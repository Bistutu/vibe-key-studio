package au05

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// TransportMode selects how Manager connects to the AU05 device.
type TransportMode string

const (
	ModeAuto     TransportMode = "auto"     // Listen for real AU05 via IOKit HID; UI simulator still triggers events
	ModeHardware TransportMode = "hardware" // Real AU05 via IOKit HID
	ModeVirtual  TransportMode = "virtual"  // Full in-memory VirtualTransport hardware simulator
)

// DeviceState is a JSON-serializable snapshot of AU05 hardware & connection state.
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

// ManagerOptions configures a Manager instance.
type ManagerOptions struct {
	InitialMode                 TransportMode
	LongPressThreshold          time.Duration
	DoublePressWindow           time.Duration
	DebounceWindow              time.Duration // 0 uses DefaultDebounceWindow (20ms); < 0 disables debounce
	HeartbeatInterval           time.Duration
	SoftwareOnlineRearmInterval time.Duration // periodic Software Online (01 01 10 00 03) re-arm interval; default 30s
	TelemetryInterval           time.Duration
	StandbyTelemetryInterval    time.Duration // slower telemetry cadence when AU05 body is asleep; default 60s
	RequestTimeout              time.Duration
	HardwareFactory             func() DeviceTransport
	VirtualFactory              func() *VirtualTransport
}

type pendingKey struct {
	op     OpKey
	access uint8
}

// Manager coordinates AU05 transport lifecycle, Software Online/Offline handoff,
// 1 Hz Studio heartbeat, telemetry polling, gesture recognition, and safe device settings.
type Manager struct {
	lifecycleMu sync.Mutex // serializes Start/SetMode/Reconnect/SafeDisconnect/Sleep/Wake/Close
	queryMu     sync.Mutex // serializes vendor HID request/response & read-modify-write transactions
	sendMu      sync.Mutex // serializes USB HID OUT SetReport writes (prevents heartbeat vs telemetry collisions)
	mu          sync.Mutex // protects state, sessionCtx, pending, and subscribers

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

// NewManager creates a new AU05 Manager with sensible defaults.
func NewManager(opts ManagerOptions) *Manager {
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
	if opts.HardwareFactory == nil {
		opts.HardwareFactory = func() DeviceTransport { return NewIOKitTransport() }
	}
	if opts.VirtualFactory == nil {
		opts.VirtualFactory = NewVirtualTransport
	}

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

// SetDoublePressEnabled enables or disables software DoublePress recognition on ctrl.
func (m *Manager) SetDoublePressEnabled(ctrl ControlID, enabled bool) {
	m.recognizer.SetDoublePressEnabled(ctrl, enabled)
}

// SetLongPressThreshold updates the live LongPress hold threshold (clamped to 150ms..1500ms).
func (m *Manager) SetLongPressThreshold(d time.Duration) {
	m.recognizer.SetLongPressThreshold(d)
}

// LongPressThreshold returns the active LongPress hold threshold.
func (m *Manager) LongPressThreshold() time.Duration {
	return m.recognizer.LongPressThreshold()
}

// SetDoublePressWindow updates the live DoublePress disambiguation window (clamped to 150ms..600ms).
func (m *Manager) SetDoublePressWindow(d time.Duration) {
	m.recognizer.SetDoublePressWindow(d)
}

// DoublePressWindow returns the active DoublePress disambiguation window.
func (m *Manager) DoublePressWindow() time.Duration {
	return m.recognizer.DoublePressWindow()
}

// Start opens the configured transport and starts background heartbeat/telemetry workers.
func (m *Manager) Start() error {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return nil
	}
	m.started = true
	m.closed = false
	m.paused = false
	m.sleeping = false
	mode := m.mode
	m.mu.Unlock()

	return m.activateModeLocked(mode)
}

// SetMode switches between auto, hardware, and virtual modes cleanly.
func (m *Manager) SetMode(mode TransportMode) error {
	switch mode {
	case ModeAuto, ModeHardware, ModeVirtual:
	default:
		return fmt.Errorf("au05: invalid transport mode %q", mode)
	}

	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	started := m.started
	m.mode = mode
	m.sleeping = false
	m.paused = false
	m.state.Mode = mode
	m.state.UpdatedAt = time.Now()
	m.mu.Unlock()

	if !started {
		m.emitState()
		return nil
	}
	return m.activateModeLocked(mode)
}

// Reconnect restarts the active transport and re-runs Software Online handoff + telemetry.
func (m *Manager) Reconnect() error {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("au05: manager is closed")
	}
	mode := m.mode
	m.paused = false
	m.sleeping = false
	m.started = true
	m.mu.Unlock()

	return m.activateModeLocked(mode)
}

// SafeDisconnect stops heartbeats, sends Software Offline (01 01 10 00 00) synchronously
// so AU05 returns to its offline preset, and closes the active transport until Reconnect().
func (m *Manager) SafeDisconnect() error {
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

// HandleSystemSleep handles macOS sleep notifications: immediately clears held key state,
// stops the 1 Hz heartbeat and tracked session goroutines, synchronously sends Software Offline
// (01 01 10 00 00) so AU05 cleanly reverts to its offline preset during Mac sleep, and closes HID.
func (m *Manager) HandleSystemSleep() {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	if m.closed || m.sleeping {
		m.mu.Unlock()
		return
	}
	m.sleeping = true
	m.mu.Unlock()

	m.recognizer.Reset()
	m.teardownTransportLocked(true)
	m.emitState()
}

// HandleSystemWake handles macOS wake notifications: cleanly resumes transport reconnect,
// Software Online handoff (01 01 10 00 03), telemetry refresh, and heartbeat loop.
func (m *Manager) HandleSystemWake() error {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.sleeping = false
	shouldResume := m.started && !m.paused
	mode := m.mode
	m.mu.Unlock()

	if !shouldResume {
		m.emitState()
		return nil
	}
	return m.activateModeLocked(mode)
}

// Stop gracefully hands control back to AU05 firmware (Software Offline) and stops all workers.
func (m *Manager) Stop() error {
	return m.Close()
}

// Close gracefully hands control back to AU05 firmware and releases transport resources.
func (m *Manager) Close() error {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.started = false
	m.sleeping = false
	m.mu.Unlock()

	m.recognizer.Reset()
	m.teardownTransportLocked(true)
	return nil
}

// State returns a thread-safe copy of the current DeviceState.
func (m *Manager) State() DeviceState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

// Virtual returns the active VirtualTransport if running in virtual mode, else nil.
func (m *Manager) Virtual() *VirtualTransport {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.virtual
}

// SubscribeInput registers a listener for all InputEvents (raw down/up + high-level gestures).
func (m *Manager) SubscribeInput(fn func(InputEvent)) func() {
	m.mu.Lock()
	id := m.nextSubID
	m.nextSubID++
	m.inputSubs[id] = fn
	m.mu.Unlock()

	return func() {
		m.mu.Lock()
		delete(m.inputSubs, id)
		m.mu.Unlock()
	}
}

// SubscribeState registers a listener for DeviceState updates.
func (m *Manager) SubscribeState(fn func(DeviceState)) func() {
	m.mu.Lock()
	id := m.nextSubID
	m.nextSubID++
	m.stateSubs[id] = fn
	m.mu.Unlock()

	return func() {
		m.mu.Lock()
		delete(m.stateSubs, id)
		m.mu.Unlock()
	}
}

// SimulateDown simulates pressing a physical control (works in virtual mode AND as UI trigger in hardware/auto mode).
func (m *Manager) SimulateDown(ctrl ControlID) {
	m.mu.Lock()
	vt := m.virtual
	m.mu.Unlock()
	if vt != nil && vt.IsConnected() {
		vt.SimulateKeyDown(ctrl)
		return
	}
	m.recognizer.HandleRaw(ctrl, true, 0x70+uint8(ctrl), true)
}

// SimulateUp simulates releasing a physical control.
func (m *Manager) SimulateUp(ctrl ControlID) {
	m.mu.Lock()
	vt := m.virtual
	m.mu.Unlock()
	if vt != nil && vt.IsConnected() {
		vt.SimulateKeyUp(ctrl)
		return
	}
	m.recognizer.HandleRaw(ctrl, false, 0x70+uint8(ctrl), true)
}

// SimulateRotate simulates a single rotary detent click (CW or CCW).
func (m *Manager) SimulateRotate(cw bool) {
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

// SimulatePress triggers a complete short or long press on ctrl for UI/testing convenience.
func (m *Manager) SimulatePress(ctrl ControlID, long bool) {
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

// RefreshTelemetry performs read-only queries to refresh device status, battery, versions, and settings.
func (m *Manager) RefreshTelemetry(ctx context.Context) error {
	m.mu.Lock()
	tr := m.transport
	connected := tr != nil && tr.IsConnected()
	m.mu.Unlock()
	if !connected {
		return errors.New("au05: device not connected")
	}

	ops := []OpKey{
		OpDeviceOnline,
		OpBattery,
		OpCharging,
		OpFirmwareVersion,
		OpHardwareVersion,
		OpDeviceSN,
		OpDongleSN,
		OpStandbyTime,
		OpSleepTime,
		OpMicNoiseReduction,
		OpIndicatorLED,
		OpBrightness,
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
	m.emitState()
	return firstErr
}

// SetStandbySeconds updates standby timeout (0 = disabled) using read-before-write,
// waiting for Write ACK (0x12), and verifying with Read-Back (0x11).
func (m *Manager) SetStandbySeconds(ctx context.Context, seconds uint32) error {
	if err := func() error {
		m.queryMu.Lock()
		defer m.queryMu.Unlock()

		if _, err := m.queryOpLocked(ctx, OpStandbyTime); err != nil {
			return fmt.Errorf("standby read-before-write failed: %w", err)
		}
		if _, err := m.writeOpLocked(ctx, OpStandbyTime, AccessWrite, BuildSetStandbyTime(seconds)); err != nil {
			return fmt.Errorf("write standby time: %w", err)
		}
		if _, err := m.queryOpLocked(ctx, OpStandbyTime); err != nil {
			return fmt.Errorf("verify standby time: %w", err)
		}
		return nil
	}(); err != nil {
		return err
	}
	m.emitState()
	return nil
}

// SetSleepSeconds updates sleep timeout using read-before-write, Write ACK, and Read-Back verify.
func (m *Manager) SetSleepSeconds(ctx context.Context, seconds uint32) error {
	if err := func() error {
		m.queryMu.Lock()
		defer m.queryMu.Unlock()

		if _, err := m.queryOpLocked(ctx, OpSleepTime); err != nil {
			return fmt.Errorf("sleep read-before-write failed: %w", err)
		}
		if _, err := m.writeOpLocked(ctx, OpSleepTime, AccessWrite, BuildSetSleepTime(seconds)); err != nil {
			return fmt.Errorf("write sleep time: %w", err)
		}
		if _, err := m.queryOpLocked(ctx, OpSleepTime); err != nil {
			return fmt.Errorf("verify sleep time: %w", err)
		}
		return nil
	}(); err != nil {
		return err
	}
	m.emitState()
	return nil
}

// SetBrightness safely updates brightness (0..100) using read-before-write + Write ACK + read-after-write verification.
func (m *Manager) SetBrightness(ctx context.Context, level uint8) error {
	if level > 100 {
		level = 100
	}
	if err := func() error {
		m.queryMu.Lock()
		defer m.queryMu.Unlock()

		if _, err := m.queryOpLocked(ctx, OpBrightness); err != nil {
			return fmt.Errorf("brightness read-before-write failed: %w", err)
		}
		req := BuildWriteOpRaw(OpBrightness, AccessWrite, []byte{level})
		if _, err := m.writeOpLocked(ctx, OpBrightness, AccessWrite, req); err != nil {
			return fmt.Errorf("write brightness: %w", err)
		}
		if _, err := m.queryOpLocked(ctx, OpBrightness); err != nil {
			return fmt.Errorf("verify brightness: %w", err)
		}
		return nil
	}(); err != nil {
		return err
	}
	m.emitState()
	return nil
}

// SetLEDMode safely updates indicator LED mode using read-before-write + Write ACK + read-after-write verification.
func (m *Manager) SetLEDMode(ctx context.Context, mode LEDMode) error {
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

	if err := func() error {
		m.queryMu.Lock()
		defer m.queryMu.Unlock()

		reply, err := m.queryOpLocked(ctx, OpIndicatorLED)
		if err != nil {
			return fmt.Errorf("led read-before-write failed: %w", err)
		}
		payload := make([]byte, 4)
		copy(payload, reply.Payload[:4])
		payload[0] = code

		req := BuildWriteOpRaw(OpIndicatorLED, AccessWrite, payload)
		if _, err := m.writeOpLocked(ctx, OpIndicatorLED, AccessWrite, req); err != nil {
			return fmt.Errorf("write led mode: %w", err)
		}
		if _, err := m.queryOpLocked(ctx, OpIndicatorLED); err != nil {
			return fmt.Errorf("verify led mode: %w", err)
		}
		return nil
	}(); err != nil {
		return err
	}
	m.emitState()
	return nil
}

// SetNoiseReduction safely updates microphone noise reduction level (0=off, 1=low, 2=high)
// using read-before-write + Write ACK + read-after-write verification.
func (m *Manager) SetNoiseReduction(ctx context.Context, level uint8) error {
	if level > 2 {
		level = 2
	}
	if err := func() error {
		m.queryMu.Lock()
		defer m.queryMu.Unlock()

		reply, err := m.queryOpLocked(ctx, OpMicNoiseReduction)
		if err != nil {
			return fmt.Errorf("noise reduction read-before-write failed: %w", err)
		}
		payload := make([]byte, 4)
		copy(payload, reply.Payload[:4])
		payload[0] = level

		req := BuildWriteOpRaw(OpMicNoiseReduction, AccessWrite, payload)
		if _, err := m.writeOpLocked(ctx, OpMicNoiseReduction, AccessWrite, req); err != nil {
			return fmt.Errorf("write noise reduction: %w", err)
		}
		if _, err := m.queryOpLocked(ctx, OpMicNoiseReduction); err != nil {
			return fmt.Errorf("verify noise reduction: %w", err)
		}
		return nil
	}(); err != nil {
		return err
	}
	m.emitState()
	return nil
}

// spawnSessionWorker launches fn tracked inside workersWG under the active sessionCtx.
// Holding m.mu guarantees workersWG.Add(1) never races with teardownTransportLocked's workersWG.Wait().
func (m *Manager) spawnSessionWorker(fn func(ctx context.Context)) bool {
	m.mu.Lock()
	ctx := m.sessionCtx
	if ctx == nil || ctx.Err() != nil || m.closed {
		m.mu.Unlock()
		return false
	}
	m.workersWG.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.workersWG.Done()
		fn(ctx)
	}()
	return true
}

func (m *Manager) activateModeLocked(mode TransportMode) error {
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

	access := CheckHIDAccess()
	sessionCtx, sessionCancel := context.WithCancel(context.Background())

	m.mu.Lock()
	m.mode = mode
	m.transport = tr
	m.virtual = vt
	m.sessionCtx = sessionCtx
	m.sessionCancel = sessionCancel
	m.state.Mode = mode
	m.state.ActiveTransport = tr.Name()
	m.state.Connected = false
	m.state.DeviceOnline = false
	m.state.SoftwareOnline = false
	m.state.BatteryPercent = -1
	m.state.BatteryVoltageMV = 0
	m.state.Charging = false
	m.state.Interface2Seized = false
	m.state.InputMonitoringGranted = access.Granted
	m.state.InputMonitoringStatus = access.Status
	m.state.LastError = ""
	m.state.UpdatedAt = time.Now()
	m.mu.Unlock()

	reportCB := func(raw []byte) {
		m.handleRawReportFor(tr, raw)
	}
	connCB := func(connected bool, err error) {
		m.handleConnChangeFor(tr, connected, err)
	}
	if err := tr.Start(reportCB, connCB); err != nil {
		m.mu.Lock()
		m.state.LastError = err.Error()
		m.state.UpdatedAt = time.Now()
		m.mu.Unlock()
		m.teardownTransportLocked(false)
		m.emitState()
		return err
	}

	m.spawnSessionWorker(m.backgroundLoop)
	m.emitState()
	return nil
}

func (m *Manager) teardownTransportLocked(sendOffline bool) {
	// Cancel active session FIRST under m.mu so no new workersWG.Add(1) can occur.
	m.mu.Lock()
	cancel := m.sessionCancel
	m.sessionCtx = nil
	m.sessionCancel = nil
	// Unblock any pending queries immediately so workers exit promptly.
	for k, ch := range m.pending {
		close(ch)
		delete(m.pending, k)
	}
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	// Wait for heartbeat, telemetry, onDeviceConnected, and auto-wake workers to stop cleanly.
	m.workersWG.Wait()

	m.mu.Lock()
	tr := m.transport
	wasOnline := m.state.SoftwareOnline
	m.mu.Unlock()

	// Synchronously send Software Offline (01 01 10 00 00) AFTER all session workers stopped
	// and BEFORE closing the HID handle (per VibeKey Lite handoff protocol).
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

	m.mu.Lock()
	m.transport = nil
	m.virtual = nil
	m.state.Connected = false
	m.state.DeviceOnline = false
	m.state.SoftwareOnline = false
	m.state.BatteryPercent = -1
	m.state.BatteryVoltageMV = 0
	m.state.Charging = false
	m.state.Interface2Seized = false
	m.state.PressedControls = []ControlID{}
	m.state.UpdatedAt = time.Now()
	for k, ch := range m.pending {
		close(ch)
		delete(m.pending, k)
	}
	m.mu.Unlock()
}

func (m *Manager) handleConnChangeFor(tr DeviceTransport, connected bool, err error) {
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
	}
	if err != nil {
		m.state.LastError = err.Error()
	} else if connected {
		m.state.LastError = ""
	}
	if !connected {
		m.state.DeviceOnline = false
		m.state.SoftwareOnline = false
		m.state.BatteryPercent = -1
		m.state.BatteryVoltageMV = 0
		m.state.Charging = false
		m.state.PressedControls = []ControlID{}
	}
	m.state.UpdatedAt = time.Now()
	shouldConnect := connected && !m.paused && !m.sleeping
	m.mu.Unlock()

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

func (m *Manager) armSoftwareOnline(ctx context.Context, retries int) error {
	if retries < 1 {
		retries = 1
	}
	var lastErr error
	for attempt := 0; attempt < retries; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt > 0 {
			delay := time.Duration(attempt*150) * time.Millisecond
			t := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			case <-t.C:
			}
		}
		if err := m.sendPlaintext(BuildSoftwareOnline()); err != nil {
			lastErr = err
			continue
		}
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

func (m *Manager) onDeviceConnected(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	// Send Software Online (01 01 10 00 03) with retry BEFORE allowing heartbeats to run.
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

	m.emitState()

	telCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_ = m.RefreshTelemetry(telCtx)
}

func (m *Manager) backgroundLoop(ctx context.Context) {
	hbTicker := time.NewTicker(m.opts.HeartbeatInterval)
	defer hbTicker.Stop()

	telTicker := time.NewTicker(m.opts.TelemetryInterval)
	defer telTicker.Stop()

	var lastStandbyPoll time.Time

	for {
		select {
		case <-ctx.Done():
			return
		case <-hbTicker.C:
			m.mu.Lock()
			connected := m.transport != nil && m.transport.IsConnected() && !m.paused && !m.sleeping
			swOnline := m.state.SoftwareOnline
			// Always periodically re-arm Software Online even if DeviceOnline was false,
			// closing the wake gap when AU05 wakes silently on Interface 2.
			needRearm := !swOnline || time.Since(m.lastSoftwareOnlineAt) >= m.opts.SoftwareOnlineRearmInterval
			m.mu.Unlock()

			if !connected {
				continue
			}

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

			if sendErr != nil {
				if ctx.Err() != nil {
					return
				}
				m.mu.Lock()
				m.consecutiveSendErrs++
				errs := m.consecutiveSendErrs
				m.state.LastError = sendErr.Error()
				m.state.UpdatedAt = time.Now()
				m.mu.Unlock()
				if errs >= 3 {
					// Recover wedged USB HID handle asynchronously (outside workersWG to avoid self-wait).
					go func() {
						_ = m.Reconnect()
					}()
					return
				}
			} else {
				m.mu.Lock()
				m.consecutiveSendErrs = 0
				m.mu.Unlock()
			}
		case <-telTicker.C:
			m.mu.Lock()
			ok := m.transport != nil && m.transport.IsConnected() && !m.paused && !m.sleeping
			devOnline := m.state.DeviceOnline
			m.mu.Unlock()
			if !ok {
				continue
			}
			if !devOnline {
				// AU05 body is asleep: slow polling 15s -> 60s and skip Battery/Charging queries.
				if !lastStandbyPoll.IsZero() && time.Since(lastStandbyPoll) < m.opts.StandbyTelemetryInterval {
					continue
				}
				lastStandbyPoll = time.Now()
				telCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				_, _ = m.queryOp(telCtx, OpDeviceOnline)
				cancel()
				m.emitState()
				continue
			}
			lastStandbyPoll = time.Time{}
			telCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			_, _ = m.queryOp(telCtx, OpDeviceOnline)
			_, _ = m.queryOp(telCtx, OpBattery)
			_, _ = m.queryOp(telCtx, OpCharging)
			cancel()
			m.emitState()
		}
	}
}

func (m *Manager) handleRawReportFor(tr DeviceTransport, raw []byte) {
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

	// Zero-allocation hot path for async 0x0B / 0x10 key & knob notices.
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
			// Physical key press woke a sleeping AU05 body — re-arm Software Online and refresh battery/status.
			m.spawnSessionWorker(func(ctx context.Context) {
				wakeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				defer cancel()
				_ = m.armSoftwareOnline(wakeCtx, 2)
				_, _ = m.queryOp(wakeCtx, OpBattery)
				_, _ = m.queryOp(wakeCtx, OpCharging)
				m.emitState()
			})
		}
		m.recognizer.HandleRaw(ev.Control, ev.Pressed, ev.LogicalAction, simulated)
		return
	}

	frame := ParseFrame(pt)
	if frame.Cmd == CmdNotice {
		if frame.NoticeSub == NoticeHeartbeat {
			m.mu.Lock()
			m.lastHeartbeatReply = time.Now()
			m.mu.Unlock()
		}
		return
	}

	if frame.IsReply {
		becameOnline, becameOffline := m.applyReplyState(frame)
		if becameOffline {
			// Clear any wedged press state when the AU05 body drops to standby/sleep.
			m.recognizer.Reset()
		} else if becameOnline {
			// Re-arm Software Online (01 01 10 00 03) whenever the AU05 body wakes up.
			m.spawnSessionWorker(func(ctx context.Context) {
				wakeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				defer cancel()
				_ = m.armSoftwareOnline(wakeCtx, 2)
				m.emitState()
			})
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
}

func (m *Manager) applyReplyState(f ParsedFrame) (becameOnline bool, becameOffline bool) {
	// Only apply Read-Back replies (AccessRead+0x10 = 0x11) so Write-ACK status bytes (0x12)
	// never corrupt cached device telemetry/settings.
	if f.Cmd != CmdDevice || f.Access != AccessRead+0x10 {
		return false, false
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	pt := f.Raw
	switch (OpKey{f.Group, f.Op}) {
	case OpDeviceOnline:
		if on, ok := ParseDeviceOnline(pt); ok {
			wasOnline := m.state.DeviceOnline
			m.state.DeviceOnline = on
			if !on {
				// Avoid showing stale/0% battery while the physical AU05 body is asleep.
				m.state.BatteryPercent = -1
				m.state.BatteryVoltageMV = 0
				m.state.Charging = false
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
			// Guard against dongle replying 0 when AU05 body is asleep/offline.
			if m.state.DeviceOnline || r.Percent > 0 {
				m.state.BatteryPercent = r.Percent
				m.state.BatteryVoltageMV = r.VoltageMV
				if r.HasCharge {
					m.state.Charging = r.Charging
				}
			} else {
				m.state.BatteryPercent = -1
				m.state.BatteryVoltageMV = 0
			}
		}
	case OpCharging:
		if ch, ok := ParseChargingReply(pt); ok {
			m.state.Charging = ch
		}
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
		m.state.NoiseReductionRaw = raw
		m.state.NoiseReductionLevel = int(raw[0])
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
	m.state.UpdatedAt = time.Now()
	return becameOnline, becameOffline
}

func (m *Manager) onRecognizedInput(ev InputEvent) {
	if ev.Gesture == GestureDown || ev.Gesture == GestureUp {
		m.mu.Lock()
		m.state.PressedControls = m.recognizer.PressedControls()
		m.state.UpdatedAt = time.Now()
		m.mu.Unlock()
		m.emitState()
	}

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

func (m *Manager) sendPlaintext(pt [PlaintextSize]byte) error {
	m.mu.Lock()
	tr := m.transport
	m.mu.Unlock()
	if tr == nil || !tr.IsConnected() {
		return errors.New("au05: transport not connected")
	}
	var report [ReportSize]byte
	EncodeReportInto(&report, &pt)
	m.sendMu.Lock()
	err := tr.SendReport(report)
	m.sendMu.Unlock()
	return err
}

func (m *Manager) queryOp(ctx context.Context, op OpKey) (ParsedFrame, error) {
	m.queryMu.Lock()
	defer m.queryMu.Unlock()
	return m.queryOpLocked(ctx, op)
}

func (m *Manager) queryOpLocked(ctx context.Context, op OpKey) (ParsedFrame, error) {
	return m.exchangeLocked(ctx, op, AccessRead+0x10, BuildReadOp(op))
}

func (m *Manager) writeOpLocked(ctx context.Context, op OpKey, access uint8, req [PlaintextSize]byte) (ParsedFrame, error) {
	return m.exchangeLocked(ctx, op, access+0x10, req)
}

func (m *Manager) exchangeLocked(ctx context.Context, op OpKey, expectedAccess uint8, req [PlaintextSize]byte) (ParsedFrame, error) {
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

func (m *Manager) snapshotLocked() DeviceState {
	cp := m.state
	if m.sleeping {
		cp.ConnectionHint = "系统休眠中（已归还离线预设）"
	} else {
		cp.ConnectionHint = computeConnectionHint(cp)
	}
	cp.PressedControls = append([]ControlID(nil), m.state.PressedControls...)
	if len(m.state.NoiseReductionRaw) > 0 {
		cp.NoiseReductionRaw = append([]uint8(nil), m.state.NoiseReductionRaw...)
	}
	if len(m.state.LEDRaw) > 0 {
		cp.LEDRaw = append([]uint8(nil), m.state.LEDRaw...)
	}
	return cp
}

func computeConnectionHint(st DeviceState) string {
	if st.Mode == ModeVirtual || st.ActiveTransport == "virtual" {
		if st.Connected {
			return "虚拟模拟器已就绪"
		}
		return "虚拟模拟器已暂停"
	}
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

func (m *Manager) emitState() {
	m.mu.Lock()
	snap := m.snapshotLocked()
	subs := make([]func(DeviceState), 0, len(m.stateSubs))
	for _, fn := range m.stateSubs {
		subs = append(subs, fn)
	}
	m.mu.Unlock()

	for _, fn := range subs {
		fn(snap)
	}
}
