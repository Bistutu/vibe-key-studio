package au05

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// TransportMode 选择 Manager 连接 AU05 设备的方式。
type TransportMode string

const (
	ModeAuto     TransportMode = "auto"     // 自动监听实机 IOKit HID，同时允许 UI 模拟触发
	ModeHardware TransportMode = "hardware" // 仅实机 IOKit HID 模式
	ModeVirtual  TransportMode = "virtual"  // 完整内存 VirtualTransport 硬件模拟模式
)

// DeviceState 为面向前端与上层服务的可序列化 AU05 硬件状态快照。
type DeviceState struct {
	Mode                   TransportMode `json:"mode"`
	ActiveTransport        string        `json:"activeTransport"`
	Connected              bool          `json:"connected"`
	DeviceOnline           bool          `json:"deviceOnline"`
	SoftwareOnline         bool          `json:"softwareOnline"`
	VendorID               string        `json:"vendorId"`
	ProductID              string        `json:"productId"`
	BatteryPercent         int           `json:"batteryPercent"`
	BatteryVoltageMV       int           `json:"batteryVoltageMv,omitempty"`
	Charging               bool          `json:"charging"`
	Interface2Seized       bool          `json:"interface2Seized,omitempty"`
	FirmwareVersion        string        `json:"firmwareVersion"`
	HardwareVersion        string        `json:"hardwareVersion"`
	DeviceSN               string        `json:"deviceSn"`
	DongleSN               string        `json:"dongleSn"`
	StandbySeconds         uint32        `json:"standbySeconds"`
	SleepSeconds           uint32        `json:"sleepSeconds"`
	NoiseReductionLevel    int           `json:"noiseReductionLevel"`
	NoiseReductionRaw      []uint8       `json:"noiseReductionRaw,omitempty"`
	LEDMode                LEDMode       `json:"ledMode"`
	LEDRaw                 []uint8       `json:"ledRaw,omitempty"`
	Brightness             int           `json:"brightness"`
	PressedControls        []ControlID   `json:"pressedControls"`
	InputMonitoringGranted bool          `json:"inputMonitoringGranted"`
	InputMonitoringStatus  string        `json:"inputMonitoringStatus"`
	ConnectionHint         string        `json:"connectionHint"`
	LastError              string        `json:"lastError,omitempty"`
	UpdatedAt              time.Time     `json:"updatedAt"`
}

// ManagerOptions 配置 AU05 Manager 的轮询间隔、手势阈值与传输层工厂。
type ManagerOptions struct {
	InitialMode                 TransportMode
	LongPressThreshold          time.Duration
	DoublePressWindow           time.Duration
	DebounceWindow              time.Duration // 0 使用默认 20ms；<0 禁用防抖
	HeartbeatInterval           time.Duration
	SoftwareOnlineRearmInterval time.Duration // 周期性重发 Software Online（01 01 10 00 03）间隔，默认 30s
	TelemetryInterval           time.Duration
	StandbyTelemetryInterval    time.Duration // 机身休眠时的降频遥测周期，默认 60s
	RequestTimeout              time.Duration
	HardwareFactory             func() DeviceTransport
	VirtualFactory              func() *VirtualTransport
}

type pendingKey struct {
	op     OpKey
	access uint8
}

// Manager 负责协调 AU05 传输层生命周期、软件上下线交接、心跳、遥测、手势识别与安全设备配置写入。
type Manager struct {
	lifecycleMu sync.Mutex // 串行化 Start/SetMode/Reconnect/SafeDisconnect/Sleep/Wake/Close
	queryMu     sync.Mutex // 串行化厂商 HID 读-改-写配置事务
	sendMu      sync.Mutex // 串行化 USB HID OUT 报文发送，避免心跳与遥测冲突
	mu          sync.Mutex // 保护 state、sessionCtx、pending 与订阅者集合

	opts                 ManagerOptions
	mode                 TransportMode
	transport            DeviceTransport
	virtual              *VirtualTransport
	started              bool
	closed               bool
	paused               bool
	sleeping             bool
	state                DeviceState
	recognizer           *GestureRecognizer
	sessionCtx           context.Context
	sessionCancel        context.CancelFunc
	workersWG            sync.WaitGroup
	pending              map[pendingKey]chan ParsedFrame
	inputSubs            map[int]func(InputEvent)
	stateSubs            map[int]func(DeviceState)
	nextSubID            int
	lastHeartbeatReply   time.Time
	lastSoftwareOnlineAt time.Time
	consecutiveSendErrs  int
}

// NewManager 按默认参数与自定义选项创建 AU05 设备管理器。
func NewManager(opts ManagerOptions) *Manager {
	// Step 1: 为未指定的配置项填充安全默认值。
	opts = normalizeManagerOptions(opts)

	// Step 2: 初始化设备状态快照、等待映射表与手势识别器。
	access := CheckHIDAccess()
	m := &Manager{
		opts: opts,
		mode: opts.InitialMode,
		state: DeviceState{
			Mode:                   opts.InitialMode,
			VendorID:               fmt.Sprintf("0x%04X", VendorID),
			ProductID:              fmt.Sprintf("0x%04X", ProductID),
			BatteryPercent:         -1,
			NoiseReductionLevel:    -1,
			LEDMode:                LEDModeUnknown,
			Brightness:             -1,
			PressedControls:        []ControlID{},
			InputMonitoringGranted: access.Granted,
			InputMonitoringStatus:  access.Status,
			UpdatedAt:              time.Now(),
		},
		pending:   make(map[pendingKey]chan ParsedFrame),
		inputSubs: make(map[int]func(InputEvent)),
		stateSubs: make(map[int]func(DeviceState)),
	}
	m.recognizer = NewGestureRecognizer(opts.LongPressThreshold, m.onRecognizedInput)
	if opts.DoublePressWindow > 0 {
		m.recognizer.SetDoublePressWindow(opts.DoublePressWindow)
	}
	if opts.DebounceWindow < 0 {
		m.recognizer.SetDebounceWindow(0)
	} else if opts.DebounceWindow > 0 {
		m.recognizer.SetDebounceWindow(opts.DebounceWindow)
	}
	return m
}

// normalizeManagerOptions 为 ManagerOptions 中的零值字段填充合理默认值。
func normalizeManagerOptions(opts ManagerOptions) ManagerOptions {
	// Step 1: 补齐模式、手势阈值、心跳与遥测周期默认值。
	if opts.InitialMode == "" {
		opts.InitialMode = ModeAuto
	}
	if opts.LongPressThreshold <= 0 {
		opts.LongPressThreshold = DefaultLongPressThreshold
	}
	if opts.HeartbeatInterval <= 0 {
		opts.HeartbeatInterval = time.Second
	}
	if opts.SoftwareOnlineRearmInterval <= 0 {
		opts.SoftwareOnlineRearmInterval = 30 * time.Second
	}
	if opts.TelemetryInterval <= 0 {
		opts.TelemetryInterval = 15 * time.Second
	}
	if opts.StandbyTelemetryInterval <= 0 {
		opts.StandbyTelemetryInterval = 60 * time.Second
	}
	if opts.RequestTimeout <= 0 {
		opts.RequestTimeout = 500 * time.Millisecond
	}

	// Step 2: 补齐实机与模拟器传输层默认工厂。
	if opts.HardwareFactory == nil {
		opts.HardwareFactory = func() DeviceTransport { return NewIOKitTransport() }
	}
	if opts.VirtualFactory == nil {
		opts.VirtualFactory = NewVirtualTransport
	}
	return opts
}

// SetDoublePressEnabled 按控件启用或禁用软件双击识别。
func (m *Manager) SetDoublePressEnabled(ctrl ControlID, enabled bool) {
	m.recognizer.SetDoublePressEnabled(ctrl, enabled)
}

// SetLongPressThreshold 动态更新长按判定阈值（150ms..1500ms）。
func (m *Manager) SetLongPressThreshold(d time.Duration) {
	m.recognizer.SetLongPressThreshold(d)
}

// LongPressThreshold 返回当前生效的长按判定阈值。
func (m *Manager) LongPressThreshold() time.Duration {
	return m.recognizer.LongPressThreshold()
}

// SetDoublePressWindow 动态更新双击判定窗口（150ms..500ms）。
func (m *Manager) SetDoublePressWindow(d time.Duration) {
	m.recognizer.SetDoublePressWindow(d)
}

// DoublePressWindow 返回当前生效的双击判定窗口。
func (m *Manager) DoublePressWindow() time.Duration {
	return m.recognizer.DoublePressWindow()
}

// RetryInterface2Seize 在输入监控权限授权后重试独占抓取 AU05 接口 2，避免离线 WorkBuddy 弹窗。
func (m *Manager) RetryInterface2Seize() bool {
	// Step 1: 刷新权限状态并读取当前活跃传输层引用。
	access := CheckHIDAccess()
	m.mu.Lock()
	tr := m.transport
	prevGranted, prevStatus, prevSeized := m.state.InputMonitoringGranted, m.state.InputMonitoringStatus, m.state.Interface2Seized
	m.state.InputMonitoringGranted = access.Granted
	m.state.InputMonitoringStatus = access.Status
	m.mu.Unlock()

	// Step 2: 若已连接且传输层支持接口 2 重试抓取，则尝试抓取并同步最新状态。
	seized := prevSeized
	if tr != nil && tr.IsConnected() {
		if retrier, ok := tr.(Interface2SeizeRetrier); ok {
			seized = retrier.RetryInterface2Seize()
		} else if seizer, ok := tr.(Interface2Seizer); ok {
			seized = seizer.Interface2Seized()
		}
	} else {
		seized = false
	}

	// Step 3: 若权限或独占状态发生变化则通知订阅者刷新 UI。
	m.mu.Lock()
	m.state.Interface2Seized = seized
	changed := prevGranted != access.Granted || prevStatus != access.Status || prevSeized != seized
	if changed {
		m.state.UpdatedAt = time.Now()
	}
	m.mu.Unlock()
	if changed {
		m.emitState()
	}
	return seized
}

// Start 启动配置的传输层以及后台心跳与遥测协程。
func (m *Manager) Start() error {
	// Step 1: 在生命周期锁下标记启动状态并激活对应模式。
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return nil
	}
	m.started, m.closed, m.paused, m.sleeping = true, false, false, false
	mode := m.mode
	m.mu.Unlock()
	return m.activateModeLocked(mode)
}

// SetMode 在 auto、hardware 与 virtual 模式间平滑切换。
func (m *Manager) SetMode(mode TransportMode) error {
	// Step 1: 校验目标模式合法性并更新状态。
	switch mode {
	case ModeAuto, ModeHardware, ModeVirtual:
	default:
		return fmt.Errorf("au05: invalid transport mode %q", mode)
	}
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	started := m.started
	m.mode, m.sleeping, m.paused = mode, false, false
	m.state.Mode = mode
	m.state.UpdatedAt = time.Now()
	m.mu.Unlock()

	// Step 2: 若尚未 Start 则仅广播配置变化，否则立即重建传输层。
	if !started {
		m.emitState()
		return nil
	}
	return m.activateModeLocked(mode)
}

// Reconnect 主动重建当前传输层并重新执行软件上线握手与遥测刷新。
func (m *Manager) Reconnect() error {
	// Step 1: 校验未关闭后清除暂停/休眠标记并重建会话。
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("au05: manager is closed")
	}
	mode := m.mode
	m.paused, m.sleeping, m.started = false, false, true
	m.mu.Unlock()
	return m.activateModeLocked(mode)
}

// reconnectIfActive 供后台心跳错误自恢复使用，严格尊重 closed/paused/sleeping 状态避免误唤醒。
func (m *Manager) reconnectIfActive() {
	// Step 1: 在生命周期锁下核验仍处于活跃运行状态，再触发会话重建。
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	if m.closed || m.paused || m.sleeping || !m.started {
		m.mu.Unlock()
		return
	}
	mode := m.mode
	m.mu.Unlock()
	_ = m.activateModeLocked(mode)
}

// SafeDisconnect 停止心跳、同步发送 Software Offline 归还板载预设并暂停连接直至手动 Reconnect。
func (m *Manager) SafeDisconnect() error {
	// Step 1: 标记暂停状态、清空手势槽位并同步归还硬件控制权。
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	m.paused = true
	m.mu.Unlock()

	m.recognizer.Reset()
	m.teardownTransportLocked(true)
	m.emitState()
	return nil
}

// HandleSystemSleep 处理 macOS 休眠通知：清空按键、停心跳、同步下线并释放 HID 句柄。
func (m *Manager) HandleSystemSleep() {
	// Step 1: 幂等标记休眠状态并阻止后续自动重连。
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	if m.closed || m.sleeping {
		m.mu.Unlock()
		return
	}
	m.sleeping = true
	m.mu.Unlock()

	// Step 2: 重置识别器、同步发送 Software Offline 并广播休眠提示。
	m.recognizer.Reset()
	m.teardownTransportLocked(true)
	m.emitState()
}

// HandleSystemWake 处理 macOS 唤醒通知：若未暂停或关闭则恢复传输连接与上线握手。
func (m *Manager) HandleSystemWake() error {
	// Step 1: 清除休眠标记并判断是否需要自动恢复连接。
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.sleeping = false
	shouldResume, mode := m.started && !m.paused, m.mode
	m.mu.Unlock()

	// Step 2: 恢复传输层或仅广播更新后的状态提示。
	if !shouldResume {
		m.emitState()
		return nil
	}
	return m.activateModeLocked(mode)
}

// Stop 等价于 Close，用于优雅归还控制权并停止全部后台协程。
func (m *Manager) Stop() error {
	return m.Close()
}

// Close 优雅停止会话协程、同步发送 Software Offline 并释放全部传输层资源。
func (m *Manager) Close() error {
	// Step 1: 幂等标记关闭并清零启动与休眠标志。
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed, m.started, m.sleeping = true, false, false
	m.mu.Unlock()

	// Step 2: 重置手势状态机并同步关闭传输层。
	m.recognizer.Reset()
	m.teardownTransportLocked(true)
	return nil
}

// State 返回线程安全的设备状态快照副本。
func (m *Manager) State() DeviceState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

// Virtual 若当前运行在虚拟模式则返回底层 VirtualTransport，否则返回 nil。
func (m *Manager) Virtual() *VirtualTransport {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.virtual
}

// SubscribeInput 订阅所有硬件或模拟输入事件并返回取消订阅函数。
func (m *Manager) SubscribeInput(fn func(InputEvent)) func() {
	// Step 1: 分配订阅 ID 并注册回调函数。
	m.mu.Lock()
	id := m.nextSubID
	m.nextSubID++
	m.inputSubs[id] = fn
	m.mu.Unlock()

	// Step 2: 返回线程安全的取消订阅闭包。
	return func() {
		m.mu.Lock()
		delete(m.inputSubs, id)
		m.mu.Unlock()
	}
}

// SubscribeState 订阅设备状态变化并返回取消订阅函数。
func (m *Manager) SubscribeState(fn func(DeviceState)) func() {
	// Step 1: 分配订阅 ID 并写入状态订阅表。
	m.mu.Lock()
	id := m.nextSubID
	m.nextSubID++
	m.stateSubs[id] = fn
	m.mu.Unlock()

	// Step 2: 返回线程安全的退订闭包。
	return func() {
		m.mu.Lock()
		delete(m.stateSubs, id)
		m.mu.Unlock()
	}
}

// SimulateDown 模拟按下指定物理控件（虚拟模式走加密协议，实机模式直通识别器）。
func (m *Manager) SimulateDown(ctrl ControlID) {
	// Step 1: 优先经由已连接的 VirtualTransport 走完整加解密链路。
	m.mu.Lock()
	vt := m.virtual
	m.mu.Unlock()
	if vt != nil && vt.IsConnected() {
		vt.SimulateKeyDown(ctrl)
		return
	}
	m.recognizer.HandleRaw(ctrl, true, 0x70+uint8(ctrl), true)
}

// SimulateUp 模拟释放指定物理控件。
func (m *Manager) SimulateUp(ctrl ControlID) {
	// Step 1: 优先经由 VirtualTransport 发送加密抬起通知。
	m.mu.Lock()
	vt := m.virtual
	m.mu.Unlock()
	if vt != nil && vt.IsConnected() {
		vt.SimulateKeyUp(ctrl)
		return
	}
	m.recognizer.HandleRaw(ctrl, false, 0x70+uint8(ctrl), true)
}

// SimulateRotate 模拟单次旋钮顺时针或逆时针刻度旋转。
func (m *Manager) SimulateRotate(cw bool) {
	// Step 1: 优先走 VirtualTransport，否则直接向识别器派发旋转脉冲。
	m.mu.Lock()
	vt := m.virtual
	m.mu.Unlock()
	if vt != nil && vt.IsConnected() {
		vt.SimulateRotate(cw)
		return
	}
	ctrl := ControlKnobCCW
	if cw {
		ctrl = ControlKnobCW
	}
	m.recognizer.HandleRaw(ctrl, true, 0x70+uint8(ctrl), true)
}

// SimulatePress 触发一次完整的短按或长按模拟（用于 UI 快捷测试与单测）。
func (m *Manager) SimulatePress(ctrl ControlID, long bool) {
	// Step 1: 旋钮直接触发旋转，按键先按下并按实时长按阈值调度抬起协程。
	if ctrl.IsRotary() {
		m.SimulateRotate(ctrl == ControlKnobCW)
		return
	}
	m.SimulateDown(ctrl)
	hold := 40 * time.Millisecond
	if long {
		hold = m.LongPressThreshold() + 40*time.Millisecond
	}
	m.spawnSessionWorker(func(ctx context.Context) {
		timer := time.NewTimer(hold)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			m.SimulateUp(ctrl)
		}
	})
}

// RefreshTelemetry 批量执行只读查询以刷新设备在线状态、电量、固件版本与各项配置。
func (m *Manager) RefreshTelemetry(ctx context.Context) error {
	// Step 1: 校验传输层在线后依次下发只读遥测操作码。
	m.mu.Lock()
	tr := m.transport
	connected := tr != nil && tr.IsConnected()
	m.mu.Unlock()
	if !connected {
		return errors.New("au05: device not connected")
	}

	ops := []OpKey{
		OpDeviceOnline, OpBattery, OpCharging,
		OpFirmwareVersion, OpHardwareVersion, OpDeviceSN, OpDongleSN,
		OpStandbyTime, OpSleepTime, OpMicNoiseReduction, OpIndicatorLED, OpBrightness,
	}
	var firstErr error
	for _, op := range ops {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := m.queryOp(ctx, op); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	// Step 2: 汇总更新后向订阅者广播最新设备快照。
	m.emitState()
	return firstErr
}

// runVerifiedSetting 在 queryMu 锁内执行“先读基线 -> 写并等待 ACK -> 回读验证”，并在解锁后广播状态。
func (m *Manager) runVerifiedSetting(ctx context.Context, op OpKey, name string, buildReq func(baseline ParsedFrame) [PlaintextSize]byte) error {
	// Step 1: 在串行查询锁内完成读基线、写入确认与回读校验。
	if err := func() error {
		m.queryMu.Lock()
		defer m.queryMu.Unlock()

		baseline, err := m.queryOpLocked(ctx, op)
		if err != nil {
			return fmt.Errorf("%s read-before-write failed: %w", name, err)
		}
		if _, err := m.writeOpLocked(ctx, op, AccessWrite, buildReq(baseline)); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
		if _, err := m.queryOpLocked(ctx, op); err != nil {
			return fmt.Errorf("verify %s: %w", name, err)
		}
		return nil
	}(); err != nil {
		return err
	}

	// Step 2: 在释放 queryMu 后安全广播最新设备状态。
	m.emitState()
	return nil
}

// SetStandbySeconds 通过先读后写并回读校验的方式更新设备待机时长（0 表示禁用）。
func (m *Manager) SetStandbySeconds(ctx context.Context, seconds uint32) error {
	return m.runVerifiedSetting(ctx, OpStandbyTime, "standby time", func(ParsedFrame) [PlaintextSize]byte {
		return BuildSetStandbyTime(seconds)
	})
}

// SetSleepSeconds 通过先读后写并回读校验的方式更新设备休眠时长。
func (m *Manager) SetSleepSeconds(ctx context.Context, seconds uint32) error {
	return m.runVerifiedSetting(ctx, OpSleepTime, "sleep time", func(ParsedFrame) [PlaintextSize]byte {
		return BuildSetSleepTime(seconds)
	})
}

// SetBrightness 安全更新指示灯亮度（0..100），带先读后写与回读校验。
func (m *Manager) SetBrightness(ctx context.Context, level uint8) error {
	if level > 100 {
		level = 100
	}
	return m.runVerifiedSetting(ctx, OpBrightness, "brightness", func(ParsedFrame) [PlaintextSize]byte {
		return BuildWriteOpRaw(OpBrightness, AccessWrite, []byte{level})
	})
}

// SetLEDMode 安全更新指示灯工作模式，保留基线其余字节并执行回读校验。
func (m *Manager) SetLEDMode(ctx context.Context, mode LEDMode) error {
	// Step 1: 将语义模式名称转换为硬件协议编码。
	var code uint8
	switch mode {
	case LEDModeWorking:
		code = 0
	case LEDModeAlwaysOn:
		code = 1
	case LEDModeAlwaysOff:
		code = 2
	default:
		return fmt.Errorf("au05: invalid LED mode %q", mode)
	}

	// Step 2: 基于读回的 4 字节基线仅修改模式字节并验证回写。
	return m.runVerifiedSetting(ctx, OpIndicatorLED, "led mode", func(baseline ParsedFrame) [PlaintextSize]byte {
		payload := make([]byte, 4)
		copy(payload, baseline.Payload[:4])
		payload[0] = code
		return BuildWriteOpRaw(OpIndicatorLED, AccessWrite, payload)
	})
}

// SetNoiseReduction 安全更新麦克风降噪等级（0=关、1=轻度、2=标准），带先读后写校验。
func (m *Manager) SetNoiseReduction(ctx context.Context, level uint8) error {
	// Step 1: 将降噪等级钳位到硬件支持的 [0, 2] 范围。
	if level > 2 {
		level = 2
	}
	// Step 2: 通过先读后写校验流程仅覆盖 payload[0] 并保留其余保留字节。
	return m.runVerifiedSetting(ctx, OpMicNoiseReduction, "noise reduction", func(baseline ParsedFrame) [PlaintextSize]byte {
		payload := make([]byte, 4)
		copy(payload, baseline.Payload[:4])
		payload[0] = level
		return BuildWriteOpRaw(OpMicNoiseReduction, AccessWrite, payload)
	})
}
