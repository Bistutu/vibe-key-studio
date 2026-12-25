package targets

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
)

const (
	defaultDoneDecay     = 15 * time.Second
	defaultIdleTimeout   = 5 * time.Minute
	studioAppBundleID    = "dev.vibekey.studio"
)

// guiTargetPriority defines the preferred order for smart initial target selection in auto_follow mode.
var guiTargetPriority = []string{
	"antigravity",
	"codex",
	"t3-code",
	"claude-desktop",
	"cursor",
	"windsurf",
	"zed",
}

// TargetManager coordinates built-in and custom TargetAdapters, frontmost auto-follow
// routing, manual locking/cycling, live status caching with idle decay, and custom CRUD.
type TargetManager struct {
	mu sync.RWMutex

	store *config.Store
	exec  macos.Executor

	order    []string
	adapters map[string]TargetAdapter
	running  map[string]bool
	statuses map[string]StatusSnapshot

	routingMode    config.RoutingMode
	lockedTargetID string
	activeTargetID string
	lastMatchedID  string
	frontmost      macos.FrontmostApp

	doneDecay   time.Duration
	idleTimeout time.Duration
	nowFn       func() time.Time

	nextSubID int
	subs      map[int]func()

	cancelPoll context.CancelFunc
	pollWG     sync.WaitGroup
}

// NewTargetManager constructs a TargetManager with optional Store and macOS Executor.
func NewTargetManager(store *config.Store, executor macos.Executor) *TargetManager {
	return &TargetManager{
		store:       store,
		exec:        executor,
		adapters:    make(map[string]TargetAdapter),
		running:     make(map[string]bool),
		statuses:    make(map[string]StatusSnapshot),
		routingMode: config.RoutingAutoFollow,
		doneDecay:   defaultDoneDecay,
		idleTimeout: defaultIdleTimeout,
		nowFn:       time.Now,
		subs:        make(map[int]func()),
	}
}

// Register adds or replaces a TargetAdapter in registration order.
func (m *TargetManager) Register(adapter TargetAdapter) {
	if adapter == nil {
		return
	}
	m.mu.Lock()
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
	if m.activeTargetID == "" {
		m.activeTargetID = m.pickInitialTargetLocked()
	} else if m.lastMatchedID == "" && m.routingMode == config.RoutingAutoFollow {
		// Upgrade initial default away from a CLI/RequireProcess target (or to antigravity) before any frontmost match.
		if cur, ok := m.adapters[m.activeTargetID]; ok && (cur.MatchRule().RequireProcess != "" || (id == "antigravity" && m.activeTargetID != "antigravity")) {
			m.activeTargetID = m.pickInitialTargetLocked()
		}
	}
	if m.lockedTargetID == "" {
		m.lockedTargetID = m.pickInitialTargetLocked()
	}
	m.mu.Unlock()
	m.notify()
}

// RegisterBuiltinPresets registers Claude Desktop, T3 Code, Claude Code, Cursor, Windsurf, Zed, OpenCode.
func (m *TargetManager) RegisterBuiltinPresets() {
	for _, adapter := range NewBuiltinProfileAdapters(m.exec) {
		m.Register(adapter)
	}
}

// LoadCustomProfiles loads all saved user profiles from Store and registers them.
func (m *TargetManager) LoadCustomProfiles() error {
	if m.store == nil {
		return nil
	}
	profiles, err := m.store.ListProfiles()
	if err != nil {
		return err
	}
	for _, p := range profiles {
		m.registerCustomSpec(p)
	}
	return nil
}

func (m *TargetManager) registerCustomSpec(p config.ProfileSpec) {
	caps := AdapterCaps{
		Hooks:          true,
		LocalAPI:       p.Status.PollURL != "",
		CustomEditable: true,
	}
	m.Register(NewProfileAdapter(p, "custom", caps, m.exec))
}

// ApplyConfig initializes routingMode and lockedTarget from AppConfig.
func (m *TargetManager) ApplyConfig(cfg *config.AppConfig) {
	if cfg == nil {
		return
	}
	m.mu.Lock()
	if cfg.RoutingMode == config.RoutingAutoFollow || cfg.RoutingMode == config.RoutingLocked {
		m.routingMode = cfg.RoutingMode
	}
	if cfg.LockedTarget != "" {
		if _, ok := m.adapters[cfg.LockedTarget]; ok {
			m.lockedTargetID = cfg.LockedTarget
			if m.routingMode == config.RoutingLocked || m.activeTargetID == "" {
				m.activeTargetID = cfg.LockedTarget
			}
		}
	}
	m.mu.Unlock()
	m.notify()
}

// Subscribe registers a listener invoked whenever targets, routing, or live statuses change.
func (m *TargetManager) Subscribe(fn func()) func() {
	if fn == nil {
		return func() {}
	}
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

func (m *TargetManager) notify() {
	m.mu.RLock()
	fns := make([]func(), 0, len(m.subs))
	for _, fn := range m.subs {
		fns = append(fns, fn)
	}
	m.mu.RUnlock()

	for _, fn := range fns {
		fn()
	}
}

// Start begins periodic frontmost-app and target-status polling until Stop or ctx cancel.
func (m *TargetManager) Start(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 2 * time.Second
	}
	m.mu.Lock()
	if m.cancelPoll != nil {
		m.mu.Unlock()
		return
	}
	pollCtx, cancel := context.WithCancel(ctx)
	m.cancelPoll = cancel
	m.pollWG.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.pollWG.Done()
		m.PollOnce(pollCtx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-pollCtx.Done():
				return
			case <-ticker.C:
				m.PollOnce(pollCtx)
			}
		}
	}()
}

// Stop halts background polling cleanly.
func (m *TargetManager) Stop() {
	m.mu.Lock()
	cancel := m.cancelPoll
	m.cancelPoll = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
		m.pollWG.Wait()
	}
}

// PollOnce refreshes frontmost app matching, running state (via a single bulk RunningApps
// pass), live probes, and idle decay.
func (m *TargetManager) PollOnce(ctx context.Context) {
	var front macos.FrontmostApp
	var hasFront bool
	var runSnap macos.RunningSnapshot
	var hasBulkSnap bool

	if m.exec != nil {
		if fm, err := m.exec.FrontmostApp(ctx); err == nil && (fm.BundleID != "" || fm.Name != "") {
			front = fm
			hasFront = true
		}
		if snap, err := m.exec.RunningApps(ctx); err == nil {
			runSnap = snap
			hasBulkSnap = true
		}
	}

	m.mu.RLock()
	adapters := make([]TargetAdapter, 0, len(m.order))
	prevStatuses := make(map[string]AgentStatus, len(m.order))
	for _, id := range m.order {
		if a, ok := m.adapters[id]; ok {
			adapters = append(adapters, a)
			prevStatuses[id] = m.statuses[id].Status
		}
	}
	m.mu.RUnlock()

	type probeResult struct {
		id      string
		running bool
		snap    StatusSnapshot
		hasSnap bool
	}
	now := m.nowFn()
	results := make([]probeResult, 0, len(adapters))
	for _, a := range adapters {
		var run bool
		var snap StatusSnapshot
		var err error

		if hasBulkSnap {
			if sa, ok := a.(SnapshotAwareAdapter); ok {
				run = sa.DetectRunningFromSnapshot(ctx, runSnap)
				snap, err = sa.GetStatusFromSnapshot(ctx, runSnap)
			} else {
				run = matchRuleRunningFromSnapshot(a.MatchRule(), runSnap)
				if run || prevStatuses[a.ID()] != StatusOffline {
					snap, err = a.GetStatus(ctx)
					if err == nil && snap.Status != "" && snap.Status != StatusOffline {
						run = true
					}
				} else {
					snap = StatusSnapshot{
						TargetID:  a.ID(),
						Status:    StatusOffline,
						Source:    "process",
						UpdatedAt: now,
					}
				}
			}
		} else {
			run, _ = a.DetectRunning(ctx)
			snap, err = a.GetStatus(ctx)
		}

		results = append(results, probeResult{
			id:      a.ID(),
			running: run,
			snap:    snap,
			hasSnap: err == nil && snap.Status != "",
		})
	}

	changed := false

	m.mu.Lock()
	if hasFront && front != m.frontmost {
		m.frontmost = front
		changed = true
	}

	for _, res := range results {
		if m.running[res.id] != res.running {
			m.running[res.id] = res.running
			changed = true
		}
		cur := m.statuses[res.id]
		updated := m.mergeStatusLocked(cur, res.running, res.snap, res.hasSnap, now)
		if updated.Status != cur.Status || updated.Detail != cur.Detail || updated.Source != cur.Source {
			m.statuses[res.id] = updated
			changed = true
		}
	}

	if hasFront {
		if m.applyFrontmostLocked(front) {
			changed = true
		}
	} else if m.routingMode == config.RoutingAutoFollow && m.lastMatchedID == "" {
		if smart := m.pickInitialTargetLocked(); smart != "" && smart != m.activeTargetID {
			m.activeTargetID = smart
			changed = true
		}
	}
	m.mu.Unlock()

	if changed {
		m.notify()
	}
}

func (m *TargetManager) mergeStatusLocked(cur StatusSnapshot, running bool, probed StatusSnapshot, hasProbe bool, now time.Time) StatusSnapshot {
	// Keep fresh hook/manual events unless the app went completely offline or decayed.
	isPushSource := cur.Source == "hook" || cur.Source == "manual"
	if isPushSource {
		age := now.Sub(cur.UpdatedAt)
		if !running && age > 30*time.Second && cur.Status != StatusRunning && cur.Status != StatusWaitingApproval {
			return StatusSnapshot{
				TargetID:  cur.TargetID,
				Status:    StatusOffline,
				Source:    "process",
				UpdatedAt: now,
			}
		}
		if cur.Status == StatusDone && age >= m.doneDecay {
			next := StatusIdle
			if !running {
				next = StatusOffline
			}
			return StatusSnapshot{
				TargetID:  cur.TargetID,
				Status:    next,
				Source:    "process",
				UpdatedAt: now,
			}
		}
		if (cur.Status == StatusRunning || cur.Status == StatusWaitingApproval) && age >= m.idleTimeout {
			next := StatusIdle
			if !running {
				next = StatusOffline
			}
			return StatusSnapshot{
				TargetID:  cur.TargetID,
				Status:    next,
				Source:    "process",
				UpdatedAt: now,
			}
		}
		// While push state is fresh, only allow a richer probe (sqlite/jsonl/api) to override if non-idle.
		if hasProbe && (probed.Source == "sqlite" || probed.Source == "jsonl" || probed.Source == "api") &&
			(probed.Status == StatusRunning || probed.Status == StatusWaitingApproval || probed.Status == StatusError) &&
			probed.UpdatedAt.After(cur.UpdatedAt) {
			return probed
		}
		return cur
	}

	if hasProbe {
		return probed
	}
	if running {
		return StatusSnapshot{
			TargetID:  cur.TargetID,
			Status:    StatusIdle,
			Source:    "process",
			UpdatedAt: now,
		}
	}
	return StatusSnapshot{
		TargetID:  cur.TargetID,
		Status:    StatusOffline,
		Source:    "process",
		UpdatedAt: now,
	}
}

// HandleFrontmostApp updates frontmost tracking and auto-follow routing immediately (useful for tests & observers).
func (m *TargetManager) HandleFrontmostApp(front macos.FrontmostApp) string {
	m.mu.Lock()
	m.frontmost = front
	changed := m.applyFrontmostLocked(front)
	active := m.activeTargetID
	m.mu.Unlock()
	if changed {
		m.notify()
	}
	return active
}

func (m *TargetManager) applyFrontmostLocked(front macos.FrontmostApp) bool {
	matchedID := m.matchFrontmostLocked(front)
	if m.routingMode != config.RoutingAutoFollow {
		return false
	}
	if matchedID != "" {
		changed := m.activeTargetID != matchedID || m.lastMatchedID != matchedID
		m.lastMatchedID = matchedID
		m.activeTargetID = matchedID
		return changed
	}
	// Sticky behavior: when frontmost is a non-AI app (Finder, Safari, Vibe Key Studio),
	// keep activeTargetID sticky on lastMatchedID; before any frontmost AI match, prefer a
	// running GUI AI app (antigravity -> codex -> t3-code -> claude-desktop -> cursor), else antigravity.
	if m.lastMatchedID != "" {
		if a, ok := m.adapters[m.lastMatchedID]; ok {
			// Do not stay stuck on a RequireProcess CLI target once its process has exited.
			if strings.TrimSpace(a.MatchRule().RequireProcess) == "" || m.running[m.lastMatchedID] {
				if m.activeTargetID != m.lastMatchedID {
					m.activeTargetID = m.lastMatchedID
					return true
				}
				return false
			}
			m.lastMatchedID = ""
		}
	}
	if smart := m.pickInitialTargetLocked(); smart != "" && smart != m.activeTargetID {
		m.activeTargetID = smart
		return true
	}
	return false
}

// pickInitialTargetLocked chooses the best initial target in priority order:
// 1) first actually-running GUI AI app (antigravity -> codex -> t3-code -> claude-desktop -> cursor -> windsurf -> zed)
// 2) antigravity if registered
// 3) first registered non-RequireProcess target (never claude-code by accident)
// 4) first registered target as last resort
func (m *TargetManager) pickInitialTargetLocked() string {
	for _, id := range guiTargetPriority {
		if a, ok := m.adapters[id]; ok && a.MatchRule().RequireProcess == "" && m.running[id] {
			return id
		}
	}
	if _, ok := m.adapters["antigravity"]; ok {
		return "antigravity"
	}
	for _, id := range guiTargetPriority {
		if a, ok := m.adapters[id]; ok && a.MatchRule().RequireProcess == "" {
			return id
		}
	}
	for _, id := range m.order {
		if a, ok := m.adapters[id]; ok && a.MatchRule().RequireProcess == "" {
			return id
		}
	}
	if len(m.order) > 0 {
		return m.order[0]
	}
	return ""
}

// matchFrontmostLocked finds the best registered adapter matching the frontmost macOS app.
// Never matches Vibe Key Studio itself, never matches RequireProcess CLI targets unless their
// required CLI process is actually running, and prefers dedicated BundleID matches over terminal hosts.
func (m *TargetManager) matchFrontmostLocked(front macos.FrontmostApp) string {
	if strings.EqualFold(strings.TrimSpace(front.BundleID), studioAppBundleID) {
		return ""
	}
	bestID := ""
	bestScore := 0
	for _, id := range m.order {
		a := m.adapters[id]
		rule := a.MatchRule()
		if strings.TrimSpace(rule.RequireProcess) != "" && !m.running[id] {
			continue
		}
		score := matchScore(rule, front)
		if score > bestScore {
			bestScore = score
			bestID = id
		}
	}
	return bestID
}

func matchScore(rule config.MatchRule, front macos.FrontmostApp) int {
	if front.BundleID != "" {
		for _, bid := range rule.BundleIDs {
			if strings.EqualFold(strings.TrimSpace(bid), strings.TrimSpace(front.BundleID)) {
				// Dedicated app with 1 bundle ID scores higher than multi-terminal fallback hosts.
				if len(rule.BundleIDs) == 1 {
					return 100
				}
				return 60
			}
		}
	}
	if front.Name != "" {
		for _, proc := range rule.ProcessNames {
			if strings.EqualFold(strings.TrimSpace(proc), strings.TrimSpace(front.Name)) {
				return 80
			}
		}
	}
	return 0
}

func matchesFrontmost(rule config.MatchRule, front macos.FrontmostApp) bool {
	return matchScore(rule, front) > 0
}

// UpdateStatus ingests a push status update (from HookServer, JSONL watcher, or test trigger).
func (m *TargetManager) UpdateStatus(snap StatusSnapshot) {
	if snap.TargetID == "" {
		return
	}
	if snap.UpdatedAt.IsZero() {
		snap.UpdatedAt = m.nowFn()
	}
	if snap.Source == "" {
		snap.Source = "hook"
	}

	m.mu.Lock()
	m.statuses[snap.TargetID] = snap
	if snap.Status != StatusOffline {
		m.running[snap.TargetID] = true
	}
	m.mu.Unlock()
	m.notify()
}

// RoutingMode returns the current routing mode ("auto_follow" or "locked").
func (m *TargetManager) RoutingMode() config.RoutingMode {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.routingMode
}

// SetRoutingMode switches between auto_follow and locked modes.
func (m *TargetManager) SetRoutingMode(mode config.RoutingMode) {
	if mode != config.RoutingAutoFollow && mode != config.RoutingLocked {
		return
	}
	m.mu.Lock()
	m.routingMode = mode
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
	m.mu.Unlock()
	m.notify()
}

// ToggleRoutingMode flips auto_follow <-> locked and returns the new mode.
func (m *TargetManager) ToggleRoutingMode() config.RoutingMode {
	if m.RoutingMode() == config.RoutingAutoFollow {
		m.SetRoutingMode(config.RoutingLocked)
		return config.RoutingLocked
	}
	m.SetRoutingMode(config.RoutingAutoFollow)
	return config.RoutingAutoFollow
}

// SetLockedTarget pins the active target and switches to locked mode.
func (m *TargetManager) SetLockedTarget(id string) error {
	m.mu.Lock()
	if _, ok := m.adapters[id]; !ok {
		m.mu.Unlock()
		return fmt.Errorf("unknown target %q", id)
	}
	m.lockedTargetID = id
	m.activeTargetID = id
	m.routingMode = config.RoutingLocked
	m.mu.Unlock()
	m.notify()
	return nil
}

// CycleTarget steps forward or backward through registered targets, locking onto the new selection.
func (m *TargetManager) CycleTarget(delta int) (string, error) {
	m.mu.Lock()
	if len(m.order) == 0 {
		m.mu.Unlock()
		return "", errors.New("no targets registered")
	}
	idx := 0
	for i, id := range m.order {
		if id == m.activeTargetID {
			idx = i
			break
		}
	}
	if delta == 0 {
		delta = 1
	}
	n := len(m.order)
	nextIdx := ((idx + delta) % n + n) % n
	nextID := m.order[nextIdx]
	m.activeTargetID = nextID
	m.lockedTargetID = nextID
	m.routingMode = config.RoutingLocked
	m.mu.Unlock()
	m.notify()
	return nextID, nil
}

// ActiveTargetID returns the currently selected target ID.
func (m *TargetManager) ActiveTargetID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.activeTargetID
}

// LockedTargetID returns the currently locked target ID.
func (m *TargetManager) LockedTargetID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lockedTargetID
}

// ActiveTarget returns the active TargetAdapter, or nil if none registered.
func (m *TargetManager) ActiveTarget() TargetAdapter {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if a, ok := m.adapters[m.activeTargetID]; ok {
		return a
	}
	if len(m.order) > 0 {
		return m.adapters[m.order[0]]
	}
	return nil
}

// Get looks up a TargetAdapter by ID.
func (m *TargetManager) Get(id string) (TargetAdapter, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a, ok := m.adapters[id]
	return a, ok
}

// TestTarget safely tests reachability and focus on a target, returning a clear
// human-readable confirmation or actionable error (never silently no-ops).
func (m *TargetManager) TestTarget(ctx context.Context, id string) (string, error) {
	a, ok := m.Get(id)
	if !ok {
		return "", fmt.Errorf("未找到目标「%s」", id)
	}
	rule := a.MatchRule()
	if reqProc := strings.TrimSpace(rule.RequireProcess); reqProc != "" {
		running, _ := a.DetectRunning(ctx)
		if !running {
			return "", fmt.Errorf("目标「%s」未运行（未检测到 %s 进程）", a.Name(), reqProc)
		}
	}
	if err := a.ExecuteAction(ctx, ActionFocus, nil); err != nil {
		return "", fmt.Errorf("测试「%s」失败：%w", a.Name(), err)
	}
	return fmt.Sprintf("已测试并聚焦「%s」", a.Name()), nil
}

// GetStatus returns the latest cached StatusSnapshot for a target.
func (m *TargetManager) GetStatus(id string) StatusSnapshot {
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

// ListTargets returns UI-ready TargetInfo snapshots in registration order.
func (m *TargetManager) ListTargets(_ context.Context) []TargetInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]TargetInfo, 0, len(m.order))
	frontID := m.matchFrontmostLocked(m.frontmost)

	for _, id := range m.order {
		a, ok := m.adapters[id]
		if !ok {
			continue
		}
		rule := a.MatchRule()
		info := TargetInfo{
			ID:           a.ID(),
			Name:         a.Name(),
			Description:  a.Description(),
			Kind:         a.Kind(),
			Icon:         a.Icon(),
			AccentColor:  a.AccentColor(),
			BundleIDs:    append([]string(nil), rule.BundleIDs...),
			ProcessNames: append([]string(nil), rule.ProcessNames...),
			Running:      m.running[id],
			Frontmost:    id == frontID,
			Active:       id == m.activeTargetID,
			Locked:       m.routingMode == config.RoutingLocked && id == m.lockedTargetID,
			Status:       m.statuses[id],
			Capabilities: a.Capabilities(),
		}
		if pp, ok := a.(ProfileProvider); ok {
			info.Profile = pp.ProfileSpec()
		}
		out = append(out, info)
	}
	return out
}

// SaveCustomProfile validates, persists to Store, and registers/updates a custom app profile.
func (m *TargetManager) SaveCustomProfile(spec config.ProfileSpec) (config.ProfileSpec, error) {
	if err := config.ValidateProfile(&spec); err != nil {
		return config.ProfileSpec{}, err
	}

	m.mu.RLock()
	existing, exists := m.adapters[spec.ID]
	m.mu.RUnlock()
	if exists && existing.Kind() == "builtin" {
		return config.ProfileSpec{}, fmt.Errorf("cannot overwrite built-in target %q", spec.ID)
	}

	saved := spec
	if m.store != nil {
		var err error
		saved, err = m.store.SaveProfile(spec)
		if err != nil {
			return config.ProfileSpec{}, err
		}
	}
	m.registerCustomSpec(saved)
	return saved, nil
}

// DeleteCustomProfile deletes a user-created profile from Store and unregisters it.
func (m *TargetManager) DeleteCustomProfile(id string) error {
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

	if m.store != nil {
		if err := m.store.DeleteProfile(id); err != nil && !errors.Is(err, os.ErrNotExist) {
			m.mu.Unlock()
			return err
		}
	}

	delete(m.adapters, id)
	delete(m.running, id)
	delete(m.statuses, id)
	newOrder := make([]string, 0, len(m.order))
	for _, oid := range m.order {
		if oid != id {
			newOrder = append(newOrder, oid)
		}
	}
	m.order = newOrder

	if m.lastMatchedID == id {
		m.lastMatchedID = ""
	}
	if m.lockedTargetID == id {
		if len(m.order) > 0 {
			m.lockedTargetID = m.order[0]
		} else {
			m.lockedTargetID = ""
		}
	}
	if m.activeTargetID == id {
		if len(m.order) > 0 {
			m.activeTargetID = m.order[0]
		} else {
			m.activeTargetID = ""
		}
	}
	m.mu.Unlock()
	m.notify()
	return nil
}
