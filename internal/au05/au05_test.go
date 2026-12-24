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
