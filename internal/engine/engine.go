package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"vibe-key-studio/internal/au05"
	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
	"vibe-key-studio/internal/targets"
)

const (
	maxActivityEntries      = 100
	defaultPTTActivateDelay = 0 // DarwinExecutor.ActivateApp already polls frontmost + 60ms settle
)

// skipActivateOnlyParams avoids per-keypress map allocation in Global Foreground Mode.
var skipActivateOnlyParams = map[string]any{"skipActivate": true}

// KeyPreview describes the live, context-resolved keycap presentation for the UI deck.
type KeyPreview struct {
	Label    string           `json:"label"`
	Sublabel string           `json:"sublabel,omitempty"`
	ActionID targets.ActionID `json:"actionId"`
	Tone     string           `json:"tone"` // "neutral" | "accent" | "success" | "warning" | "danger"
}

// ActivityEntry records a single dispatched hardware/UI/hook event for the studio activity feed.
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

// ActionEngine translates AU05 InputEvents (and manual UI triggers) through the active Layer
// and context-smart rules into TargetManager actions, recording an ActivityEntry ring buffer.
type ActionEngine struct {
	mu sync.RWMutex

	store           *config.Store
	configPersister func(mutate func(*config.AppConfig)) error
	cfg             *config.AppConfig
	targetMgr       *targets.TargetManager
	exec            macos.Executor

	activeLayer     int
	actRing         [maxActivityEntries]ActivityEntry
	actHead         int // index where next newest entry will be written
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
	lastNonTargetApp macos.FrontmostApp
	scrollActFailAt  map[string]time.Time

	nextSubID       int
	subs            map[int]func(ActivityEntry)
	ledHook         func(au05.LEDMode)
	pttHook         func(bool)
	doublePressHook func(au05.ControlID, bool)
}

// NewActionEngine constructs an ActionEngine.
func NewActionEngine(cfg *config.AppConfig, store *config.Store, targetMgr *targets.TargetManager, executor macos.Executor) *ActionEngine {
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	cp := cfg.Clone()
	cp.Normalize()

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
		scrollActFailAt: make(map[string]time.Time),
		subs:            make(map[int]func(ActivityEntry)),
	}
}

// SetConfigPersister installs a single-owner persistence callback (e.g. StudioService).
// When set, ActionEngine NEVER writes its local copy of AppConfig directly to Store, preventing
// dual-owner config.json overwrites.
func (e *ActionEngine) SetConfigPersister(fn func(mutate func(*config.AppConfig)) error) {
	e.mu.Lock()
	e.configPersister = fn
	e.mu.Unlock()
}

// SyncConfig replaces ActionEngine's in-memory AppConfig snapshot (e.g. after ImportBundle)
// without writing back to disk.
func (e *ActionEngine) SyncConfig(cfg config.AppConfig) {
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

// SyncDisabledTargets updates ActionEngine's cached DisabledTargets list cleanly without
// resetting layers; if the currently active PTT session targets a newly disabled app, it is released safely.
func (e *ActionEngine) SyncDisabledTargets(disabled []string) {
	e.mu.Lock()
	e.cfg.DisabledTargets = append([]string(nil), disabled...)
	e.cfg.Normalize()
	shouldRelease := e.activePTT != nil && !e.activePTT.canceled && e.activePTT.targetID != "" && !e.cfg.IsTargetEnabled(e.activePTT.targetID)
	e.mu.Unlock()
	if shouldRelease {
		e.releaseActivePTTPreserveHeld(context.Background())
	}
}

// SyncDevicePrefs updates ActionEngine's cached DevicePrefs (scroll step, natural scroll, gesture thresholds).
func (e *ActionEngine) SyncDevicePrefs(prefs config.DevicePrefs) {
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
	e.mu.Lock()
	e.cfg.Device = prefs
	e.mu.Unlock()
}

// SyncAutoJumpOnKey updates ActionEngine's cached AutoJumpOnKey preference (false = Global Foreground Mode).
func (e *ActionEngine) SyncAutoJumpOnKey(enabled bool) {
	e.mu.Lock()
	e.cfg.AutoJumpOnKey = enabled
	e.mu.Unlock()
}

// SyncShortcutOverrides replaces ActionEngine's cached per-app shortcut overrides cleanly.
func (e *ActionEngine) SyncShortcutOverrides(overrides map[string]map[string][]string) {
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
	e.mu.Lock()
	e.cfg.ShortcutOverrides = cp
	e.mu.Unlock()
}

func (e *ActionEngine) shortcutOverride(targetID string, action targets.ActionID) []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cfg.GetShortcutOverride(targetID, string(action))
}

func (e *ActionEngine) isTargetEnabled(id string) bool {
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

func (e *ActionEngine) persistConfig(mutate func(*config.AppConfig)) error {
	e.mu.RLock()
	persister := e.configPersister
	store := e.store
	var cfgCopy *config.AppConfig
	if persister == nil && store != nil {
		cfgCopy = e.cfg.Clone()
	}
	e.mu.RUnlock()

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

// SetLEDHintCallback registers an optional callback notified with recommended AU05 LEDMode
// when status-driven updates occur.
func (e *ActionEngine) SetLEDHintCallback(fn func(au05.LEDMode)) {
	e.mu.Lock()
	e.ledHook = fn
	e.mu.Unlock()
}

// SetPTTStateCallback registers an optional callback notified whenever PTTActive() changes.
func (e *ActionEngine) SetPTTStateCallback(fn func(active bool)) {
	e.mu.Lock()
	e.pttHook = fn
	e.mu.Unlock()
}

// SetDoublePressSyncCallback registers a callback invoked whenever the active layer's knob
// double-press enabled state changes (e.g. to sync au05.Manager.SetDoublePressEnabled).
func (e *ActionEngine) SetDoublePressSyncCallback(fn func(ctrl au05.ControlID, enabled bool)) {
	e.mu.Lock()
	e.doublePressHook = fn
	e.mu.Unlock()
	if fn != nil {
		e.notifyDoublePressSync()
	}
}

func (e *ActionEngine) doublePressStatesLocked() [4]bool {
	var states [4]bool
	if len(e.cfg.Layers) == 0 {
		return states
	}
	idx := e.activeLayer
	if idx < 0 || idx >= len(e.cfg.Layers) {
		idx = 0
	}
	layer := e.cfg.Layers[idx]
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

func (e *ActionEngine) notifyDoublePressSync() {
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

// Subscribe registers a callback invoked on every new ActivityEntry.
func (e *ActionEngine) Subscribe(fn func(ActivityEntry)) func() {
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

// PTTActive reports whether a Push-to-Talk hold session is currently active (pending or held).
func (e *ActionEngine) PTTActive() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activePTT != nil && !e.activePTT.canceled
}

// PTTConfig returns a copy of the current Push-to-Talk configuration.
func (e *ActionEngine) PTTConfig() config.PTTConfig {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := e.cfg.PTT
	out.TriggerKeys = append([]string(nil), e.cfg.PTT.TriggerKeys...)
	return out
}

// UpdatePTTConfig normalizes, stores, and persists Push-to-Talk settings.
// If PTT is disabled while a hold is active, the active PTT key is released safely.
func (e *ActionEngine) UpdatePTTConfig(ptt config.PTTConfig) error {
	ptt.Normalize()
	if _, err := macos.ParseHoldKey(ptt.TriggerKeys); err != nil {
		return fmt.Errorf("invalid PTT trigger keys %v: %w", ptt.TriggerKeys, err)
	}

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

// ActiveLayer returns the current 0-based layer index.
func (e *ActionEngine) ActiveLayer() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activeLayer
}

// SetActiveLayer switches to a specific layer index and persists config.
// Any active Push-to-Talk hold or pending AutoSend timer is safely cancelled first,
// while preserving gesture suppression for any key still physically held down.
func (e *ActionEngine) SetActiveLayer(idx int) error {
	e.releaseActivePTTPreserveHeld(context.Background())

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

// Layers returns a copy of the configured keymap layers.
func (e *ActionEngine) Layers() []config.LayerConfig {
	e.mu.RLock()
	defer e.mu.RUnlock()
	cp := e.cfg.Clone()
	return cp.Layers
}

// UpdateLayers replaces the layer keymap configuration and persists it.
func (e *ActionEngine) UpdateLayers(layers []config.LayerConfig) error {
	if len(layers) == 0 {
		return errors.New("at least one layer is required")
	}
	e.releaseActivePTTPreserveHeld(context.Background())

	e.mu.Lock()
	e.cfg.Layers = layers
	e.cfg.Normalize()
	if e.activeLayer >= len(e.cfg.Layers) {
		e.activeLayer = 0
		e.cfg.ActiveLayer = 0
	}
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

// ResetLayer restores a single layer (0..2) back to its clean factory default mapping and persists.
func (e *ActionEngine) ResetLayer(layerIdx int) error {
	defaults := config.DefaultLayers()
	if layerIdx < 0 || layerIdx >= len(defaults) {
		return fmt.Errorf("layer index %d out of range [0, %d)", layerIdx, len(defaults))
	}
	e.releaseActivePTTPreserveHeld(context.Background())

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

// ResetAllLayers restores all keymap layers to factory defaults and resets ActiveLayer to 0.
func (e *ActionEngine) ResetAllLayers() error {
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

// pruneStaleSuppressLocked keeps suppression ONLY for controls still physically held in a PTT cycle.
func (e *ActionEngine) pruneStaleSuppressLocked() {
	for ctrl := range e.suppressGesture {
		if !e.heldPTTControls[ctrl] {
			delete(e.suppressGesture, ctrl)
			delete(e.longSuppressed, ctrl)
		}
	}
}

func (e *ActionEngine) cancelAutoSendLocked() {
	e.autoSendGen++
	if e.autoSendTimer != nil {
		e.autoSendTimer.Stop()
		e.autoSendTimer = nil
	}
}

// ResolveKeyPreview computes the dynamic, context-aware label, sublabel, resolved action, and visual tone
// for a single physical keycap (keyIdx 0..2) on layerIdx (pass <0 for ActiveLayer).
func (e *ActionEngine) ResolveKeyPreview(layerIdx, keyIdx int) KeyPreview {
	e.mu.RLock()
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
	pttEnabled := e.cfg.PTT.Enabled
	pttKeys := append([]string(nil), e.cfg.PTT.TriggerKeys...)
	pttHeldOnKey := e.activePTT != nil && !e.activePTT.canceled && e.activePTT.control == au05.ControlID(keyIdx)
	targetMgr := e.targetMgr
	e.mu.RUnlock()

	if !hasSlot {
		return KeyPreview{
			Label:    fmt.Sprintf("Key %d", keyIdx+1),
			ActionID: targets.ActionFocus,
			Tone:     "neutral",
		}
	}

	// 1. Push-to-Talk keycap preview.
	if pttEnabled && (strings.EqualFold(strings.TrimSpace(slot.Mode), config.KeyModePushToTalk) ||
		strings.EqualFold(strings.TrimSpace(slot.Short), string(targets.ActionPushToTalk))) {
		if pttHeldOnKey {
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

	// Determine live status of the target this key acts on.
	liveStatus := targets.StatusIdle
	if targetMgr != nil {
		tid := strings.TrimSpace(slot.ShortTarget)
		if tid == "" {
			tid = targetMgr.ActiveTargetID()
		}
		if tid != "" {
			liveStatus = targetMgr.GetStatus(tid).Status
		}
	}

	shortAct := targets.ActionID(strings.TrimSpace(slot.Short))
	longAct := targets.ActionID(strings.TrimSpace(slot.Long))
	longHint := ""
	if longAct != "" {
		longHint = "长按 " + shortActionLabel(longAct)
	}

	// 2. Context-smart confirm & cancel previews.
	switch shortAct {
	case targets.ActionSmartConfirm:
		if liveStatus == targets.StatusWaitingApproval {
			return KeyPreview{
				Label:    "批准操作",
				Sublabel: "等待审批",
				ActionID: targets.ActionApprove,
				Tone:     "warning",
			}
		}
		return KeyPreview{
			Label:    "发送消息",
			Sublabel: longHint,
			ActionID: targets.ActionSend,
			Tone:     "accent",
		}

	case targets.ActionSmartCancel:
		switch liveStatus {
		case targets.StatusWaitingApproval:
			return KeyPreview{
				Label:    "拒绝操作",
				Sublabel: "等待审批",
				ActionID: targets.ActionReject,
				Tone:     "danger",
			}
		case targets.StatusRunning:
			return KeyPreview{
				Label:    "停止生成",
				Sublabel: "运行中",
				ActionID: targets.ActionStop,
				Tone:     "warning",
			}
		default:
			return KeyPreview{
				Label:    "新建会话",
				Sublabel: longHint,
				ActionID: targets.ActionNewChat,
				Tone:     "neutral",
			}
		}
	}

	// 3. Static action preview.
	label := strings.TrimSpace(slot.Label)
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

// ResolveLayerKeyPreviews returns live KeyPreviews for keys 0..2 on layerIdx (pass <0 for ActiveLayer).
func (e *ActionEngine) ResolveLayerKeyPreviews(layerIdx int) []KeyPreview {
	out := make([]KeyPreview, 3)
	for i := 0; i < 3; i++ {
		out[i] = e.ResolveKeyPreview(layerIdx, i)
	}
	return out
}

func formatTriggerHint(keys []string) string {
	if len(keys) == 0 {
		return "右 Option"
	}
	if len(keys) == 1 {
		switch strings.ToLower(strings.TrimSpace(keys[0])) {
		case "right_opt", "right_option":
			return "右 Option"
		case "left_opt", "left_option":
			return "左 Option"
		case "right_cmd", "right_command":
			return "右 Command"
		case "left_cmd", "left_command":
			return "左 Command"
		case "fn", "globe":
			return "Fn / Globe"
		}
	}
	return strings.Join(keys, "+")
}

func shortActionLabel(id targets.ActionID) string {
	switch id {
	case targets.ActionPushToTalk:
		return "按住说话"
	case targets.ActionVoiceToggle:
		return "语音"
	case targets.ActionDictation:
		return "听写"
	case targets.ActionSmartConfirm:
		return "确认/发送"
	case targets.ActionSmartCancel:
		return "停止/新建"
	case targets.ActionSend:
		return "发送"
	case targets.ActionApprove:
		return "批准"
	case targets.ActionReject:
		return "拒绝"
	case targets.ActionStop:
		return "停止"
	case targets.ActionNewChat:
		return "新建会话"
	case targets.ActionFocus:
		return "显示/切回"
	case targets.ActionFocusInput:
		return "输入框"
	case targets.ActionQuickSwitcher:
		return "会话切换"
	case targets.ActionToggleFollowMode:
		return "跟随/锁定"
	case targets.ActionLockTarget:
		return "锁定目标"
	case targets.ActionToggleSidebar:
		return "侧边栏"
	case targets.ActionToggleTerminal:
		return "终端"
	case targets.ActionToggleDiff:
		return "Diff"
	case targets.ActionToggleMode:
		return "模式"
	case targets.ActionCommandPalette:
		return "命令面板"
	default:
		return actionLabel(id)
	}
}

// Activities returns a newest-first snapshot of up to 100 recent ActivityEntries.
func (e *ActionEngine) Activities() []ActivityEntry {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.actCount == 0 {
		return []ActivityEntry{}
	}
	out := make([]ActivityEntry, e.actCount)
	for i := 0; i < e.actCount; i++ {
		idx := (e.actHead - 1 - i + maxActivityEntries) % maxActivityEntries
		out[i] = e.actRing[idx]
	}
	return out
}

// ClearActivities atomically empties the activity ring buffer.
func (e *ActionEngine) ClearActivities() {
	e.mu.Lock()
	e.actHead = 0
	e.actCount = 0
	e.mu.Unlock()
}

// RecordHookActivity appends a status-change event from hooks/watchers and updates LED hint.
func (e *ActionEngine) RecordHookActivity(snap targets.StatusSnapshot) {
	targetName := snap.TargetID
	if e.targetMgr != nil {
		if adapter, ok := e.targetMgr.Get(snap.TargetID); ok {
			targetName = adapter.Name()
		}
	}
	msg := string(snap.Status)
	if snap.Detail != "" {
		msg = fmt.Sprintf("%s · %s", snap.Status, snap.Detail)
	}

	e.mu.RLock()
	layerIdx := e.activeLayer
	ledHook := e.ledHook
	e.mu.RUnlock()

	e.appendActivity(ActivityEntry{
		ID:          e.nextID(),
		Timestamp:   e.nowFn(),
		Source:      "hook",
		Control:     snap.Source,
		Gesture:     string(snap.Status),
		LayerIndex:  layerIdx,
		TargetID:    snap.TargetID,
		TargetName:  targetName,
		ActionID:    targets.ActionCustom,
		ActionLabel: "状态同步",
		OK:          snap.Status != targets.StatusError,
		Message:     msg,
	})

	if ledHook != nil {
		ledHook(LEDModeForStatus(snap.Status))
	}
}

// LEDModeForStatus returns the recommended AU05 indicator LED mode for an AgentStatus.
func LEDModeForStatus(status targets.AgentStatus) au05.LEDMode {
	switch status {
	case targets.StatusWaitingApproval, targets.StatusRunning, targets.StatusError:
		return au05.LEDModeAlwaysOn
	default:
		return au05.LEDModeWorking
	}
}

// ResolveSmartAction maps context-smart actions (`smart_confirm`, `smart_cancel`) to concrete
// ActionIDs given the target's live AgentStatus.
func ResolveSmartAction(action targets.ActionID, status targets.AgentStatus) targets.ActionID {
	switch action {
	case targets.ActionSmartConfirm:
		if status == targets.StatusWaitingApproval {
			return targets.ActionApprove
		}
		return targets.ActionSend
	case targets.ActionSmartCancel:
		switch status {
		case targets.StatusWaitingApproval:
			return targets.ActionReject
		case targets.StatusRunning:
			return targets.ActionStop
		default:
			return targets.ActionNewChat
		}
	default:
		return action
	}
}

func (e *ActionEngine) isControlPTTLocked(layer config.LayerConfig, control au05.ControlID) (bool, string) {
	if !e.cfg.PTT.Enabled {
		return false, ""
	}
	switch control {
	case au05.ControlKey1, au05.ControlKey2, au05.ControlKey3:
		idx := int(control)
		if idx < len(layer.Keys) {
			slot := layer.Keys[idx]
			if strings.EqualFold(strings.TrimSpace(slot.Mode), config.KeyModePushToTalk) ||
				strings.EqualFold(strings.TrimSpace(slot.Short), string(targets.ActionPushToTalk)) {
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

// HandleInputEvent processes a hardware or simulator au05.InputEvent.
// For controls configured in `push_to_talk` mode (or bound to `push_to_talk`), raw GestureDown
// starts PTT and GestureUp releases it while suppressing trailing short_press/long_press events.
// For regular `tap_hold` controls, raw GestureDown / GestureUp edges return nil.
func (e *ActionEngine) HandleInputEvent(ctx context.Context, ev au05.InputEvent) *ActivityEntry {
	return e.HandleInputEventWithParams(ctx, ev, nil)
}

// HandleInputEventWithParams processes an au05.InputEvent with optional action parameters
// (such as coalesced rotary `steps`).
func (e *ActionEngine) HandleInputEventWithParams(ctx context.Context, ev au05.InputEvent, params map[string]any) *ActivityEntry {
	source := "hardware"
	if ev.Simulated {
		source = "simulator"
	}

	e.mu.Lock()
	layerIdx := e.activeLayer
	if layerIdx < 0 || layerIdx >= len(e.cfg.Layers) {
		layerIdx = 0
	}
	layer := e.cfg.Layers[layerIdx]
	isPTT, targetOverride := e.isControlPTTLocked(layer, ev.Control)
	actionStr, override := resolveLayerBinding(layer, ev.Control, ev.Gesture)

	switch ev.Gesture {
	case au05.GestureDown:
		if !isPTT {
			delete(e.heldPTTControls, ev.Control)
			delete(e.suppressGesture, ev.Control)
			delete(e.longSuppressed, ev.Control)
			e.mu.Unlock()
			return nil
		}
		e.heldPTTControls[ev.Control] = true
		e.suppressGesture[ev.Control] = true
		delete(e.longSuppressed, ev.Control)
		e.mu.Unlock()
		entry := e.startPTT(ctx, source, ev.Control, targetOverride)
		return &entry

	case au05.GestureUp:
		delete(e.heldPTTControls, ev.Control)
		// If GestureLongPress already fired during this hold, no trailing GestureShortPress will arrive,
		// so clear suppressGesture immediately to avoid swallowing future UI short_press events.
		if e.longSuppressed[ev.Control] {
			delete(e.longSuppressed, ev.Control)
			delete(e.suppressGesture, ev.Control)
		}
		activeMatch := e.activePTT != nil && e.activePTT.control == ev.Control
		if !activeMatch {
			e.mu.Unlock()
			return nil
		}
		token := e.activePTT.token
		e.mu.Unlock()
		entry := e.releasePTTSession(ctx, token, "key_up", true)
		return entry

	case au05.GestureShortPress, au05.GestureDoublePress:
		if e.suppressGesture[ev.Control] || (e.activePTT != nil && e.activePTT.control == ev.Control) {
			delete(e.suppressGesture, ev.Control)
			delete(e.longSuppressed, ev.Control)
			e.mu.Unlock()
			return nil
		}
		e.mu.Unlock()

	case au05.GestureLongPress:
		if e.suppressGesture[ev.Control] || (e.activePTT != nil && e.activePTT.control == ev.Control) {
			e.longSuppressed[ev.Control] = true
			e.mu.Unlock()
			return nil
		}
		e.mu.Unlock()

	default:
		e.mu.Unlock()
	}

	if actionStr == "" || strings.EqualFold(actionStr, "none") {
		return nil
	}

	entry := e.ExecuteAction(
		ctx,
		source,
		ev.Control.String(),
		string(ev.Gesture),
		targets.ActionID(actionStr),
		override,
		params,
	)
	return &entry
}

func (e *ActionEngine) startPTT(ctx context.Context, source string, control au05.ControlID, targetOverride string) ActivityEntry {
	// Ensure any previous PTT session or pending AutoSend timer is cleanly cancelled first.
	e.releaseActivePTTPreserveHeld(ctx)

	e.mu.Lock()
	e.cancelAutoSendLocked()
	pttCfg := e.cfg.PTT
	pttCfg.TriggerKeys = append([]string(nil), e.cfg.PTT.TriggerKeys...)
	autoJump := e.cfg.AutoJumpOnKey
	layerIdx := e.activeLayer
	activateWait := e.pttActivateWait

	// Record pending session under lock BEFORE any blocking I/O (ActivateApp / FocusInputBox / HoldKeyDown)
	// so any mid-flight GestureUp, ReleaseActivePTT, layer change, or disconnect aborts cleanly.
	pttCtx, cancelFn := context.WithCancel(ctx)
	token := e.seq.Add(1)
	sess := &activePTTSession{
		control:       control,
		source:        source,
		triggerKeys:   append([]string(nil), pttCfg.TriggerKeys...),
		autoSend:      pttCfg.AutoSendOnRelease,
		autoSendDelay: time.Duration(pttCfg.AutoSendDelayMs) * time.Millisecond,
		startedAt:     e.nowFn(),
		cancelFn:      cancelFn,
		token:         token,
		held:          false,
	}
	e.activePTT = sess
	e.mu.Unlock()

	clearPending := func(failed bool) {
		cancelFn()
		e.mu.Lock()
		if e.activePTT == sess {
			e.activePTT = nil
		}
		if failed {
			delete(e.heldPTTControls, control)
			delete(e.suppressGesture, control)
			delete(e.longSuppressed, control)
		}
		e.mu.Unlock()
	}

	entry := ActivityEntry{
		ID:          e.nextID(),
		Timestamp:   e.nowFn(),
		Source:      source,
		Control:     control.String(),
		Gesture:     "ptt_start",
		LayerIndex:  layerIdx,
		ActionID:    targets.ActionPushToTalk,
		ActionLabel: actionLabel(targets.ActionPushToTalk),
		OK:          true,
	}

	if e.exec == nil {
		clearPending(true)
		entry.OK = false
		entry.Message = "macOS 执行器未初始化"
		e.appendActivity(entry)
		return entry
	}

	// 1. Resolve target adapter.
	// In default Global Foreground Mode (autoJump == false && targetOverride == ""), Key 1 PTT
	// NEVER hijacks window focus away from the currently active macOS app (Chrome, WeChat, Notes,
	// Codex, Antigravity, etc.) and skips invasive AX click-walks on non-AI apps (<0.5ms hot path!).
	var adapter targets.TargetAdapter
	var primaryBundleID string
	var focusHint []string
	allowAutoFocusInput := pttCfg.AutoFocusInput

	if !autoJump && targetOverride == "" {
		front, _ := e.exec.FrontmostApp(pttCtx)
		if e.targetMgr != nil && isValidFrontmostApp(front) {
			adapter = e.targetMgr.MatchFrontmostTarget(front)
		}
		if adapter != nil {
			entry.TargetID = adapter.ID()
			entry.TargetName = adapter.Name()
			primaryBundleID = front.BundleID
			if hp, ok := adapter.(targets.FocusInputHintProvider); ok {
				focusHint = hp.FocusInputShortcut()
			}
		} else {
			entry.TargetID = "foreground"
			if strings.TrimSpace(front.Name) != "" {
				entry.TargetName = front.Name
			} else {
				entry.TargetName = "当前前景应用"
			}
			primaryBundleID = front.BundleID
			// Skip invasive FocusInputBox click-walks on arbitrary non-AI foreground apps.
			allowAutoFocusInput = false
		}
	} else {
		if e.targetMgr != nil {
			if targetOverride != "" {
				if a, ok := e.targetMgr.Get(targetOverride); ok {
					adapter = a
				}
			}
			if adapter == nil {
				adapter = e.targetMgr.ActiveTarget()
			}
		}

		if adapter != nil && !e.isTargetEnabled(adapter.ID()) {
			clearPending(true)
			entry.TargetID = adapter.ID()
			entry.TargetName = adapter.Name()
			entry.OK = false
			entry.Message = fmt.Sprintf("「%s」未启用，请在应用设置中开启生效", adapter.Name())
			e.appendActivity(entry)
			return entry
		}
		if adapter == nil && e.targetMgr != nil && len(e.targetMgr.ListTargets(pttCtx)) > 0 {
			clearPending(true)
			entry.OK = false
			entry.Message = "当前没有已启用的 AI 目标应用，请在应用设置中开启生效"
			e.appendActivity(entry)
			return entry
		}

		if adapter != nil {
			entry.TargetID = adapter.ID()
			entry.TargetName = adapter.Name()
			rule := adapter.MatchRule()
			if len(rule.BundleIDs) > 0 {
				primaryBundleID = rule.BundleIDs[0]
			}
			if hp, ok := adapter.(targets.FocusInputHintProvider); ok {
				focusHint = hp.FocusInputShortcut()
			}

			// For RequireProcess CLI targets (e.g. claude-code / opencode), never pop open a blank terminal
			// window when the required CLI process is not actually running.
			canFocus := true
			if strings.TrimSpace(rule.RequireProcess) != "" {
				if run, err := adapter.DetectRunning(pttCtx); err != nil || !run {
					canFocus = false
					primaryBundleID = ""
				}
			}

			alreadyFront := false
			if canFocus {
				if front, err := e.exec.FrontmostApp(pttCtx); err == nil {
					for _, bid := range rule.BundleIDs {
						if strings.EqualFold(front.BundleID, bid) {
							alreadyFront = true
							primaryBundleID = front.BundleID
							break
						}
					}
				}
			}
			if canFocus && !alreadyFront {
				_ = adapter.ExecuteAction(pttCtx, targets.ActionFocus, nil)
				if activateWait > 0 {
					select {
					case <-pttCtx.Done():
					case <-time.After(activateWait):
					}
				}
				// Refresh actual frontmost bundleID (important for multi-host terminals like Ghostty vs iTerm2).
				if front, err := e.exec.FrontmostApp(pttCtx); err == nil && front.BundleID != "" {
					for _, bid := range rule.BundleIDs {
						if strings.EqualFold(front.BundleID, bid) {
							primaryBundleID = front.BundleID
							break
						}
					}
				}
			}
		} else {
			entry.TargetID = "system"
			entry.TargetName = "当前应用"
		}
	}

	// Abort before FocusInputBox/HoldKeyDown if released/canceled during activation!
	if e.isSessionCanceled(sess) || pttCtx.Err() != nil {
		clearPending(false)
		entry.Message = "按住说话在唤醒阶段已取消"
		e.appendActivity(entry)
		return entry
	}

	var details []string

	// 2. Optional 3-tier Auto-Focus Input Box (enabled AI targets or AutoJumpOnKey mode).
	if allowAutoFocusInput {
		focusRes, _ := e.exec.FocusInputBox(pttCtx, primaryBundleID, focusHint)
		if focusRes.Method != "" {
			details = append(details, "聚焦:"+focusRes.Method)
		}
	}

	// 3. Optional macOS Input Source switch (e.g. Doubao IME).
	if pttCfg.SwitchInputSource && strings.TrimSpace(pttCfg.InputSourceID) != "" {
		if err := e.exec.SelectInputSource(pttCtx, pttCfg.InputSourceID); err != nil {
			details = append(details, "输入法切换跳过")
		} else {
			details = append(details, "输入法:"+pttCfg.InputSourceID)
		}
	}

	// Final cancellation check immediately prior to HoldKeyDown!
	if e.isSessionCanceled(sess) || pttCtx.Err() != nil {
		clearPending(false)
		entry.Message = "按住说话在触发前已松开"
		e.appendActivity(entry)
		return entry
	}

	// 4. Press & hold configured trigger key (default: Right Option).
	if err := e.exec.HoldKeyDown(pttCtx, pttCfg.TriggerKeys); err != nil {
		clearPending(true)
		entry.OK = false
		if errors.Is(err, macos.ErrAccessibilityRequired) {
			entry.Message = "按住说话需要 macOS 辅助功能 (Accessibility) 权限，请前往「状态与权限」开启"
		} else {
			entry.Message = fmt.Sprintf("按住说话触发失败: %v", err)
		}
		e.appendActivity(entry)
		return entry
	}

	// 5. Commit held state & start safety release watchdog. If canceled concurrently with HoldKeyDown,
	// immediately release the modifier so Right Option can NEVER stick!
	maxHold := time.Duration(pttCfg.MaxHoldSec) * time.Second
	if maxHold <= 0 {
		maxHold = time.Duration(config.DefaultPTTMaxHoldSec) * time.Second
	}

	e.mu.Lock()
	if e.activePTT != sess || sess.canceled {
		if e.activePTT == sess {
			e.activePTT = nil
		}
		e.mu.Unlock()
		cancelFn()
		_ = e.exec.HoldKeyUp(context.Background(), pttCfg.TriggerKeys)
		entry.Message = "按住说话在按下瞬间已松开并安全释放"
		e.appendActivity(entry)
		return entry
	}
	sess.targetID = entry.TargetID
	sess.targetName = entry.TargetName
	sess.targetBundleID = primaryBundleID
	sess.held = true
	sess.watchdog = time.AfterFunc(maxHold, func() {
		e.releasePTTSession(context.Background(), token, "watchdog_timeout", false)
	})
	ledHook := e.ledHook
	pttHook := e.pttHook
	e.mu.Unlock()

	if ledHook != nil {
		ledHook(au05.LEDModeAlwaysOn)
	}
	if pttHook != nil {
		pttHook(true)
	}

	keyDesc := strings.Join(pttCfg.TriggerKeys, "+")
	if len(details) > 0 {
		entry.Message = fmt.Sprintf("按住说话开始 (%s · %s)", keyDesc, strings.Join(details, " · "))
	} else {
		entry.Message = fmt.Sprintf("按住说话开始 (%s)", keyDesc)
	}
	e.appendActivity(entry)
	return entry
}

func (e *ActionEngine) isSessionCanceled(sess *activePTTSession) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activePTT != sess || sess.canceled
}

func (e *ActionEngine) releasePTTSession(_ context.Context, token uint64, reason string, allowAutoSend bool) *ActivityEntry {
	e.mu.Lock()
	sess := e.activePTT
	if sess == nil || (token != 0 && sess.token != token) {
		e.mu.Unlock()
		return nil
	}
	sess.canceled = true
	wasHeld := sess.held
	sess.held = false
	cancelFn := sess.cancelFn
	if sess.watchdog != nil {
		sess.watchdog.Stop()
		sess.watchdog = nil
	}
	e.activePTT = nil
	if !allowAutoSend {
		e.cancelAutoSendLocked()
	}
	layerIdx := e.activeLayer
	ledHook := e.ledHook
	pttHook := e.pttHook
	e.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}

	heldMs := e.nowFn().Sub(sess.startedAt).Milliseconds()
	if heldMs < 0 {
		heldMs = 0
	}

	entry := ActivityEntry{
		ID:          e.nextID(),
		Timestamp:   e.nowFn(),
		Source:      sess.source,
		Control:     sess.control.String(),
		Gesture:     "ptt_stop",
		LayerIndex:  layerIdx,
		TargetID:    sess.targetID,
		TargetName:  sess.targetName,
		ActionID:    targets.ActionPushToTalk,
		ActionLabel: actionLabel(targets.ActionPushToTalk),
		OK:          true,
	}

	// If released while startPTT was still in ActivateApp/FocusInputBox (before HoldKeyDown),
	// there is no held modifier to release.
	if !wasHeld {
		if pttHook != nil {
			pttHook(false)
		}
		if ledHook != nil {
			ledHook(au05.LEDModeWorking)
		}
		entry.Message = fmt.Sprintf("按住说话已取消 (%dms)", heldMs)
		e.appendActivity(entry)
		return &entry
	}

	// Always release modifier using a non-canceled background context so Right Option can never stick.
	var releaseErr error
	if e.exec != nil {
		releaseErr = e.exec.HoldKeyUp(context.Background(), sess.triggerKeys)
	}

	// Notify LED and UI immediately upon HoldKeyUp (never delayed by AutoSendDelayMs).
	if ledHook != nil {
		ledHook(au05.LEDModeWorking)
	}
	if pttHook != nil {
		pttHook(false)
	}

	autoSendScheduled := false
	if releaseErr == nil && allowAutoSend && sess.autoSend && e.exec != nil {
		if sess.autoSendDelay <= 0 {
			if e.tryAutoSend(sess.targetBundleID) {
				autoSendScheduled = true
			}
		} else {
			e.scheduleAutoSend(sess.autoSendDelay, sess.targetBundleID)
			autoSendScheduled = true
		}
	}

	if releaseErr != nil {
		entry.OK = false
		entry.Message = fmt.Sprintf("按住说话释放失败: %v", releaseErr)
	} else {
		keyDesc := strings.Join(sess.triggerKeys, "+")
		switch {
		case reason == "watchdog_timeout":
			entry.Message = fmt.Sprintf("按住说话超时自动释放 (%s · %dms)", keyDesc, heldMs)
		case reason == "safety_release":
			entry.Message = fmt.Sprintf("按住说话安全释放 (%s · %dms)", keyDesc, heldMs)
		case autoSendScheduled:
			entry.Message = fmt.Sprintf("按住说话结束并自动发送 (%s · %dms)", keyDesc, heldMs)
		default:
			entry.Message = fmt.Sprintf("按住说话结束 (%s · %dms)", keyDesc, heldMs)
		}
	}

	e.appendActivity(entry)
	return &entry
}

func (e *ActionEngine) tryAutoSend(expectedBundleID string) bool {
	if e.exec == nil {
		return false
	}
	if expectedBundleID != "" {
		if front, err := e.exec.FrontmostApp(context.Background()); err == nil && front.BundleID != "" {
			if !strings.EqualFold(front.BundleID, expectedBundleID) {
				return false
			}
		}
	}
	return e.exec.SendShortcut(context.Background(), []string{"return"}) == nil
}

func (e *ActionEngine) scheduleAutoSend(delay time.Duration, expectedBundleID string) {
	e.mu.Lock()
	e.cancelAutoSendLocked()
	gen := e.autoSendGen
	e.autoSendTimer = time.AfterFunc(delay, func() {
		e.mu.Lock()
		if e.autoSendGen != gen || e.activePTT != nil {
			e.mu.Unlock()
			return
		}
		e.autoSendTimer = nil
		e.mu.Unlock()
		_ = e.tryAutoSend(expectedBundleID)
	})
	e.mu.Unlock()
}

// ResetHeldControls clears all tracked held PTT controls and gesture suppression state.
// Invoked automatically by ReleaseActivePTT on hardware disconnect/sleep/close where no GestureUp will follow.
func (e *ActionEngine) ResetHeldControls() {
	e.mu.Lock()
	clear(e.heldPTTControls)
	clear(e.suppressGesture)
	clear(e.longSuppressed)
	e.mu.Unlock()
}

func (e *ActionEngine) releaseActivePTTPreserveHeld(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	e.mu.Lock()
	e.cancelAutoSendLocked()
	e.mu.Unlock()
	e.releasePTTSession(ctx, 0, "safety_release", false)
}

// ReleaseActivePTT safely releases any held Push-to-Talk trigger key, cancels pending AutoSend,
// and resets held-control tracking (idempotent). Call on AU05 disconnect, system sleep, or app quit
// so modifiers can never stay stuck and the next tap is never swallowed.
func (e *ActionEngine) ReleaseActivePTT(ctx context.Context) {
	e.releaseActivePTTPreserveHeld(ctx)
	e.ResetHeldControls()
}

func resolveLayerBinding(layer config.LayerConfig, control au05.ControlID, gesture au05.GestureType) (string, string) {
	switch control {
	case au05.ControlKey1, au05.ControlKey2, au05.ControlKey3:
		idx := int(control)
		if idx >= len(layer.Keys) {
			return "", ""
		}
		slot := layer.Keys[idx]
		switch gesture {
		case au05.GestureShortPress:
			return strings.TrimSpace(slot.Short), strings.TrimSpace(slot.ShortTarget)
		case au05.GestureDoublePress:
			return slot.EffectiveDouble(), strings.TrimSpace(slot.DoubleTarget)
		case au05.GestureLongPress:
			if strings.TrimSpace(slot.Long) != "" {
				return strings.TrimSpace(slot.Long), strings.TrimSpace(slot.LongTarget)
			}
			return strings.TrimSpace(slot.Short), strings.TrimSpace(slot.ShortTarget)
		}
	case au05.ControlKnobPress:
		switch gesture {
		case au05.GestureShortPress:
			return strings.TrimSpace(layer.Knob.Press), ""
		case au05.GestureDoublePress:
			return layer.Knob.EffectiveDoublePress(), ""
		case au05.GestureLongPress:
			return strings.TrimSpace(layer.Knob.LongPress), ""
		}
	case au05.ControlKnobCW:
		if gesture == au05.GestureRotateCW {
			return strings.TrimSpace(layer.Knob.CW), ""
		}
	case au05.ControlKnobCCW:
		if gesture == au05.GestureRotateCCW {
			return strings.TrimSpace(layer.Knob.CCW), ""
		}
	}
	return "", ""
}

// ExecuteAction resolves system/smart actions, executes against the active or overridden target,
// records an ActivityEntry, and notifies subscribers.
func (e *ActionEngine) ExecuteAction(
	ctx context.Context,
	source string,
	control string,
	gesture string,
	action targets.ActionID,
	targetOverride string,
	params map[string]any,
) ActivityEntry {
	if source == "" {
		source = "ui"
	}

	// Direct Push-to-Talk manual trigger (e.g. from UI "Test" button): run a brief safe hold/release pulse.
	if action == targets.ActionPushToTalk {
		ctrl := au05.ControlKey1
		if parsed, ok := au05.ParseControlID(control); ok {
			ctrl = parsed
		}
		switch strings.ToLower(strings.TrimSpace(gesture)) {
		case "down", "ptt_start":
			return e.startPTT(ctx, source, ctrl, targetOverride)
		case "up", "ptt_stop":
			if rel := e.releasePTTSession(ctx, 0, "key_up", true); rel != nil {
				return *rel
			}
			return ActivityEntry{
				ID:          e.nextID(),
				Timestamp:   e.nowFn(),
				Source:      source,
				Control:     ctrl.String(),
				Gesture:     "ptt_stop",
				LayerIndex:  e.ActiveLayer(),
				ActionID:    targets.ActionPushToTalk,
				ActionLabel: actionLabel(targets.ActionPushToTalk),
				OK:          true,
				Message:     "当前无活跃的按住说话会话",
			}
		default:
			startEntry := e.startPTT(ctx, source, ctrl, targetOverride)
			if !startEntry.OK {
				return startEntry
			}
			if rel := e.releasePTTSession(ctx, 0, "key_up", false); rel != nil {
				return *rel
			}
			return startEntry
		}
	}

	// Cancel any pending PTT AutoSend timer when the user invokes a manual send/confirm/cancel or routing action.
	switch action {
	case targets.ActionSend, targets.ActionSmartConfirm, targets.ActionApprove, targets.ActionNewChat,
		targets.ActionReject, targets.ActionStop, targets.ActionSmartCancel,
		targets.ActionNextLayer, targets.ActionPrevLayer, targets.ActionCycleTarget, targets.ActionPrevTarget:
		e.mu.Lock()
		e.cancelAutoSendLocked()
		e.mu.Unlock()
	}

	e.mu.RLock()
	layerIdx := e.activeLayer
	layerCount := len(e.cfg.Layers)
	autoJump := e.cfg.AutoJumpOnKey
	e.mu.RUnlock()

	entry := ActivityEntry{
		ID:          e.nextID(),
		Timestamp:   e.nowFn(),
		Source:      source,
		Control:     control,
		Gesture:     gesture,
		LayerIndex:  layerIdx,
		ActionID:    action,
		ActionLabel: actionLabel(action),
		OK:          true,
	}

	// 1. Handle engine / device-level actions first.
	switch action {
	case targets.ActionNextLayer:
		next := 0
		if layerCount > 0 {
			next = (layerIdx + 1) % layerCount
		}
		_ = e.SetActiveLayer(next)
		entry.LayerIndex = next
		entry.TargetID = "system"
		entry.TargetName = "Vibe Key"
		entry.Message = fmt.Sprintf("切换到 Layer %d (%s)", next+1, e.layerName(next))
		e.appendActivity(entry)
		return entry

	case targets.ActionPrevLayer:
		prev := 0
		if layerCount > 0 {
			prev = (layerIdx - 1 + layerCount) % layerCount
		}
		_ = e.SetActiveLayer(prev)
		entry.LayerIndex = prev
		entry.TargetID = "system"
		entry.TargetName = "Vibe Key"
		entry.Message = fmt.Sprintf("切换到 Layer %d (%s)", prev+1, e.layerName(prev))
		e.appendActivity(entry)
		return entry

	case targets.ActionCycleTarget, targets.ActionPrevTarget:
		if e.targetMgr == nil {
			entry.OK = false
			entry.Message = "TargetManager 未初始化"
			e.appendActivity(entry)
			return entry
		}
		delta := 1
		if action == targets.ActionPrevTarget {
			delta = -1
		}
		nextID, err := e.targetMgr.CycleTarget(delta)
		if err != nil {
			entry.OK = false
			entry.Message = err.Error()
		} else {
			entry.TargetID = nextID
			entry.TargetName = e.targetName(nextID)
			entry.Message = fmt.Sprintf("已锁定目标: %s", entry.TargetName)
			_ = e.persistConfig(func(c *config.AppConfig) {
				c.RoutingMode = config.RoutingLocked
				c.LockedTarget = nextID
			})
		}
		e.appendActivity(entry)
		return entry

	case targets.ActionToggleFollowMode:
		if e.targetMgr == nil {
			entry.OK = false
			entry.Message = "TargetManager 未初始化"
			e.appendActivity(entry)
			return entry
		}
		mode := e.targetMgr.ToggleRoutingMode()
		lockedID := e.targetMgr.LockedTargetID()
		entry.TargetID = e.targetMgr.ActiveTargetID()
		entry.TargetName = e.targetName(entry.TargetID)
		if mode == config.RoutingAutoFollow {
			entry.Message = "路由模式: 自动跟随前景应用"
		} else {
			entry.Message = fmt.Sprintf("路由模式: 已锁定 %s", entry.TargetName)
		}
		_ = e.persistConfig(func(c *config.AppConfig) {
			c.RoutingMode = mode
			if lockedID != "" {
				c.LockedTarget = lockedID
			}
		})
		e.appendActivity(entry)
		return entry

	case targets.ActionLockTarget:
		if e.targetMgr == nil {
			entry.OK = false
			entry.Message = "TargetManager 未初始化"
			e.appendActivity(entry)
			return entry
		}
		id := targetOverride
		if id == "" {
			id = e.targetMgr.ActiveTargetID()
		}
		if err := e.targetMgr.SetLockedTarget(id); err != nil {
			entry.OK = false
			entry.Message = err.Error()
		} else {
			entry.TargetID = id
			entry.TargetName = e.targetName(id)
			entry.Message = fmt.Sprintf("已锁定目标: %s", entry.TargetName)
			_ = e.persistConfig(func(c *config.AppConfig) {
				c.RoutingMode = config.RoutingLocked
				c.LockedTarget = id
			})
		}
		e.appendActivity(entry)
		return entry
	}

	// 2. Resolve target adapter (honoring Global Foreground Mode when AutoJumpOnKey == false).
	if e.targetMgr == nil {
		entry.OK = false
		entry.Message = "TargetManager 未初始化"
		e.appendActivity(entry)
		return entry
	}

	globalForeground := !autoJump && targetOverride == "" && source != "ui" && action != targets.ActionFocus
	var adapter targets.TargetAdapter
	forceSkipActivate := false

	if globalForeground {
		// Fast path for scroll in Global Foreground Mode: NEVER hijack focus or activate another app!
		if action == targets.ActionScrollUp || action == targets.ActionScrollDown {
			return e.executeGlobalForegroundScroll(ctx, entry, action, params)
		}

		var front macos.FrontmostApp
		if e.exec != nil {
			front, _ = e.exec.FrontmostApp(ctx)
		}
		if isValidFrontmostApp(front) {
			if matched := e.targetMgr.MatchFrontmostTarget(front); matched != nil {
				adapter = matched
				forceSkipActivate = true
			} else if isVibeKeyStudioApp(front) {
				entry.TargetID = "foreground"
				entry.TargetName = "Vibe Key Studio"
				entry.OK = true
				entry.Message = "当前前景为 Vibe Key Studio，按旋钮可快速切往目标 AI 应用"
				e.appendActivity(entry)
				return entry
			} else {
				return e.executeUniversalForegroundAction(ctx, entry, front, action)
			}
		} else {
			// Empty frontmost (e.g. headless unit test without Frontmost set): route to active target without jump.
			adapter = e.targetMgr.ActiveTarget()
			forceSkipActivate = true
		}
	} else if targetOverride != "" {
		a, ok := e.targetMgr.Get(targetOverride)
		if !ok {
			entry.OK = false
			entry.TargetID = targetOverride
			entry.Message = fmt.Sprintf("未找到目标应用 %q", targetOverride)
			e.appendActivity(entry)
			return entry
		}
		adapter = a
	} else {
		adapter = e.targetMgr.ActiveTarget()
	}

	if adapter == nil {
		entry.OK = false
		if len(e.targetMgr.ListTargets(ctx)) > 0 {
			entry.Message = "当前没有已启用的 AI 目标应用，请在应用设置中开启生效"
		} else {
			entry.Message = "当前没有可用的 AI 目标应用"
		}
		e.appendActivity(entry)
		return entry
	}

	entry.TargetID = adapter.ID()
	entry.TargetName = adapter.Name()

	if !e.isTargetEnabled(adapter.ID()) {
		entry.OK = false
		entry.Message = fmt.Sprintf("「%s」未启用，请在应用设置中开启生效", adapter.Name())
		e.appendActivity(entry)
		return entry
	}

	// 3. Resolve context-smart action based on live target status.
	liveStatus := e.targetMgr.GetStatus(adapter.ID()).Status
	effectiveAction := ResolveSmartAction(action, liveStatus)
	if effectiveAction != action {
		entry.ActionID = effectiveAction
		entry.ActionLabel = fmt.Sprintf("%s (%s)", actionLabel(effectiveAction), actionLabel(action))
	}

	// 4. Execute against adapter (with Show / Toggle-Back semantics for ActionFocus)
	// and handle graceful permission degradation.
	if effectiveAction == targets.ActionFocus {
		msg, err := e.executeFocusToggle(ctx, adapter, params)
		if err != nil {
			entry.OK = false
			if errors.Is(err, macos.ErrAccessibilityRequired) {
				entry.Message = "需要授予 macOS 辅助功能 (Accessibility) 权限以发送快捷键/滚动，请前往「状态与权限」开启"
			} else {
				entry.Message = err.Error()
			}
		} else {
			entry.Message = msg
		}
		e.appendActivity(entry)
		return entry
	}

	if overrideKeys := e.shortcutOverride(adapter.ID(), effectiveAction); len(overrideKeys) > 0 && effectiveAction != targets.ActionFocus {
		err := e.executeShortcutOverride(ctx, adapter, overrideKeys, forceSkipActivate)
		if err != nil {
			entry.OK = false
			if errors.Is(err, macos.ErrAccessibilityRequired) {
				entry.Message = "需要授予 macOS 辅助功能 (Accessibility) 权限以发送快捷键/滚动，请前往「状态与权限」开启"
			} else {
				entry.Message = err.Error()
			}
		} else {
			entry.Message = fmt.Sprintf("%s -> %s (%s)", adapter.Name(), actionLabel(effectiveAction), strings.Join(overrideKeys, "+"))
		}
		e.appendActivity(entry)
		return entry
	}

	execParams := params
	if forceSkipActivate && effectiveAction != targets.ActionScrollUp && effectiveAction != targets.ActionScrollDown {
		if len(execParams) == 0 {
			execParams = skipActivateOnlyParams
		} else {
			cloned := make(map[string]any, len(execParams)+1)
			for k, v := range execParams {
				cloned[k] = v
			}
			cloned["skipActivate"] = true
			execParams = cloned
		}
	}
	if effectiveAction == targets.ActionScrollUp || effectiveAction == targets.ActionScrollDown {
		e.mu.RLock()
		failAt := e.scrollActFailAt[adapter.ID()]
		scrollStep := e.cfg.Device.ScrollStep
		naturalScroll := e.cfg.Device.NaturalScroll
		e.mu.RUnlock()
		if scrollStep <= 0 {
			scrollStep = config.DefaultScrollStep
		}

		skipAct := forceSkipActivate || targets.SkipActivateFromParams(execParams)
		if !skipAct {
			if !failAt.IsZero() && e.nowFn().Sub(failAt) < time.Second {
				skipAct = true
			} else if e.exec != nil {
				if front, fErr := e.exec.FrontmostApp(ctx); fErr == nil && adapterMatchesFrontmost(adapter, front) {
					skipAct = true
				} else {
					running, known := e.targetMgr.IsTargetRunning(adapter.ID())
					if !known {
						run, rErr := adapter.DetectRunning(ctx)
						running = rErr == nil && run
					}
					if !running {
						skipAct = true
					}
				}
			}
		}

		steps := targets.ScrollStepsFromParams(execParams)
		dir := 1
		if effectiveAction == targets.ActionScrollDown {
			dir = -1
		}
		if naturalScroll {
			dir = -dir
		}
		cloned := make(map[string]any, len(execParams)+2)
		for k, v := range execParams {
			cloned[k] = v
		}
		cloned["deltaY"] = dir * scrollStep * steps
		if skipAct {
			cloned["skipActivate"] = true
		}
		execParams = cloned
	}

	err := adapter.ExecuteAction(ctx, effectiveAction, execParams)
	if err != nil {
		if (effectiveAction == targets.ActionScrollUp || effectiveAction == targets.ActionScrollDown) &&
			!targets.SkipActivateFromParams(execParams) && !errors.Is(err, macos.ErrAccessibilityRequired) {
			e.mu.Lock()
			e.scrollActFailAt[adapter.ID()] = e.nowFn()
			e.mu.Unlock()
		}
		entry.OK = false
		if errors.Is(err, macos.ErrAccessibilityRequired) {
			entry.Message = "需要授予 macOS 辅助功能 (Accessibility) 权限以发送快捷键/滚动，请前往「状态与权限」开启"
		} else {
			entry.Message = err.Error()
		}
	} else {
		entry.Message = fmt.Sprintf("%s -> %s", adapter.Name(), actionLabel(effectiveAction))
	}

	e.appendActivity(entry)
	return entry
}

func (e *ActionEngine) executeGlobalForegroundScroll(ctx context.Context, entry ActivityEntry, action targets.ActionID, params map[string]any) ActivityEntry {
	if e.exec == nil {
		entry.OK = false
		entry.Message = "macOS 执行器未初始化"
		e.appendActivity(entry)
		return entry
	}
	e.mu.RLock()
	scrollStep := e.cfg.Device.ScrollStep
	naturalScroll := e.cfg.Device.NaturalScroll
	e.mu.RUnlock()
	if scrollStep <= 0 {
		scrollStep = config.DefaultScrollStep
	}
	steps := targets.ScrollStepsFromParams(params)
	dir := 1
	if action == targets.ActionScrollDown {
		dir = -1
	}
	if naturalScroll {
		dir = -dir
	}
	deltaY := dir * scrollStep * steps

	front, _ := e.exec.FrontmostApp(ctx)
	if matched := e.targetMgr.MatchFrontmostTarget(front); matched != nil {
		entry.TargetID = matched.ID()
		entry.TargetName = matched.Name()
	} else {
		entry.TargetID = "foreground"
		if strings.TrimSpace(front.Name) != "" {
			entry.TargetName = front.Name
		} else {
			entry.TargetName = "当前窗口"
		}
	}

	if err := e.exec.SendScroll(ctx, deltaY); err != nil {
		entry.OK = false
		if errors.Is(err, macos.ErrAccessibilityRequired) {
			entry.Message = "需要授予 macOS 辅助功能 (Accessibility) 权限以发送快捷键/滚动，请前往「状态与权限」开启"
		} else {
			entry.Message = err.Error()
		}
	} else {
		entry.Message = entry.TargetName + " -> " + actionLabel(action)
	}
	e.appendActivity(entry)
	return entry
}

func (e *ActionEngine) executeUniversalForegroundAction(ctx context.Context, entry ActivityEntry, front macos.FrontmostApp, action targets.ActionID) ActivityEntry {
	entry.TargetID = "foreground"
	if strings.TrimSpace(front.Name) != "" {
		entry.TargetName = front.Name
	} else {
		entry.TargetName = "当前前景应用"
	}
	if e.exec == nil {
		entry.OK = false
		entry.Message = "macOS 执行器未初始化"
		e.appendActivity(entry)
		return entry
	}

	var err error
	switch action {
	case targets.ActionSmartConfirm, targets.ActionApprove, targets.ActionSend:
		err = e.exec.SendShortcut(ctx, []string{"return"})
	case targets.ActionSmartCancel, targets.ActionReject, targets.ActionStop:
		err = e.exec.SendShortcut(ctx, []string{"escape"})
	case targets.ActionNewChat:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "n"})
	case targets.ActionQuickSwitcher:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "k"})
	case targets.ActionPrevSession:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "shift", "["})
	case targets.ActionNextSession:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "shift", "]"})
	case targets.ActionVoiceToggle, targets.ActionDictation:
		err = e.exec.TriggerDictation(ctx)
	case targets.ActionToggleSidebar:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "b"})
	case targets.ActionToggleTerminal:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "j"})
	case targets.ActionCommandPalette:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "shift", "p"})
	case targets.ActionToggleMode:
		err = e.exec.SendShortcut(ctx, []string{"shift", "tab"})
	case targets.ActionToggleDiff:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "d"})
	case targets.ActionFocusInput:
		_, err = e.exec.FocusInputBox(ctx, front.BundleID, nil)
	default:
		err = fmt.Errorf("当前应用「%s」不支持动作 %q", entry.TargetName, action)
	}

	if err != nil {
		entry.OK = false
		if errors.Is(err, macos.ErrAccessibilityRequired) {
			entry.Message = "需要授予 macOS 辅助功能 (Accessibility) 权限以发送快捷键/滚动，请前往「状态与权限」开启"
		} else {
			entry.Message = err.Error()
		}
	} else {
		entry.Message = entry.TargetName + " -> " + actionLabel(action)
	}
	e.appendActivity(entry)
	return entry
}

func (e *ActionEngine) executeShortcutOverride(ctx context.Context, adapter targets.TargetAdapter, keys []string, skipActivate bool) error {
	if e.exec == nil {
		return errors.New("macOS 执行器未初始化")
	}
	rule := adapter.MatchRule()
	if reqProc := strings.TrimSpace(rule.RequireProcess); reqProc != "" && !skipActivate {
		if run, err := adapter.DetectRunning(ctx); err != nil || !run {
			return fmt.Errorf("目标「%s」未运行（未检测到 %s 进程）", adapter.Name(), reqProc)
		}
	}
	if !skipActivate {
		alreadyFront := false
		if front, err := e.exec.FrontmostApp(ctx); err == nil && adapterMatchesFrontmost(adapter, front) {
			alreadyFront = true
		}
		if !alreadyFront {
			if err := adapter.ExecuteAction(ctx, targets.ActionFocus, nil); err != nil {
				return err
			}
		}
	}
	return e.exec.SendShortcut(ctx, keys)
}

func isValidFrontmostApp(app macos.FrontmostApp) bool {
	return strings.TrimSpace(app.BundleID) != "" || strings.TrimSpace(app.Name) != ""
}

func isVibeKeyStudioApp(app macos.FrontmostApp) bool {
	return strings.EqualFold(strings.TrimSpace(app.BundleID), "dev.vibekey.studio") ||
		strings.EqualFold(strings.TrimSpace(app.Name), "Vibe Key Studio")
}

func sameFrontmostApp(a, b macos.FrontmostApp) bool {
	ab := strings.TrimSpace(a.BundleID)
	bb := strings.TrimSpace(b.BundleID)
	if ab != "" && bb != "" {
		return strings.EqualFold(ab, bb)
	}
	an := strings.TrimSpace(a.Name)
	bn := strings.TrimSpace(b.Name)
	if an != "" && bn != "" {
		return strings.EqualFold(an, bn)
	}
	return false
}

func adapterMatchesFrontmost(adapter targets.TargetAdapter, front macos.FrontmostApp) bool {
	if adapter == nil || !isValidFrontmostApp(front) {
		return false
	}
	rule := adapter.MatchRule()
	if fb := strings.TrimSpace(front.BundleID); fb != "" {
		for _, bid := range rule.BundleIDs {
			if strings.EqualFold(strings.TrimSpace(bid), fb) {
				return true
			}
		}
	}
	if fn := strings.TrimSpace(front.Name); fn != "" {
		for _, proc := range rule.ProcessNames {
			if strings.EqualFold(strings.TrimSpace(proc), fn) {
				return true
			}
		}
	}
	return false
}

func (e *ActionEngine) isFrontmostAppRunning(ctx context.Context, app macos.FrontmostApp) bool {
	if e.exec == nil || !isValidFrontmostApp(app) {
		return false
	}
	var bids, procs []string
	if b := strings.TrimSpace(app.BundleID); b != "" {
		bids = []string{b}
	}
	if n := strings.TrimSpace(app.Name); n != "" {
		procs = []string{n}
	}
	running, err := e.exec.IsAppRunning(ctx, bids, procs)
	return err == nil && running
}

// executeFocusToggle implements Show / Toggle-Back for ActionFocus:
//   - If adapter is NOT frontmost: saves current frontmost into lastFocusReturn[targetID], shows target.
//   - If adapter IS already frontmost: activates lastFocusReturn[targetID] (falling back to lastNonTargetApp)
//     if still running, otherwise hides the frontmost target app via macOS HideApp so macOS returns to the prior app.
func (e *ActionEngine) executeFocusToggle(ctx context.Context, adapter targets.TargetAdapter, params map[string]any) (string, error) {
	if e.exec == nil {
		if err := adapter.ExecuteAction(ctx, targets.ActionFocus, params); err != nil {
			return "", err
		}
		return fmt.Sprintf("已显示「%s」", adapter.Name()), nil
	}

	frontmost, fmErr := e.exec.FrontmostApp(ctx)
	if fmErr == nil && adapterMatchesFrontmost(adapter, frontmost) {
		e.mu.RLock()
		prev := e.lastFocusReturn[adapter.ID()]
		engineLastNonTarget := e.lastNonTargetApp
		mgr := e.targetMgr
		e.mu.RUnlock()

		var mgrLastNonTarget macos.FrontmostApp
		if mgr != nil {
			mgrLastNonTarget = mgr.LastNonTargetApp()
		}

		candidates := []macos.FrontmostApp{prev, mgrLastNonTarget, engineLastNonTarget}
		for _, cand := range candidates {
			if !isValidFrontmostApp(cand) || isVibeKeyStudioApp(cand) || sameFrontmostApp(cand, frontmost) {
				continue
			}
			if !e.isFrontmostAppRunning(ctx, cand) {
				continue
			}
			if err := e.exec.ActivateApp(ctx, cand.BundleID, cand.Name); err == nil {
				display := strings.TrimSpace(cand.Name)
				if display == "" {
					display = strings.TrimSpace(cand.BundleID)
				}
				return fmt.Sprintf("已切回「%s」", display), nil
			}
		}

		if err := e.exec.HideApp(ctx, frontmost.BundleID, frontmost.Name); err != nil {
			return "", err
		}
		return fmt.Sprintf("已隐藏「%s」并切回上一应用", adapter.Name()), nil
	}

	if fmErr == nil && isValidFrontmostApp(frontmost) && !isVibeKeyStudioApp(frontmost) {
		isTargetApp := false
		if e.targetMgr != nil {
			for _, info := range e.targetMgr.ListTargets(ctx) {
				if !info.Enabled {
					continue
				}
				if a, ok := e.targetMgr.Get(info.ID); ok && adapterMatchesFrontmost(a, frontmost) {
					isTargetApp = true
					break
				}
			}
		}
		e.mu.Lock()
		e.lastFocusReturn[adapter.ID()] = frontmost
		if !isTargetApp {
			e.lastNonTargetApp = frontmost
		}
		e.mu.Unlock()
	}

	if err := adapter.ExecuteAction(ctx, targets.ActionFocus, params); err != nil {
		return "", err
	}
	return fmt.Sprintf("已显示「%s」", adapter.Name()), nil
}

func (e *ActionEngine) nextID() string {
	n := e.seq.Add(1)
	return fmt.Sprintf("act-%d-%d", e.nowFn().UnixMilli(), n)
}

func (e *ActionEngine) layerName(idx int) string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if idx >= 0 && idx < len(e.cfg.Layers) {
		return e.cfg.Layers[idx].Name
	}
	return fmt.Sprintf("Layer %d", idx+1)
}

func (e *ActionEngine) targetName(id string) string {
	if e.targetMgr != nil {
		if a, ok := e.targetMgr.Get(id); ok {
			return a.Name()
		}
	}
	return id
}

func (e *ActionEngine) appendActivity(entry ActivityEntry) {
	e.mu.Lock()
	e.actRing[e.actHead] = entry
	e.actHead = (e.actHead + 1) % maxActivityEntries
	if e.actCount < maxActivityEntries {
		e.actCount++
	}
	var singleSub func(ActivityEntry)
	var subs []func(ActivityEntry)
	switch len(e.subs) {
	case 0:
	case 1:
		for _, fn := range e.subs {
			singleSub = fn
		}
	default:
		subs = make([]func(ActivityEntry), 0, len(e.subs))
		for _, fn := range e.subs {
			subs = append(subs, fn)
		}
	}
	e.mu.Unlock()

	if singleSub != nil {
		singleSub(entry)
		return
	}
	for _, fn := range subs {
		fn(entry)
	}
}

var staticActionLabels = func() map[targets.ActionID]string {
	catalog := targets.CanonicalActionCatalog()
	m := make(map[targets.ActionID]string, len(catalog)+2)
	for _, meta := range catalog {
		m[meta.ID] = meta.Label
	}
	m[targets.ActionLockTarget] = "锁定目标"
	m[targets.ActionCustom] = "自定义动作"
	return m
}()

func actionLabel(id targets.ActionID) string {
	if label, ok := staticActionLabels[id]; ok {
		return label
	}
	return string(id)
}
