package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/macos"
	"keymote/internal/targets"
)

const (
	maxActivityEntries      = 100
	defaultPTTActivateDelay = 0 // DarwinExecutor.ActivateApp 已内置前景轮询与 60ms 稳定等待
)

// skipActivateOnlyParams 在全局前景模式下复用只读参数表，避免每次按键分配新 map。
var skipActivateOnlyParams = map[string]any{"skipActivate": true}

// KeyPreview 描述 UI 键帽展示所需的实时动态文案、副标题、解析动作与语义色调。
type KeyPreview struct {
	Label    string           `json:"label"`
	Sublabel string           `json:"sublabel,omitempty"`
	ActionID targets.ActionID `json:"actionId"`
	Tone     string           `json:"tone"` // "neutral" | "accent" | "success" | "warning" | "danger"
}

// ActivityEntry 记录一次硬件、模拟器、UI 或 Hook 触发的活动事件，供动态流展示。
type ActivityEntry struct {
	ID          string           `json:"id"`
	Timestamp   time.Time        `json:"timestamp"`
	Source      string           `json:"source"` // hardware | simulator | ui | hook
	Control     string           `json:"control"`
	Gesture     string           `json:"gesture"`
	LayerIndex  int              `json:"layerIndex"`
	TargetID    string           `json:"targetId"`
	TargetName  string           `json:"targetName"`
	ActionID    targets.ActionID `json:"actionId"`
	ActionLabel string           `json:"actionLabel"`
	OK          bool             `json:"ok"`
	Message     string           `json:"message"`
}

// activePTTSession 保存一次进行中或待确认的按住说话（Push-to-Talk）会话状态。
type activePTTSession struct {
	control        au05.ControlID
	source         string
	targetID       string
	targetName     string
	targetBundleID string
	triggerKeys    []string
	autoSend       bool
	autoSendDelay  time.Duration
	startedAt      time.Time
	watchdog       *time.Timer
	cancelFn       context.CancelFunc
	token          uint64
	held           bool
	canceled       bool
}

// ActionEngine 将 AU05 输入事件与 UI 手动触发按当前图层与智能上下文规则派发给 TargetManager，
// 并维护定长活动环形缓冲区与状态回调。
type ActionEngine struct {
	mu sync.RWMutex

	store           *config.Store
	configPersister func(mutate func(*config.AppConfig)) error
	cfg             *config.AppConfig
	targetMgr       *targets.TargetManager
	exec            macos.Executor

	activeLayer     int
	actRing         [maxActivityEntries]ActivityEntry
	actHead         int // 下一条最新事件写入索引
	actCount        int
	seq             atomic.Uint64
	nowFn           func() time.Time
	pttActivateWait time.Duration

	activePTT       *activePTTSession
	heldPTTControls map[au05.ControlID]bool
	suppressGesture map[au05.ControlID]bool
	longSuppressed  map[au05.ControlID]bool

	autoSendTimer *time.Timer
	autoSendGen   uint64

	lastFocusReturn  map[string]macos.FrontmostApp
	lastFocusOrigin  map[string]macos.FrontmostApp
	lastNonTargetApp macos.FrontmostApp
	scrollActFailAt  map[string]time.Time

	nextSubID         int
	subs              map[int]func(ActivityEntry)
	ledHook           func(au05.LEDMode)
	pttHook           func(bool)
	doublePressHook   func(au05.ControlID, bool)
	actionCountedHook func(isVoice bool)
}

// NewActionEngine 构造动作引擎实例并初始化默认配置与状态映射。
func NewActionEngine(cfg *config.AppConfig, store *config.Store, targetMgr *targets.TargetManager, executor macos.Executor) *ActionEngine {
	// Step 1: 规范化配置副本，避免调用方后续修改引发数据竞争。
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	cp := cfg.Clone()
	cp.Normalize()

	// Step 2: 初始化引擎核心状态与活动订阅容器。
	return &ActionEngine{
		store:           store,
		cfg:             cp,
		targetMgr:       targetMgr,
		exec:            executor,
		activeLayer:     cp.ActiveLayer,
		nowFn:           time.Now,
		pttActivateWait: defaultPTTActivateDelay,
		heldPTTControls: make(map[au05.ControlID]bool),
		suppressGesture: make(map[au05.ControlID]bool),
		longSuppressed:  make(map[au05.ControlID]bool),
		lastFocusReturn: make(map[string]macos.FrontmostApp),
		lastFocusOrigin: make(map[string]macos.FrontmostApp),
		scrollActFailAt: make(map[string]time.Time),
		subs:            make(map[int]func(ActivityEntry)),
	}
}

// SetConfigPersister 注册单一所有者的配置持久化回调（如 StudioService），防止双写覆盖 config.json。
func (e *ActionEngine) SetConfigPersister(fn func(mutate func(*config.AppConfig)) error) {
	e.mu.Lock()
	e.configPersister = fn
	e.mu.Unlock()
}

// SyncConfig 同步内存配置快照（如导入配置后）而不触发写盘，并安全释放旧 PTT 会话。
func (e *ActionEngine) SyncConfig(cfg config.AppConfig) {
	// Step 1: 先释放活跃 PTT 会话，再原子替换配置并修剪过期抑制标记。
	e.releaseActivePTTPreserveHeld(context.Background())

	cp := cfg.Clone()
	cp.Normalize()
	e.mu.Lock()
	e.cfg = cp
	e.activeLayer = cp.ActiveLayer
	e.pruneStaleSuppressLocked()
	e.mu.Unlock()
	e.notifyDoublePressSync()
}

// SyncDisabledTargets 更新禁用目标列表，若当前 PTT 目标被禁用则立即安全释放。
func (e *ActionEngine) SyncDisabledTargets(disabled []string) {
	// Step 1: 更新配置禁用列表并检查当前 PTT 目标是否受影响。
	e.mu.Lock()
	e.cfg.DisabledTargets = append([]string(nil), disabled...)
	e.cfg.Normalize()
	shouldRelease := e.activePTT != nil && !e.activePTT.canceled && e.activePTT.targetID != "" && !e.cfg.IsTargetEnabled(e.activePTT.targetID)
	e.mu.Unlock()
	if shouldRelease {
		e.releaseActivePTTPreserveHeld(context.Background())
	}
}

// SyncDevicePrefs 同步设备偏好（滚动步长、自然滚动及手势阈值）并钳位到合法范围。
func (e *ActionEngine) SyncDevicePrefs(prefs config.DevicePrefs) {
	// Step 1: 校验并钳位长按、双击与滚动步长参数。
	if prefs.LongPressMs < 150 || prefs.LongPressMs > 1500 {
		prefs.LongPressMs = config.DefaultLongPressMs
	}
	if prefs.DoublePressMs <= 0 {
		prefs.DoublePressMs = config.DefaultDoublePressMs
	} else if prefs.DoublePressMs < 150 {
		prefs.DoublePressMs = 150
	} else if prefs.DoublePressMs > 500 {
		prefs.DoublePressMs = 500
	}
	if prefs.ScrollStep <= 0 {
		prefs.ScrollStep = config.DefaultScrollStep
	} else if prefs.ScrollStep > 12 {
		prefs.ScrollStep = 12
	}
	// Step 2: 写回内存配置。
	e.mu.Lock()
	e.cfg.Device = prefs
	e.mu.Unlock()
}

// SyncAutoJumpOnKey 更新按键自动跳转偏好（false 表示全局前景模式）。
func (e *ActionEngine) SyncAutoJumpOnKey(enabled bool) {
	e.mu.Lock()
	e.cfg.AutoJumpOnKey = enabled
	e.mu.Unlock()
}

// SyncShortcutOverrides 校验并替换引擎缓存的按应用快捷键覆写表。
func (e *ActionEngine) SyncShortcutOverrides(overrides map[string]map[string][]string) {
	// Step 1: 规范化目标 ID、动作 ID 与按键序列，过滤无效项。
	var cp map[string]map[string][]string
	if len(overrides) > 0 {
		cp = make(map[string]map[string][]string, len(overrides))
		for tid, acts := range overrides {
			normTID := strings.ToLower(strings.TrimSpace(tid))
			if normTID == "" || len(acts) == 0 {
				continue
			}
			inner := make(map[string][]string, len(acts))
			for aid, keys := range acts {
				normAID := strings.ToLower(strings.TrimSpace(aid))
				if normAID == "" || len(keys) == 0 {
					continue
				}
				if normKeys, err := config.ValidateShortcutKeys(keys); err == nil && len(normKeys) > 0 {
					inner[normAID] = normKeys
				}
			}
			if len(inner) > 0 {
				cp[normTID] = inner
			}
		}
		if len(cp) == 0 {
			cp = nil
		}
	}
	// Step 2: 加锁替换内存覆写表。
	e.mu.Lock()
	e.cfg.ShortcutOverrides = cp
	e.mu.Unlock()
}

// shortcutOverride 查询指定目标与动作的自定义快捷键覆写。
func (e *ActionEngine) shortcutOverride(targetID string, action targets.ActionID) []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cfg.GetShortcutOverride(targetID, string(action))
}

// isTargetEnabled 检查目标在配置与 TargetManager 两侧是否均处于启用状态。
func (e *ActionEngine) isTargetEnabled(id string) bool {
	// Step 1: 空目标 ID 视为通用系统上下文默认启用。
	if strings.TrimSpace(id) == "" {
		return true
	}
	e.mu.RLock()
	cfgEnabled := e.cfg.IsTargetEnabled(id)
	mgr := e.targetMgr
	e.mu.RUnlock()
	if !cfgEnabled {
		return false
	}
	if mgr != nil && !mgr.IsTargetEnabled(id) {
		return false
	}
	return true
}

// persistConfig 通过单一所有者 persister 或本地 store 持久化配置变更。
func (e *ActionEngine) persistConfig(mutate func(*config.AppConfig)) error {
	// Step 1: 读锁获取持久化回调或配置克隆。
	e.mu.RLock()
	persister := e.configPersister
	store := e.store
	var cfgCopy *config.AppConfig
	if persister == nil && store != nil {
		cfgCopy = e.cfg.Clone()
	}
	e.mu.RUnlock()

	// Step 2: 优先调用外部单一所有者持久化回调。
	if persister != nil {
		return persister(mutate)
	}
	if store != nil && cfgCopy != nil {
		if mutate != nil {
			mutate(cfgCopy)
		}
		return store.Save(cfgCopy)
	}
	return nil
}

// SetLEDHintCallback 注册状态驱动的 AU05 LED 指示灯模式回调。
func (e *ActionEngine) SetLEDHintCallback(fn func(au05.LEDMode)) {
	e.mu.Lock()
	e.ledHook = fn
	e.mu.Unlock()
}

// SetPTTStateCallback 注册 PTT 激活状态变化回调。
func (e *ActionEngine) SetPTTStateCallback(fn func(active bool)) {
	e.mu.Lock()
	e.pttHook = fn
	e.mu.Unlock()
}

// SetActionCountedCallback 注册单次完成动作统计回调（仅在真实用户动作完成时触发一次，不含 ptt_start/hook/失败）。
func (e *ActionEngine) SetActionCountedCallback(fn func(isVoice bool)) {
	e.mu.Lock()
	e.actionCountedHook = fn
	e.mu.Unlock()
}

// SetDoublePressSyncCallback 注册双击启用状态同步回调，并立即同步当前图层状态。
func (e *ActionEngine) SetDoublePressSyncCallback(fn func(ctrl au05.ControlID, enabled bool)) {
	e.mu.Lock()
	e.doublePressHook = fn
	e.mu.Unlock()
	if fn != nil {
		e.notifyDoublePressSync()
	}
}

// doublePressStatesLocked 在持锁状态下计算当前图层 4 个控件是否需要开启双击手势检测。
func (e *ActionEngine) doublePressStatesLocked() [4]bool {
	// Step 1: 定位当前有效图层，PTT 控件强制关闭双击以保证 0ms 零延迟。
	var states [4]bool
	if len(e.cfg.Layers) == 0 {
		return states
	}
	idx := e.activeLayer
	if idx < 0 || idx >= len(e.cfg.Layers) {
		idx = 0
	}
	layer := e.cfg.Layers[idx]
	// Step 2: 计算 3 个按键与旋钮按压的双击启用位。
	for i := 0; i < 3 && i < len(layer.Keys); i++ {
		ctrl := au05.ControlID(i)
		if isPTT, _ := e.isControlPTTLocked(layer, ctrl); isPTT {
			states[i] = false
			continue
		}
		states[i] = layer.Keys[i].EffectiveDouble() != ""
	}
	if isPTT, _ := e.isControlPTTLocked(layer, au05.ControlKnobPress); !isPTT {
		states[3] = layer.Knob.EffectiveDoublePress() != ""
	}
	return states
}

// notifyDoublePressSync 在锁外将当前图层双击状态推送给设备手势管理器。
func (e *ActionEngine) notifyDoublePressSync() {
	// Step 1: 读锁快照回调与状态，解锁后逐控件通知。
	e.mu.RLock()
	fn := e.doublePressHook
	states := e.doublePressStatesLocked()
	e.mu.RUnlock()
	if fn != nil {
		for i, enabled := range states {
			fn(au05.ControlID(i), enabled)
		}
	}
}

// Subscribe 注册活动流订阅者，并返回取消订阅函数。
func (e *ActionEngine) Subscribe(fn func(ActivityEntry)) func() {
	// Step 1: 忽略空回调并分配递增订阅 ID。
	if fn == nil {
		return func() {}
	}
	e.mu.Lock()
	e.nextSubID++
	id := e.nextSubID
	e.subs[id] = fn
	e.mu.Unlock()
	return func() {
		e.mu.Lock()
		delete(e.subs, id)
		e.mu.Unlock()
	}
}

// PTTActive 返回当前是否存在尚未取消的按住说话会话。
func (e *ActionEngine) PTTActive() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activePTT != nil && !e.activePTT.canceled
}

// PTTConfig 返回当前按住说话配置的深拷贝。
func (e *ActionEngine) PTTConfig() config.PTTConfig {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := e.cfg.PTT
	out.TriggerKeys = append([]string(nil), e.cfg.PTT.TriggerKeys...)
	return out
}

// UpdatePTTConfig 校验、更新并持久化按住说话配置；若停用时正在录音则先安全释放。
func (e *ActionEngine) UpdatePTTConfig(ptt config.PTTConfig) error {
	// Step 1: 规范化并校验触发键序列合法性。
	ptt.Normalize()
	if _, err := macos.ParseHoldKey(ptt.TriggerKeys); err != nil {
		return fmt.Errorf("invalid PTT trigger keys %v: %w", ptt.TriggerKeys, err)
	}

	// Step 2: 更新内存配置并在停用时释放活跃 PTT 会话。
	e.mu.Lock()
	e.cfg.PTT = ptt
	e.pruneStaleSuppressLocked()
	shouldRelease := !ptt.Enabled && e.activePTT != nil
	e.mu.Unlock()

	if shouldRelease {
		e.releaseActivePTTPreserveHeld(context.Background())
	}
	e.notifyDoublePressSync()
	return e.persistConfig(func(c *config.AppConfig) {
		c.PTT = ptt
		c.PTT.TriggerKeys = append([]string(nil), ptt.TriggerKeys...)
	})
}

// ActiveLayer 返回当前 0 基图层索引。
func (e *ActionEngine) ActiveLayer() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activeLayer
}

// SetActiveLayer 切换到指定图层索引并持久化，切换前安全结束活跃 PTT 与待发送定时器。
func (e *ActionEngine) SetActiveLayer(idx int) error {
	// Step 1: 切换图层前安全释放活跃 PTT（保留仍按住键的抑制状态）。
	e.releaseActivePTTPreserveHeld(context.Background())

	// Step 2: 校验索引并更新图层与双击状态。
	e.mu.Lock()
	if idx < 0 || idx >= len(e.cfg.Layers) {
		e.mu.Unlock()
		return fmt.Errorf("layer index %d out of range [0, %d)", idx, len(e.cfg.Layers))
	}
	e.activeLayer = idx
	e.cfg.ActiveLayer = idx
	e.cancelAutoSendLocked()
	e.pruneStaleSuppressLocked()
	e.mu.Unlock()
	e.notifyDoublePressSync()

	return e.persistConfig(func(c *config.AppConfig) {
		c.ActiveLayer = idx
	})
}

// Layers 返回当前全部图层键位配置的深拷贝。
func (e *ActionEngine) Layers() []config.LayerConfig {
	e.mu.RLock()
	defer e.mu.RUnlock()
	cp := e.cfg.Clone()
	return cp.Layers
}

// UpdateLayers 替换全部图层配置、规范化并持久化。
func (e *ActionEngine) UpdateLayers(layers []config.LayerConfig) error {
	// Step 1: 校验非空并释放活跃 PTT 会话。
	if len(layers) == 0 {
		return errors.New("at least one layer is required")
	}
	e.releaseActivePTTPreserveHeld(context.Background())

	// Step 2: 原子更新图层与越界索引钳位，同步双击检测后落盘。
	e.mu.Lock()
	e.cfg.Layers = layers
	if e.activeLayer >= len(e.cfg.Layers) {
		e.activeLayer = len(e.cfg.Layers) - 1
	}
	if e.activeLayer < 0 {
		e.activeLayer = 0
	}
	e.cfg.ActiveLayer = e.activeLayer
	e.cfg.Normalize()
	e.pruneStaleSuppressLocked()
	layersCopy := e.cfg.Clone().Layers
	activeLayer := e.activeLayer
	e.mu.Unlock()
	e.notifyDoublePressSync()

	return e.persistConfig(func(c *config.AppConfig) {
		c.Layers = layersCopy
		c.ActiveLayer = activeLayer
	})
}

// ApplyKeymapPreset 应用指定内置键位预设方案，钳位越界活动层索引、同步双击检测并持久化。
func (e *ActionEngine) ApplyKeymapPreset(presetID string) error {
	// Step 1: 查找并校验内置预设。
	preset, ok := config.LookupKeymapPreset(presetID)
	if !ok {
		return fmt.Errorf("unknown keymap preset %q", presetID)
	}
	return e.ApplyLayerSet(preset.Layers, preset.ID)
}

// ApplyLayerSet 应用任意合法图层集合（内置或自定义预设），钳位越界活动层索引、同步双击检测并持久化。
func (e *ActionEngine) ApplyLayerSet(layers []config.LayerConfig, presetID string) error {
	// Step 1: 校验图层非空并在切换前安全释放活跃 PTT 会话。
	if len(layers) == 0 {
		return errors.New("at least one layer is required")
	}
	e.releaseActivePTTPreserveHeld(context.Background())

	// Step 2: 原子替换图层并钳位活动层索引（如 3 层切 2 层时将索引 2 钳位至 1）。
	e.mu.Lock()
	e.cfg.Layers = layers
	if e.activeLayer >= len(e.cfg.Layers) {
		e.activeLayer = len(e.cfg.Layers) - 1
	}
	if e.activeLayer < 0 {
		e.activeLayer = 0
	}
	e.cfg.ActiveLayer = e.activeLayer
	e.cfg.Normalize()
	if trimmed := strings.TrimSpace(presetID); trimmed != "" && e.cfg.KeymapPreset == config.PresetCustom {
		e.cfg.KeymapPreset = trimmed
	}
	e.cancelAutoSendLocked()
	e.pruneStaleSuppressLocked()
	layersCopy := e.cfg.Clone().Layers
	activeLayer := e.activeLayer
	resolvedPreset := e.cfg.KeymapPreset
	e.mu.Unlock()
	e.notifyDoublePressSync()

	// Step 3: 持久化预设图层、活动层索引与预设标识。
	return e.persistConfig(func(c *config.AppConfig) {
		c.Layers = layersCopy
		c.ActiveLayer = activeLayer
		c.KeymapPreset = resolvedPreset
	})
}

// IsScrollRotaryEvent 判断旋钮旋转事件在当前活动层是否绑定为连续滚屏动作（仅滚屏允许合流多格）。
func (e *ActionEngine) IsScrollRotaryEvent(ev au05.InputEvent) bool {
	// Step 1: 过滤非旋转手势，读锁提取当前活动层对应的旋钮动作。
	if ev.Gesture != au05.GestureRotateCW && ev.Gesture != au05.GestureRotateCCW {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if len(e.cfg.Layers) == 0 {
		return false
	}
	idx := e.activeLayer
	if idx < 0 || idx >= len(e.cfg.Layers) {
		idx = 0
	}
	actionStr, _ := resolveLayerBinding(e.cfg.Layers[idx], ev.Control, ev.Gesture)
	act := targets.ActionID(actionStr)
	return act == targets.ActionScrollUp || act == targets.ActionScrollDown
}

// ResetLayer 将指定图层（0..2）恢复为出厂默认映射并持久化。
func (e *ActionEngine) ResetLayer(layerIdx int) error {
	// Step 1: 校验图层索引并释放活跃 PTT 会话。
	defaults := config.DefaultLayers()
	if layerIdx < 0 || layerIdx >= len(defaults) {
		return fmt.Errorf("layer index %d out of range [0, %d)", layerIdx, len(defaults))
	}
	e.releaseActivePTTPreserveHeld(context.Background())

	// Step 2: 恢复目标图层默认配置并持久化。
	e.mu.Lock()
	for len(e.cfg.Layers) <= layerIdx {
		e.cfg.Layers = append(e.cfg.Layers, defaults[len(e.cfg.Layers)])
	}
	e.cfg.Layers[layerIdx] = defaults[layerIdx]
	e.cfg.Normalize()
	e.pruneStaleSuppressLocked()
	layersCopy := e.cfg.Clone().Layers
	e.mu.Unlock()
	e.notifyDoublePressSync()

	return e.persistConfig(func(c *config.AppConfig) {
		c.Layers = layersCopy
	})
}

// ResetAllLayers 将全部图层恢复为出厂默认并切回第 0 层。
func (e *ActionEngine) ResetAllLayers() error {
	// Step 1: 释放活跃 PTT 并重置所有图层与激活层索引。
	e.releaseActivePTTPreserveHeld(context.Background())

	e.mu.Lock()
	e.cfg.Layers = config.DefaultLayers()
	e.activeLayer = 0
	e.cfg.ActiveLayer = 0
	e.cfg.Normalize()
	e.pruneStaleSuppressLocked()
	layersCopy := e.cfg.Clone().Layers
	e.mu.Unlock()
	e.notifyDoublePressSync()

	return e.persistConfig(func(c *config.AppConfig) {
		c.Layers = layersCopy
		c.ActiveLayer = 0
	})
}

// pruneStaleSuppressLocked 仅保留物理上仍处于按住状态的 PTT 控件手势抑制标记。
func (e *ActionEngine) pruneStaleSuppressLocked() {
	for ctrl := range e.suppressGesture {
		if !e.heldPTTControls[ctrl] {
			delete(e.suppressGesture, ctrl)
			delete(e.longSuppressed, ctrl)
		}
	}
}

// cancelAutoSendLocked 在持锁状态下递增代数并停止待执行的自动发送定时器。
func (e *ActionEngine) cancelAutoSendLocked() {
	e.autoSendGen++
	if e.autoSendTimer != nil {
		e.autoSendTimer.Stop()
		e.autoSendTimer = nil
	}
}

// ResolveKeyPreview 计算单个物理键帽（keyIdx 0..2）在当前上下文中的动态文案与色调预览。
func (e *ActionEngine) ResolveKeyPreview(layerIdx, keyIdx int) KeyPreview {
	// Step 1: 读锁拷贝键槽配置与 PTT 状态，避免解锁后出现切片竞争。
	slot, hasSlot, pttEnabled, pttKeys, pttHeldOnKey, targetMgr := e.snapshotKeySlotForPreview(layerIdx, keyIdx)
	if !hasSlot {
		return KeyPreview{
			Label:    fmt.Sprintf("Key %d", keyIdx+1),
			ActionID: targets.ActionFocus,
			Tone:     "neutral",
		}
	}

	// Step 2: 优先返回按住说话模式预览。
	if pttEnabled && isKeySlotPTT(slot) {
		return buildPTTKeyPreview(pttHeldOnKey, pttKeys)
	}

	// Step 3: 解析关联目标实时状态，优先匹配智能确认/取消预览，否则回退静态动作预览。
	liveStatus := resolvePreviewTargetStatus(targetMgr, slot.ShortTarget)
	shortAct := targets.ActionID(strings.TrimSpace(slot.Short))
	dblAct := targets.ActionID(slot.EffectiveDouble())
	subHint := buildKeyPreviewSublabel(slot)
	if smart, ok := buildSmartKeyPreview(shortAct, dblAct, liveStatus, subHint); ok {
		return smart
	}
	return buildStaticKeyPreview(slot.Label, shortAct, subHint)
}

// buildKeyPreviewSublabel 按双击优先、长按其次的策略构造键帽副标题提示文案。
func buildKeyPreviewSublabel(slot config.KeySlotConfig) string {
	// Step 1: 优先突出双击取消或其它双击绑定提示。
	if dbl := targets.ActionID(slot.EffectiveDouble()); dbl != "" {
		if dbl == targets.ActionSmartCancel || dbl == targets.ActionStop || dbl == targets.ActionReject {
			return "双击取消"
		}
		return "双击 " + shortActionLabel(dbl)
	}
	// Step 2: 未配置双击时回退显示长按提示。
	if longAct := targets.ActionID(strings.TrimSpace(slot.Long)); longAct != "" {
		return "长按 " + shortActionLabel(longAct)
	}
	return ""
}

// snapshotKeySlotForPreview 在读锁下安全提取键帽预览所需的键槽副本与 PTT 状态。
func (e *ActionEngine) snapshotKeySlotForPreview(layerIdx, keyIdx int) (config.KeySlotConfig, bool, bool, []string, bool, *targets.TargetManager) {
	// Step 1: 读锁解析图层索引与键槽值拷贝。
	e.mu.RLock()
	defer e.mu.RUnlock()

	if layerIdx < 0 {
		layerIdx = e.activeLayer
	}
	if layerIdx < 0 || layerIdx >= len(e.cfg.Layers) {
		layerIdx = 0
	}
	var slot config.KeySlotConfig
	hasSlot := false
	if len(e.cfg.Layers) > 0 && keyIdx >= 0 && keyIdx < len(e.cfg.Layers[layerIdx].Keys) {
		slot = e.cfg.Layers[layerIdx].Keys[keyIdx]
		hasSlot = true
	}
	pttKeys := append([]string(nil), e.cfg.PTT.TriggerKeys...)
	pttHeldOnKey := e.activePTT != nil && !e.activePTT.canceled && e.activePTT.control == au05.ControlID(keyIdx)
	return slot, hasSlot, e.cfg.PTT.Enabled, pttKeys, pttHeldOnKey, e.targetMgr
}

// isKeySlotPTT 判断键槽是否配置为按住说话模式。
func isKeySlotPTT(slot config.KeySlotConfig) bool {
	return strings.EqualFold(strings.TrimSpace(slot.Mode), config.KeyModePushToTalk) ||
		strings.EqualFold(strings.TrimSpace(slot.Short), string(targets.ActionPushToTalk))
}

// buildPTTKeyPreview 构造按住说话键帽在待机或录音中的展示内容。
func buildPTTKeyPreview(held bool, pttKeys []string) KeyPreview {
	// Step 1: 根据当前是否按住切换状态文案与强调色。
	if held {
		return KeyPreview{
			Label:    "正在录音...",
			Sublabel: formatTriggerHint(pttKeys),
			ActionID: targets.ActionPushToTalk,
			Tone:     "success",
		}
	}
	return KeyPreview{
		Label:    "按住说话",
		Sublabel: formatTriggerHint(pttKeys),
		ActionID: targets.ActionPushToTalk,
		Tone:     "accent",
	}
}

// resolvePreviewTargetStatus 查询键槽关联目标的实时 AgentStatus。
func resolvePreviewTargetStatus(targetMgr *targets.TargetManager, shortTarget string) targets.AgentStatus {
	// Step 1: 优先使用键槽绑定的覆写目标，否则回退当前激活目标。
	if targetMgr == nil {
		return targets.StatusIdle
	}
	tid := strings.TrimSpace(shortTarget)
	if tid == "" {
		tid = targetMgr.ActiveTargetID()
	}
	if tid == "" {
		return targets.StatusIdle
	}
	return targetMgr.GetStatus(tid).Status
}

// buildSmartKeyPreview 根据实时状态构造 smart_confirm 与 smart_cancel 的动态键帽预览。
func buildSmartKeyPreview(shortAct, dblAct targets.ActionID, liveStatus targets.AgentStatus, subHint string) (KeyPreview, bool) {
	// Step 1: 分支匹配智能确认与智能取消动作，结合双击取消提示生成动态文案。
	switch shortAct {
	case targets.ActionSmartConfirm:
		if liveStatus == targets.StatusWaitingApproval {
			sub := "等待审批"
			if dblAct == targets.ActionSmartCancel || dblAct == targets.ActionReject {
				sub = "等待审批 · 双击拒绝"
			}
			return KeyPreview{Label: "批准操作", Sublabel: sub, ActionID: targets.ActionApprove, Tone: "warning"}, true
		}
		return KeyPreview{Label: "发送消息", Sublabel: subHint, ActionID: targets.ActionSend, Tone: "accent"}, true
	case targets.ActionSmartCancel:
		switch liveStatus {
		case targets.StatusWaitingApproval:
			return KeyPreview{Label: "拒绝操作", Sublabel: "等待审批", ActionID: targets.ActionReject, Tone: "danger"}, true
		case targets.StatusRunning:
			return KeyPreview{Label: "停止生成", Sublabel: "运行中", ActionID: targets.ActionStop, Tone: "warning"}, true
		default:
			return KeyPreview{Label: "取消 / 停止", Sublabel: subHint, ActionID: targets.ActionStop, Tone: "neutral"}, true
		}
	default:
		return KeyPreview{}, false
	}
}

// buildStaticKeyPreview 构造常规静态动作键帽的文案与色调。
func buildStaticKeyPreview(rawLabel string, shortAct targets.ActionID, longHint string) KeyPreview {
	// Step 1: 计算展示文案并按动作类型映射语义色调。
	label := strings.TrimSpace(rawLabel)
	if label == "" {
		label = shortActionLabel(shortAct)
	}
	tone := "neutral"
	switch shortAct {
	case targets.ActionVoiceToggle, targets.ActionDictation, targets.ActionFocus:
		tone = "accent"
	case targets.ActionApprove:
		tone = "success"
	case targets.ActionStop:
		tone = "warning"
	case targets.ActionReject:
		tone = "danger"
	}
	return KeyPreview{
		Label:    label,
		Sublabel: longHint,
		ActionID: shortAct,
		Tone:     tone,
	}
}

// ResolveLayerKeyPreviews 返回指定图层 3 个物理键帽的实时预览列表。
func (e *ActionEngine) ResolveLayerKeyPreviews(layerIdx int) []KeyPreview {
	out := make([]KeyPreview, 3)
	for i := 0; i < 3; i++ {
		out[i] = e.ResolveKeyPreview(layerIdx, i)
	}
	return out
}

// isControlPTTLocked 在持锁状态下判断指定控件在当前图层是否作为按住说话键使用。
func (e *ActionEngine) isControlPTTLocked(layer config.LayerConfig, control au05.ControlID) (bool, string) {
	// Step 1: PTT 总开关关闭时所有控件均按常规手势处理。
	if !e.cfg.PTT.Enabled {
		return false, ""
	}
	switch control {
	case au05.ControlKey1, au05.ControlKey2, au05.ControlKey3:
		idx := int(control)
		if idx < len(layer.Keys) {
			slot := layer.Keys[idx]
			if isKeySlotPTT(slot) {
				return true, strings.TrimSpace(slot.ShortTarget)
			}
		}
	case au05.ControlKnobPress:
		if strings.EqualFold(strings.TrimSpace(layer.Knob.Press), string(targets.ActionPushToTalk)) {
			return true, ""
		}
	}
	return false, ""
}

// HandleInputEvent 处理硬件或模拟器发出的 AU05 输入事件。
func (e *ActionEngine) HandleInputEvent(ctx context.Context, ev au05.InputEvent) *ActivityEntry {
	return e.HandleInputEventWithParams(ctx, ev, nil)
}

// HandleInputEventWithParams 处理带可选扩展参数（如合并后的旋钮步数）的 AU05 输入事件。
func (e *ActionEngine) HandleInputEventWithParams(ctx context.Context, ev au05.InputEvent, params map[string]any) *ActivityEntry {
	// Step 1: 在锁内同步解析图层绑定与 PTT 边沿/抑制状态，避免切片并发竞争。
	source := "hardware"
	if ev.Simulated {
		source = "simulator"
	}
	actionStr, override, pttAction, pttTarget, pttToken := e.classifyInputEvent(ev)

	// Step 2: 优先派发按住说话开始/松开边沿或丢弃被抑制手势。
	switch pttAction {
	case pttEdgeStart:
		entry := e.startPTT(ctx, source, ev.Control, pttTarget)
		return &entry
	case pttEdgeStop:
		return e.releasePTTSession(ctx, pttToken, "key_up", true)
	case pttEdgeSwallow:
		return nil
	}

	// Step 3: 派发常规按键或旋钮动作。
	if actionStr == "" || strings.EqualFold(actionStr, "none") {
		return nil
	}
	entry := e.ExecuteAction(ctx, source, ev.Control.String(), string(ev.Gesture), targets.ActionID(actionStr), override, params)
	return &entry
}

type pttEdgeKind int

const (
	pttEdgeNone pttEdgeKind = iota
	pttEdgeStart
	pttEdgeStop
	pttEdgeSwallow
)

// classifyInputEvent 在互斥锁保护下完成图层绑定解析、PTT 边沿判定及防重触发手势抑制。
func (e *ActionEngine) classifyInputEvent(ev au05.InputEvent) (string, string, pttEdgeKind, string, uint64) {
	// Step 1: 读取当前图层、PTT 判定与动作绑定。
	e.mu.Lock()
	defer e.mu.Unlock()

	layerIdx := e.activeLayer
	if layerIdx < 0 || layerIdx >= len(e.cfg.Layers) {
		layerIdx = 0
	}
	layer := e.cfg.Layers[layerIdx]
	isPTT, targetOverride := e.isControlPTTLocked(layer, ev.Control)
	actionStr, override := resolveLayerBinding(layer, ev.Control, ev.Gesture)

	// Step 2: 根据手势类型更新按住/抑制状态并返回派发决策。
	switch ev.Gesture {
	case au05.GestureDown:
		if !isPTT {
			delete(e.heldPTTControls, ev.Control)
			delete(e.suppressGesture, ev.Control)
			delete(e.longSuppressed, ev.Control)
			return "", "", pttEdgeSwallow, "", 0
		}
		e.heldPTTControls[ev.Control] = true
		e.suppressGesture[ev.Control] = true
		delete(e.longSuppressed, ev.Control)
		return "", "", pttEdgeStart, targetOverride, 0

	case au05.GestureUp:
		delete(e.heldPTTControls, ev.Control)
		if e.longSuppressed[ev.Control] {
			delete(e.longSuppressed, ev.Control)
			delete(e.suppressGesture, ev.Control)
		}
		if e.activePTT != nil && e.activePTT.control == ev.Control {
			return "", "", pttEdgeStop, "", e.activePTT.token
		}
		return "", "", pttEdgeSwallow, "", 0

	case au05.GestureShortPress, au05.GestureDoublePress:
		if e.suppressGesture[ev.Control] || (e.activePTT != nil && e.activePTT.control == ev.Control) {
			delete(e.suppressGesture, ev.Control)
			delete(e.longSuppressed, ev.Control)
			return "", "", pttEdgeSwallow, "", 0
		}

	case au05.GestureLongPress:
		if e.suppressGesture[ev.Control] || (e.activePTT != nil && e.activePTT.control == ev.Control) {
			e.longSuppressed[ev.Control] = true
			return "", "", pttEdgeSwallow, "", 0
		}
	}
	return actionStr, override, pttEdgeNone, "", 0
}
