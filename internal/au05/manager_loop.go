package au05

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// spawnSessionWorker 在活跃 sessionCtx 下受控拉起后台协程并纳入 workersWG 追踪。
func (m *Manager) spawnSessionWorker(fn func(ctx context.Context)) bool {
	// Step 1: 持 m.mu 校验会话有效并递增 WaitGroup，杜绝与 teardown 的 Add/Wait 竞态。
	m.mu.Lock()
	ctx := m.sessionCtx
	if ctx == nil || ctx.Err() != nil || m.closed {
		m.mu.Unlock()
		return false
	}
	m.workersWG.Add(1)
	m.mu.Unlock()

	// Step 2: 在独立协程中运行任务并在退出时自动归还计数。
	go func() {
		defer m.workersWG.Done()
		fn(ctx)
	}()
	return true
}

// activateModeLocked 在持有 lifecycleMu 时销毁旧传输层并启动目标模式的新传输会话。
func (m *Manager) activateModeLocked(mode TransportMode) error {
	// Step 1: 先优雅关闭旧会话并根据模式实例化新传输层。
	m.teardownTransportLocked(true)
	var (
		tr DeviceTransport
		vt *VirtualTransport
	)
	if mode == ModeVirtual {
		vt = m.opts.VirtualFactory()
		tr = vt
	} else {
		tr = m.opts.HardwareFactory()
	}

	// Step 2: 重置会话上下文与设备状态快照，随后启动传输层并绑定防过期闭包。
	access := CheckHIDAccess()
	sessionCtx, sessionCancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.mode, m.transport, m.virtual = mode, tr, vt
	m.sessionCtx, m.sessionCancel = sessionCtx, sessionCancel
	m.state.Mode, m.state.ActiveTransport = mode, tr.Name()
	m.state.Connected, m.state.DeviceOnline, m.state.SoftwareOnline = false, false, false
	m.state.BatteryPercent, m.state.BatteryVoltageMV, m.state.Charging = -1, 0, false
	m.state.Interface2Seized = false
	m.state.InputMonitoringGranted, m.state.InputMonitoringStatus = access.Granted, access.Status
	m.state.LastError, m.state.UpdatedAt = "", time.Now()
	m.mu.Unlock()

	reportCB := func(raw []byte) { m.handleRawReportFor(tr, raw) }
	connCB := func(connected bool, err error) { m.handleConnChangeFor(tr, connected, err) }
	if err := tr.Start(reportCB, connCB); err != nil {
		m.mu.Lock()
		m.state.LastError, m.state.UpdatedAt = err.Error(), time.Now()
		m.mu.Unlock()
		m.teardownTransportLocked(false)
		m.emitState()
		return err
	}

	// Step 3: 启动心跳/遥测主循环并对外广播初始状态。
	m.spawnSessionWorker(m.backgroundLoop)
	m.emitState()
	return nil
}

// teardownTransportLocked 在持有 lifecycleMu 时按序停止后台协程、同步发送软件下线并关闭传输层。
func (m *Manager) teardownTransportLocked(sendOffline bool) {
	// Step 1: 先在锁内清空 sessionCtx 并关闭全部挂起查询，再取消上下文并等待所有协程退出。
	m.mu.Lock()
	cancel := m.sessionCancel
	m.sessionCtx, m.sessionCancel = nil, nil
	for k, ch := range m.pending {
		close(ch)
		delete(m.pending, k)
	}
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	m.workersWG.Wait()

	// Step 2: 所有后台协程停止后同步发送 Software Offline（01 01 10 00 00）并关闭传输层。
	m.mu.Lock()
	tr, wasOnline := m.transport, m.state.SoftwareOnline
	m.mu.Unlock()
	if sendOffline && tr != nil && tr.IsConnected() && wasOnline {
		off := BuildSoftwareOffline()
		var enc [ReportSize]byte
		EncodeReportInto(&enc, &off)
		m.sendMu.Lock()
		_ = tr.SendReport(enc)
		m.sendMu.Unlock()
	}
	if tr != nil {
		_ = tr.Close()
	}

	// Step 3: 重置所有连接与遥测缓存，确保状态快照干净一致。
	m.mu.Lock()
	m.transport, m.virtual = nil, nil
	m.state.Connected, m.state.DeviceOnline, m.state.SoftwareOnline = false, false, false
	m.state.BatteryPercent, m.state.BatteryVoltageMV, m.state.Charging = -1, 0, false
	m.state.Interface2Seized = false
	m.state.PressedControls = []ControlID{}
	m.state.UpdatedAt = time.Now()
	for k, ch := range m.pending {
		close(ch)
		delete(m.pending, k)
	}
	m.mu.Unlock()
}

// handleConnChangeFor 处理绑定到特定传输层实例的连接与断开事件（自动忽略过期传输层回调）。
func (m *Manager) handleConnChangeFor(tr DeviceTransport, connected bool, err error) {
	// Step 1: 校验回调归属当前活跃传输层，并同步连接与接口 2 独占状态。
	m.mu.Lock()
	if m.closed || m.transport != tr {
		m.mu.Unlock()
		return
	}
	m.state.Connected = connected
	if connected {
		if seizer, ok := tr.(Interface2Seizer); ok {
			m.state.Interface2Seized = seizer.Interface2Seized()
		}
	} else {
		m.state.Interface2Seized = false
		m.state.DeviceOnline, m.state.SoftwareOnline = false, false
		m.state.BatteryPercent, m.state.BatteryVoltageMV, m.state.Charging = -1, 0, false
		m.state.PressedControls = []ControlID{}
	}
	if err != nil {
		m.state.LastError = err.Error()
	} else if connected {
		m.state.LastError = ""
	}
	m.state.UpdatedAt = time.Now()
	shouldConnect := connected && !m.paused && !m.sleeping
	m.mu.Unlock()

	// Step 2: 断连时重置手势状态机；建连时拉起上线握手与遥测初始化协程。
	if !connected {
		m.recognizer.Reset()
		m.emitState()
		return
	}
	if shouldConnect {
		m.spawnSessionWorker(m.onDeviceConnected)
	}
	m.emitState()
}

// armSoftwareOnline 发送软件上线握手帧（01 01 10 00 03），支持短暂退避重试以抵御 USB 建连抖动。
func (m *Manager) armSoftwareOnline(ctx context.Context, retries int) error {
	// Step 1: 按重试次数循环发送 Software Online 报文。
	if retries < 1 {
		retries = 1
	}
	var lastErr error
	for attempt := 0; attempt < retries; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt > 0 {
			timer := time.NewTimer(time.Duration(attempt*150) * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		if err := m.sendPlaintext(BuildSoftwareOnline()); err != nil {
			lastErr = err
			continue
		}

		// Step 2: 握手成功后验证会话未切换并记录最新上线时间戳。
		m.mu.Lock()
		if m.sessionCtx != ctx || m.closed || m.sleeping || m.paused {
			m.mu.Unlock()
			return context.Canceled
		}
		m.state.SoftwareOnline = true
		m.lastSoftwareOnlineAt = time.Now()
		m.consecutiveSendErrs = 0
		m.state.LastError = ""
		m.state.UpdatedAt = time.Now()
		m.mu.Unlock()
		return nil
	}
	return lastErr
}

// onDeviceConnected 在硬件建连后执行上线握手并拉取全量初始遥测。
func (m *Manager) onDeviceConnected(ctx context.Context) {
	// Step 1: 执行带重试的 Software Online 握手，失败则记录错误并通知界面。
	if ctx.Err() != nil {
		return
	}
	if err := m.armSoftwareOnline(ctx, 3); err != nil {
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		m.state.LastError = fmt.Sprintf("software online failed: %v", err)
		m.state.UpdatedAt = time.Now()
		m.mu.Unlock()
		m.emitState()
		return
	}

	// Step 2: 广播上线状态并刷新设备版本、电量与配置遥测。
	m.emitState()
	telCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_ = m.RefreshTelemetry(telCtx)
}

// backgroundLoop 调度 1Hz 设备心跳保活、周期性上线重装以及按在线状态自适应的遥测轮询。
func (m *Manager) backgroundLoop(ctx context.Context) {
	// Step 1: 创建心跳与遥测定时器并跟踪休眠期上次轮询时刻。
	hbTicker := time.NewTicker(m.opts.HeartbeatInterval)
	defer hbTicker.Stop()
	telTicker := time.NewTicker(m.opts.TelemetryInterval)
	defer telTicker.Stop()

	var lastStandbyPoll time.Time

	// Step 2: 响应退出信号、心跳周期与遥测周期。
	for {
		select {
		case <-ctx.Done():
			return
		case <-hbTicker.C:
			if m.handleHeartbeatTick(ctx) {
				return
			}
		case <-telTicker.C:
			m.handleTelemetryTick(ctx, &lastStandbyPoll)
		}
	}
}

// handleHeartbeatTick 执行单次心跳与周期性 Software Online 重装；若触发异步自恢复则返回 true。
func (m *Manager) handleHeartbeatTick(ctx context.Context) bool {
	// Step 1: 判断是否处于活跃连接状态以及是否需要周期性重发 Software Online。
	m.mu.Lock()
	connected := m.transport != nil && m.transport.IsConnected() && !m.paused && !m.sleeping
	swOnline := m.state.SoftwareOnline
	needRearm := !swOnline || time.Since(m.lastSoftwareOnlineAt) >= m.opts.SoftwareOnlineRearmInterval
	m.mu.Unlock()
	if !connected {
		return false
	}

	// Step 2: 必要时先重装 Software Online，再发送 1Hz 设备心跳。
	var sendErr error
	if needRearm {
		sendErr = m.armSoftwareOnline(ctx, 1)
	}
	if sendErr == nil {
		m.mu.Lock()
		swOnline = m.state.SoftwareOnline
		m.mu.Unlock()
		if swOnline {
			sendErr = m.sendPlaintext(BuildHeartbeat())
		}
	}

	// Step 3: 统计连续写入失败，达到 3 次时安全触发 reconnectIfActive（不违背休眠/暂停状态）。
	if sendErr == nil {
		m.mu.Lock()
		m.consecutiveSendErrs = 0
		m.mu.Unlock()
		return false
	}
	if ctx.Err() != nil {
		return true
	}
	m.mu.Lock()
	m.consecutiveSendErrs++
	errs := m.consecutiveSendErrs
	m.state.LastError, m.state.UpdatedAt = sendErr.Error(), time.Now()
	m.mu.Unlock()
	if errs >= 3 {
		go m.reconnectIfActive()
		return true
	}
	return false
}

// handleTelemetryTick 按机身在线状态自适应执行遥测轮询（休眠时降频至 60s 并跳过电量查询）。
func (m *Manager) handleTelemetryTick(ctx context.Context, lastStandbyPoll *time.Time) {
	// Step 1: 读取连接与机身在线标志，未连接时跳过本轮轮询。
	m.mu.Lock()
	ok := m.transport != nil && m.transport.IsConnected() && !m.paused && !m.sleeping
	devOnline := m.state.DeviceOnline
	m.mu.Unlock()
	if !ok {
		return
	}

	// Step 2: 机身休眠期按 StandbyTelemetryInterval 降频且仅探测 OpDeviceOnline。
	if !devOnline {
		if !lastStandbyPoll.IsZero() && time.Since(*lastStandbyPoll) < m.opts.StandbyTelemetryInterval {
			return
		}
		*lastStandbyPoll = time.Now()
		telCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		_, _ = m.queryOp(telCtx, OpDeviceOnline)
		cancel()
		m.emitState()
		return
	}

	// Step 3: 机身在线时刷新在线状态、电量与充电标志。
	*lastStandbyPoll = time.Time{}
	telCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	_, _ = m.queryOp(telCtx, OpDeviceOnline)
	_, _ = m.queryOp(telCtx, OpBattery)
	_, _ = m.queryOp(telCtx, OpCharging)
	cancel()
	m.emitState()
}

// handleRawReportFor 解密并分发特定传输层的入站 0x55 报文（热路径零堆分配）。
func (m *Manager) handleRawReportFor(tr DeviceTransport, raw []byte) {
	// Step 1: 过滤已关闭或过期传输层，并零分配解密入站报文。
	m.mu.Lock()
	if m.closed || m.transport != tr {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()

	var pt [PlaintextSize]byte
	if err := DecodeReportInto(&pt, raw); err != nil {
		return
	}

	// Step 2: 优先走零分配按键/旋钮通知快路径，并在休眠唤醒时立即重装上线并刷新电量。
	if ev, ok := ParseInputNotice(&pt); ok {
		m.mu.Lock()
		simulated := m.virtual != nil
		wokeUp := !m.state.DeviceOnline
		if wokeUp {
			m.state.DeviceOnline = true
			m.state.UpdatedAt = time.Now()
		}
		m.mu.Unlock()
		if wokeUp {
			m.triggerWakeRearmAndBattery()
		}
		m.recognizer.HandleRaw(ev.Control, ev.Pressed, ev.LogicalAction, simulated)
		return
	}

	// Step 3: 处理心跳回执与读写查询回复，并唤醒等待该 (op, access) 的请求方。
	frame := ParseFrame(pt)
	if frame.Cmd == CmdNotice {
		if frame.NoticeSub == NoticeHeartbeat {
			m.mu.Lock()
			m.lastHeartbeatReply = time.Now()
			m.mu.Unlock()
		}
		return
	}
	if !frame.IsReply {
		return
	}

	becameOnline, becameOffline := m.applyReplyState(frame)
	if becameOffline {
		m.recognizer.Reset()
	} else if becameOnline {
		m.triggerWakeRearmAndBattery()
	}
	pk := pendingKey{op: OpKey{Group: frame.Group, Op: frame.Op}, access: frame.Access}
	m.mu.Lock()
	if ch, ok := m.pending[pk]; ok {
		select {
		case ch <- frame:
		default:
		}
		delete(m.pending, pk)
	}
	m.mu.Unlock()
}

// triggerWakeRearmAndBattery 在设备从休眠唤醒后异步重装 Software Online 并立即补查电量与充电状态。
func (m *Manager) triggerWakeRearmAndBattery() {
	// Step 1: 派发会话级后台任务并设置 1.5s 超时，防止唤醒风暴阻塞收包回调。
	m.spawnSessionWorker(func(ctx context.Context) {
		wakeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		// Step 2: 立即重装 Software Online 并补查电量与充电状态，随后广播最新快照。
		_ = m.armSoftwareOnline(wakeCtx, 2)
		_, _ = m.queryOp(wakeCtx, OpBattery)
		_, _ = m.queryOp(wakeCtx, OpCharging)
		m.emitState()
	})
}

// applyReplyState 仅将合法的只读回复帧（0x81 / acc=0x11）应用到本地设备状态快照。
func (m *Manager) applyReplyState(f ParsedFrame) (becameOnline bool, becameOffline bool) {
	// Step 1: 严格过滤非设备命令与写确认回复（0x12），避免状态码污染缓存。
	if f.Cmd != CmdDevice || f.Access != AccessRead+0x10 {
		return false, false
	}

	// Step 2: 在状态锁内按类别更新在线/电量状态或版本/参数设置。
	m.mu.Lock()
	defer m.mu.Unlock()
	op := OpKey{f.Group, f.Op}
	becameOnline, becameOffline = m.applyStatusReplyLocked(op, f.Raw)
	m.applySettingsReplyLocked(op, f.Raw)
	m.state.UpdatedAt = time.Now()
	return becameOnline, becameOffline
}

// applyStatusReplyLocked 在持有 m.mu 时应用机身在线、电量电压与充电状态回复。
func (m *Manager) applyStatusReplyLocked(op OpKey, pt [PlaintextSize]byte) (becameOnline bool, becameOffline bool) {
	// Step 1: 按操作码解码在线状态、电量毫伏/百分比及充电标志。
	switch op {
	case OpDeviceOnline:
		if on, ok := ParseDeviceOnline(pt); ok {
			wasOnline := m.state.DeviceOnline
			m.state.DeviceOnline = on
			if !on {
				m.state.BatteryPercent, m.state.BatteryVoltageMV, m.state.Charging = -1, 0, false
				if wasOnline {
					becameOffline = true
					m.state.PressedControls = []ControlID{}
				}
			} else if !wasOnline {
				becameOnline = true
			}
		}
	case OpBattery:
		if r, ok := ParseBatteryReading(pt); ok {
			if m.state.DeviceOnline || r.Percent > 0 {
				m.state.BatteryPercent, m.state.BatteryVoltageMV = r.Percent, r.VoltageMV
				if r.HasCharge {
					m.state.Charging = r.Charging
				}
			} else {
				m.state.BatteryPercent, m.state.BatteryVoltageMV = -1, 0
			}
		}
	case OpCharging:
		if ch, ok := ParseChargingReply(pt); ok {
			m.state.Charging = ch
		}
	}
	return becameOnline, becameOffline
}

// applySettingsReplyLocked 在持有 m.mu 时应用版本、序列号与硬件参数回复。
func (m *Manager) applySettingsReplyLocked(op OpKey, pt [PlaintextSize]byte) {
	// Step 1: 解析版本、SN、待机/休眠时间、降噪、指示灯模式与亮度（校验亮度 <= 100）。
	switch op {
	case OpFirmwareVersion:
		if v := ParseVersionReply(pt); v != "" {
			m.state.FirmwareVersion = v
		}
	case OpHardwareVersion:
		if v := ParseVersionReply(pt); v != "" {
			m.state.HardwareVersion = v
		}
	case OpDeviceSN:
		if sn := ParseASCIIPayload(pt); sn != "" {
			m.state.DeviceSN = sn
		}
	case OpDongleSN:
		if sn := ParseASCIIPayload(pt); sn != "" {
			m.state.DongleSN = sn
		}
	case OpStandbyTime:
		m.state.StandbySeconds = ParseU32LEPayload(pt)
	case OpSleepTime:
		m.state.SleepSeconds = ParseU32LEPayload(pt)
	case OpMicNoiseReduction:
		raw := make([]uint8, 4)
		copy(raw, pt[4:8])
		m.state.NoiseReductionRaw, m.state.NoiseReductionLevel = raw, int(raw[0])
	case OpIndicatorLED:
		raw := make([]uint8, 4)
		copy(raw, pt[4:8])
		m.state.LEDRaw = raw
		switch raw[0] {
		case 0:
			m.state.LEDMode = LEDModeWorking
		case 1:
			m.state.LEDMode = LEDModeAlwaysOn
		case 2:
			m.state.LEDMode = LEDModeAlwaysOff
		default:
			m.state.LEDMode = LEDModeUnknown
		}
	case OpBrightness:
		if pt[4] <= 100 {
			m.state.Brightness = int(pt[4])
		}
	}
}

// onRecognizedInput 处理手势识别器产出的事件，先同步按下高亮态再扇出给输入订阅者。
func (m *Manager) onRecognizedInput(ev InputEvent) {
	// Step 1: 按下或抬起边沿时刷新 PressedControls 并广播 UI 高亮。
	if ev.Gesture == GestureDown || ev.Gesture == GestureUp {
		m.mu.Lock()
		m.state.PressedControls = m.recognizer.PressedControls()
		m.state.UpdatedAt = time.Now()
		m.mu.Unlock()
		m.emitState()
	}

	// Step 2: 拷贝订阅列表并在锁外顺序投递输入事件。
	m.mu.Lock()
	subs := make([]func(InputEvent), 0, len(m.inputSubs))
	for _, fn := range m.inputSubs {
		subs = append(subs, fn)
	}
	m.mu.Unlock()
	for _, fn := range subs {
		fn(ev)
	}
}

// sendPlaintext 将 64 字节明文帧零分配加密并在 sendMu 保护下串行发送至 USB 接收器。
func (m *Manager) sendPlaintext(pt [PlaintextSize]byte) error {
	// Step 1: 读取当前传输层引用并校验在线状态。
	m.mu.Lock()
	tr := m.transport
	m.mu.Unlock()
	if tr == nil || !tr.IsConnected() {
		return errors.New("au05: transport not connected")
	}

	// Step 2: 加密封装为 0x55 报文并串行化下发，防止心跳与查询碰撞。
	var report [ReportSize]byte
	EncodeReportInto(&report, &pt)
	m.sendMu.Lock()
	err := tr.SendReport(report)
	m.sendMu.Unlock()
	return err
}

// queryOp 获取 queryMu 后执行一次只读操作码查询。
func (m *Manager) queryOp(ctx context.Context, op OpKey) (ParsedFrame, error) {
	m.queryMu.Lock()
	defer m.queryMu.Unlock()
	return m.queryOpLocked(ctx, op)
}

// queryOpLocked 在持有 queryMu 时发送只读查询并等待对应 0x11 回复。
func (m *Manager) queryOpLocked(ctx context.Context, op OpKey) (ParsedFrame, error) {
	return m.exchangeLocked(ctx, op, AccessRead+0x10, BuildReadOp(op))
}

// writeOpLocked 在持有 queryMu 时发送写入帧并等待对应写确认回复（acc+0x10）。
func (m *Manager) writeOpLocked(ctx context.Context, op OpKey, access uint8, req [PlaintextSize]byte) (ParsedFrame, error) {
	return m.exchangeLocked(ctx, op, access+0x10, req)
}

// exchangeLocked 注册按 (op, expectedAccess) 隔离的等待通道，下发请求并等待回复或超时。
func (m *Manager) exchangeLocked(ctx context.Context, op OpKey, expectedAccess uint8, req [PlaintextSize]byte) (ParsedFrame, error) {
	// Step 1: 注册等待通道并设置退出清理。
	pk := pendingKey{op: op, access: expectedAccess}
	ch := make(chan ParsedFrame, 1)
	m.mu.Lock()
	if m.sessionCtx == nil || m.closed {
		m.mu.Unlock()
		return ParsedFrame{}, errors.New("au05: transport closed")
	}
	m.pending[pk] = ch
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if cur, ok := m.pending[pk]; ok && cur == ch {
			delete(m.pending, pk)
		}
		m.mu.Unlock()
	}()

	// Step 2: 发送加密请求并等待回复、调用方取消或请求超时。
	if err := m.sendPlaintext(req); err != nil {
		return ParsedFrame{}, err
	}
	timer := time.NewTimer(m.opts.RequestTimeout)
	defer timer.Stop()

	select {
	case f, ok := <-ch:
		if !ok {
			return ParsedFrame{}, errors.New("au05: transport closed")
		}
		return f, nil
	case <-ctx.Done():
		return ParsedFrame{}, ctx.Err()
	case <-timer.C:
		return ParsedFrame{}, fmt.Errorf("au05: timeout waiting for reply (%02x/%02x acc=0x%02x)", op.Group, op.Op, expectedAccess)
	}
}

// snapshotLocked 在持有 m.mu 时深拷贝切片字段并计算用户友好的连接提示文案。
func (m *Manager) snapshotLocked() DeviceState {
	// Step 1: 复制结构体并按休眠或实时连接状态生成 ConnectionHint。
	cp := m.state
	if m.sleeping {
		cp.ConnectionHint = "系统休眠中（已归还离线预设）"
	} else {
		cp.ConnectionHint = computeConnectionHint(cp)
	}

	// Step 2: 拷贝切片字段，防止调用方读写与内部状态发生数据竞争。
	cp.PressedControls = append([]ControlID(nil), m.state.PressedControls...)
	if len(m.state.NoiseReductionRaw) > 0 {
		cp.NoiseReductionRaw = append([]uint8(nil), m.state.NoiseReductionRaw...)
	}
	if len(m.state.LEDRaw) > 0 {
		cp.LEDRaw = append([]uint8(nil), m.state.LEDRaw...)
	}
	return cp
}

// computeConnectionHint 根据设备模式、错误码与在线状态生成简洁中文状态提示。
func computeConnectionHint(st DeviceState) string {
	// Step 1: 优先处理虚拟模拟器模式。
	if st.Mode == ModeVirtual || st.ActiveTransport == "virtual" {
		if st.Connected {
			return "虚拟模拟器已就绪"
		}
		return "虚拟模拟器已暂停"
	}

	// Step 2: 识别权限不足或被其他软件占用等实机连接错误，其次区分未插、休眠与在线。
	lowerErr := strings.ToLower(st.LastError)
	if strings.Contains(lowerErr, "permission denied") || strings.Contains(lowerErr, "0xe00002e2") {
		return "需要输入监控权限"
	}
	if strings.Contains(lowerErr, "exclusive access") || strings.Contains(lowerErr, "0xe00002c5") {
		return "AU05 被其他应用占用（请退出 Ulanzi Studio）"
	}
	if !st.Connected {
		return "未检测到 AU05 接收器（可切换模拟器）"
	}
	if !st.DeviceOnline {
		return "AU05 已休眠，按任意键唤醒"
	}
	return "已连接实机"
}

// emitState 获取最新状态快照并在锁外广播给全部状态订阅者。
func (m *Manager) emitState() {
	// Step 1: 锁内生成快照并拷贝订阅者列表。
	m.mu.Lock()
	snap := m.snapshotLocked()
	subs := make([]func(DeviceState), 0, len(m.stateSubs))
	for _, fn := range m.stateSubs {
		subs = append(subs, fn)
	}
	m.mu.Unlock()

	// Step 2: 锁外顺序投递，杜绝订阅者回调重入死锁。
	for _, fn := range subs {
		fn(snap)
	}
}
