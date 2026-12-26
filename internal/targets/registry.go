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

	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
)

const (
	defaultDoneDecay    = 15 * time.Second
	defaultErrorDecay   = 60 * time.Second
	defaultOfflineGrace = 5 * time.Second
	defaultIdleTimeout  = 5 * time.Minute
	defaultPollTimeout  = 3 * time.Second
	studioAppBundleID   = "dev.vibekey.studio"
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

// NewTargetManager constructs a TargetManager with optional Store and macOS Executor.
func NewTargetManager(store *config.Store, executor macos.Executor) *TargetManager {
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

// Register adds or replaces a TargetAdapter in registration order.
func (m *TargetManager) Register(adapter TargetAdapter) {
	if adapter == nil {
		return
	}
	m.mu.Lock()
	m.registerLocked(adapter)
	m.mu.Unlock()
	m.notify()
}

func (m *TargetManager) registerLocked(adapter TargetAdapter) {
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
}

// RegisterBuiltinPresets registers Claude Desktop, T3 Code, Claude Code, Cursor, Windsurf, Zed, OpenCode.
func (m *TargetManager) RegisterBuiltinPresets() {
	for _, adapter := range NewBuiltinProfileAdapters(m.exec) {
		m.Register(adapter)
	}
}

// LoadCustomProfiles loads all saved user profiles from Store and registers them,
// strictly refusing to overwrite any built-in TargetAdapter.
func (m *TargetManager) LoadCustomProfiles() error {
	if m.store == nil {
		return nil
	}
	profiles, err := m.store.ListProfiles()
	if err != nil {
		return err
	}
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

// SyncCustomProfiles reconciles in-memory custom profiles with disk (e.g. after ImportBundle):
// adds/updates current custom profiles (never overwriting built-ins) and prunes any custom
// profiles removed from disk.
func (m *TargetManager) SyncCustomProfiles() error {
	if m.store == nil {
		return nil
	}
	profiles, err := m.store.ListProfiles()
	if err != nil {
		return err
	}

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

	// Prune custom adapters that no longer exist on disk.
	var toPrune []string
	for id, a := range m.adapters {
		if a.Kind() == "custom" {
			if _, ok := keepIDs[id]; !ok {
				toPrune = append(toPrune, id)
			}
		}
	}
	for _, id := range toPrune {
		m.removeAdapterLocked(id)
		changed = true
	}
	if len(toPrune) > 0 {
		m.frontEpoch++
	}
	m.mu.Unlock()

	if changed {
		m.notify()
	}
	return nil
}

func (m *TargetManager) registerCustomSpecLocked(p config.ProfileSpec) {
	caps := AdapterCaps{
		Hooks:          true,
		LocalAPI:       p.Status.PollURL != "",
		CustomEditable: true,
	}
	m.registerLocked(NewProfileAdapter(p, "custom", caps, m.exec))
}

func (m *TargetManager) removeAdapterLocked(id string) {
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

// HasTarget reports whether targetID is registered in TargetManager.
func (m *TargetManager) HasTarget(id string) bool {
	m.mu.RLock()
	_, ok := m.adapters[id]
	m.mu.RUnlock()
	return ok
}

// ApplyConfig initializes routingMode, lockedTarget, and disabledTargets from AppConfig.
func (m *TargetManager) ApplyConfig(cfg *config.AppConfig) {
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
	m.syncWatchedCLIProcesses()
	m.notify()
}

func (m *TargetManager) isEnabledLocked(id string) bool {
	norm := strings.ToLower(strings.TrimSpace(id))
	if norm == "" {
		return true
	}
	return !m.disabled[norm]
}

// IsTargetEnabled reports whether target id is currently enabled for AU05 auto-follow and actions.
func (m *TargetManager) IsTargetEnabled(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.isEnabledLocked(id)
}

// IsTargetRunning returns the cached running state for target id from the latest poll.
// known is false if target id has not been polled yet.
func (m *TargetManager) IsTargetRunning(id string) (running bool, known bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	running, known = m.running[id]
	return running, known
}

// SetTargetEnabled enables or disables a registered target. When disabling the active or locked
// target, TargetManager falls back cleanly to the first enabled running target or first enabled target.
func (m *TargetManager) SetTargetEnabled(id string, enabled bool) error {
	m.mu.Lock()
	if _, ok := m.adapters[id]; !ok {
		m.mu.Unlock()
		return fmt.Errorf("unknown target %q", id)
	}
	norm := strings.ToLower(strings.TrimSpace(id))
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
	m.syncWatchedCLIProcesses()
	m.notify()
	return nil
}

// syncWatchedCLIProcesses informs internal/macos of the exact RequireProcess CLI names
// needed by currently enabled targets so fillCLIProcesses skips unneeded PID scans.
func (m *TargetManager) syncWatchedCLIProcesses() {
	if _, isMock := m.exec.(*macos.MockExecutor); isMock {
		return
	}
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

// CachedFrontmost returns the most recently observed frontmost macOS app in O(1) without syscalls.
func (m *TargetManager) CachedFrontmost() macos.FrontmostApp {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.frontmost
}

// MatchFrontmostTarget returns the enabled TargetAdapter matching front (honoring RequireProcess
// and excluding Vibe Key Studio), or nil if front is a non-AI app.
func (m *TargetManager) MatchFrontmostTarget(front macos.FrontmostApp) TargetAdapter {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id := m.matchFrontmostLocked(front)
	if id == "" {
		return nil
	}
	return m.adapters[id]
}

// LastNonTargetApp returns the most recently observed non-target macOS app (excluding Vibe Key Studio).
func (m *TargetManager) LastNonTargetApp() macos.FrontmostApp {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lastNonTargetApp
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

// Start begins event-driven NSWorkspace reaction + calm maintenance polling until Stop or ctx cancel.
func (m *TargetManager) Start(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	m.mu.Lock()
	if m.cancelPoll != nil {
		m.mu.Unlock()
		return
	}
	pollCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	m.cancelPoll = cancel
	m.pollDone = done
	_, isMock := m.exec.(*macos.MockExecutor)
	m.mu.Unlock()

	wsSigCh := make(chan struct{}, 1)
	if !isMock {
		m.syncWatchedCLIProcesses()
		macos.SetWorkspaceChangeCallback(func() {
			select {
			case wsSigCh <- struct{}{}:
			default:
			}
		})
		macos.StartWorkspaceObserver()
	}

	go func() {
		defer close(done)
		defer func() {
			if !isMock {
				macos.ClearWorkspaceChangeCallback()
			}
		}()
		m.PollOnce(pollCtx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-pollCtx.Done():
				return
			case <-wsSigCh:
				m.PollOnce(pollCtx)
			case <-ticker.C:
				m.PollOnce(pollCtx)
			}
		}
	}()
}

// Stop halts background polling cleanly and can safely be called concurrently or repeatedly.
func (m *TargetManager) Stop() {
	m.mu.Lock()
	cancel := m.cancelPoll
	done := m.pollDone
	m.cancelPoll = nil
	m.pollDone = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// PollOnce refreshes frontmost app matching, running state (via a single bulk RunningApps
// pass), live probes, and idle decay under a bounded per-poll timeout and monotonic epoch guard.
func (m *TargetManager) PollOnce(ctx context.Context) {
	timeout := m.pollTimeout
	if timeout <= 0 {
		timeout = defaultPollTimeout
	}
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Snapshot monotonic epochs BEFORE running probes so slower polls never clobber
	// newer HandleFrontmostApp or UpdateStatus events that arrive mid-poll.
	m.mu.RLock()
	startFrontEpoch := m.frontEpoch
	adapters := make([]TargetAdapter, 0, len(m.order))
	enabledByID := make(map[string]bool, len(m.order))
	prevStatuses := make(map[string]AgentStatus, len(m.order))
	startStatusEpochs := make(map[string]uint64, len(m.order))
	for _, id := range m.order {
		if a, ok := m.adapters[id]; ok {
			adapters = append(adapters, a)
			enabledByID[id] = m.isEnabledLocked(id)
			prevStatuses[id] = m.statuses[id].Status
			startStatusEpochs[id] = m.statusEpochs[id]
		}
	}
	m.mu.RUnlock()

	var front macos.FrontmostApp
	var hasFront bool
	var runSnap macos.RunningSnapshot
	var hasBulkSnap bool

	if m.exec != nil {
		if fm, err := m.exec.FrontmostApp(pollCtx); err == nil && (fm.BundleID != "" || fm.Name != "") {
			front = fm
			hasFront = true
		}
		if snap, err := m.exec.RunningApps(pollCtx); err == nil {
			runSnap = snap
			hasBulkSnap = true
		}
	}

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
			// Fast skip for disabled targets that aren't running in the bulk snapshot (avoids T3 SQLite/TCP/JSONL work).
			if !enabledByID[a.ID()] && !matchRuleRunningFromSnapshot(a.MatchRule(), runSnap) {
				results = append(results, probeResult{
					id:      a.ID(),
					running: false,
					snap: StatusSnapshot{
						TargetID:  a.ID(),
						Status:    StatusOffline,
						Source:    "process",
						UpdatedAt: now,
					},
					hasSnap: true,
				})
				continue
			}
			if sa, ok := a.(SnapshotAwareAdapter); ok {
				run = sa.DetectRunningFromSnapshot(pollCtx, runSnap)
				snap, err = sa.GetStatusFromSnapshot(pollCtx, runSnap)
			} else {
				run = matchRuleRunningFromSnapshot(a.MatchRule(), runSnap)
				if run || prevStatuses[a.ID()] != StatusOffline {
					snap, err = a.GetStatus(pollCtx)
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
			run, _ = a.DetectRunning(pollCtx)
			snap, err = a.GetStatus(pollCtx)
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
	for _, res := range results {
		if _, exists := m.adapters[res.id]; !exists {
			continue
		}
		if m.running[res.id] != res.running {
			m.running[res.id] = res.running
			changed = true
		}
		// Skip overwriting status if a newer push UpdateStatus arrived while probing.
		if m.statusEpochs[res.id] != startStatusEpochs[res.id] {
			continue
		}
		cur := m.statuses[res.id]
		updated := m.mergeStatusLocked(cur, res.running, res.snap, res.hasSnap, now)
		if updated.Status != cur.Status || updated.Detail != cur.Detail || updated.Source != cur.Source {
			m.statuses[res.id] = updated
			changed = true
		}
	}

	// Only apply polled frontmost routing if no newer frontmost/routing mutation happened mid-poll.
	if m.frontEpoch == startFrontEpoch {
		if hasFront {
			if front != m.frontmost {
				m.frontmost = front
				changed = true
			}
			if m.applyFrontmostLocked(front) {
				changed = true
			}
		} else if m.routingMode == config.RoutingAutoFollow && m.lastMatchedID == "" {
			if smart := m.pickInitialTargetLocked(); smart != "" && smart != m.activeTargetID {
				m.activeTargetID = smart
				changed = true
			}
		}
	}
	m.mu.Unlock()

	if changed {
		m.notify()
	}
}

func (m *TargetManager) mergeStatusLocked(cur StatusSnapshot, running bool, probed StatusSnapshot, hasProbe bool, now time.Time) StatusSnapshot {
	isPushSource := cur.Source == "hook" || cur.Source == "manual"
	if isPushSource {
		age := now.Sub(cur.UpdatedAt)

		// If the app exited, clear stale push state promptly after a brief grace window.
		if !running && age >= m.offlineGrace {
			return StatusSnapshot{
				TargetID:  cur.TargetID,
				Status:    StatusOffline,
				Source:    "process",
				UpdatedAt: now,
			}
		}
		// If the app is now running, clear stale push offline immediately.
		if running && cur.Status == StatusOffline {
			if hasProbe && probed.Status != "" && probed.Status != StatusOffline {
				return probed
			}
			return StatusSnapshot{
				TargetID:  cur.TargetID,
				Status:    StatusIdle,
				Source:    "process",
				UpdatedAt: now,
			}
		}
		// Decay done -> idle after doneDecay.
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
		// Decay error -> idle after errorDecay so LEDs don't stay stuck forever.
		if cur.Status == StatusError && age >= m.errorDecay {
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
		// Decay running / waiting_approval -> idle after idleTimeout.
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
		// Allow newer rich probes (sqlite/jsonl/api) to override/clear stale push state,
		// including StatusDone and StatusIdle when probe timestamp is newer.
		if hasProbe && (probed.Source == "sqlite" || probed.Source == "jsonl" || probed.Source == "api") &&
			probed.Status != "" && probed.Status != StatusOffline &&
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
	m.frontEpoch++
	changed := m.applyFrontmostLocked(front)
	active := m.activeTargetID
	m.mu.Unlock()
	if changed {
		m.notify()
	}
	return active
}

func isStudioFrontmost(front macos.FrontmostApp) bool {
	if strings.EqualFold(strings.TrimSpace(front.BundleID), studioAppBundleID) {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(front.Name), "Vibe Key Studio")
}

func (m *TargetManager) applyFrontmostLocked(front macos.FrontmostApp) bool {
	matchedID := m.matchFrontmostLocked(front)
	// Passively remember the most recent non-target app (excluding Vibe Key Studio)
	// for ActionFocus toggle-back even when routingMode is locked.
	if matchedID == "" && (strings.TrimSpace(front.BundleID) != "" || strings.TrimSpace(front.Name) != "") && !isStudioFrontmost(front) {
		m.lastNonTargetApp = front
	}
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
	// running enabled GUI AI app (antigravity -> codex -> t3-code -> claude-desktop -> cursor), else antigravity.
	if m.lastMatchedID != "" {
		if a, ok := m.adapters[m.lastMatchedID]; ok && m.isEnabledLocked(m.lastMatchedID) {
			// Do not stay stuck on a RequireProcess CLI target once its process has exited.
			if strings.TrimSpace(a.MatchRule().RequireProcess) == "" || m.running[m.lastMatchedID] {
				if m.activeTargetID != m.lastMatchedID {
					m.activeTargetID = m.lastMatchedID
					return true
				}
				return false
			}
			m.lastMatchedID = ""
		} else {
			m.lastMatchedID = ""
		}
	}
	if smart := m.pickInitialTargetLocked(); smart != m.activeTargetID {
		m.activeTargetID = smart
		return true
	}
	return false
}

// pickInitialTargetLocked chooses the best initial enabled target in priority order:
// 1) first actually-running enabled GUI AI app (antigravity -> codex -> t3-code -> claude-desktop -> cursor -> windsurf -> zed)
// 2) first actually-running enabled non-RequireProcess target (e.g. running custom app)
// 3) antigravity if registered and enabled
// 4) first registered enabled non-RequireProcess target (never claude-code by accident)
// 5) first registered enabled target as last resort (returns "" if all targets are disabled)
func (m *TargetManager) pickInitialTargetLocked() string {
	for _, id := range guiTargetPriority {
		if a, ok := m.adapters[id]; ok && m.isEnabledLocked(id) && a.MatchRule().RequireProcess == "" && m.running[id] {
			return id
		}
	}
	for _, id := range m.order {
		if a, ok := m.adapters[id]; ok && m.isEnabledLocked(id) && a.MatchRule().RequireProcess == "" && m.running[id] {
			return id
		}
	}
	if _, ok := m.adapters["antigravity"]; ok && m.isEnabledLocked("antigravity") {
		return "antigravity"
	}
	for _, id := range guiTargetPriority {
		if a, ok := m.adapters[id]; ok && m.isEnabledLocked(id) && a.MatchRule().RequireProcess == "" {
			return id
		}
	}
	for _, id := range m.order {
		if a, ok := m.adapters[id]; ok && m.isEnabledLocked(id) && a.MatchRule().RequireProcess == "" {
			return id
		}
	}
	for _, id := range m.order {
		if _, ok := m.adapters[id]; ok && m.isEnabledLocked(id) {
			return id
		}
	}
	return ""
}

// matchFrontmostLocked finds the best registered enabled adapter matching the frontmost macOS app.
// Never matches Vibe Key Studio itself, skips disabled targets, never matches RequireProcess CLI targets
// unless their required CLI process is actually running, and prefers dedicated BundleID matches over terminal hosts.
func (m *TargetManager) matchFrontmostLocked(front macos.FrontmostApp) string {
	if isStudioFrontmost(front) {
		return ""
	}
	bestID := ""
	bestScore := 0
	for _, id := range m.order {
		if !m.isEnabledLocked(id) {
			continue
		}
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
	m.statusEpochs[snap.TargetID]++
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
	m.setRoutingModeLocked(mode)
	m.mu.Unlock()
	m.notify()
}

func (m *TargetManager) setRoutingModeLocked(mode config.RoutingMode) {
	m.routingMode = mode
	m.frontEpoch++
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

// ToggleRoutingMode atomically flips auto_follow <-> locked and returns the new mode.
func (m *TargetManager) ToggleRoutingMode() config.RoutingMode {
	m.mu.Lock()
	next := config.RoutingLocked
	if m.routingMode == config.RoutingLocked {
		next = config.RoutingAutoFollow
	}
	m.setRoutingModeLocked(next)
	m.mu.Unlock()
	m.notify()
	return next
}

// SetLockedTarget pins the active target and switches to locked mode.
func (m *TargetManager) SetLockedTarget(id string) error {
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
	m.lockedTargetID = id
	m.activeTargetID = id
	m.routingMode = config.RoutingLocked
	m.frontEpoch++
	m.mu.Unlock()
	m.notify()
	return nil
}

// CycleTarget steps forward or backward through registered enabled targets, locking onto the new selection.
func (m *TargetManager) CycleTarget(delta int) (string, error) {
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
	nextIdx := ((idx + delta) % n + n) % n
	nextID := enabledOrder[nextIdx]
	m.activeTargetID = nextID
	m.lockedTargetID = nextID
	m.routingMode = config.RoutingLocked
	m.frontEpoch++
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

// ActiveTarget returns the active enabled TargetAdapter, or nil if none enabled/registered.
func (m *TargetManager) ActiveTarget() TargetAdapter {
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

// ListTargetsShallow returns UI-ready TargetInfo snapshots without deep-cloning full ProfileSpecs
// (uses ReadOnlyActions when available so StudioService.buildSnapshot avoids ~100 KB of per-call cloning).
func (m *TargetManager) ListTargetsShallow(_ context.Context) ([]TargetInfo, []map[string]config.ActionSpec) {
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
		info := TargetInfo{
			ID:           a.ID(),
			Name:         a.Name(),
			Description:  a.Description(),
			Kind:         a.Kind(),
			Icon:         a.Icon(),
			AccentColor:  a.AccentColor(),
			BundleIDs:    rule.BundleIDs,
			ProcessNames: rule.ProcessNames,
			Running:      m.running[id],
			Enabled:      m.isEnabledLocked(id),
			Frontmost:    id == frontID,
			Active:       id == m.activeTargetID,
			Locked:       m.routingMode == config.RoutingLocked && id == m.lockedTargetID,
			Status:       m.statuses[id],
			Capabilities: a.Capabilities(),
		}
		var actionMap map[string]config.ActionSpec
		if rap, ok := a.(ReadOnlyActionsProvider); ok {
			actionMap = rap.ReadOnlyActions()
		} else if pp, ok := a.(ProfileProvider); ok {
			if ps := pp.ProfileSpec(); ps != nil {
				actionMap = ps.Actions
			}
		}
		out = append(out, info)
		acts = append(acts, actionMap)
	}
	return out, acts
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
			Enabled:      m.isEnabledLocked(id),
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

// SaveCustomProfile atomically validates, persists to Store, and registers/updates a custom app profile.
func (m *TargetManager) SaveCustomProfile(spec config.ProfileSpec) (config.ProfileSpec, error) {
	if err := config.ValidateProfile(&spec); err != nil {
		return config.ProfileSpec{}, err
	}

	m.mu.Lock()
	if existing, exists := m.adapters[spec.ID]; exists && existing.Kind() == "builtin" {
		m.mu.Unlock()
		return config.ProfileSpec{}, fmt.Errorf("cannot overwrite built-in target %q", spec.ID)
	}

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
	m.notify()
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

	m.removeAdapterLocked(id)
	m.frontEpoch++
	m.mu.Unlock()
	m.syncWatchedCLIProcesses()
	m.notify()
	return nil
}
