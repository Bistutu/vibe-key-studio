package au05

import (
	"bytes"
	"context"
	"encoding/hex"
	"sync"
	"testing"
	"time"
)

func TestTEABlockRoundTripAndKnownConstants(t *testing.T) {
	// Verify standard TEA 32-round block encrypt/decrypt invertibility across arbitrary inputs.
	cases := [][2]uint32{
		{0x00000000, 0x00000000},
		{0x01011000, 0x00000003},
		{0xDEADBEEF, 0xCAFEBABE},
		{0xFFFFFFFF, 0x12345678},
	}
	for _, tc := range cases {
		c0, c1 := TEAEncryptBlock(tc[0], tc[1], teaKeyWords)
		if c0 == tc[0] && c1 == tc[1] {
			t.Fatalf("ciphertext unexpectedly equal to plaintext for %x %x", tc[0], tc[1])
		}
		p0, p1 := TEADecryptBlock(c0, c1, teaKeyWords)
		if p0 != tc[0] || p1 != tc[1] {
			t.Fatalf("TEA roundtrip mismatch: got (%x,%x) want (%x,%x)", p0, p1, tc[0], tc[1])
		}
	}

	// Verify exact key bytes match MrCroxx/olanzi & elliclee/ulanzi-au05-keys.
	wantKey, _ := hex.DecodeString("cabaa5ca6d8a2abcba9e5acaca8bb89b")
	if !bytes.Equal(TEAKeyBytes[:], wantKey) {
		t.Fatalf("TEA key mismatch: got %x want %x", TEAKeyBytes, wantKey)
	}
}

func TestReport55FramingAndTruncation(t *testing.T) {
	pt := BuildSoftwareOnline()
	// Also populate bytes up to 55 (7 full blocks) and byte 60 (8th block, truncated on wire).
	pt[55] = 0xAB
	pt[60] = 0xCD

	rep := EncodeReport(pt[:])
	if len(rep) != ReportSize {
		t.Fatalf("report length = %d, want %d", len(rep), ReportSize)
	}
	if rep[0] != VendorReportID {
		t.Fatalf("report[0] = 0x%02x, want 0x%02x", rep[0], VendorReportID)
	}

	// Decode full 64-byte report (with Report ID 0x55)
	dec, err := DecodeReport(rep[:])
	if err != nil {
		t.Fatalf("DecodeReport(64B) error: %v", err)
	}
	if !bytes.Equal(dec[:DecryptedValidSize], pt[:DecryptedValidSize]) {
		t.Fatalf("first 56 bytes mismatch:\ngot:  %x\nwant: %x", dec[:DecryptedValidSize], pt[:DecryptedValidSize])
	}
	// Trailing 8 bytes (block 7) must be zeroed due to 63-byte ciphertext truncation.
	for i := DecryptedValidSize; i < PlaintextSize; i++ {
		if dec[i] != 0 {
			t.Fatalf("expected zero padding at byte %d, got 0x%02x", i, dec[i])
		}
	}

	// Decode 63-byte raw ciphertext (Report ID stripped by HID layer)
	dec63, err := DecodeReport(rep[1:])
	if err != nil {
		t.Fatalf("DecodeReport(63B) error: %v", err)
	}
	if dec63 != dec {
		t.Fatalf("63B decode did not match 64B decode")
	}

	// Reject malformed reports
	if _, err := DecodeReport(nil); err == nil {
		t.Fatalf("expected error on nil report")
	}
	bad := rep
	bad[0] = 0x11
	if _, err := DecodeReport(bad[:]); err == nil {
		t.Fatalf("expected error on wrong report ID")
	}
}

func TestProtocolBuildersAndParsers(t *testing.T) {
	// Software Online: 01 01 10 00 03
	on := BuildSoftwareOnline()
	if !bytes.Equal(on[:5], []byte{0x01, 0x01, 0x10, 0x00, 0x03}) {
		t.Fatalf("SoftwareOnline = %x", on[:5])
	}
	// Software Offline: 01 01 10 00 00
	off := BuildSoftwareOffline()
	if !bytes.Equal(off[:5], []byte{0x01, 0x01, 0x10, 0x00, 0x00}) {
		t.Fatalf("SoftwareOffline = %x", off[:5])
	}
	// Studio Heartbeat: 06 01 23 00 01
	hb := BuildHeartbeat()
	if !bytes.Equal(hb[:5], []byte{0x06, 0x01, 0x23, 0x00, 0x01}) {
		t.Fatalf("Heartbeat = %x", hb[:5])
	}
	// Hooks Poll: 01 0b 89 01
	hp := BuildHooksPoll()
	if !bytes.Equal(hp[:4], []byte{0x01, 0x0b, 0x89, 0x01}) {
		t.Fatalf("HooksPoll = %x", hp[:4])
	}
	// Standby / Sleep write little-endian u32
	st := BuildSetStandbyTime(300)
	if !bytes.Equal(st[:8], []byte{0x01, 0x01, 0x2c, 0x02, 0x2c, 0x01, 0x00, 0x00}) {
		t.Fatalf("SetStandbyTime(300) = %x", st[:8])
	}
	sl := BuildSetSleepTime(3600)
	if !bytes.Equal(sl[:8], []byte{0x01, 0x01, 0x42, 0x02, 0x10, 0x0e, 0x00, 0x00}) {
		t.Fatalf("SetSleepTime(3600) = %x", sl[:8])
	}

	// Async key notice (0x0B / 0x10)
	kn := BuildKeyNotice(ControlKey2, true, 0x71)
	f := ParseFrame(kn)
	if f.Cmd != CmdNotice || f.NoticeSub != NoticeKeyEvent || f.KeyEvent == nil {
		t.Fatalf("failed to parse key notice: %+v", f)
	}
	if f.KeyEvent.Control != ControlKey2 || !f.KeyEvent.Pressed || f.KeyEvent.LogicalAction != 0x71 {
		t.Fatalf("unexpected key event: %+v", f.KeyEvent)
	}

	// Device online reply (81 03 0A 11 01)
	var onlineReply [PlaintextSize]byte
	onlineReply[0] = CmdDevice | 0x80
	onlineReply[1] = OpDeviceOnline.Group
	onlineReply[2] = OpDeviceOnline.Op
	onlineReply[3] = AccessRead + 0x10
	onlineReply[4] = 0x01
	if online, ok := ParseDeviceOnline(onlineReply); !ok || !online {
		t.Fatalf("ParseDeviceOnline = (%v, %v), want (true, true)", online, ok)
	}
}

func TestGestureRecognizerShortLongAndRotaryQuirk(t *testing.T) {
	var (
		mu     sync.Mutex
		events []InputEvent
	)
	rec := NewGestureRecognizer(60*time.Millisecond, func(ev InputEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})

	// 1. Short press on Key1 -> Down, Up, ShortPress
	rec.HandleRaw(ControlKey1, true, 0x70, false)
	time.Sleep(15 * time.Millisecond)
	rec.HandleRaw(ControlKey1, false, 0x70, false)

	mu.Lock()
	if len(events) != 3 || events[0].Gesture != GestureDown || events[1].Gesture != GestureUp || events[2].Gesture != GestureShortPress {
		t.Fatalf("short press events = %+v", events)
	}
	events = nil
	mu.Unlock()

	// 2. Long press on KnobPress -> Down, LongPress (fired while held!), Up (no extra ShortPress!)
	rec.HandleRaw(ControlKnobPress, true, 0x73, false)
	time.Sleep(95 * time.Millisecond)
	rec.HandleRaw(ControlKnobPress, false, 0x73, false)

	mu.Lock()
	if len(events) != 3 || events[0].Gesture != GestureDown || events[1].Gesture != GestureLongPress || events[2].Gesture != GestureUp {
		t.Fatalf("long press events = %+v", events)
	}
	events = nil
	mu.Unlock()

	// 3. Rotary quirk: KnobCW (4) and KnobCCW (5) ONLY emit down pulses, never up.
	rec.HandleRaw(ControlKnobCW, true, 0x74, false)
	rec.HandleRaw(ControlKnobCCW, true, 0x75, false)
	// Any spurious up event on 4/5 is ignored.
	rec.HandleRaw(ControlKnobCW, false, 0x74, false)

	mu.Lock()
	if len(events) != 2 || events[0].Gesture != GestureRotateCW || events[1].Gesture != GestureRotateCCW {
		t.Fatalf("rotary events = %+v", events)
	}
	mu.Unlock()
}

func TestManagerVirtualLifecycleTelemetrySettingsAndInputs(t *testing.T) {
	mgr := NewManager(ManagerOptions{
		InitialMode:        ModeVirtual,
		LongPressThreshold: 60 * time.Millisecond,
		HeartbeatInterval:  50 * time.Millisecond,
		TelemetryInterval:  5 * time.Second,
		RequestTimeout:     300 * time.Millisecond,
	})

	var (
		mu     sync.Mutex
		inputs []InputEvent
	)
	unsub := mgr.SubscribeInput(func(ev InputEvent) {
		mu.Lock()
		inputs = append(inputs, ev)
		mu.Unlock()
	})
	defer unsub()

	if err := mgr.Start(); err != nil {
		t.Fatalf("Start() error: %v", err)
	}

	// Wait for async Software Online + initial RefreshTelemetry to complete.
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		st := mgr.State()
		if st.Connected && st.SoftwareOnline && st.BatteryPercent == 87 && st.FirmwareVersion == "1.0.5-sim" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	st := mgr.State()
	if !st.Connected || !st.DeviceOnline || !st.SoftwareOnline {
		t.Fatalf("unexpected initial state: %+v", st)
	}
	if st.BatteryPercent != 87 || st.StandbySeconds != 300 || st.SleepSeconds != 3600 {
		t.Fatalf("unexpected telemetry: %+v", st)
	}
	if !mgr.Virtual().SoftwareOnline() {
		t.Fatalf("expected virtual transport SoftwareOnline == true")
	}

	// Verify read-after-write settings mutations.
	ctx := context.Background()
	if err := mgr.SetStandbySeconds(ctx, 600); err != nil {
		t.Fatalf("SetStandbySeconds error: %v", err)
	}
	if err := mgr.SetSleepSeconds(ctx, 1800); err != nil {
		t.Fatalf("SetSleepSeconds error: %v", err)
	}
	if err := mgr.SetBrightness(ctx, 45); err != nil {
		t.Fatalf("SetBrightness error: %v", err)
	}
	if err := mgr.SetLEDMode(ctx, LEDModeAlwaysOn); err != nil {
		t.Fatalf("SetLEDMode error: %v", err)
	}
	if err := mgr.SetNoiseReduction(ctx, 2); err != nil {
		t.Fatalf("SetNoiseReduction error: %v", err)
	}

	st = mgr.State()
	if st.StandbySeconds != 600 || st.SleepSeconds != 1800 || st.Brightness != 45 || st.LEDMode != LEDModeAlwaysOn || st.NoiseReductionLevel != 2 {
		t.Fatalf("settings did not stick: %+v", st)
	}

	// Verify simulated physical key & rotary events traverse full TEA + Report 0x55 pipeline.
	mgr.SimulateDown(ControlKey3)
	time.Sleep(15 * time.Millisecond)
	mgr.SimulateUp(ControlKey3)
	mgr.SimulateRotate(true)

	mu.Lock()
	gotInputs := append([]InputEvent(nil), inputs...)
	mu.Unlock()
	if len(gotInputs) != 4 {
		t.Fatalf("expected 4 input events (down, up, short_press, rotate_cw), got %d: %+v", len(gotInputs), gotInputs)
	}
	if gotInputs[2].Control != ControlKey3 || gotInputs[2].Gesture != GestureShortPress || gotInputs[3].Gesture != GestureRotateCW {
		t.Fatalf("unexpected input events: %+v", gotInputs)
	}

	// Capture VirtualTransport reference before Close() to verify synchronous Software Offline handoff.
	vt := mgr.Virtual()
	if err := mgr.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	if vt.SoftwareOnline() {
		t.Fatalf("expected synchronous Software Offline (01 01 10 00 00) on Close()")
	}
}

func TestManagerSafeDisconnectAndReconnect(t *testing.T) {
	mgr := NewManager(ManagerOptions{
		InitialMode:       ModeVirtual,
		HeartbeatInterval: 50 * time.Millisecond,
		RequestTimeout:    300 * time.Millisecond,
	})
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start error: %v", err)
	}
	defer mgr.Close()

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.State().SoftwareOnline {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	vt1 := mgr.Virtual()
	if vt1 == nil || !vt1.SoftwareOnline() {
		t.Fatalf("expected virtual transport online before SafeDisconnect")
	}

	if err := mgr.SafeDisconnect(); err != nil {
		t.Fatalf("SafeDisconnect error: %v", err)
	}
	if vt1.SoftwareOnline() {
		t.Fatalf("expected SoftwareOffline sent synchronously on SafeDisconnect")
	}
	if mgr.State().Connected {
		t.Fatalf("expected Connected=false after SafeDisconnect")
	}

	if err := mgr.Reconnect(); err != nil {
		t.Fatalf("Reconnect error: %v", err)
	}
	deadline = time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.State().Connected && mgr.State().SoftwareOnline {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !mgr.State().Connected || !mgr.State().SoftwareOnline {
		t.Fatalf("expected reconnected + SoftwareOnline after Reconnect(), got %+v", mgr.State())
	}
}

func TestManagerBatteryUnknownWhenDisconnectedOrAsleepAndAutoWake(t *testing.T) {
	// 1. Disconnected state must report BatteryPercent == -1 and clear ConnectionHint.
	mgr := NewManager(ManagerOptions{
		InitialMode:       ModeVirtual,
		HeartbeatInterval: 50 * time.Millisecond,
		RequestTimeout:    300 * time.Millisecond,
	})
	st0 := mgr.State()
	if st0.BatteryPercent != -1 {
		t.Fatalf("expected disconnected BatteryPercent=-1, got %d", st0.BatteryPercent)
	}

	if err := mgr.Start(); err != nil {
		t.Fatalf("Start error: %v", err)
	}
	defer mgr.Close()

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.State().SoftwareOnline && mgr.State().BatteryPercent == 87 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// 2. Simulate AU05 body going to sleep (dongle still connected, DeviceOnline=false, battery=0).
	vt := mgr.Virtual()
	vt.SetDeviceOnline(false)
	vt.SetBattery(0, false)
	if err := mgr.RefreshTelemetry(context.Background()); err != nil {
		t.Fatalf("RefreshTelemetry error: %v", err)
	}
	stSleep := mgr.State()
	if stSleep.DeviceOnline {
		t.Fatalf("expected DeviceOnline=false while asleep")
	}
	if stSleep.BatteryPercent != -1 {
		t.Fatalf("expected BatteryPercent=-1 while asleep (never misleading 0%%), got %d", stSleep.BatteryPercent)
	}

	// 3. Physical key press wakes sleeping AU05 body and triggers battery refresh.
	vt.SetDeviceOnline(true)
	vt.SetBattery(73, true)
	vt.SimulateKeyDown(ControlKey1)
	vt.SimulateKeyUp(ControlKey1)

	deadline = time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		st := mgr.State()
		if st.DeviceOnline && st.BatteryPercent == 73 && st.Charging {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	stAwake := mgr.State()
	if !stAwake.DeviceOnline || stAwake.BatteryPercent != 73 || !stAwake.Charging {
		t.Fatalf("expected auto-wake telemetry refresh (online=true, battery=73, charging=true), got %+v", stAwake)
	}

	// 4. SafeDisconnect resets BatteryPercent back to -1.
	_ = mgr.SafeDisconnect()
	if got := mgr.State().BatteryPercent; got != -1 {
		t.Fatalf("expected BatteryPercent=-1 after SafeDisconnect, got %d", got)
	}
}

func TestComputeConnectionHintStates(t *testing.T) {
	cases := []struct {
		name string
		st   DeviceState
		want string
	}{
		{
			name: "virtual connected",
			st:   DeviceState{Mode: ModeVirtual, ActiveTransport: "virtual", Connected: true},
			want: "虚拟模拟器已就绪",
		},
		{
			name: "hardware missing dongle",
			st:   DeviceState{Mode: ModeAuto, ActiveTransport: "iokit", Connected: false},
			want: "未检测到 AU05 接收器（可切换模拟器）",
		},
		{
			name: "hardware permission denied",
			st:   DeviceState{Mode: ModeAuto, ActiveTransport: "iokit", LastError: "IOHIDDeviceOpen permission denied (0xe00002e2)"},
			want: "需要输入监控权限",
		},
		{
			name: "hardware exclusive conflict",
			st:   DeviceState{Mode: ModeAuto, ActiveTransport: "iokit", LastError: "IOHIDDeviceOpen exclusive access conflict (0xe00002c5)"},
			want: "AU05 被其他应用占用（请退出 Ulanzi Studio）",
		},
		{
			name: "hardware asleep",
			st:   DeviceState{Mode: ModeAuto, ActiveTransport: "iokit", Connected: true, DeviceOnline: false},
			want: "AU05 已休眠，按任意键唤醒",
		},
		{
			name: "hardware online",
			st:   DeviceState{Mode: ModeAuto, ActiveTransport: "iokit", Connected: true, DeviceOnline: true},
			want: "已连接实机",
		},
	}
	for _, tc := range cases {
		if got := computeConnectionHint(tc.st); got != tc.want {
			t.Errorf("%s: computeConnectionHint() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseInputNoticeFlagBitmaskAndRotary(t *testing.T) {
	// Upper status/flag bits in pt[3] (e.g. 0x11) must still decode Pressed=true via (pt[3] & 0x01) != 0.
	pt := BuildKeyNotice(ControlKnobCW, true, 0x74)
	pt[3] = 0x11
	ev, ok := ParseInputNotice(&pt)
	if !ok || !ev.Pressed || ev.Control != ControlKnobCW {
		t.Fatalf("ParseInputNotice(pt[3]=0x11) = (%+v, %v), want Pressed=true ControlKnobCW", ev, ok)
	}
	f := ParseFrame(pt)
	if f.KeyEvent == nil || !f.KeyEvent.Pressed {
		t.Fatalf("ParseFrame(pt[3]=0x11) = %+v, want Pressed=true", f.KeyEvent)
	}

	pt[3] = 0x10
	ev, ok = ParseInputNotice(&pt)
	if !ok || ev.Pressed {
		t.Fatalf("ParseInputNotice(pt[3]=0x10) = (%+v, %v), want Pressed=false", ev, ok)
	}
}

func TestGestureRecognizerDoublePressAndZeroLatencyKey1(t *testing.T) {
	var (
		mu     sync.Mutex
		events []InputEvent
	)
	rec := NewGestureRecognizer(200*time.Millisecond, func(ev InputEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})
	rec.SetDebounceWindow(15 * time.Millisecond)
	rec.SetDoublePressWindow(150 * time.Millisecond)
	rec.SetDoublePressEnabled(ControlKnobPress, true)

	// 1. Key1 (double-press disabled) still emits ShortPress with 0ms delay on Up.
	rec.HandleRaw(ControlKey1, true, 0x70, false)
	time.Sleep(20 * time.Millisecond)
	rec.HandleRaw(ControlKey1, false, 0x70, false)

	mu.Lock()
	if len(events) != 3 || events[2].Gesture != GestureShortPress {
		t.Fatalf("Key1 (no double-press) should emit immediate ShortPress, got %+v", events)
	}
	events = nil
	mu.Unlock()

	// 2. KnobPress double-click within 150ms -> Down, Up, Down, Up, DoublePress (no stray ShortPress).
	rec.HandleRaw(ControlKnobPress, true, 0x73, false)
	time.Sleep(20 * time.Millisecond)
	rec.HandleRaw(ControlKnobPress, false, 0x73, false)
	time.Sleep(30 * time.Millisecond) // > 15ms debounce, < 150ms double-press window
	rec.HandleRaw(ControlKnobPress, true, 0x73, false)
	time.Sleep(20 * time.Millisecond)
	rec.HandleRaw(ControlKnobPress, false, 0x73, false)
	time.Sleep(180 * time.Millisecond) // confirm no delayed ShortPress fires after DoublePress

	mu.Lock()
	if len(events) != 5 ||
		events[0].Gesture != GestureDown ||
		events[1].Gesture != GestureUp ||
		events[2].Gesture != GestureDown ||
		events[3].Gesture != GestureUp ||
		events[4].Gesture != GestureDoublePress {
		t.Fatalf("KnobPress double-click events = %+v", events)
	}
	events = nil
	mu.Unlock()

	// 3. KnobPress single-click -> Down, Up, then delayed ShortPress after 150ms window.
	rec.HandleRaw(ControlKnobPress, true, 0x73, false)
	time.Sleep(20 * time.Millisecond)
	rec.HandleRaw(ControlKnobPress, false, 0x73, false)

	mu.Lock()
	if len(events) != 2 || events[0].Gesture != GestureDown || events[1].Gesture != GestureUp {
		t.Fatalf("KnobPress single-click before window should only emit Down+Up, got %+v", events)
	}
	mu.Unlock()

	time.Sleep(185 * time.Millisecond)
	mu.Lock()
	if len(events) != 3 || events[2].Gesture != GestureShortPress {
		t.Fatalf("KnobPress single-click after window should emit ShortPress, got %+v", events)
	}
	events = nil
	mu.Unlock()

	// 4. Reset() cancels a pending single-press timer cleanly.
	rec.HandleRaw(ControlKnobPress, true, 0x73, false)
	time.Sleep(20 * time.Millisecond)
	rec.HandleRaw(ControlKnobPress, false, 0x73, false)
	rec.Reset()
	time.Sleep(185 * time.Millisecond)

	mu.Lock()
	if len(events) != 2 {
		t.Fatalf("Reset() did not cancel pending single-press timer: events=%+v", events)
	}
	mu.Unlock()
}

func TestGestureRecognizerStaleHoldRecoveryAfterDroppedRFUp(t *testing.T) {
	now := time.Date(2026, 12, 26, 1, 0, 0, 0, time.UTC)
	var events []InputEvent
	rec := NewGestureRecognizer(450*time.Millisecond, func(ev InputEvent) {
		events = append(events, ev)
	})
	rec.SetDebounceWindow(20 * time.Millisecond)
	rec.SetStaleHoldTimeout(10 * time.Second)
	rec.nowFn = func() time.Time { return now }
	rec.afterFunc = func(d time.Duration, fn func()) *time.Timer {
		return time.NewTimer(time.Hour)
	}

	// Press down, RF Up packet is dropped.
	rec.HandleRaw(ControlKey2, true, 0x71, false)
	events = nil

	// 12 seconds later (>= staleHoldTimeout), next press recovers cleanly instead of wedging.
	now = now.Add(12 * time.Second)
	rec.HandleRaw(ControlKey2, true, 0x71, false)
	now = now.Add(50 * time.Millisecond)
	rec.HandleRaw(ControlKey2, false, 0x71, false)

	if len(events) != 3 || events[0].Gesture != GestureDown || events[1].Gesture != GestureUp || events[2].Gesture != GestureShortPress {
		t.Fatalf("expected stale-hold recovery to emit Down/Up/ShortPress, got %+v", events)
	}
}

type faultInjectTransport struct {
	*VirtualTransport
	mu            sync.Mutex
	onlineCount   int
	failSendsLeft int
}

func (f *faultInjectTransport) SendReport(report [ReportSize]byte) error {
	f.mu.Lock()
	if f.failSendsLeft > 0 {
		f.failSendsLeft--
		f.mu.Unlock()
		return context.DeadlineExceeded
	}
	var pt [PlaintextSize]byte
	if err := DecodeReportInto(&pt, report[:]); err == nil {
		if pt[0] == CmdDevice && pt[1] == 0x01 && pt[2] == 0x10 && pt[3] == 0x00 && pt[4] == 0x03 {
			f.onlineCount++
		}
	}
	f.mu.Unlock()
	return f.VirtualTransport.SendReport(report)
}

func (f *faultInjectTransport) softwareOnlineSends() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.onlineCount
}

func TestManagerRearmsSoftwareOnlineOnWakeAndRecoversSendFailures(t *testing.T) {
	var (
		mu          sync.Mutex
		created     []*faultInjectTransport
		initialFail = 1 // first SoftwareOnline attempt fails -> retry succeeds!
	)
	mgr := NewManager(ManagerOptions{
		InitialMode:                 ModeHardware,
		HeartbeatInterval:           25 * time.Millisecond,
		SoftwareOnlineRearmInterval: 10 * time.Second,
		TelemetryInterval:           5 * time.Second,
		RequestTimeout:              300 * time.Millisecond,
		HardwareFactory: func() DeviceTransport {
			mu.Lock()
			defer mu.Unlock()
			ft := &faultInjectTransport{
				VirtualTransport: NewVirtualTransport(),
				failSendsLeft:    initialFail,
			}
			initialFail = 0
			created = append(created, ft)
			return ft
		},
	})
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start error: %v", err)
	}
	defer mgr.Close()

	// 1. Retry recovers from initial transient SendReport failure.
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if mgr.State().SoftwareOnline && mgr.State().DeviceOnline {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !mgr.State().SoftwareOnline {
		t.Fatalf("expected SoftwareOnline=true after retry, state=%+v", mgr.State())
	}

	mu.Lock()
	ft1 := created[0]
	mu.Unlock()
	beforeWake := ft1.softwareOnlineSends()

	// 2. Device body goes to standby (DeviceOnline=false) -> resets held keys, then wakes (DeviceOnline=true) -> re-arms Software Online!
	ft1.SimulateKeyDown(ControlKey1)
	if len(mgr.State().PressedControls) != 1 {
		t.Fatalf("expected Key1 pressed before standby")
	}
	ft1.SetDeviceOnline(false)
	_ = mgr.RefreshTelemetry(context.Background())
	if len(mgr.State().PressedControls) != 0 {
		t.Fatalf("expected recognizer.Reset() when DeviceOnline drops to false, pressed=%v", mgr.State().PressedControls)
	}

	ft1.SetDeviceOnline(true)
	_ = mgr.RefreshTelemetry(context.Background())
	deadline = time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if ft1.softwareOnlineSends() > beforeWake {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if ft1.softwareOnlineSends() <= beforeWake {
		t.Fatalf("expected Software Online re-arm on standby->wake (before=%d, after=%d)", beforeWake, ft1.softwareOnlineSends())
	}

	// 3. Inject 3 consecutive SendReport failures on heartbeat -> triggers automatic transport reopen!
	ft1.mu.Lock()
	ft1.failSendsLeft = 5
	ft1.mu.Unlock()

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(created)
		mu.Unlock()
		if n >= 2 && mgr.State().Connected && mgr.State().SoftwareOnline {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	totalCreated := len(created)
	mu.Unlock()
	if totalCreated < 2 {
		t.Fatalf("expected automatic Reconnect() after 3 consecutive heartbeat SendReport errors (transports created=%d)", totalCreated)
	}
}

func TestManagerLiveGestureTimingSettersAcrossAllFourControls(t *testing.T) {
	mgr := NewManager(ManagerOptions{
		InitialMode:        ModeVirtual,
		LongPressThreshold: 800 * time.Millisecond,
		DoublePressWindow:  400 * time.Millisecond,
		DebounceWindow:     -1,
		HeartbeatInterval:  200 * time.Millisecond,
	})
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start error: %v", err)
	}
	defer mgr.Close()

	// Verify clamping bounds on both runtime setters.
	mgr.SetLongPressThreshold(50 * time.Millisecond)
	if got := mgr.LongPressThreshold(); got != MinLongPressThreshold {
		t.Fatalf("LongPressThreshold floor = %v, want %v", got, MinLongPressThreshold)
	}
	mgr.SetLongPressThreshold(5 * time.Second)
	if got := mgr.LongPressThreshold(); got != MaxLongPressThreshold {
		t.Fatalf("LongPressThreshold ceiling = %v, want %v", got, MaxLongPressThreshold)
	}
	mgr.SetDoublePressWindow(50 * time.Millisecond)
	if got := mgr.DoublePressWindow(); got != MinDoublePressWindow {
		t.Fatalf("DoublePressWindow floor = %v, want %v", got, MinDoublePressWindow)
	}
	mgr.SetDoublePressWindow(2 * time.Second)
	if got := mgr.DoublePressWindow(); got != MaxDoublePressWindow {
		t.Fatalf("DoublePressWindow ceiling = %v, want %v", got, MaxDoublePressWindow)
	}

	// Lower live thresholds to 150ms without restarting Manager and verify all 4 controls respond immediately.
	mgr.SetLongPressThreshold(150 * time.Millisecond)
	mgr.SetDoublePressWindow(150 * time.Millisecond)

	var (
		mu     sync.Mutex
		events []InputEvent
	)
	unsub := mgr.SubscribeInput(func(ev InputEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})
	defer unsub()

	controls := []ControlID{ControlKey1, ControlKey2, ControlKey3, ControlKnobPress}
	for _, ctrl := range controls {
		mgr.SetDoublePressEnabled(ctrl, true)

		// Live DoublePress within 150ms
		mu.Lock()
		events = nil
		mu.Unlock()
		mgr.SimulateDown(ctrl)
		mgr.SimulateUp(ctrl)
		time.Sleep(25 * time.Millisecond)
		mgr.SimulateDown(ctrl)
		mgr.SimulateUp(ctrl)

		mu.Lock()
		gotDouble := false
		for _, ev := range events {
			if ev.Control == ctrl && ev.Gesture == GestureDoublePress {
				gotDouble = true
			}
		}
		mu.Unlock()
		if !gotDouble {
			t.Fatalf("control %s did not emit DoublePress with live 150ms window", ctrl)
		}

		// Live LongPress at 150ms (originally constructed at 800ms!)
		mu.Lock()
		events = nil
		mu.Unlock()
		mgr.SimulateDown(ctrl)
		time.Sleep(180 * time.Millisecond)
		mgr.SimulateUp(ctrl)

		mu.Lock()
		gotLong := false
		for _, ev := range events {
			if ev.Control == ctrl && ev.Gesture == GestureLongPress {
				gotLong = true
			}
		}
		mu.Unlock()
		if !gotLong {
			t.Fatalf("control %s did not emit LongPress after live threshold lowered to 150ms", ctrl)
		}
	}
}

func TestParseRealHardwareBatteryAndFirmwareFrames(t *testing.T) {
	// 1. Live captured AU05 WorkBuddy frame: 4117 mV (0x1015 LE) + 100% (0x64), not charging.
	var pt [PlaintextSize]byte
	raw1, _ := hex.DecodeString("8101021115106400fc0100000000000000000000")
	copy(pt[:], raw1)
	r, ok := ParseBatteryReading(pt)
	if !ok || r.Percent != 100 || r.VoltageMV != 4117 || r.Charging {
		t.Fatalf("ParseBatteryReading(4117mV/100%%) = (%+v, %v), want Percent=100 VoltageMV=4117 Charging=false", r, ok)
	}

	// 2. Freshly charged 4120 mV (0x1018 LE -> low byte 0x18 = 24!) MUST decode as 100%, NEVER 24%!
	var pt2 [PlaintextSize]byte
	raw2, _ := hex.DecodeString("8101021118106401000000000000000000000000")
	copy(pt2[:], raw2)
	r2, ok := ParseBatteryReading(pt2)
	if !ok || r2.Percent != 100 || r2.VoltageMV != 4120 || !r2.Charging {
		t.Fatalf("ParseBatteryReading(4120mV/100%%/chg) = (%+v, %v), want Percent=100 VoltageMV=4120 Charging=true", r2, ok)
	}
	if pct, ok := ParseBatteryReply(pt2); !ok || pct != 100 {
		t.Fatalf("ParseBatteryReply(4120mV) = (%d, %v), want (100, true)", pct, ok)
	}

	// 3. Voltage-curve fallback when pt[6] > 100 (e.g. 0xFF) with 3725 mV (~50%).
	var pt3 [PlaintextSize]byte
	pt3[0] = CmdDevice | 0x80
	pt3[1] = OpBattery.Group
	pt3[2] = OpBattery.Op
	pt3[3] = AccessRead + 0x10
	pt3[4] = byte(3725 & 0xFF)
	pt3[5] = byte(3725 >> 8)
	pt3[6] = 0xFF
	r3, ok := ParseBatteryReading(pt3)
	if !ok || r3.VoltageMV != 3725 || r3.Percent < 45 || r3.Percent > 55 {
		t.Fatalf("ParseBatteryReading(voltage fallback) = (%+v, %v), want ~50%% / 3725mV", r3, ok)
	}

	// 4. Legacy single-byte fallback [pct=75, 0, 0] still works.
	var pt4 [PlaintextSize]byte
	pt4[0] = CmdDevice | 0x80
	pt4[1] = OpBattery.Group
	pt4[2] = OpBattery.Op
	pt4[3] = AccessRead + 0x10
	pt4[4] = 75
	r4, ok := ParseBatteryReading(pt4)
	if !ok || r4.Percent != 75 || r4.VoltageMV != 0 {
		t.Fatalf("ParseBatteryReading(legacy 75%%) = (%+v, %v), want Percent=75 VoltageMV=0", r4, ok)
	}

	// 5. Real AU05 FirmwareVersion (04/04) binary header -> "1.4.6" (NEVER "65.0.0"!).
	var ptFW [PlaintextSize]byte
	rawFW, _ := hex.DecodeString("8104041141000028280104060326092909100000")
	copy(ptFW[:], rawFW)
	if got := ParseVersionReply(ptFW); got != "1.4.6" {
		t.Fatalf("ParseVersionReply(real AU05 04/04) = %q, want \"1.4.6\"", got)
	}
}

type mockSeizeTransport struct {
	*VirtualTransport
	seizeMu sync.Mutex
	seized  bool
}

func (m *mockSeizeTransport) Start(onRep func([]byte), onConn func(bool, error)) error {
	m.seizeMu.Lock()
	m.seized = true
	m.seizeMu.Unlock()
	return m.VirtualTransport.Start(onRep, onConn)
}

func (m *mockSeizeTransport) Close() error {
	m.seizeMu.Lock()
	m.seized = false
	m.seizeMu.Unlock()
	return m.VirtualTransport.Close()
}

func (m *mockSeizeTransport) Interface2Seized() bool {
	m.seizeMu.Lock()
	defer m.seizeMu.Unlock()
	return m.seized
}

func TestManagerInterface2SeizedAndVoltageTelemetryAndReleaseOnSleepClose(t *testing.T) {
	var created []*mockSeizeTransport
	mgr := NewManager(ManagerOptions{
		InitialMode: ModeHardware,
		HardwareFactory: func() DeviceTransport {
			mt := &mockSeizeTransport{VirtualTransport: NewVirtualTransport()}
			created = append(created, mt)
			return mt
		},
		HeartbeatInterval:           50 * time.Millisecond,
		SoftwareOnlineRearmInterval: 80 * time.Millisecond,
		TelemetryInterval:           5 * time.Second,
		RequestTimeout:              300 * time.Millisecond,
	})
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start error: %v", err)
	}

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		st := mgr.State()
		if st.Connected && st.SoftwareOnline && st.BatteryPercent == 87 && st.BatteryVoltageMV == 4117 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	st := mgr.State()
	if !st.Interface2Seized {
		t.Fatalf("expected Interface2Seized=true when transport seized Interface 2, state=%+v", st)
	}
	if st.BatteryPercent != 87 || st.BatteryVoltageMV != 4117 {
		t.Fatalf("expected BatteryPercent=87 BatteryVoltageMV=4117, got %d%% / %dmV", st.BatteryPercent, st.BatteryVoltageMV)
	}

	// HandleSystemSleep must release Interface 2 synchronously.
	mgr.HandleSystemSleep()
	if created[0].Interface2Seized() || mgr.State().Interface2Seized {
		t.Fatalf("expected Interface 2 released synchronously on HandleSystemSleep()")
	}

	// HandleSystemWake re-seizes cleanly, and Close() releases synchronously.
	if err := mgr.HandleSystemWake(); err != nil {
		t.Fatalf("HandleSystemWake error: %v", err)
	}
	deadline = time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.State().Connected && mgr.State().Interface2Seized {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !mgr.State().Interface2Seized {
		t.Fatalf("expected Interface2Seized=true after wake")
	}

	if err := mgr.Close(); err != nil {
		t.Fatalf("Close error: %v", err)
	}
	if created[len(created)-1].Interface2Seized() {
		t.Fatalf("expected Interface 2 released synchronously on Close()")
	}
}

// TestManagerHeartbeatAutoRecoveryRespectsPauseAndSleep 回归验证 Bug #7：
// 暂停（SafeDisconnect）、系统休眠（HandleSystemSleep）或关闭后，后台心跳自愈绝不会偷偷重新打开 HID 句柄。
func TestManagerHeartbeatAutoRecoveryRespectsPauseAndSleep(t *testing.T) {
	var (
		mu      sync.Mutex
		created []*VirtualTransport
	)
	mgr := NewManager(ManagerOptions{
		InitialMode:                 ModeHardware,
		HeartbeatInterval:           25 * time.Millisecond,
		SoftwareOnlineRearmInterval: 10 * time.Second,
		TelemetryInterval:           10 * time.Second,
		RequestTimeout:              300 * time.Millisecond,
		HardwareFactory: func() DeviceTransport {
			mu.Lock()
			defer mu.Unlock()
			vt := NewVirtualTransport()
			created = append(created, vt)
			return vt
		},
	})
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start error: %v", err)
	}
	defer mgr.Close()

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.State().Connected && mgr.State().SoftwareOnline {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !mgr.State().Connected {
		t.Fatalf("expected initial connection before pause")
	}

	// 1. SafeDisconnect 后触发 reconnectIfActive 不得唤醒或新建传输层。
	if err := mgr.SafeDisconnect(); err != nil {
		t.Fatalf("SafeDisconnect error: %v", err)
	}
	mgr.reconnectIfActive()
	mu.Lock()
	afterPause := len(created)
	mu.Unlock()
	mgr.mu.Lock()
	paused := mgr.paused
	mgr.mu.Unlock()
	if afterPause != 1 || !paused || mgr.State().Connected {
		t.Fatalf("reconnectIfActive leaked across pause: created=%d paused=%v state=%+v", afterPause, paused, mgr.State())
	}

	// 2. Reconnect 后恢复正常，再进入 HandleSystemSleep，reconnectIfActive 仍不得重连。
	if err := mgr.Reconnect(); err != nil {
		t.Fatalf("Reconnect error: %v", err)
	}
	deadline = time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.State().Connected {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mgr.HandleSystemSleep()
	mgr.reconnectIfActive()
	mu.Lock()
	afterSleep := len(created)
	mu.Unlock()
	mgr.mu.Lock()
	sleeping := mgr.sleeping
	mgr.mu.Unlock()
	if afterSleep != 2 || !sleeping || mgr.State().Connected {
		t.Fatalf("reconnectIfActive leaked across sleep: created=%d sleeping=%v state=%+v", afterSleep, sleeping, mgr.State())
	}

	// 3. Close 后 reconnectIfActive 不得重连。
	if err := mgr.Close(); err != nil {
		t.Fatalf("Close error: %v", err)
	}
	mgr.reconnectIfActive()
	mu.Lock()
	afterClose := len(created)
	mu.Unlock()
	if afterClose != 2 {
		t.Fatalf("reconnectIfActive leaked after Close: created=%d", afterClose)
	}
}

// TestManagerStandbyWakeViaOnlinePollRefreshesBatteryImmediately 回归验证 Bug #11：
// 设备从待机态通过 OpDeviceOnline 轮询转为在线时，必须立即补查电量与充电状态而非等待下一个 15s 遥测周期。
func TestManagerStandbyWakeViaOnlinePollRefreshesBatteryImmediately(t *testing.T) {
	vt := NewVirtualTransport()
	vt.SetDeviceOnline(false)

	mgr := NewManager(ManagerOptions{
		InitialMode:                 ModeHardware,
		HeartbeatInterval:           50 * time.Millisecond,
		SoftwareOnlineRearmInterval: 30 * time.Second,
		TelemetryInterval:           30 * time.Second,
		RequestTimeout:              300 * time.Millisecond,
		HardwareFactory:             func() DeviceTransport { return vt },
	})
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start error: %v", err)
	}
	defer mgr.Close()

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.State().Connected && !mgr.State().DeviceOnline {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !mgr.State().Connected || mgr.State().DeviceOnline {
		t.Fatalf("expected connected standby state, got %+v", mgr.State())
	}

	// 模拟设备待机期间电量尚未查出（-1），随后机身唤醒且电量变化为 63% / 3890mV / 充电中。
	mgr.mu.Lock()
	mgr.state.BatteryPercent = -1
	mgr.state.BatteryVoltageMV = 0
	mgr.state.Charging = false
	mgr.mu.Unlock()

	vt.mu.Lock()
	vt.batteryPercent = 63
	vt.batteryMV = 3890
	vt.charging = true
	vt.deviceOnline = true
	vt.mu.Unlock()

	// 仅触发一次 OpDeviceOnline 查询（与待机遥测路径完全一致），验证自动补查电量与充电状态。
	if _, err := mgr.queryOp(context.Background(), OpDeviceOnline); err != nil {
		t.Fatalf("queryOp(OpDeviceOnline) error: %v", err)
	}

	deadline = time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		st := mgr.State()
		if st.DeviceOnline && st.BatteryPercent == 63 && st.BatteryVoltageMV == 3890 && st.Charging {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("expected immediate battery+charging refresh on standby wake, got %+v", mgr.State())
}

type mockRetrySeizeTransport struct {
	*VirtualTransport
	seizeMu    sync.Mutex
	allowSeize bool
	seized     bool
	retryCalls int
}

func (m *mockRetrySeizeTransport) Interface2Seized() bool {
	m.seizeMu.Lock()
	defer m.seizeMu.Unlock()
	return m.seized
}

func (m *mockRetrySeizeTransport) RetryInterface2Seize() bool {
	m.seizeMu.Lock()
	defer m.seizeMu.Unlock()
	m.retryCalls++
	if m.allowSeize {
		m.seized = true
	}
	return m.seized
}

// TestManagerRetryInterface2Seize 回归验证 Bug #12：
// 输入监控权限延迟授予后，调用 Manager.RetryInterface2Seize() 可无中断重试独占接口 2 并广播最新状态。
func TestManagerRetryInterface2Seize(t *testing.T) {
	mt := &mockRetrySeizeTransport{VirtualTransport: NewVirtualTransport()}
	mgr := NewManager(ManagerOptions{
		InitialMode:                 ModeHardware,
		HeartbeatInterval:           100 * time.Millisecond,
		SoftwareOnlineRearmInterval: 10 * time.Second,
		TelemetryInterval:           10 * time.Second,
		RequestTimeout:              300 * time.Millisecond,
		HardwareFactory:             func() DeviceTransport { return mt },
	})
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start error: %v", err)
	}
	defer mgr.Close()

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.State().Connected {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if mgr.State().Interface2Seized {
		t.Fatalf("expected Interface2Seized=false before permission grant")
	}

	// 权限未授予时重试返回 false。
	if mgr.RetryInterface2Seize() {
		t.Fatalf("expected RetryInterface2Seize=false before permission grant")
	}
	if mgr.State().Interface2Seized {
		t.Fatalf("expected state.Interface2Seized still false")
	}

	// 权限授予后重试返回 true，且状态订阅者立即收到 Interface2Seized=true。
	var (
		subMu       sync.Mutex
		sawSeized   bool
	)
	unsub := mgr.SubscribeState(func(st DeviceState) {
		if st.Interface2Seized {
			subMu.Lock()
			sawSeized = true
			subMu.Unlock()
		}
	})
	defer unsub()

	mt.seizeMu.Lock()
	mt.allowSeize = true
	mt.seizeMu.Unlock()

	if !mgr.RetryInterface2Seize() {
		t.Fatalf("expected RetryInterface2Seize=true after permission grant")
	}
	if !mgr.State().Interface2Seized {
		t.Fatalf("expected state.Interface2Seized=true after retry")
	}
	subMu.Lock()
	notified := sawSeized
	subMu.Unlock()
	if !notified {
		t.Fatalf("expected state subscriber notified when Interface2Seized flipped to true")
	}
}

// TestMaxDoublePressWindowAlignedWithConfig 回归验证 Bug #16：
// au05.MaxDoublePressWindow 与 internal/config 上限严格对齐为 500ms。
func TestMaxDoublePressWindowAlignedWithConfig(t *testing.T) {
	if MaxDoublePressWindow != 500*time.Millisecond {
		t.Fatalf("MaxDoublePressWindow = %v, want 500ms", MaxDoublePressWindow)
	}
	mgr := NewManager(ManagerOptions{
		InitialMode:       ModeVirtual,
		DoublePressWindow: 600 * time.Millisecond,
	})
	if got := mgr.DoublePressWindow(); got != 500*time.Millisecond {
		t.Fatalf("initial DoublePressWindow(600ms) = %v, want 500ms", got)
	}
	mgr.SetDoublePressWindow(600 * time.Millisecond)
	if got := mgr.DoublePressWindow(); got != 500*time.Millisecond {
		t.Fatalf("SetDoublePressWindow(600ms) = %v, want 500ms", got)
	}
}
