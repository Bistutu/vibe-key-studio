package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"keymote/internal/au05"
	"keymote/internal/engine"
	"keymote/internal/targets"
)

// registerSubscriptions 绑定动作引擎回调与各后台管理器的事件订阅。
func (s *StudioService) registerSubscriptions() {
	// Step 1: 绑定 LED 提示、PTT 状态、双击窗口与精确使用统计回调。
	s.registerEngineCallbacks()

	// Step 2: 订阅 AU05 输入/设备状态、目标状态与活动日志流并保存退订句柄。
	unsubs := s.registerManagerSubscriptions()
	s.mu.Lock()
	s.unsubs = unsubs
	s.mu.Unlock()
}

// registerEngineCallbacks 注册 ActionEngine 产生的 LED、PTT、双击窗口与单次动作计数回调。
func (s *StudioService) registerEngineCallbacks() {
	// Step 1: 注册合流 LED 指示灯回调，仅在用户配置为自动工作模式时触发。
	s.actionEngine.SetLEDHintCallback(func(mode au05.LEDMode) {
		s.mu.RLock()
		prefLED := s.cfg.Device.LEDMode
		closed := s.closed
		s.mu.RUnlock()
		if closed || prefLED != 0 {
			return
		}
		s.ledMu.Lock()
		s.pendingLED = mode
		s.hasPendingLED = true
		s.ledMu.Unlock()
		select {
		case s.ledSigCh <- struct{}{}:
		default:
		}
	})

	// Step 2: 注册 PTT 状态、双击窗口同步及无上限持久化动作计数回调。
	s.actionEngine.SetPTTStateCallback(func(bool) { s.requestBroadcast() })
	s.actionEngine.SetDoublePressSyncCallback(func(ctrl au05.ControlID, enabled bool) {
		s.au05Mgr.SetDoublePressEnabled(ctrl, enabled)
	})
	s.actionEngine.SetActionCountedCallback(func(isVoice bool) {
		s.usageStats.RecordAction(isVoice, time.Now())
		s.requestBroadcast()
	})
}

// registerManagerSubscriptions 订阅 AU05 输入/状态、TargetManager 与 ActionEngine 活动流。
func (s *StudioService) registerManagerSubscriptions() []func() {
	// Step 1: 订阅非阻塞 HID 输入事件，并在突发负载下优先保留按键松开（防 PTT 卡键）。
	var unsubs []func()
	unsubs = append(unsubs, s.au05Mgr.SubscribeInput(s.enqueueHIDInput))

	// Step 2: 订阅 AU05 设备可见状态变化，断连/休眠时立即释放 PTT 并过滤无变化心跳。
	unsubs = append(unsubs, s.au05Mgr.SubscribeState(func(dev au05.DeviceState) {
		if !dev.Connected || !dev.DeviceOnline {
			s.actionEngine.ReleaseActivePTT(context.Background())
		}
		key := makeDeviceVisibleKey(dev)
		s.mu.Lock()
		changed := !s.hasDevKey || s.lastDevKey != key
		s.hasDevKey = true
		s.lastDevKey = key
		s.mu.Unlock()
		if changed {
			s.requestBroadcast()
		}
	}))

	// Step 3: 订阅目标状态与活动日志变化，硬件切层成功或连续失败时同步推送 HUD 轻提示。
	unsubs = append(unsubs, s.targetMgr.Subscribe(func() { s.requestBroadcast() }))
	unsubs = append(unsubs, s.actionEngine.Subscribe(func(entry engine.ActivityEntry) {
		if entry.OK && (entry.ActionID == targets.ActionNextLayer || entry.ActionID == targets.ActionPrevLayer) {
			s.notifyLayerSwitchHUD(entry.LayerIndex)
		}
		s.handleHardwareActivityHUD(entry)
		s.requestBroadcast()
	}))
	return unsubs
}

const (
	hwFailHUDCooldown = 30 * time.Second
	hwFailStreakSpan  = 10 * time.Second
)

// handleHardwareActivityHUD 监控物理硬件按键执行结果，在缺少辅助功能或 10 秒内连续失败时按 30 秒节流弹出 HUD 提示。
func (s *StudioService) handleHardwareActivityHUD(entry engine.ActivityEntry) {
	// Step 1: 仅响应真实物理硬件来源；成功事件直接重置连续失败计数。
	if entry.Source != "hardware" {
		return
	}
	if entry.OK {
		s.mu.Lock()
		s.hwFailStreak = 0
		s.lastHWFailAt = time.Time{}
		s.mu.Unlock()
		return
	}

	// Step 2: 检测辅助功能缺失或 10 秒内连续 2 次失败，并在 30 秒冷却窗口外触发系统通知。
	now := s.currentHWFailTime()
	isAX := isAccessibilityFailureMessage(entry.Message)
	if !isAX && s.exec != nil {
		isAX = !s.exec.CheckPermissions().Accessibility
	}
	title, body, shouldNotify := s.evaluateHardwareFailureHUD(now, isAX, entry.Message)
	if shouldNotify {
		s.notifyHUD(title, body)
	}
}

// currentHWFailTime 返回硬件失败节流判定所用当前时间（支持单元测试注入虚拟时钟）。
func (s *StudioService) currentHWFailTime() time.Time {
	s.mu.RLock()
	fn := s.hwFailNowFn
	s.mu.RUnlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

// evaluateHardwareFailureHUD 在持锁状态下更新连续失败计数与 30 秒冷却时间戳，并返回待展示的 HUD 文案。
func (s *StudioService) evaluateHardwareFailureHUD(now time.Time, isAX bool, rawMsg string) (string, string, bool) {
	// Step 1: 判断是否处于 30 秒提示冷却期。
	s.mu.Lock()
	defer s.mu.Unlock()

	inCooldown := !s.lastHWFailHUDAt.IsZero() && now.Sub(s.lastHWFailHUDAt) < hwFailHUDCooldown
	if isAX {
		s.hwFailStreak = 0
		if inCooldown {
			return "", "", false
		}
		s.lastHWFailHUDAt = now
		return "需要辅助功能权限", "按键暂时无法生效，请在「设置 › 权限」重新授权（覆盖安装后需删旧重添）", true
	}

	// Step 2: 非权限失败在 10 秒窗口内累计达到 2 次且不在冷却期时推送精简原因。
	if !s.lastHWFailAt.IsZero() && now.Sub(s.lastHWFailAt) <= hwFailStreakSpan {
		s.hwFailStreak++
	} else {
		s.hwFailStreak = 1
	}
	s.lastHWFailAt = now
	if s.hwFailStreak < 2 || inCooldown {
		return "", "", false
	}
	s.lastHWFailHUDAt = now
	s.hwFailStreak = 0
	return "按键未生效", conciseHardwareFailureReason(rawMsg), true
}

// isAccessibilityFailureMessage 判断失败描述是否明确指向 macOS 辅助功能权限缺失。
func isAccessibilityFailureMessage(msg string) bool {
	return strings.Contains(msg, "辅助功能") || strings.Contains(strings.ToLower(msg), "accessibility")
}

// conciseHardwareFailureReason 裁剪硬件失败原因为简洁可读的单行通知正文。
func conciseHardwareFailureReason(msg string) string {
	// Step 1: 去除空白并按字符长度上限截断，避免系统通知正文过长。
	trimmed := strings.TrimSpace(msg)
	if trimmed == "" {
		return "请检查目标应用状态或快捷键设置"
	}
	runes := []rune(trimmed)
	if len(runes) > 80 {
		return string(runes[:80]) + "…"
	}
	return trimmed
}

// enqueueHIDInput 将 AU05 输入事件非阻塞送入有界 FIFO，在队满时为 KeyUp 腾出槽位。
func (s *StudioService) enqueueHIDInput(ev au05.InputEvent) {
	// Step 1: 推送即时前端高亮事件并尝试直接入队。
	if s.emitMyGoEvents {
		DevicePressUpdated.Broadcast(ev)
	}
	select {
	case s.inputCh <- ev:
		return
	default:
	}

	// Step 2: 极端突发下丢弃队首旧事件以保障 GestureUp（PTT 松开）绝不丢失。
	if ev.Gesture == au05.GestureUp {
		select {
		case <-s.inputCh:
		default:
		}
		select {
		case s.inputCh <- ev:
		default:
		}
	}
}

// SetTraySyncCallback 注册全量 StudioState 托盘同步回调（兼容旧调用方）。
func SetTraySyncCallback(s *StudioService, fn func(StudioState)) {
	s.mu.Lock()
	s.onTraySync = fn
	s.mu.Unlock()
}

// SetTraySummaryCallback 注册轻量标量 TraySummary 托盘同步回调，隐藏窗口时零快照开销。
func SetTraySummaryCallback(s *StudioService, fn func(TraySummary)) {
	s.mu.Lock()
	s.onTraySummary = fn
	s.mu.Unlock()
}

// SetWindowVisible 更新主窗口可见状态；窗口隐藏且无 SSE 订阅者时跳过全量快照构建。
func SetWindowVisible(s *StudioService, visible bool) {
	prev := s.windowVisible.Swap(visible)
	if visible && !prev {
		s.requestBroadcast()
	}
}

// RefreshPermissions 探测辅助功能与输入监控权限变化，授权后立即触发状态广播并重试抢占 Interface 2。
func RefreshPermissions(s *StudioService) bool {
	// Step 1: 检查当前辅助功能与输入监控授权状态。
	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return false
	}
	perms := s.exec.CheckPermissions()
	hasAX := perms.Accessibility
	hasIM := perms.InputMonitoring || s.au05Mgr.State().InputMonitoringGranted

	// Step 2: 对比上次缓存值，输入监控刚授权时重试抑制 WorkBuddy 弹窗的 Interface 2 独占。
	prevAX := s.lastPermAX.Swap(hasAX)
	prevIM := s.lastPermIM.Swap(hasIM)
	if hasIM && !prevIM {
		_ = s.au05Mgr.RetryInterface2Seize()
	}

	// Step 3: 任一权限变化时主动触发状态刷新，使界面立即更新为已就绪。
	if hasAX != prevAX || hasIM != prevIM {
		s.requestBroadcast()
		return true
	}
	return false
}

// BuildTraySummary 生成不依赖完整 StudioState 的轻量托盘菜单标量摘要。
func BuildTraySummary(s *StudioService) TraySummary {
	return s.buildTraySummary()
}

// buildTraySummary 收集活动目标、路由模式与各层名称用于增量更新顶部菜单栏。
func (s *StudioService) buildTraySummary() TraySummary {
	// Step 1: 查询当前活动目标名称、状态、路由模式与活动层索引。
	activeID := s.targetMgr.ActiveTargetID()
	activeName := activeID
	if a, ok := s.targetMgr.Get(activeID); ok {
		activeName = a.Name()
	}
	status := s.targetMgr.GetStatus(activeID).Status
	routingMode := s.targetMgr.RoutingMode()
	activeLayer := s.actionEngine.ActiveLayer()

	// Step 2: 持读锁提取自动跳转开关与格式化层名称列表。
	s.mu.RLock()
	autoJump := s.cfg.AutoJumpOnKey
	layerNames := make([]string, len(s.cfg.Layers))
	for idx, l := range s.cfg.Layers {
		layerNames[idx] = fmt.Sprintf("Layer %d: %s", idx+1, strings.TrimPrefix(l.Name, fmt.Sprintf("Layer %d: ", idx+1)))
	}
	s.mu.RUnlock()

	return TraySummary{
		ActiveTargetID:   activeID,
		ActiveTargetName: activeName,
		ActiveStatus:     status,
		RoutingMode:      routingMode,
		AutoJumpOnKey:    autoJump,
		ActiveLayer:      activeLayer,
		LayerNames:       layerNames,
	}
}

// SetThemeSyncCallback 注册主题变更同步回调，使原生 macOS 窗口外观实时跟随。
func SetThemeSyncCallback(s *StudioService, fn func(string)) {
	s.mu.Lock()
	s.onThemeSync = fn
	s.mu.Unlock()
}

// SetWindowStyleSyncCallback 注册 Meso 窗口背景材质（素白/玻璃/通透）同步回调。
func SetWindowStyleSyncCallback(s *StudioService, fn func(string)) {
	s.mu.Lock()
	s.onWindowStyleSync = fn
	s.mu.Unlock()
}

// SetHideDockSyncCallback 注册“关闭时隐藏程序坞图标”开关同步回调。
func SetHideDockSyncCallback(s *StudioService, fn func(bool)) {
	s.mu.Lock()
	s.onHideDockSync = fn
	s.mu.Unlock()
}

// SetHUDFeedbackCallback 注册窗口隐藏时的系统静默通知提示回调。
func SetHUDFeedbackCallback(s *StudioService, fn func(title, body string)) {
	s.mu.Lock()
	s.onHUDFeedback = fn
	s.mu.Unlock()
}

// HandleSystemSleep 在 macOS 休眠前同步释放 PTT 修饰键并将 AU05 归还为离线预设模式。
func HandleSystemSleep(s *StudioService) {
	// Step 1: 加生命周期锁确认服务处于运行态。
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.mu.RLock()
	active := s.started && !s.closed
	s.mu.RUnlock()
	if !active {
		return
	}

	// Step 2: 释放活跃 PTT、发送 Software Offline 并通知状态刷新。
	s.actionEngine.ReleaseActivePTT(context.Background())
	s.au05Mgr.HandleSystemSleep()
	s.requestBroadcast()
}

// HandleSystemWake 在 macOS 唤醒后恢复 AU05 通信、重同步虚拟设备参数并刷新状态。
func HandleSystemWake(s *StudioService) {
	// Step 1: 加生命周期锁确认服务仍处于运行态。
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.mu.RLock()
	active := s.started && !s.closed
	s.mu.RUnlock()
	if !active {
		return
	}

	// Step 2: 唤醒 AU05、补同步偏好设置并触发状态广播。
	s.au05Mgr.HandleSystemWake()
	s.syncPersistedPrefsToVirtualDevice()
	s.requestBroadcast()
}

// SubscribeState 注册进程内类型化 StudioState 订阅者并返回退订函数。
func SubscribeState(s *StudioService, fn func(StudioState)) func() {
	// Step 1: 过滤空回调并注册到 stateSubs 映射。
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextSubID++
	id := s.nextSubID
	s.stateSubs[id] = fn
	s.mu.Unlock()

	// Step 2: 返回幂等退订闭包。
	return func() {
		s.mu.Lock()
		delete(s.stateSubs, id)
		s.mu.Unlock()
	}
}

// SubscribeRawState 注册共享单次 JSON 序列化的 SSE 帧订阅者并返回退订函数。
func SubscribeRawState(s *StudioService, fn func([]byte)) func() {
	// Step 1: 过滤空回调并注册到 rawSubs 映射。
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextSubID++
	id := s.nextSubID
	s.rawSubs[id] = fn
	s.mu.Unlock()

	// Step 2: 返回幂等退订闭包。
	return func() {
		s.mu.Lock()
		delete(s.rawSubs, id)
		s.mu.Unlock()
	}
}

// HookServerURL 返回本地回环 HookServer 的基础监听地址。
func HookServerURL(s *StudioService) string {
	return s.hookSrv.BaseURL()
}

// HookHandler 返回内部 HookServer 实例（供进程内集成测试直接调用）。
func HookHandler(s *StudioService) *targets.HookServer {
	return s.hookSrv
}

// StartService 启动回环 HookServer、后台工作协程、AU05 驱动与事件驱动目标监测。
func StartService(s *StudioService, ctx context.Context) error {
	// Step 1: 持有生命周期锁防止重复启动，并初始化工作协程上下文。
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	needResub := len(s.unsubs) == 0
	s.started = true
	s.closed = false
	workerCtx, workerCancel := context.WithCancel(context.Background())
	s.workerCancel = workerCancel
	s.mu.Unlock()

	// Step 2: 按需重建订阅并启动广播、输入、LED 与维护协程。
	if needResub {
		s.registerSubscriptions()
	}
	s.startWorkers(workerCtx)

	// Step 3: 启动 Hook 服务、AU05 传输与目标监测，并推送初始状态快照。
	if err := s.hookSrv.Start(); err == nil {
		s.mu.Lock()
		s.hookRunning = true
		s.mu.Unlock()
	}
	_ = s.au05Mgr.Start()
	s.syncPersistedPrefsToVirtualDevice()
	if !s.disablePolling {
		s.targetMgr.Start(ctx, 15*time.Second)
	}
	s.markDirtyAndBroadcast()
	return nil
}

// startWorkers 启动广播、HID 输入合流、LED 控制及跨天统计/权限巡检四类后台协程。
func (s *StudioService) startWorkers(workerCtx context.Context) {
	// Step 1: 按职责派生四个受 workerWG 管理的独立后台工作协程。
	s.workerWG.Add(4)
	go s.runBroadcastWorker(workerCtx)
	go s.runInputWorker(workerCtx)
	go s.runLEDWorker(workerCtx)
	go s.runMaintenanceWorker(workerCtx)
}

// runBroadcastWorker 消费合流广播信号，串行执行状态广播。
func (s *StudioService) runBroadcastWorker(workerCtx context.Context) {
	// Step 1: 循环等待取消信号或广播请求并调用 broadcastState。
	defer s.workerWG.Done()
	for {
		select {
		case <-workerCtx.Done():
			return
		case <-s.broadcastSigCh:
			s.broadcastState()
		}
	}
}

// runInputWorker 顺序消费 HID 输入事件并对连续同向旋钮刻度执行批量合流。
func (s *StudioService) runInputWorker(workerCtx context.Context) {
	// Step 1: 顺序取出输入事件（保留上次合流时预读出的非同向尾随事件）。
	defer s.workerWG.Done()
	var pending *au05.InputEvent
	for {
		var ev au05.InputEvent
		if pending != nil {
			ev = *pending
			pending = nil
		} else {
			select {
			case <-workerCtx.Done():
				return
			case ev = <-s.inputCh:
			}
		}

		// Step 2: 若为旋钮旋转则贪婪合流队列中连续同向刻度（上限 6 格）。
		steps, nextPending := s.coalesceRotaryBurst(ev)
		pending = nextPending

		// Step 3: 带 5 秒超时派发给动作引擎执行，并触发合流状态广播。
		ctx, cancel := context.WithTimeout(workerCtx, 5*time.Second)
		if steps > 1 {
			s.actionEngine.HandleInputEventWithParams(ctx, ev, map[string]any{"steps": steps})
		} else {
			s.actionEngine.HandleInputEvent(ctx, ev)
		}
		cancel()
		s.requestBroadcast()
	}
}

// coalesceRotaryBurst 仅对连续滚屏绑定合流队列中的同向旋钮刻度；离散导航（切会话/切应用）保持逐格精确触发。
func (s *StudioService) coalesceRotaryBurst(ev au05.InputEvent) (int, *au05.InputEvent) {
	// Step 1: 非旋钮旋转或当前层旋转绑定为离散导航时，直接返回步长 1 确保一格一动。
	if ev.Gesture != au05.GestureRotateCW && ev.Gesture != au05.GestureRotateCCW {
		return 1, nil
	}
	if !s.actionEngine.IsScrollRotaryEvent(ev) {
		return 1, nil
	}

	// Step 2: 滚屏模式下非阻塞预读后续事件，同向累加步数，遇不同事件则暂存为 pending。
	steps := 1
	for steps < maxCoalescedRotarySteps {
		select {
		case nextEv := <-s.inputCh:
			if nextEv.Gesture == ev.Gesture && nextEv.Control == ev.Control {
				steps++
				continue
			}
			cp := nextEv
			return steps, &cp
		default:
			return steps, nil
		}
	}
	return steps, nil
}

// runLEDWorker 消费最新优先的 LED 模式提示并安全下发至已连接的 AU05。
func (s *StudioService) runLEDWorker(workerCtx context.Context) {
	// Step 1: 等待取消信号或 LED 更新触发。
	defer s.workerWG.Done()
	for {
		select {
		case <-workerCtx.Done():
			return
		case <-s.ledSigCh:
			s.ledMu.Lock()
			has := s.hasPendingLED
			mode := s.pendingLED
			s.hasPendingLED = false
			s.ledMu.Unlock()
			if !has || !s.au05Mgr.State().Connected {
				continue
			}
			// Step 2: 带 400ms 超时向 AU05 写入最新 LED 指示模式。
			ctx, cancel := context.WithTimeout(workerCtx, 400*time.Millisecond)
			_ = s.au05Mgr.SetLEDMode(ctx, mode)
			cancel()
		}
	}
}

// runMaintenanceWorker 负责午夜统计零点翻转与未授权期低频权限轮询（双授权后零轮询开销）。
func (s *StudioService) runMaintenanceWorker(workerCtx context.Context) {
	// Step 1: 初始化 2 秒权限检查定时器与 30 秒跨天检查定时器。
	defer s.workerWG.Done()
	permTick := time.NewTicker(2 * time.Second)
	rolloverTick := time.NewTicker(30 * time.Second)
	defer permTick.Stop()
	defer rolloverTick.Stop()

	// Step 2: 仅在权限尚未齐备时低频检测授权，并在本地日期翻转时刷新前端统计。
	for {
		select {
		case <-workerCtx.Done():
			return
		case <-permTick.C:
			if !s.lastPermAX.Load() || !s.lastPermIM.Load() {
				RefreshPermissions(s)
			}
		case <-rolloverTick.C:
			if s.usageStats.RolloverIfNeeded(time.Now()) {
				s.requestBroadcast()
			}
		}
	}
}

// CloseService 按安全顺序停止 Hook、目标轮询、内部协程、PTT 与 AU05，并强制落盘统计数据。
func CloseService(s *StudioService) error {
	// Step 1: 持有生命周期锁标记关闭状态并清空所有外部回调与退订句柄。
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	unsubs, workerCancel, alreadyClosed := s.markClosedLocked()
	if alreadyClosed {
		return nil
	}
	s.detachCallbacksAndUnsubs(unsubs)

	// Step 2: 停止 Hook 与目标监测，随后停止内部协程并清空输入队列。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.hookSrv.Stop(ctx)
	s.mu.Lock()
	s.hookRunning = false
	s.mu.Unlock()
	s.targetMgr.Stop()
	s.stopAndDrainWorkers(workerCancel)

	// Step 3: 释放残留 PTT、落盘使用统计并向 AU05 发送 Software Offline 归还离线预设。
	s.actionEngine.ReleaseActivePTT(context.Background())
	_ = s.usageStats.Flush()
	_ = s.au05Mgr.Close()
	return nil
}

// markClosedLocked 原子标记关闭态、清空回调并取出待清理句柄。
func (s *StudioService) markClosedLocked() ([]func(), context.CancelFunc, bool) {
	// Step 1: 持锁判断幂等关闭状态并摘除所有 UI/托盘回调引用。
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil, true
	}
	s.closed = true
	s.started = false
	s.onTraySync = nil
	s.onTraySummary = nil
	s.onThemeSync = nil
	s.onWindowStyleSync = nil
	s.onHideDockSync = nil
	s.onHUDFeedback = nil
	unsubs := s.unsubs
	s.unsubs = nil
	workerCancel := s.workerCancel
	s.workerCancel = nil
	return unsubs, workerCancel, false
}

// detachCallbacksAndUnsubs 解除引擎回调与全部事件订阅。
func (s *StudioService) detachCallbacksAndUnsubs(unsubs []func()) {
	// Step 1: 注销动作引擎全部回调并依次调用退订函数。
	s.actionEngine.SetLEDHintCallback(nil)
	s.actionEngine.SetPTTStateCallback(nil)
	s.actionEngine.SetDoublePressSyncCallback(nil)
	s.actionEngine.SetActionCountedCallback(nil)
	for _, u := range unsubs {
		u()
	}
}

// stopAndDrainWorkers 取消后台协程上下文、等待全部退出并排空输入缓冲队列。
func (s *StudioService) stopAndDrainWorkers(workerCancel context.CancelFunc) {
	// Step 1: 停止所有后台工作协程并等待安全收敛。
	if workerCancel != nil {
		workerCancel()
	}
	s.workerWG.Wait()

	// Step 2: 排空尚未消费的 HID 事件，避免残留状态影响后续重开。
	for {
		select {
		case <-s.inputCh:
		default:
			return
		}
	}
}

// requestBroadcast 递增单调脏版本号并异步触发一次合流状态广播。
func (s *StudioService) requestBroadcast() {
	// Step 1: 原子递增 stateRev，未关闭时向长度为 1 的合流信号通道投递通知。
	s.stateRev.Add(1)
	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return
	}
	select {
	case s.broadcastSigCh <- struct{}{}:
	default:
	}
}

// markDirtyAndBroadcast 立即递增脏版本号并同步执行一次状态广播。
func (s *StudioService) markDirtyAndBroadcast() bool {
	s.stateRev.Add(1)
	return s.broadcastState()
}

// broadcastState 使用 O(1) 版本号实现零分配跳过，在隐藏托盘或无变更时保持 ~20ns/0B 开销。
func (s *StudioService) broadcastState() bool {
	// Step 1: 持串行广播锁读取最新脏版本号与订阅状态。
	s.broadcastMu.Lock()
	defer s.broadcastMu.Unlock()
	curRev := s.stateRev.Load()

	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return false
	}
	hasExternal := len(s.stateSubs) > 0 || len(s.rawSubs) > 0 || s.onTraySync != nil
	traySummaryFn := s.onTraySummary
	hasBroadcast := s.hasBroadcast
	lastBroadcastRev := s.lastBroadcastRev
	lastTrayRev := s.lastTrayRev
	s.mu.RUnlock()

	// Step 2: 快速路径 1（隐藏在托盘且无外部订阅者）：跳过全量快照，仅在脏时更新标量托盘摘要。
	if !s.windowVisible.Load() && !hasExternal {
		if curRev == lastTrayRev {
			return false
		}
		s.mu.Lock()
		s.lastTrayRev = curRev
		s.mu.Unlock()
		if traySummaryFn != nil {
			traySummaryFn(s.buildTraySummary())
		}
		return false
	}

	// Step 3: 快速路径 2（状态版本未变化）：直接零分配返回。
	if hasBroadcast && curRev == lastBroadcastRev {
		return false
	}
	return s.dispatchBroadcastSnapshot(curRev)
}

// dispatchBroadcastSnapshot 构建一次快照并分发给前端事件、类型化订阅者、SSE 与托盘。
func (s *StudioService) dispatchBroadcastSnapshot(curRev uint64) bool {
	// Step 1: 构建状态快照并在写锁下推进发布版本号与拷贝订阅者切片。
	snap := s.buildSnapshot(0, time.Time{})
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	s.revision++
	rev := s.revision
	s.lastBroadcastRev = curRev
	s.lastTrayRev = curRev
	s.hasBroadcast = true
	subs := copyStateSubsLocked(s.stateSubs)
	rawSubs := copyRawSubsLocked(s.rawSubs)
	trayFn := s.onTraySync
	traySumFn := s.onTraySummary
	s.mu.Unlock()

	// Step 2: 填充发布时间戳并向可见 MyGo 窗口与类型化订阅者广播。
	snap.Revision = rev
	snap.UpdatedAt = time.Now().UTC()
	if s.emitMyGoEvents && s.windowVisible.Load() {
		StateUpdated.Broadcast(snap)
	}
	for _, fn := range subs {
		fn(snap)
	}

	// Step 3: 单次序列化共享 SSE 帧并刷新托盘回调。
	if len(rawSubs) > 0 {
		fanoutRawSSEFrame(snap, rawSubs)
	}
	if trayFn != nil {
		trayFn(snap)
	}
	if traySumFn != nil {
		traySumFn(s.buildTraySummary())
	}
	return true
}

// copyStateSubsLocked 在持有锁的情况下拷贝类型化订阅回调列表。
func copyStateSubsLocked(m map[int]func(StudioState)) []func(StudioState) {
	// Step 1: 若无订阅者则快速返回，否则拷贝回调切片避免持锁回调。
	if len(m) == 0 {
		return nil
	}
	out := make([]func(StudioState), 0, len(m))
	for _, fn := range m {
		out = append(out, fn)
	}
	return out
}

// copyRawSubsLocked 在持有锁的情况下拷贝原始 SSE 帧订阅回调列表。
func copyRawSubsLocked(m map[int]func([]byte)) []func([]byte) {
	// Step 1: 若无 SSE 客户端则快速返回，否则拷贝回调切片避免持锁回调。
	if len(m) == 0 {
		return nil
	}
	out := make([]func([]byte), 0, len(m))
	for _, fn := range m {
		out = append(out, fn)
	}
	return out
}

// fanoutRawSSEFrame 将状态快照序列化一次并扇出至全部 SSE 客户端。
func fanoutRawSSEFrame(snap StudioState, rawSubs []func([]byte)) {
	// Step 1: 编码 JSON 并封装标准 SSE 事件帧头尾。
	data, err := json.Marshal(snap)
	if err != nil {
		return
	}
	frame := make([]byte, 0, len(data)+28)
	frame = append(frame, "event: stateUpdated\ndata: "...)
	frame = append(frame, data...)
	frame = append(frame, '\n', '\n')

	// Step 2: 将共享字节帧分发给所有在线 SSE 订阅者。
	for _, fn := range rawSubs {
		fn(frame)
	}
}
