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
	Charging               bool          `json:"charging"`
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
	InitialMode        TransportMode
	LongPressThreshold time.Duration
	DebounceWindow     time.Duration // 0 uses DefaultDebounceWindow (20ms); < 0 disables debounce
	HeartbeatInterval  time.Duration
	TelemetryInterval  time.Duration
	RequestTimeout     time.Duration
	HardwareFactory    func() DeviceTransport
	VirtualFactory     func() *VirtualTransport
}

// Manager coordinates AU05 transport lifecycle, Software Online/Offline handoff,
// 1 Hz Studio heartbeat, telemetry polling, gesture recognition, and safe device settings.
type Manager struct {
	mu                 sync.Mutex
	opts               ManagerOptions
	mode               TransportMode
	transport          DeviceTransport
	virtual            *VirtualTransport
	started            bool
	closed             bool
	paused             bool
	sleeping           bool
	state              DeviceState
	recognizer         *GestureRecognizer
	stopWorkers        chan struct{}
	workersWG          sync.WaitGroup
	pending            map[OpKey]chan ParsedFrame
	inputSubs          map[int]func(InputEvent)
	stateSubs          map[int]func(DeviceState)
	nextSubID          int
	lastHeartbeatReply time.Time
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
	if opts.TelemetryInterval <= 0 {
		opts.TelemetryInterval = 15 * time.Second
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
		pending:       make(map[OpKey]chan ParsedFrame),
		inputSubs:     make(map[int]func(InputEvent)),
		stateSubs:     make(map[int]func(DeviceState)),
	}
	m.recognizer = NewGestureRecognizer(opts.LongPressThreshold, m.onRecognizedInput)
	if opts.DebounceWindow < 0 {
		m.recognizer.SetDebounceWindow(0)
	} else if opts.DebounceWindow > 0 {
		m.recognizer.SetDebounceWindow(opts.DebounceWindow)
	}
	return m
}

// Start opens the configured transport and starts background heartbeat/telemetry workers.
func (m *Manager) Start() error {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return nil
	}
	m.started = true
	m.closed = false
	m.paused = false
	mode := m.mode
	m.mu.Unlock()

	return m.activateMode(mode)
}

// SetMode switches between auto, hardware, and virtual modes cleanly.
func (m *Manager) SetMode(mode TransportMode) error {
	switch mode {
	case ModeAuto, ModeHardware, ModeVirtual:
	default:
		return fmt.Errorf("au05: invalid transport mode %q", mode)
	}

	m.mu.Lock()
	started := m.started
	m.mode = mode
	m.state.Mode = mode
	m.state.UpdatedAt = time.Now()
	m.mu.Unlock()

	if !started {
		m.emitState()
		return nil
	}
	return m.activateMode(mode)
}

// Reconnect restarts the active transport and re-runs Software Online handoff + telemetry.
func (m *Manager) Reconnect() error {
	m.mu.Lock()
	mode := m.mode
	m.paused = false
	m.mu.Unlock()
	return m.activateMode(mode)
}

// SafeDisconnect stops heartbeats, sends Software Offline (01 01 10 00 00) synchronously
// so AU05 returns to its offline preset, and closes the active transport until Reconnect().
func (m *Manager) SafeDisconnect() error {
	m.mu.Lock()
	m.paused = true
	m.mu.Unlock()
	m.recognizer.Reset()
	m.teardownTransport(true)
	m.emitState()
	return nil
}

// HandleSystemSleep handles macOS sleep notifications: immediately clears held key state,
// stops the 1 Hz heartbeat, synchronously sends Software Offline (01 01 10 00 00) so AU05
// cleanly reverts to its offline preset during Mac sleep, and closes the HID handle.
func (m *Manager) HandleSystemSleep() {
	m.mu.Lock()
	if m.closed || m.sleeping {
		m.mu.Unlock()
		return
	}
	m.sleeping = true
	m.mu.Unlock()

	m.recognizer.Reset()
	m.teardownTransport(true)
	m.emitState()
}

// HandleSystemWake handles macOS wake notifications: cleanly resumes transport reconnect,
// Software Online handoff (01 01 10 00 03), telemetry refresh, and heartbeat loop.
func (m *Manager) HandleSystemWake() error {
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
	return m.activateMode(mode)
}

// Stop gracefully hands control back to AU05 firmware (Software Offline) and stops all workers.
func (m *Manager) Stop() error {
	return m.Close()
}

// Close gracefully hands control back to AU05 firmware and releases transport resources.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.started = false
	m.mu.Unlock()

	m.recognizer.Reset()
	m.teardownTransport(true)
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
		hold = m.opts.LongPressThreshold + 40*time.Millisecond
	}
	go func() {
		time.Sleep(hold)
		m.SimulateUp(ctrl)
	}()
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

// SetStandbySeconds writes standby timeout (0 = disabled) and reads back to verify.
func (m *Manager) SetStandbySeconds(ctx context.Context, seconds uint32) error {
	if err := m.sendPlaintext(BuildSetStandbyTime(seconds)); err != nil {
		return err
	}
	if _, err := m.queryOp(ctx, OpStandbyTime); err != nil {
		return fmt.Errorf("verify standby time: %w", err)
	}
	m.emitState()
	return nil
}

// SetSleepSeconds writes sleep timeout and reads back to verify.
func (m *Manager) SetSleepSeconds(ctx context.Context, seconds uint32) error {
	if err := m.sendPlaintext(BuildSetSleepTime(seconds)); err != nil {
		return err
	}
	if _, err := m.queryOp(ctx, OpSleepTime); err != nil {
		return fmt.Errorf("verify sleep time: %w", err)
	}
	m.emitState()
	return nil
}

// SetBrightness safely updates brightness (0..100) using read-before-write + read-after-write verification.
func (m *Manager) SetBrightness(ctx context.Context, level uint8) error {
	if level > 100 {
		level = 100
	}
	// Read baseline first so we never write blindly to an unresponsive device.
	if _, err := m.queryOp(ctx, OpBrightness); err != nil {
		return fmt.Errorf("brightness read-before-write failed: %w", err)
	}
	req := BuildWriteOpRaw(OpBrightness, AccessWrite, []byte{level})
	if err := m.sendPlaintext(req); err != nil {
		return err
	}
	if _, err := m.queryOp(ctx, OpBrightness); err != nil {
		return fmt.Errorf("verify brightness: %w", err)
	}
	m.emitState()
	return nil
}

// SetLEDMode safely updates indicator LED mode using read-before-write verification.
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

	reply, err := m.queryOp(ctx, OpIndicatorLED)
	if err != nil {
		return fmt.Errorf("led read-before-write failed: %w", err)
	}
	payload := make([]byte, 4)
	copy(payload, reply.Payload[:4])
	payload[0] = code

	req := BuildWriteOpRaw(OpIndicatorLED, AccessWrite, payload)
	if err := m.sendPlaintext(req); err != nil {
		return err
	}
	if _, err := m.queryOp(ctx, OpIndicatorLED); err != nil {
		return fmt.Errorf("verify led mode: %w", err)
	}
	m.emitState()
	return nil
}

// SetNoiseReduction safely updates microphone noise reduction level (0=off, 1=low, 2=high)
// using read-before-write + read-after-write verification.
func (m *Manager) SetNoiseReduction(ctx context.Context, level uint8) error {
	if level > 2 {
		level = 2
	}
	reply, err := m.queryOp(ctx, OpMicNoiseReduction)
	if err != nil {
		return fmt.Errorf("noise reduction read-before-write failed: %w", err)
	}
	payload := make([]byte, 4)
	copy(payload, reply.Payload[:4])
	payload[0] = level

	req := BuildWriteOpRaw(OpMicNoiseReduction, AccessWrite, payload)
	if err := m.sendPlaintext(req); err != nil {
		return err
	}
	if _, err := m.queryOp(ctx, OpMicNoiseReduction); err != nil {
		return fmt.Errorf("verify noise reduction: %w", err)
	}
	m.emitState()
	return nil
}

func (m *Manager) activateMode(mode TransportMode) error {
	m.teardownTransport(true)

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
	stopCh := make(chan struct{})

	m.mu.Lock()
	m.mode = mode
	m.transport = tr
	m.virtual = vt
	m.stopWorkers = stopCh
	m.state.Mode = mode
	m.state.ActiveTransport = tr.Name()
	m.state.Connected = false
	m.state.DeviceOnline = false
	m.state.SoftwareOnline = false
	m.state.InputMonitoringGranted = access.Granted
	m.state.InputMonitoringStatus = access.Status
	m.state.LastError = ""
	m.state.UpdatedAt = time.Now()
	m.mu.Unlock()

	if err := tr.Start(m.handleRawReport, m.handleConnChange); err != nil {
		m.mu.Lock()
		m.state.LastError = err.Error()
		m.state.UpdatedAt = time.Now()
		m.mu.Unlock()
		m.emitState()
		return err
	}

	m.workersWG.Add(1)
	go m.backgroundLoop(stopCh)
	m.emitState()
	return nil
}

func (m *Manager) teardownTransport(sendOffline bool) {
	m.mu.Lock()
	stopCh := m.stopWorkers
	m.stopWorkers = nil
	tr := m.transport
	wasOnline := m.state.SoftwareOnline
	m.mu.Unlock()

	// Stop heartbeat loop FIRST per VibeKey Lite handoff protocol.
	if stopCh != nil {
		close(stopCh)
		m.workersWG.Wait()
	}

	// Synchronously send Software Offline (01 01 10 00 00) before closing HID handle.
	if sendOffline && tr != nil && tr.IsConnected() && wasOnline {
		off := BuildSoftwareOffline()
		enc := EncodeReport(off[:])
		_ = tr.SendReport(enc)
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
	m.state.Charging = false
	m.state.PressedControls = []ControlID{}
	m.state.UpdatedAt = time.Now()
	// Unblock any pending queries.
	for k, ch := range m.pending {
		close(ch)
		delete(m.pending, k)
	}
	m.mu.Unlock()
}

func (m *Manager) handleConnChange(connected bool, err error) {
	m.mu.Lock()
	m.state.Connected = connected
	if err != nil {
		m.state.LastError = err.Error()
	} else if connected {
		m.state.LastError = ""
	}
	if !connected {
		m.state.DeviceOnline = false
		m.state.SoftwareOnline = false
		m.state.BatteryPercent = -1
		m.state.Charging = false
		m.state.PressedControls = []ControlID{}
	}
	m.state.UpdatedAt = time.Now()
	paused := m.paused
	m.mu.Unlock()

	if !connected {
		m.recognizer.Reset()
		m.emitState()
		return
	}

	if !paused {
		go m.onDeviceConnected()
	}
	m.emitState()
}

func (m *Manager) onDeviceConnected() {
	// Send Software Online (01 01 10 00 03) BEFORE allowing heartbeats to run.
	if err := m.sendPlaintext(BuildSoftwareOnline()); err != nil {
		m.mu.Lock()
		m.state.LastError = fmt.Sprintf("software online failed: %v", err)
		m.state.UpdatedAt = time.Now()
		m.mu.Unlock()
		m.emitState()
		return
	}

	m.mu.Lock()
	m.state.SoftwareOnline = true
	m.state.UpdatedAt = time.Now()
	m.mu.Unlock()
	m.emitState()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = m.RefreshTelemetry(ctx)
}

func (m *Manager) backgroundLoop(stopCh <-chan struct{}) {
	defer m.workersWG.Done()

	hbTicker := time.NewTicker(m.opts.HeartbeatInterval)
	defer hbTicker.Stop()

	telTicker := time.NewTicker(m.opts.TelemetryInterval)
	defer telTicker.Stop()

	for {
		select {
		case <-stopCh:
			return
		case <-hbTicker.C:
			m.mu.Lock()
			ok := m.transport != nil && m.transport.IsConnected() && m.state.SoftwareOnline && !m.paused
			m.mu.Unlock()
			if ok {
				_ = m.sendPlaintext(BuildHeartbeat())
			}
		case <-telTicker.C:
			m.mu.Lock()
			ok := m.transport != nil && m.transport.IsConnected() && !m.paused
			m.mu.Unlock()
			if ok {
				ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
				_, _ = m.queryOp(ctx, OpDeviceOnline)
				_, _ = m.queryOp(ctx, OpBattery)
				_, _ = m.queryOp(ctx, OpCharging)
				cancel()
				m.emitState()
			}
		}
	}
}

func (m *Manager) handleRawReport(raw []byte) {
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
			// Physical key press woke a sleeping AU05 body — refresh battery/status immediately.
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
				defer cancel()
				_, _ = m.queryOp(ctx, OpBattery)
				_, _ = m.queryOp(ctx, OpCharging)
				m.emitState()
			}()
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
		m.applyReplyState(frame)
		key := OpKey{Group: frame.Group, Op: frame.Op}
		m.mu.Lock()
		if ch, ok := m.pending[key]; ok {
			select {
			case ch <- frame:
			default:
			}
			delete(m.pending, key)
		}
		m.mu.Unlock()
	}
}

func (m *Manager) applyReplyState(f ParsedFrame) {
	m.mu.Lock()
	defer m.mu.Unlock()

	pt := f.Raw
	switch (OpKey{f.Group, f.Op}) {
	case OpDeviceOnline:
		if on, ok := ParseDeviceOnline(pt); ok {
			m.state.DeviceOnline = on
			if !on {
				// Avoid showing stale/0% battery while the physical AU05 body is asleep.
				m.state.BatteryPercent = -1
				m.state.Charging = false
			}
		}
	case OpBattery:
		if pct, ok := ParseBatteryReply(pt); ok {
			// Guard against dongle replying 0 when AU05 body is asleep/offline.
			if m.state.DeviceOnline || pct > 0 {
				m.state.BatteryPercent = pct
			} else {
				m.state.BatteryPercent = -1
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
		m.state.Brightness = int(pt[4])
	}
	m.state.UpdatedAt = time.Now()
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
	return tr.SendReport(report)
}

func (m *Manager) queryOp(ctx context.Context, op OpKey) (ParsedFrame, error) {
	ch := make(chan ParsedFrame, 1)
	m.mu.Lock()
	m.pending[op] = ch
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		if cur, ok := m.pending[op]; ok && cur == ch {
			delete(m.pending, op)
		}
		m.mu.Unlock()
	}()

	if err := m.sendPlaintext(BuildReadOp(op)); err != nil {
		return ParsedFrame{}, err
	}

	timeout := m.opts.RequestTimeout
	timer := time.NewTimer(timeout)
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
		return ParsedFrame{}, fmt.Errorf("au05: timeout waiting for reply (%02x/%02x)", op.Group, op.Op)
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
