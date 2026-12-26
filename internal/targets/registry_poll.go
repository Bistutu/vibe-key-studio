package targets

import (
	"context"
	"strings"
	"time"

	"keymote/internal/config"
	"keymote/internal/macos"
)

type pollSnapshotState struct {
	startFrontEpoch   uint64
	adapters          []TargetAdapter
	enabledByID       map[string]bool
	prevStatuses      map[string]AgentStatus
	startStatusEpochs map[string]uint64
}

type targetProbeResult struct {
	id      string
	running bool
	snap    StatusSnapshot
	hasSnap bool
}

// Start 启动基于 macOS NSWorkspace 事件回调与低频维护轮询的后台监控协程。
func (m *TargetManager) Start(ctx context.Context, interval time.Duration) {
	// Step 1: 规范化维护轮询周期并确保防重入启动。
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
	// Step 2: 在非 Mock 环境下注册 NSWorkspace 实时变更回调与 CLI 进程监听名单。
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
	// Step 3: 启动事件驱动 + 定时维护循环，退出时注销回调。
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

// Stop 优雅停止后台轮询协程（可安全重复或并发调用）。
func (m *TargetManager) Stop() {
	// Step 1: 在锁内取出取消函数与完成通道并清空句柄。
	m.mu.Lock()
	cancel := m.cancelPoll
	done := m.pollDone
	m.cancelPoll = nil
	m.pollDone = nil
	m.mu.Unlock()
	// Step 2: 触发取消并等待后台协程彻底退出。
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// PollOnce 在有界超时与单调版本号保护下刷新前景应用、批量存活状态与探针快照。
func (m *TargetManager) PollOnce(ctx context.Context) {
	// Step 1: 设定本次轮询超时并捕获探测前版本号快照。
	timeout := m.pollTimeout
	if timeout <= 0 {
		timeout = defaultPollTimeout
	}
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	snapState := m.snapshotPollState()
	// Step 2: 批量获取前景应用与运行进程快照，并逐一探测适配器状态。
	front, hasFront, runSnap, hasBulkSnap := m.collectOSPollInputs(pollCtx)
	now := m.nowFn()
	results := m.probeAdapters(pollCtx, snapState, runSnap, hasBulkSnap, now)
	// Step 3: 以版本号守卫提交探测结果，有变化时通知订阅者。
	if m.commitPollResults(snapState, results, front, hasFront, now) {
		m.notify()
	}
}

// snapshotPollState 在读锁下采集本轮轮询所需的适配器列表、启用态与单调版本号。
func (m *TargetManager) snapshotPollState() pollSnapshotState {
	// Step 1: 复制当前适配器集合与起始 epoch，防止慢探测覆盖新事件。
	m.mu.RLock()
	defer m.mu.RUnlock()
	st := pollSnapshotState{
		startFrontEpoch:   m.frontEpoch,
		adapters:          make([]TargetAdapter, 0, len(m.order)),
		enabledByID:       make(map[string]bool, len(m.order)),
		prevStatuses:      make(map[string]AgentStatus, len(m.order)),
		startStatusEpochs: make(map[string]uint64, len(m.order)),
	}
	for _, id := range m.order {
		if a, ok := m.adapters[id]; ok {
			st.adapters = append(st.adapters, a)
			st.enabledByID[id] = m.isEnabledLocked(id)
			st.prevStatuses[id] = m.statuses[id].Status
			st.startStatusEpochs[id] = m.statusEpochs[id]
		}
	}
	return st
}

// collectOSPollInputs 调用 macOS 执行器一次性拉取前景应用与批量运行应用快照。
func (m *TargetManager) collectOSPollInputs(ctx context.Context) (macos.FrontmostApp, bool, macos.RunningSnapshot, bool) {
	// Step 1: 执行器为空时直接跳过。
	var front macos.FrontmostApp
	var hasFront bool
	var runSnap macos.RunningSnapshot
	var hasBulkSnap bool
	if m.exec == nil {
		return front, false, runSnap, false
	}
	// Step 2: 获取前景应用与批量进程快照。
	if fm, err := m.exec.FrontmostApp(ctx); err == nil && (fm.BundleID != "" || fm.Name != "") {
		front = fm
		hasFront = true
	}
	if snap, err := m.exec.RunningApps(ctx); err == nil {
		runSnap = snap
		hasBulkSnap = true
	}
	return front, hasFront, runSnap, hasBulkSnap
}

// probeAdapters 依据批量快照探测各目标运行态，跳过已停用离线目标的重型探针。
func (m *TargetManager) probeAdapters(ctx context.Context, st pollSnapshotState, runSnap macos.RunningSnapshot, hasBulkSnap bool, now time.Time) []targetProbeResult {
	// Step 1: 逐个遍历适配器并优先利用零子进程批量快照。
	results := make([]targetProbeResult, 0, len(st.adapters))
	for _, a := range st.adapters {
		results = append(results, probeSingleAdapter(ctx, a, st.enabledByID[a.ID()], st.prevStatuses[a.ID()], runSnap, hasBulkSnap, now))
	}
	return results
}

// probeSingleAdapter 对单个目标执行存活与状态探测。
func probeSingleAdapter(ctx context.Context, a TargetAdapter, enabled bool, prevStatus AgentStatus, runSnap macos.RunningSnapshot, hasBulkSnap bool, now time.Time) targetProbeResult {
	// Step 1: 批量快照下对未运行且已停用的目标快速短路返回 offline。
	if hasBulkSnap {
		if !enabled && !matchRuleRunningFromSnapshot(a.MatchRule(), runSnap) {
			return targetProbeResult{
				id:      a.ID(),
				running: false,
				snap:    StatusSnapshot{TargetID: a.ID(), Status: StatusOffline, Source: "process", UpdatedAt: now},
				hasSnap: true,
			}
		}
		if sa, ok := a.(SnapshotAwareAdapter); ok {
			run := sa.DetectRunningFromSnapshot(ctx, runSnap)
			snap, err := sa.GetStatusFromSnapshot(ctx, runSnap)
			return targetProbeResult{id: a.ID(), running: run, snap: snap, hasSnap: err == nil && snap.Status != ""}
		}
		run := matchRuleRunningFromSnapshot(a.MatchRule(), runSnap)
		if run || prevStatus != StatusOffline {
			snap, err := a.GetStatus(ctx)
			if err == nil && snap.Status != "" && snap.Status != StatusOffline {
				run = true
			}
			return targetProbeResult{id: a.ID(), running: run, snap: snap, hasSnap: err == nil && snap.Status != ""}
		}
		return targetProbeResult{
			id:      a.ID(),
			running: false,
			snap:    StatusSnapshot{TargetID: a.ID(), Status: StatusOffline, Source: "process", UpdatedAt: now},
			hasSnap: true,
		}
	}
	// Step 2: 无批量快照时回退到单目标探测接口。
	run, _ := a.DetectRunning(ctx)
	snap, err := a.GetStatus(ctx)
	return targetProbeResult{id: a.ID(), running: run, snap: snap, hasSnap: err == nil && snap.Status != ""}
}

// commitPollResults 在写锁与单调版本号守卫下合并本轮探测结果与前景路由。
func (m *TargetManager) commitPollResults(st pollSnapshotState, results []targetProbeResult, front macos.FrontmostApp, hasFront bool, now time.Time) bool {
	// Step 1: 在写锁下逐项合并运行态与未被新推送覆盖的状态快照。
	changed := false
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, res := range results {
		if _, exists := m.adapters[res.id]; !exists {
			continue
		}
		if m.running[res.id] != res.running {
			m.running[res.id] = res.running
			changed = true
		}
		if m.statusEpochs[res.id] != st.startStatusEpochs[res.id] {
			continue
		}
		cur := m.statuses[res.id]
		updated := m.mergeStatusLocked(cur, res.running, res.snap, res.hasSnap, now)
		if updated.Status != cur.Status || updated.Detail != cur.Detail || updated.Source != cur.Source {
			m.statuses[res.id] = updated
			changed = true
		}
	}
	// Step 2: 仅当前台 epoch 未变化时应用本次轮询的前景路由更新。
	if m.frontEpoch == st.startFrontEpoch {
		if hasFront {
			if front != m.frontmost {
				m.recordPreviousFrontmostLocked(front)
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
	return changed
}

// mergeStatusLocked 融合主动推送状态（hook/manual）与轮询探针状态并执行过期衰减。
func (m *TargetManager) mergeStatusLocked(cur StatusSnapshot, running bool, probed StatusSnapshot, hasProbe bool, now time.Time) StatusSnapshot {
	// Step 1: 主动推送来源进入专属衰减与覆写合并逻辑。
	if cur.Source == "hook" || cur.Source == "manual" {
		return m.mergePushStatusLocked(cur, running, probed, hasProbe, now)
	}
	// Step 2: 非推送来源优先采用最新探针，否则按存活态生成 process 快照。
	if hasProbe {
		return probed
	}
	status := StatusOffline
	if running {
		status = StatusIdle
	}
	return StatusSnapshot{
		TargetID:  cur.TargetID,
		Status:    status,
		Source:    "process",
		UpdatedAt: now,
	}
}

// mergePushStatusLocked 对 hook/manual 推送状态执行离线宽限、超时衰减与新富探针覆盖。
func (m *TargetManager) mergePushStatusLocked(cur StatusSnapshot, running bool, probed StatusSnapshot, hasProbe bool, now time.Time) StatusSnapshot {
	// Step 1: 应用退出超过宽限期时立即转离线；应用重开时清除过期离线态。
	age := now.Sub(cur.UpdatedAt)
	if !running && age >= m.offlineGrace {
		return StatusSnapshot{TargetID: cur.TargetID, Status: StatusOffline, Source: "process", UpdatedAt: now}
	}
	if running && cur.Status == StatusOffline {
		if hasProbe && probed.Status != "" && probed.Status != StatusOffline {
			return probed
		}
		return StatusSnapshot{TargetID: cur.TargetID, Status: StatusIdle, Source: "process", UpdatedAt: now}
	}
	// Step 2: 对 done/error/running/waiting_approval 按各自阈值衰减至 idle/offline。
	decayStatus := StatusIdle
	if !running {
		decayStatus = StatusOffline
	}
	if (cur.Status == StatusDone && age >= m.doneDecay) ||
		(cur.Status == StatusError && age >= m.errorDecay) ||
		((cur.Status == StatusRunning || cur.Status == StatusWaitingApproval) && age >= m.idleTimeout) {
		return StatusSnapshot{TargetID: cur.TargetID, Status: decayStatus, Source: "process", UpdatedAt: now}
	}
	// Step 3: 允许时间戳更新的富探针（sqlite/jsonl/api）覆盖陈旧推送态。
	if hasProbe && (probed.Source == "sqlite" || probed.Source == "jsonl" || probed.Source == "api") &&
		probed.Status != "" && probed.Status != StatusOffline && probed.UpdatedAt.After(cur.UpdatedAt) {
		return probed
	}
	return cur
}

// HandleFrontmostApp 立即更新前景应用记录并在自动跟随模式下刷新激活目标。
func (m *TargetManager) HandleFrontmostApp(front macos.FrontmostApp) string {
	// Step 1: 记录上一有效非 Keymote 应用、更新前景缓存并计算路由变化。
	m.mu.Lock()
	m.recordPreviousFrontmostLocked(front)
	m.frontmost = front
	m.frontEpoch++
	changed := m.applyFrontmostLocked(front)
	active := m.activeTargetID
	m.mu.Unlock()
	// Step 2: 有变化时通知订阅者并返回最新激活目标 ID。
	if changed {
		m.notify()
	}
	return active
}

// isValidFrontmostApp 判断前景应用记录是否包含有效的 BundleID 或名称。
func isValidFrontmostApp(front macos.FrontmostApp) bool {
	return strings.TrimSpace(front.BundleID) != "" || strings.TrimSpace(front.Name) != ""
}

// sameFrontmostApp 忽略大小写比较两个前景应用记录是否指向同一 macOS 应用。
func sameFrontmostApp(a, b macos.FrontmostApp) bool {
	// Step 1: 优先比对 BundleID，缺失时退回应用名称比对。
	ab, bb := strings.TrimSpace(a.BundleID), strings.TrimSpace(b.BundleID)
	if ab != "" && bb != "" {
		return strings.EqualFold(ab, bb)
	}
	an, bn := strings.TrimSpace(a.Name), strings.TrimSpace(b.Name)
	if an != "" && bn != "" {
		return strings.EqualFold(an, bn)
	}
	return false
}

// recordPreviousFrontmostLocked 在前景应用切换前维护最近非 Keymote 上一应用记录（包含其他 AI 应用）。
func (m *TargetManager) recordPreviousFrontmostLocked(next macos.FrontmostApp) {
	// Step 1: 若切换前的前景为有效非 Keymote 应用且不同于新前景，则记为上一应用。
	prev := m.frontmost
	if isValidFrontmostApp(prev) && !isStudioFrontmost(prev) && !sameFrontmostApp(prev, next) {
		m.lastPreviousApp = prev
		return
	}
	// Step 2: 尚无历史记录且首次观察到有效非 Keymote 前景时预填充候选（同应用会被调用方过滤）。
	if !isValidFrontmostApp(m.lastPreviousApp) && isValidFrontmostApp(next) && !isStudioFrontmost(next) {
		m.lastPreviousApp = next
	}
}

// isStudioFrontmost 判断给定前景应用是否为 Keymote 自身。
func isStudioFrontmost(front macos.FrontmostApp) bool {
	if strings.EqualFold(strings.TrimSpace(front.BundleID), studioAppBundleID) {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(front.Name), "Keymote")
}

// applyFrontmostLocked 在写锁下更新非目标记忆与自动跟随粘性路由。
func (m *TargetManager) applyFrontmostLocked(front macos.FrontmostApp) bool {
	// Step 1: 记录非 AI 且非 Studio 的最近前景应用，供旋钮切回功能使用。
	matchedID := m.matchFrontmostLocked(front)
	if matchedID == "" && (strings.TrimSpace(front.BundleID) != "" || strings.TrimSpace(front.Name) != "") && !isStudioFrontmost(front) {
		m.lastNonTargetApp = front
	}
	if m.routingMode != config.RoutingAutoFollow {
		return false
	}
	// Step 2: 命中已启用 AI 应用时直接切换激活目标并更新粘性记录。
	if matchedID != "" {
		changed := m.activeTargetID != matchedID || m.lastMatchedID != matchedID
		m.lastMatchedID = matchedID
		m.activeTargetID = matchedID
		return changed
	}
	// Step 3: 前景为普通应用时保持粘性目标（若 CLI 进程已退出则解除粘性并回退默认 GUI 目标）。
	if m.lastMatchedID != "" {
		if a, ok := m.adapters[m.lastMatchedID]; ok && m.isEnabledLocked(m.lastMatchedID) {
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

// pickInitialTargetLocked 按优先顺序挑选最佳默认已启用目标（运行中 GUI -> Antigravity -> 任意 GUI -> 兜底）。
func (m *TargetManager) pickInitialTargetLocked() string {
	// Step 1: 优先选择正在运行的已启用非 CLI 桌面 AI 目标。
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
	// Step 2: 无运行中目标时优先选择已启用的 Antigravity 或其他 GUI 目标。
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
	// Step 3: 最终兜底返回任意已启用目标，全停用时返回空字符串。
	for _, id := range m.order {
		if _, ok := m.adapters[id]; ok && m.isEnabledLocked(id) {
			return id
		}
	}
	return ""
}

// matchFrontmostLocked 查找与前景应用匹配度最高的已启用适配器 ID（排除 Studio 与离线 CLI）。
func (m *TargetManager) matchFrontmostLocked(front macos.FrontmostApp) string {
	// Step 1: 永不匹配 Keymote 自身。
	if isStudioFrontmost(front) {
		return ""
	}
	// Step 2: 遍历已启用适配器并按匹配权重挑选最高分目标。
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
		if score := matchScore(rule, front); score > bestScore {
			bestScore = score
			bestID = id
		}
	}
	return bestID
}

// matchScore 计算前景应用与目标匹配规则的权重分（独占 BundleID 100 > 进程名 80 > 多终端宿主 60）。
func matchScore(rule config.MatchRule, front macos.FrontmostApp) int {
	// Step 1: 优先按 BundleID 精确匹配。
	if front.BundleID != "" {
		for _, bid := range rule.BundleIDs {
			if strings.EqualFold(strings.TrimSpace(bid), strings.TrimSpace(front.BundleID)) {
				if len(rule.BundleIDs) == 1 {
					return 100
				}
				return 60
			}
		}
	}
	// Step 2: 回退按进程展示名不区分大小写匹配。
	if front.Name != "" {
		for _, proc := range rule.ProcessNames {
			if strings.EqualFold(strings.TrimSpace(proc), strings.TrimSpace(front.Name)) {
				return 80
			}
		}
	}
	return 0
}

// matchesFrontmost 判断前景应用是否命中指定匹配规则。
func matchesFrontmost(rule config.MatchRule, front macos.FrontmostApp) bool {
	return matchScore(rule, front) > 0
}

// UpdateStatus 接收并写入外部推送的实时状态快照（Webhook / 手动模拟），同时标记目标存活。
func (m *TargetManager) UpdateStatus(snap StatusSnapshot) {
	// Step 1: 补齐默认时间戳与来源字段。
	if snap.TargetID == "" {
		return
	}
	if snap.UpdatedAt.IsZero() {
		snap.UpdatedAt = m.nowFn()
	}
	if snap.Source == "" {
		snap.Source = "hook"
	}
	// Step 2: 写入状态并递增该目标单调版本号以防旧轮询覆写。
	m.mu.Lock()
	m.statuses[snap.TargetID] = snap
	m.statusEpochs[snap.TargetID]++
	if snap.Status != StatusOffline {
		m.running[snap.TargetID] = true
	}
	m.mu.Unlock()
	m.notify()
}
