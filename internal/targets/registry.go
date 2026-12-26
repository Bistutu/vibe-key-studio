package targets

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"keymote/internal/config"
	"keymote/internal/macos"
)

const (
	defaultDoneDecay    = 15 * time.Second
	defaultErrorDecay   = 60 * time.Second
	defaultOfflineGrace = 5 * time.Second
	defaultIdleTimeout  = 5 * time.Minute
	defaultPollTimeout  = 3 * time.Second
	studioAppBundleID   = "dev.keymote.app"
)

// guiTargetPriority 定义自动跟随模式下初始首选 GUI AI 应用的优先级顺序。
var guiTargetPriority = []string{
	"antigravity",
	"codex",
	"workbuddy",
	"t3-code",
	"claude-desktop",
	"cursor",
	"windsurf",
	"zed",
}

// TargetManager 统一管理内置与自定义 TargetAdapter、前台自动跟随、锁定切换、状态缓存与 CRUD。
type TargetManager struct {
	mu sync.RWMutex

	store *config.Store
	exec  macos.Executor

	order        []string
	adapters     map[string]TargetAdapter
	running      map[string]bool
	disabled     map[string]bool
	statuses     map[string]StatusSnapshot
	statusEpochs map[string]uint64
	frontEpoch   uint64

	routingMode      config.RoutingMode
	lockedTargetID   string
	activeTargetID   string
	lastMatchedID    string
	frontmost        macos.FrontmostApp
	lastPreviousApp  macos.FrontmostApp
	lastNonTargetApp macos.FrontmostApp

	doneDecay    time.Duration
	errorDecay   time.Duration
	offlineGrace time.Duration
	idleTimeout  time.Duration
	pollTimeout  time.Duration
	nowFn        func() time.Time

	nextSubID int
	subs      map[int]func()

	cancelPoll context.CancelFunc
	pollDone   chan struct{}
}

// NewTargetManager 构造带默认衰减周期的 TargetManager 实例。
func NewTargetManager(store *config.Store, executor macos.Executor) *TargetManager {
	// Step 1: 初始化内部状态映射表、默认自动跟随模式与衰减超时参数。
	return &TargetManager{
		store:        store,
		exec:         executor,
		adapters:     make(map[string]TargetAdapter),
		running:      make(map[string]bool),
		disabled:     make(map[string]bool),
		statuses:     make(map[string]StatusSnapshot),
		statusEpochs: make(map[string]uint64),
		routingMode:  config.RoutingAutoFollow,
		doneDecay:    defaultDoneDecay,
		errorDecay:   defaultErrorDecay,
		offlineGrace: defaultOfflineGrace,
		idleTimeout:  defaultIdleTimeout,
		pollTimeout:  defaultPollTimeout,
		nowFn:        time.Now,
		subs:         make(map[int]func()),
	}
}

// Register 按注册顺序新增或替换一个目标适配器并通知订阅者。
func (m *TargetManager) Register(adapter TargetAdapter) {
	if adapter == nil {
		return
	}
	m.mu.Lock()
	m.registerLocked(adapter)
	m.mu.Unlock()
	m.notify()
}

// registerLocked 在持有写锁的情况下注册适配器并维护初始默认目标选择。
func (m *TargetManager) registerLocked(adapter TargetAdapter) {
	// Step 1: 写入适配器表并初始化离线状态快照。
	id := adapter.ID()
	if _, exists := m.adapters[id]; !exists {
		m.order = append(m.order, id)
	}
	m.adapters[id] = adapter
	if _, exists := m.statuses[id]; !exists {
		m.statuses[id] = StatusSnapshot{
			TargetID:  id,
			Status:    StatusOffline,
			Source:    "process",
			UpdatedAt: m.nowFn(),
		}
	}
	// Step 2: 维护自动跟随默认激活目标（避免误落到 CLI 目标上）。
	if m.activeTargetID == "" {
		m.activeTargetID = m.pickInitialTargetLocked()
	} else if m.lastMatchedID == "" && m.routingMode == config.RoutingAutoFollow {
		if cur, ok := m.adapters[m.activeTargetID]; ok && (cur.MatchRule().RequireProcess != "" || (id == "antigravity" && m.activeTargetID != "antigravity")) {
			m.activeTargetID = m.pickInitialTargetLocked()
		}
	}
	if m.lockedTargetID == "" {
		m.lockedTargetID = m.pickInitialTargetLocked()
	}
}

// RegisterBuiltinPresets 批量注册 8 个内置声明式 AI 应用适配器。
func (m *TargetManager) RegisterBuiltinPresets() {
	for _, adapter := range NewBuiltinProfileAdapters(m.exec) {
		m.Register(adapter)
	}
}

// LoadCustomProfiles 从磁盘加载用户自定义档案并注册（严格禁止覆盖内置目标）。
func (m *TargetManager) LoadCustomProfiles() error {
	// Step 1: 无 Store 时直接返回，否则列出磁盘上的合法自定义档案。
	if m.store == nil {
		return nil
	}
	profiles, err := m.store.ListProfiles()
	if err != nil {
		return err
	}
	// Step 2: 在写锁下逐一注册非冲突档案并在有变更时通知订阅者。
	m.mu.Lock()
	changed := false
	for _, p := range profiles {
		if existing, exists := m.adapters[p.ID]; exists && existing.Kind() == "builtin" {
			log.Printf("targets: skipping custom profile %q that conflicts with built-in target", p.ID)
			continue
		}
		m.registerCustomSpecLocked(p)
		changed = true
	}
	m.mu.Unlock()
	if changed {
		m.notify()
	}
	return nil
}

// SyncCustomProfiles 将内存中的自定义适配器与磁盘档案全量对齐（新增、更新与裁剪）。
func (m *TargetManager) SyncCustomProfiles() error {
	// Step 1: 读取磁盘上的最新自定义档案列表。
	if m.store == nil {
		return nil
	}
	profiles, err := m.store.ListProfiles()
	if err != nil {
		return err
	}
	// Step 2: 更新现存自定义档案并记录保留集合。
	keepIDs := make(map[string]struct{}, len(profiles))
	m.mu.Lock()
	changed := false
	for _, p := range profiles {
		if existing, exists := m.adapters[p.ID]; exists && existing.Kind() == "builtin" {
			log.Printf("targets: skipping custom profile %q that conflicts with built-in target", p.ID)
			continue
		}
		keepIDs[p.ID] = struct{}{}
		m.registerCustomSpecLocked(p)
		changed = true
	}
	// Step 3: 移除磁盘上已删除的过期自定义适配器。
	if m.pruneMissingCustomLocked(keepIDs) {
		m.frontEpoch++
		changed = true
	}
	m.mu.Unlock()
	if changed {
		m.syncWatchedCLIProcesses()
		m.notify()
	}
	return nil
}

// pruneMissingCustomLocked 在写锁下清理不在 keepIDs 中的自定义适配器。
func (m *TargetManager) pruneMissingCustomLocked(keepIDs map[string]struct{}) bool {
	// Step 1: 收集待移除的自定义适配器 ID。
	var toPrune []string
	for id, a := range m.adapters {
		if a.Kind() == "custom" {
			if _, ok := keepIDs[id]; !ok {
				toPrune = append(toPrune, id)
			}
		}
	}
	// Step 2: 逐一执行移除并返回是否发生变化。
	for _, id := range toPrune {
		m.removeAdapterLocked(id)
	}
	return len(toPrune) > 0
}

// registerCustomSpecLocked 在写锁下根据 ProfileSpec 注册自定义适配器。
func (m *TargetManager) registerCustomSpecLocked(p config.ProfileSpec) {
	caps := AdapterCaps{
		Hooks:          true,
		LocalAPI:       p.Status.PollURL != "",
		CustomEditable: true,
	}
	m.registerLocked(NewProfileAdapter(p, "custom", caps, m.exec))
}

// removeAdapterLocked 在写锁下彻底移除目标适配器并修正激活/锁定引用。
func (m *TargetManager) removeAdapterLocked(id string) {
	// Step 1: 从所有内部索引表删除该目标。
	delete(m.adapters, id)
	delete(m.running, id)
	delete(m.disabled, strings.ToLower(strings.TrimSpace(id)))
	delete(m.statuses, id)
	delete(m.statusEpochs, id)
	newOrder := make([]string, 0, len(m.order))
	for _, oid := range m.order {
		if oid != id {
			newOrder = append(newOrder, oid)
		}
	}
	m.order = newOrder
	// Step 2: 若被删目标是当前活跃/锁定/最近匹配目标，则安全回退到可用目标。
	if m.lastMatchedID == id {
		m.lastMatchedID = ""
	}
	if m.lockedTargetID == id {
		m.lockedTargetID = m.pickInitialTargetLocked()
	}
	if m.activeTargetID == id {
		m.activeTargetID = m.pickInitialTargetLocked()
	}
}

// HasTarget 判断指定目标 ID 是否已在管理器中注册。
func (m *TargetManager) HasTarget(id string) bool {
	m.mu.RLock()
	_, ok := m.adapters[id]
	m.mu.RUnlock()
	return ok
}

// ApplyConfig 将持久化 AppConfig 中的路由模式、锁定目标与停用列表同步到内存状态。
func (m *TargetManager) ApplyConfig(cfg *config.AppConfig) {
	// Step 1: 校验配置非空并重建停用目标集合。
	if cfg == nil {
		return
	}
	m.mu.Lock()
	m.disabled = make(map[string]bool, len(cfg.DisabledTargets))
	for _, raw := range cfg.DisabledTargets {
		if norm := strings.ToLower(strings.TrimSpace(raw)); norm != "" {
			m.disabled[norm] = true
		}
	}
	// Step 2: 恢复路由模式与锁定目标，并确保活跃目标处于启用态。
	if cfg.RoutingMode == config.RoutingAutoFollow || cfg.RoutingMode == config.RoutingLocked {
		m.routingMode = cfg.RoutingMode
	}
	if cfg.LockedTarget != "" {
		if _, ok := m.adapters[cfg.LockedTarget]; ok && m.isEnabledLocked(cfg.LockedTarget) {
			m.lockedTargetID = cfg.LockedTarget
			if m.routingMode == config.RoutingLocked || m.activeTargetID == "" {
				m.activeTargetID = cfg.LockedTarget
			}
		}
	}
	if m.lastMatchedID != "" && !m.isEnabledLocked(m.lastMatchedID) {
		m.lastMatchedID = ""
	}
	if m.lockedTargetID == "" || !m.isEnabledLocked(m.lockedTargetID) {
		m.lockedTargetID = m.pickInitialTargetLocked()
	}
	if m.activeTargetID == "" || !m.isEnabledLocked(m.activeTargetID) {
		m.activeTargetID = m.pickInitialTargetLocked()
	}
	m.frontEpoch++
	m.mu.Unlock()
	// Step 3: 同步受监控 CLI 进程列表并通知订阅者。
	m.syncWatchedCLIProcesses()
	m.notify()
}

// isEnabledLocked 在持有锁的情况下判断目标是否处于启用状态。
func (m *TargetManager) isEnabledLocked(id string) bool {
	norm := strings.ToLower(strings.TrimSpace(id))
	if norm == "" {
		return true
	}
	return !m.disabled[norm]
}

// IsTargetEnabled 返回目标是否启用（参与自动跟随与动作调度）。
func (m *TargetManager) IsTargetEnabled(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.isEnabledLocked(id)
}

// IsTargetRunning 返回目标最近一次轮询缓存的运行状态及是否已轮询过。
func (m *TargetManager) IsTargetRunning(id string) (running bool, known bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	running, known = m.running[id]
	return running, known
}

// SetTargetEnabled 启用或停用已注册目标；停用当前目标时自动回退至其他可用目标。
func (m *TargetManager) SetTargetEnabled(id string, enabled bool) error {
	// Step 1: 校验目标存在并更新停用集合。
	m.mu.Lock()
	if _, ok := m.adapters[id]; !ok {
		m.mu.Unlock()
		return fmt.Errorf("unknown target %q", id)
	}
	norm := strings.ToLower(strings.TrimSpace(id))
	// Step 2: 启用时填补空活跃目标，停用时回退活跃与锁定引用。
	if enabled {
		delete(m.disabled, norm)
		if m.activeTargetID == "" {
			m.activeTargetID = id
		}
		if m.lockedTargetID == "" {
			m.lockedTargetID = id
		}
	} else {
		m.disabled[norm] = true
		if m.lastMatchedID == id {
			m.lastMatchedID = ""
		}
		if m.activeTargetID == id || m.lockedTargetID == id {
			fallback := m.pickInitialTargetLocked()
			if m.activeTargetID == id {
				m.activeTargetID = fallback
			}
			if m.lockedTargetID == id {
				m.lockedTargetID = fallback
			}
		}
	}
	m.frontEpoch++
	m.mu.Unlock()
	// Step 3: 同步受监控 CLI 进程列表并通知订阅者。
	m.syncWatchedCLIProcesses()
	m.notify()
	return nil
}

// syncWatchedCLIProcesses 将当前启用的 CLI 依赖进程名同步给 macOS 扫描器以消除无效 PID 遍历。
func (m *TargetManager) syncWatchedCLIProcesses() {
	// Step 1: Mock 环境下跳过全局 macOS 扫描器配置。
	if _, isMock := m.exec.(*macos.MockExecutor); isMock {
		return
	}
	// Step 2: 收集全部已启用目标声明的 RequireProcess（非 nil 空切片表示 0 系统调用）。
	m.mu.RLock()
	watched := make([]string, 0, 2)
	seen := make(map[string]struct{})
	for _, id := range m.order {
		if !m.isEnabledLocked(id) {
			continue
		}
		if a, ok := m.adapters[id]; ok {
			if req := strings.ToLower(strings.TrimSpace(a.MatchRule().RequireProcess)); req != "" {
				if _, dup := seen[req]; !dup {
					seen[req] = struct{}{}
					watched = append(watched, req)
				}
			}
		}
	}
	m.mu.RUnlock()
	macos.SetWatchedCLIProcesses(watched)
}

// CachedFrontmost 以 O(1) 无系统调用方式返回最近缓存的前景应用信息。
func (m *TargetManager) CachedFrontmost() macos.FrontmostApp {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.frontmost
}

// MatchFrontmostTarget 返回与前景应用匹配的已启用适配器（排除 Keymote 与停用目标）。
func (m *TargetManager) MatchFrontmostTarget(front macos.FrontmostApp) TargetAdapter {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id := m.matchFrontmostLocked(front)
	if id == "" {
		return nil
	}
	return m.adapters[id]
}

// IsFrontmostDisabledTarget 检测前景应用是否命中了用户已停用的 AI 目标（Bug #4 修复）。
func (m *TargetManager) IsFrontmostDisabledTarget(front macos.FrontmostApp) (string, bool) {
	// Step 1: 排除 Keymote 自身，以及已命中启用目标的前景窗口。
	if isStudioFrontmost(front) {
		return "", false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.matchFrontmostLocked(front) != "" {
		return "", false
	}
	// Step 2: 在已停用目标中寻找最高匹配分，避免已停用 AI 应用在全局前景模式下被通用快捷键误操作。
	bestName := ""
	bestScore := 0
	for _, id := range m.order {
		if m.isEnabledLocked(id) {
			continue
		}
		a := m.adapters[id]
		rule := a.MatchRule()
		if strings.TrimSpace(rule.RequireProcess) != "" && !m.running[id] {
			continue
		}
		if score := matchScore(rule, front); score > bestScore {
			bestScore = score
			bestName = a.Name()
		}
	}
	return bestName, bestScore > 0
}

// LastPreviousApp 返回最近记录的上一非 Keymote 前景应用（包含其他 AI 应用，供旋钮切回使用）。
func (m *TargetManager) LastPreviousApp() macos.FrontmostApp {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lastPreviousApp
}

// LastNonTargetApp 返回最近记录的非 AI 目标前景应用（用于旋钮切回）。
func (m *TargetManager) LastNonTargetApp() macos.FrontmostApp {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lastNonTargetApp
}

// Subscribe 注册状态变更监听器并返回对应的取消订阅函数。
func (m *TargetManager) Subscribe(fn func()) func() {
	// Step 1: 空回调直接返回无操作取消函数。
	if fn == nil {
		return func() {}
	}
	// Step 2: 分配订阅 ID 并注册回调。
	m.mu.Lock()
	m.nextSubID++
	id := m.nextSubID
	m.subs[id] = fn
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.subs, id)
		m.mu.Unlock()
	}
}

// notify 在锁外安全派发所有已注册的状态变更监听回调。
func (m *TargetManager) notify() {
	// Step 1: 拷贝当前订阅函数列表后立即释放读锁。
	m.mu.RLock()
	fns := make([]func(), 0, len(m.subs))
	for _, fn := range m.subs {
		fns = append(fns, fn)
	}
	m.mu.RUnlock()
	// Step 2: 逐一调用订阅回调。
	for _, fn := range fns {
		fn()
	}
}

// RoutingMode 返回当前路由模式（auto_follow 或 locked）。
func (m *TargetManager) RoutingMode() config.RoutingMode {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.routingMode
}

// SetRoutingMode 切换路由模式并通知订阅者。
func (m *TargetManager) SetRoutingMode(mode config.RoutingMode) {
	if mode != config.RoutingAutoFollow && mode != config.RoutingLocked {
		return
	}
	m.mu.Lock()
	m.setRoutingModeLocked(mode)
	m.mu.Unlock()
	m.notify()
}

// setRoutingModeLocked 在写锁下更新路由模式并同步活跃与锁定目标。
func (m *TargetManager) setRoutingModeLocked(mode config.RoutingMode) {
	// Step 1: 记录模式并递增前台版本号。
	m.routingMode = mode
	m.frontEpoch++
	// Step 2: 锁定模式对齐锁定目标，自动跟随模式按前景应用重算。
	if mode == config.RoutingLocked {
		if m.lockedTargetID != "" {
			if _, ok := m.adapters[m.lockedTargetID]; ok {
				m.activeTargetID = m.lockedTargetID
			}
		}
		if m.activeTargetID != "" {
			m.lockedTargetID = m.activeTargetID
		}
	} else {
		m.applyFrontmostLocked(m.frontmost)
	}
}

// ToggleRoutingMode 原子翻转自动跟随与锁定模式并返回新模式。
func (m *TargetManager) ToggleRoutingMode() config.RoutingMode {
	// Step 1: 计算目标模式并在写锁下应用。
	m.mu.Lock()
	next := config.RoutingLocked
	if m.routingMode == config.RoutingLocked {
		next = config.RoutingAutoFollow
	}
	m.setRoutingModeLocked(next)
	m.mu.Unlock()
	// Step 2: 通知订阅者并返回最新模式。
	m.notify()
	return next
}

// SetLockedTarget 将指定已启用目标设为锁定目标并切换至锁定模式。
func (m *TargetManager) SetLockedTarget(id string) error {
	// Step 1: 校验目标已注册且处于启用态。
	m.mu.Lock()
	a, ok := m.adapters[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("unknown target %q", id)
	}
	if !m.isEnabledLocked(id) {
		name := a.Name()
		m.mu.Unlock()
		return fmt.Errorf("「%s」未启用，请在应用设置中开启生效", name)
	}
	// Step 2: 更新锁定与活跃目标并通知订阅者。
	m.lockedTargetID = id
	m.activeTargetID = id
	m.routingMode = config.RoutingLocked
	m.frontEpoch++
	m.mu.Unlock()
	m.notify()
	return nil
}

// CycleTarget 按 delta 方向在已启用目标列表中循环切换并锁定到新目标。
func (m *TargetManager) CycleTarget(delta int) (string, error) {
	// Step 1: 构建当前所有已启用目标的有序切片。
	m.mu.Lock()
	if len(m.order) == 0 {
		m.mu.Unlock()
		return "", errors.New("no targets registered")
	}
	enabledOrder := make([]string, 0, len(m.order))
	for _, id := range m.order {
		if m.isEnabledLocked(id) {
			enabledOrder = append(enabledOrder, id)
		}
	}
	if len(enabledOrder) == 0 {
		m.mu.Unlock()
		return "", errors.New("当前没有已启用的 AI 目标应用，请在应用设置中开启生效")
	}
	// Step 2: 计算循环步进后的目标索引并切入锁定模式。
	idx := 0
	for i, id := range enabledOrder {
		if id == m.activeTargetID {
			idx = i
			break
		}
	}
	if delta == 0 {
		delta = 1
	}
	n := len(enabledOrder)
	nextID := enabledOrder[((idx+delta)%n+n)%n]
	m.activeTargetID = nextID
	m.lockedTargetID = nextID
	m.routingMode = config.RoutingLocked
	m.frontEpoch++
	m.mu.Unlock()
	m.notify()
	return nextID, nil
}

// ActiveTargetID 返回当前激活目标 ID。
func (m *TargetManager) ActiveTargetID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.activeTargetID
}

// LockedTargetID 返回当前锁定目标 ID。
func (m *TargetManager) LockedTargetID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lockedTargetID
}

// ActiveTarget 返回当前激活且启用的 TargetAdapter，不可用时回退首个启用目标。
func (m *TargetManager) ActiveTarget() TargetAdapter {
	// Step 1: 优先返回当前激活的启用适配器，否则回退初始可用目标。
	m.mu.RLock()
	defer m.mu.RUnlock()
	if a, ok := m.adapters[m.activeTargetID]; ok && m.isEnabledLocked(m.activeTargetID) {
		return a
	}
	if id := m.pickInitialTargetLocked(); id != "" {
		return m.adapters[id]
	}
	return nil
}

// Get 按目标 ID 查找已注册适配器。
func (m *TargetManager) Get(id string) (TargetAdapter, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a, ok := m.adapters[id]
	return a, ok
}

// TestTarget 校验目标可达性并尝试将其窗口置前，返回清晰的可读反馈或错误。
func (m *TargetManager) TestTarget(ctx context.Context, id string) (string, error) {
	// Step 1: 查找目标并对 CLI 目标检查依赖进程是否存活。
	a, ok := m.Get(id)
	if !ok {
		return "", fmt.Errorf("未找到目标「%s」", id)
	}
	rule := a.MatchRule()
	if reqProc := strings.TrimSpace(rule.RequireProcess); reqProc != "" {
		if running, _ := a.DetectRunning(ctx); !running {
			return "", fmt.Errorf("目标「%s」未运行（未检测到 %s 进程）", a.Name(), reqProc)
		}
	}
	// Step 2: 触发焦点动作验证窗口激活链路。
	if err := a.ExecuteAction(ctx, ActionFocus, nil); err != nil {
		return "", fmt.Errorf("测试「%s」失败：%w", a.Name(), err)
	}
	return fmt.Sprintf("已测试并聚焦「%s」", a.Name()), nil
}

// GetStatus 返回指定目标最近缓存的实时状态快照。
func (m *TargetManager) GetStatus(id string) StatusSnapshot {
	// Step 1: 读锁返回缓存状态，无记录时构造默认离线快照。
	m.mu.RLock()
	defer m.mu.RUnlock()
	if snap, ok := m.statuses[id]; ok {
		return snap
	}
	return StatusSnapshot{
		TargetID:  id,
		Status:    StatusOffline,
		Source:    "process",
		UpdatedAt: m.nowFn(),
	}
}

// ListTargetsShallow 返回无需深拷贝完整 ProfileSpec 的目标快照与只读动作映射（优化 GetSnapshot 性能）。
func (m *TargetManager) ListTargetsShallow(_ context.Context) ([]TargetInfo, []map[string]config.ActionSpec) {
	// Step 1: 在读锁下按注册顺序收集目标元数据与只读动作表。
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TargetInfo, 0, len(m.order))
	acts := make([]map[string]config.ActionSpec, 0, len(m.order))
	frontID := m.matchFrontmostLocked(m.frontmost)
	for _, id := range m.order {
		a, ok := m.adapters[id]
		if !ok {
			continue
		}
		rule := a.MatchRule()
		out = append(out, m.buildTargetInfoLocked(a, id, rule, frontID, false))
		var actionMap map[string]config.ActionSpec
		if rap, ok := a.(ReadOnlyActionsProvider); ok {
			actionMap = rap.ReadOnlyActions()
		} else if pp, ok := a.(ProfileProvider); ok {
			if ps := pp.ProfileSpec(); ps != nil {
				actionMap = ps.Actions
			}
		}
		acts = append(acts, actionMap)
	}
	return out, acts
}

// ListTargets 按注册顺序返回包含完整 ProfileSpec 深拷贝的目标快照列表。
func (m *TargetManager) ListTargets(_ context.Context) []TargetInfo {
	// Step 1: 在读锁下收集全部目标元数据并附带深拷贝 ProfileSpec。
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TargetInfo, 0, len(m.order))
	frontID := m.matchFrontmostLocked(m.frontmost)
	for _, id := range m.order {
		a, ok := m.adapters[id]
		if !ok {
			continue
		}
		info := m.buildTargetInfoLocked(a, id, a.MatchRule(), frontID, true)
		if pp, ok := a.(ProfileProvider); ok {
			info.Profile = pp.ProfileSpec()
		}
		out = append(out, info)
	}
	return out
}

// buildTargetInfoLocked 组装单个目标的 TargetInfo 结构体（由调用方决定是否拷贝切片）。
func (m *TargetManager) buildTargetInfoLocked(a TargetAdapter, id string, rule MatchRule, frontID string, copySlices bool) TargetInfo {
	// Step 1: 按需拷贝 BundleIDs/ProcessNames 切片。
	bids := rule.BundleIDs
	procs := rule.ProcessNames
	if copySlices {
		bids = append([]string(nil), rule.BundleIDs...)
		procs = append([]string(nil), rule.ProcessNames...)
	}
	// Step 2: 填充运行态、启用态、焦点与能力信息。
	return TargetInfo{
		ID:           a.ID(),
		Name:         a.Name(),
		Description:  a.Description(),
		Kind:         a.Kind(),
		Icon:         a.Icon(),
		AccentColor:  a.AccentColor(),
		BundleIDs:    bids,
		ProcessNames: procs,
		Running:      m.running[id],
		Enabled:      m.isEnabledLocked(id),
		Frontmost:    id == frontID,
		Active:       id == m.activeTargetID,
		Locked:       m.routingMode == config.RoutingLocked && id == m.lockedTargetID,
		Status:       m.statuses[id],
		Capabilities: a.Capabilities(),
	}
}

// SaveCustomProfile 校验、持久化并注册或更新一个用户自定义应用档案。
func (m *TargetManager) SaveCustomProfile(spec config.ProfileSpec) (config.ProfileSpec, error) {
	// Step 1: 校验自定义档案字段并拒绝覆盖内置目标。
	if err := config.ValidateProfile(&spec); err != nil {
		return config.ProfileSpec{}, err
	}
	m.mu.Lock()
	if existing, exists := m.adapters[spec.ID]; exists && existing.Kind() == "builtin" {
		m.mu.Unlock()
		return config.ProfileSpec{}, fmt.Errorf("cannot overwrite built-in target %q", spec.ID)
	}
	// Step 2: 落盘并更新内存注册表，随后刷新 CLI 监控列表并通知订阅者。
	saved := spec
	if m.store != nil {
		var err error
		saved, err = m.store.SaveProfile(spec)
		if err != nil {
			m.mu.Unlock()
			return config.ProfileSpec{}, err
		}
	}
	m.registerCustomSpecLocked(saved)
	m.frontEpoch++
	m.mu.Unlock()
	m.syncWatchedCLIProcesses()
	m.notify()
	return saved, nil
}

// DeleteCustomProfile 从磁盘与内存中移除一个用户自定义应用档案。
func (m *TargetManager) DeleteCustomProfile(id string) error {
	// Step 1: 校验目标存在且不是内置目标。
	m.mu.Lock()
	existing, exists := m.adapters[id]
	if !exists {
		m.mu.Unlock()
		return fmt.Errorf("unknown target %q", id)
	}
	if existing.Kind() == "builtin" {
		m.mu.Unlock()
		return fmt.Errorf("cannot delete built-in target %q", id)
	}
	// Step 2: 删除磁盘档案文件并清理内存索引。
	if m.store != nil {
		if err := m.store.DeleteProfile(id); err != nil && !errors.Is(err, os.ErrNotExist) {
			m.mu.Unlock()
			return err
		}
	}
	m.removeAdapterLocked(id)
	m.frontEpoch++
	m.mu.Unlock()
	m.syncWatchedCLIProcesses()
	m.notify()
	return nil
}
