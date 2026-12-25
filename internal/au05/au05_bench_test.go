package au05

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGestureRecognizerMechanicalDebounce(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	var (
		mu     sync.Mutex
		events []InputEvent
	)

	rec := NewGestureRecognizer(450*time.Millisecond, func(ev InputEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})
	rec.SetDebounceWindow(20 * time.Millisecond)
	rec.nowFn = func() time.Time { return now }

	// 1. Initial Key Down must fire immediately with 0ms latency (critical for PTT).
	rec.HandleRaw(ControlKey1, true, 0x70, false)
	mu.Lock()
	if len(events) != 1 || events[0].Gesture != GestureDown {
		t.Fatalf("expected immediate GestureDown, got %+v", events)
	}
	mu.Unlock()

	// 2. Normal release after 80ms -> GestureUp + GestureShortPress.
	now = now.Add(80 * time.Millisecond)
	rec.HandleRaw(ControlKey1, false, 0x70, false)

	mu.Lock()
	if len(events) != 3 || events[1].Gesture != GestureUp || events[2].Gesture != GestureShortPress {
		t.Fatalf("expected Down/Up/ShortPress, got %+v", events)
	}
	events = nil
	mu.Unlock()

	// 3. Mechanical switch chatter: up->down glitch 5ms after release, followed by bounce up at 9ms.
	now = now.Add(5 * time.Millisecond)
	rec.HandleRaw(ControlKey1, true, 0x70, false)
	now = now.Add(4 * time.Millisecond)
	rec.HandleRaw(ControlKey1, false, 0x70, false)

	mu.Lock()
	if len(events) != 0 {
		t.Fatalf("expected mechanical bounce within 20ms to be suppressed, got %+v", events)
	}
	mu.Unlock()
	if got := rec.SuppressedBounces(); got != 1 {
		t.Fatalf("SuppressedBounces() = %d, want 1", got)
	}

	// 4. Genuine press 21ms after real release -> accepted immediately with 0ms latency!
	now = now.Add(15 * time.Millisecond) // total 24ms since lastUpAt
	rec.HandleRaw(ControlKey1, true, 0x70, false)
	now = now.Add(50 * time.Millisecond)
	rec.HandleRaw(ControlKey1, false, 0x70, false)

	mu.Lock()
	if len(events) != 3 || events[0].Gesture != GestureDown || events[2].Gesture != GestureShortPress {
		t.Fatalf("expected genuine press after debounce window to pass, got %+v", events)
	}
	mu.Unlock()
}

func TestGestureRecognizerPressChatterDoesNotDropPTTAndOrdering(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	var (
		mu     sync.Mutex
		events []InputEvent
	)
	rec := NewGestureRecognizer(450*time.Millisecond, func(ev InputEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})
	rec.SetDebounceWindow(20 * time.Millisecond)
	rec.nowFn = func() time.Time { return now }
	// Use a no-op timer hook so we deterministically control release vs timer ordering.
	rec.afterFunc = func(d time.Duration, fn func()) *time.Timer {
		return time.NewTimer(time.Hour)
	}

	// 1. Brief 3ms press-chatter on initial PTT press must NOT suppress the settled Down 3ms later.
	rec.HandleRaw(ControlKey1, true, 0x70, false)
	now = now.Add(3 * time.Millisecond)
	rec.HandleRaw(ControlKey1, false, 0x70, false) // brief chatter up (<20ms)
	now = now.Add(3 * time.Millisecond)
	rec.HandleRaw(ControlKey1, true, 0x70, false) // settled PTT down must be accepted!
	if len(rec.PressedControls()) != 1 || rec.PressedControls()[0] != ControlKey1 {
		t.Fatalf("settled PTT down was dropped by press-chatter; pressed=%v", rec.PressedControls())
	}

	// 2. Release at >= threshold before timer fires must emit LongPress BEFORE Up.
	mu.Lock()
	events = nil
	mu.Unlock()

	now = now.Add(500 * time.Millisecond)
	rec.HandleRaw(ControlKey1, false, 0x70, false)

	mu.Lock()
	if len(events) != 2 || events[0].Gesture != GestureLongPress || events[1].Gesture != GestureUp {
		t.Fatalf("expected [LongPress, Up] ordering on threshold release, got %+v", events)
	}
	mu.Unlock()
}

type asyncReplyTransport struct {
	*VirtualTransport
	onReport func([]byte)
}

func (a *asyncReplyTransport) Start(onReport func([]byte), onConn func(bool, error)) error {
	a.onReport = onReport
	return a.VirtualTransport.Start(func(rep []byte) {
		cp := append([]byte(nil), rep...)
		go func() {
			time.Sleep(2 * time.Millisecond)
			onReport(cp)
		}()
	}, onConn)
}

func TestManagerSleepingClearedWriteAckIsolationAndBoundsValidation(t *testing.T) {
	mgr := NewManager(ManagerOptions{
		InitialMode: ModeVirtual,
		VirtualFactory: func() *VirtualTransport {
			return NewVirtualTransport()
		},
		HardwareFactory: func() DeviceTransport {
			return &asyncReplyTransport{VirtualTransport: NewVirtualTransport()}
		},
		HeartbeatInterval: 30 * time.Millisecond,
		TelemetryInterval: 40 * time.Millisecond,
		RequestTimeout:    400 * time.Millisecond,
	})
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start error: %v", err)
	}
	defer mgr.Close()

	// Verify Sleep -> Reconnect clears sleeping hint cleanly.
	mgr.HandleSystemSleep()
	if got := mgr.State().ConnectionHint; got != "系统休眠中（已归还离线预设）" {
		t.Fatalf("sleep hint = %q", got)
	}
	if err := mgr.Reconnect(); err != nil {
		t.Fatalf("Reconnect error: %v", err)
	}
	if got := mgr.State().ConnectionHint; got == "系统休眠中（已归还离线预设）" {
		t.Fatalf("Reconnect did not clear sleeping ConnectionHint: %q", got)
	}

	// Verify Sleep -> SetMode(ModeHardware with async transport) clears sleeping and isolates Write ACK vs Read-Back.
	mgr.HandleSystemSleep()
	if err := mgr.SetMode(ModeHardware); err != nil {
		t.Fatalf("SetMode(hardware/async) error: %v", err)
	}
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.State().Connected && mgr.State().SoftwareOnline {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	ctx := context.Background()
	var wg sync.WaitGroup
	wg.Add(2)
	var setErr error
	go func() {
		defer wg.Done()
		if err := mgr.SetStandbySeconds(ctx, 450); err != nil {
			setErr = err
			return
		}
		if err := mgr.SetSleepSeconds(ctx, 2400); err != nil {
			setErr = err
			return
		}
		if err := mgr.SetBrightness(ctx, 72); err != nil {
			setErr = err
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 5; i++ {
			_ = mgr.RefreshTelemetry(ctx)
		}
	}()
	wg.Wait()
	if setErr != nil {
		t.Fatalf("async read-before-write / write-ACK / read-back failed under concurrency: %v", setErr)
	}

	st := mgr.State()
	if st.StandbySeconds != 450 || st.SleepSeconds != 2400 || st.Brightness != 72 {
		t.Fatalf("unexpected async settings state: standby=%d sleep=%d brightness=%d", st.StandbySeconds, st.SleepSeconds, st.Brightness)
	}

	// Verify applyReplyState rejects non-CmdDevice frames and out-of-range brightness (>100).
	badBright := ParsedFrame{
		Cmd:     CmdDevice,
		IsReply: true,
		Group:   OpBrightness.Group,
		Op:      OpBrightness.Op,
		Access:  AccessRead + 0x10,
	}
	badBright.Raw[4] = 250
	mgr.applyReplyState(badBright)
	if mgr.State().Brightness != 72 {
		t.Fatalf("out-of-range brightness (250) was not rejected: got %d", mgr.State().Brightness)
	}

	nonDevice := ParsedFrame{
		Cmd:     CmdUSB,
		IsReply: true,
		Group:   OpBrightness.Group,
		Op:      OpBrightness.Op,
		Access:  AccessRead + 0x10,
	}
	nonDevice.Raw[4] = 10
	mgr.applyReplyState(nonDevice)
	if mgr.State().Brightness != 72 {
		t.Fatalf("non-CmdDevice frame mutated brightness: got %d", mgr.State().Brightness)
	}

	// Verify Write-ACK (AccessWrite+0x10 = 0x12) status byte 0x00 never corrupts cached state.
	writeAck := ParsedFrame{
		Cmd:     CmdDevice,
		IsReply: true,
		Group:   OpBrightness.Group,
		Op:      OpBrightness.Op,
		Access:  AccessWrite + 0x10,
	}
	writeAck.Raw[4] = 0
	mgr.applyReplyState(writeAck)
	if mgr.State().Brightness != 72 {
		t.Fatalf("Write-ACK (0x12) corrupted cached brightness: got %d, want 72", mgr.State().Brightness)
	}
}

func TestManagerStaleTransportCallbackIgnoredAndSetterUnlocksQueryMuBeforeEmit(t *testing.T) {
	var (
		staleConnMu sync.Mutex
		staleOnConn func(bool, error)
		staleOnRep  func([]byte)
	)
	mgr := NewManager(ManagerOptions{
		InitialMode: ModeHardware,
		HardwareFactory: func() DeviceTransport {
			vt := NewVirtualTransport()
			return &capturingTransport{
				VirtualTransport: vt,
				onCapture: func(onRep func([]byte), onConn func(bool, error)) {
					staleConnMu.Lock()
					staleOnRep = onRep
					staleOnConn = onConn
					staleConnMu.Unlock()
				},
			}
		},
		HeartbeatInterval: 50 * time.Millisecond,
		RequestTimeout:    300 * time.Millisecond,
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
		time.Sleep(10 * time.Millisecond)
	}

	// Verify queryMu is unlocked before emitState() inside setters (re-entrant queryOp in subscriber must NOT deadlock).
	var reentrantOnce sync.Once
	reentrantDone := make(chan error, 1)
	unsub := mgr.SubscribeState(func(st DeviceState) {
		if st.Brightness == 55 {
			reentrantOnce.Do(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
				defer cancel()
				_, err := mgr.queryOp(ctx, OpBattery)
				reentrantDone <- err
			})
		}
	})
	if err := mgr.SetBrightness(context.Background(), 55); err != nil {
		t.Fatalf("SetBrightness(55) error: %v", err)
	}
	unsub()
	select {
	case err := <-reentrantDone:
		if err != nil {
			t.Fatalf("re-entrant queryOp inside SubscribeState failed: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("re-entrant queryOp inside SubscribeState deadlocked or did not run")
	}

	// Disconnect cleanly, then fire stale callbacks from the old transport -> MUST be ignored!
	if err := mgr.SafeDisconnect(); err != nil {
		t.Fatalf("SafeDisconnect error: %v", err)
	}
	staleConnMu.Lock()
	cCB, rCB := staleOnConn, staleOnRep
	staleConnMu.Unlock()

	cCB(true, nil)
	pt := BuildKeyNotice(ControlKey1, true, 0x70)
	var enc [ReportSize]byte
	EncodeReportInto(&enc, &pt)
	rCB(enc[:])

	if mgr.State().Connected {
		t.Fatalf("stale transport onConn(true) flipped Connected back to true after SafeDisconnect")
	}
}

type capturingTransport struct {
	*VirtualTransport
	onCapture func(onRep func([]byte), onConn func(bool, error))
}

func (c *capturingTransport) Start(onRep func([]byte), onConn func(bool, error)) error {
	if c.onCapture != nil {
		c.onCapture(onRep, onConn)
	}
	return c.VirtualTransport.Start(onRep, onConn)
}

func TestGestureRecognizerResetSerializesWithLongPress(t *testing.T) {
	var postResetEvents atomic.Int32
	var resetDone atomic.Bool
	rec := NewGestureRecognizer(25*time.Millisecond, func(ev InputEvent) {
		if resetDone.Load() {
			postResetEvents.Add(1)
		}
	})
	rec.SetDebounceWindow(0)

	for i := 0; i < 20; i++ {
		resetDone.Store(false)
		rec.HandleRaw(ControlKey1, true, 0x70, false)
		time.Sleep(24 * time.Millisecond)
		rec.Reset()
		resetDone.Store(true)
		time.Sleep(10 * time.Millisecond)
	}
	if got := postResetEvents.Load(); got != 0 {
		t.Fatalf("received %d events after Reset() returned", got)
	}
}

func TestManagerSystemSleepAndWakeHandoff(t *testing.T) {
	mgr := NewManager(ManagerOptions{
		InitialMode:        ModeVirtual,
		LongPressThreshold: 60 * time.Millisecond,
		HeartbeatInterval:  40 * time.Millisecond,
		TelemetryInterval:  5 * time.Second,
		RequestTimeout:     300 * time.Millisecond,
	})
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start error: %v", err)
	}
	defer mgr.Close()

	waitOnline := func(t *testing.T) *VirtualTransport {
		t.Helper()
		deadline := time.Now().Add(1 * time.Second)
		for time.Now().Before(deadline) {
			st := mgr.State()
			if st.Connected && st.SoftwareOnline && st.BatteryPercent == 87 {
				return mgr.Virtual()
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for virtual AU05 online, state=%+v", mgr.State())
		return nil
	}

	vt1 := waitOnline(t)
	// Hold a key right before sleep to verify HandleSystemSleep clears held state cleanly.
	mgr.SimulateDown(ControlKey1)
	if len(mgr.State().PressedControls) != 1 {
		t.Fatalf("expected Key1 held before sleep")
	}

	mgr.HandleSystemSleep()
	if vt1.SoftwareOnline() {
		t.Fatalf("expected Software Offline (01 01 10 00 00) sent synchronously on HandleSystemSleep()")
	}
	stSleep := mgr.State()
	if stSleep.Connected || len(stSleep.PressedControls) != 0 || stSleep.BatteryPercent != -1 {
		t.Fatalf("unexpected sleep state: %+v", stSleep)
	}
	if stSleep.ConnectionHint != "系统休眠中（已归还离线预设）" {
		t.Fatalf("unexpected sleep ConnectionHint = %q", stSleep.ConnectionHint)
	}

	// Idempotent second sleep call must not panic.
	mgr.HandleSystemSleep()

	// Wake cleanly resumes connection, Software Online, and telemetry.
	if err := mgr.HandleSystemWake(); err != nil {
		t.Fatalf("HandleSystemWake error: %v", err)
	}
	vt2 := waitOnline(t)
	if !vt2.SoftwareOnline() {
		t.Fatalf("expected SoftwareOnline=true after HandleSystemWake()")
	}
}

func TestManagerChaosSoak10000EventsAndSleepWake(t *testing.T) {
	runtime.GC()
	time.Sleep(25 * time.Millisecond)
	baselineGoroutines := runtime.NumGoroutine()

	mgr := NewManager(ManagerOptions{
		InitialMode:        ModeVirtual,
		LongPressThreshold: 40 * time.Millisecond,
		DebounceWindow:     -1, // disable debounce so all 10,000 rapid events are processed end-to-end
		HeartbeatInterval:  25 * time.Millisecond,
		TelemetryInterval:  200 * time.Millisecond,
		RequestTimeout:     250 * time.Millisecond,
	})

	var totalEvents atomic.Int64
	unsub := mgr.SubscribeInput(func(ev InputEvent) {
		totalEvents.Add(1)
	})
	defer unsub()

	if err := mgr.Start(); err != nil {
		t.Fatalf("Start error: %v", err)
	}

	waitConnected := func() *VirtualTransport {
		deadline := time.Now().Add(1 * time.Second)
		for time.Now().Before(deadline) {
			st := mgr.State()
			if st.Connected && st.SoftwareOnline {
				return mgr.Virtual()
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for connect; state=%+v", mgr.State())
		return nil
	}

	waitConnected()

	// Phase A: 10,000+ rapid mixed input events + concurrent telemetry/settings/state reads.
	const targetEvents = 10000
	var bgWG sync.WaitGroup
	stopBG := make(chan struct{})
	bgWG.Add(2)
	go func() {
		defer bgWG.Done()
		for i := 0; ; i++ {
			select {
			case <-stopBG:
				return
			default:
			}
			_ = mgr.State()
			if i%50 == 0 {
				ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
				_ = mgr.SetBrightness(ctx, uint8(30+(i%60)))
				cancel()
			}
		}
	}()
	go func() {
		defer bgWG.Done()
		for {
			select {
			case <-stopBG:
				return
			default:
			}
			u := mgr.SubscribeState(func(DeviceState) {})
			u()
			time.Sleep(time.Millisecond)
		}
	}()

	// Emit 10,000 raw protocol frames: 3,000 short key taps (6,000 raw frames -> 9,000 events)
	// + 4,000 rotary CW/CCW pulses (4,000 events) = 13,000 recognized InputEvents across 10,000 wire notices!
	for i := 0; i < 3000; i++ {
		ctrl := ControlID(i % 4)
		mgr.SimulateDown(ctrl)
		mgr.SimulateUp(ctrl)
	}
	for i := 0; i < 4000; i++ {
		mgr.SimulateRotate(i%2 == 0)
	}
	close(stopBG)
	bgWG.Wait()

	if got := totalEvents.Load(); got < targetEvents {
		t.Fatalf("expected >= %d recognized events in soak, got %d", targetEvents, got)
	}

	// Phase B: 50 connect / disconnect / sleep / wake cycles verifying Software Offline on EVERY cycle!
	for cycle := 0; cycle < 50; cycle++ {
		vt := waitConnected()
		if cycle%2 == 0 {
			mgr.HandleSystemSleep()
			if vt.SoftwareOnline() {
				t.Fatalf("cycle %d: HandleSystemSleep did not emit Software Offline", cycle)
			}
			if err := mgr.HandleSystemWake(); err != nil {
				t.Fatalf("cycle %d: HandleSystemWake error: %v", cycle, err)
			}
		} else {
			if err := mgr.SafeDisconnect(); err != nil {
				t.Fatalf("cycle %d: SafeDisconnect error: %v", cycle, err)
			}
			if vt.SoftwareOnline() {
				t.Fatalf("cycle %d: SafeDisconnect did not emit Software Offline", cycle)
			}
			if err := mgr.Reconnect(); err != nil {
				t.Fatalf("cycle %d: Reconnect error: %v", cycle, err)
			}
		}
	}

	vtFinal := waitConnected()
	if err := mgr.Close(); err != nil {
		t.Fatalf("Close error: %v", err)
	}
	if vtFinal.SoftwareOnline() {
		t.Fatalf("Close() did not emit Software Offline")
	}

	// Allow any transient background goroutines to finish and check for goroutine leaks.
	deadline := time.Now().Add(1 * time.Second)
	var afterGoroutines int
	for time.Now().Before(deadline) {
		runtime.GC()
		afterGoroutines = runtime.NumGoroutine()
		if afterGoroutines <= baselineGoroutines+2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if afterGoroutines > baselineGoroutines+2 {
		t.Fatalf("goroutine leak detected after 10,000-event soak + 50 sleep/wake cycles: baseline=%d after=%d", baselineGoroutines, afterGoroutines)
	}
}

// ---- Benchmarks ----

func BenchmarkTEAEncrypt(b *testing.B) {
	pt := BuildSoftwareOnline()
	var dst [PlaintextSize]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		TEAEncryptInto(&dst, pt[:])
	}
}

func BenchmarkTEADecrypt(b *testing.B) {
	pt := BuildSoftwareOnline()
	ct := TEAEncrypt(pt[:])
	var dst [PlaintextSize]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		TEADecryptInto(&dst, ct[:63])
	}
}

func BenchmarkEncodeReportInto(b *testing.B) {
	pt := BuildKeyNotice(ControlKey1, true, 0x70)
	var dst [ReportSize]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		EncodeReportInto(&dst, &pt)
	}
}

func BenchmarkDecodeReportInto(b *testing.B) {
	pt := BuildKeyNotice(ControlKey1, true, 0x70)
	var wire [ReportSize]byte
	EncodeReportInto(&wire, &pt)
	var dst [PlaintextSize]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := DecodeReportInto(&dst, wire[:]); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseInputNotice(b *testing.B) {
	pt := BuildKeyNotice(ControlKnobCW, true, 0x74)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ev, ok := ParseInputNotice(&pt)
		if !ok || ev.Control != ControlKnobCW {
			b.Fatal("unexpected parse failure")
		}
	}
}

func BenchmarkGestureRecognizerRotary(b *testing.B) {
	rec := NewGestureRecognizer(DefaultLongPressThreshold, func(InputEvent) {})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec.HandleRaw(ControlKnobCW, true, 0x74, false)
	}
}

func BenchmarkGestureRecognizerShortPress(b *testing.B) {
	rec := NewGestureRecognizer(DefaultLongPressThreshold, func(InputEvent) {})
	rec.SetDebounceWindow(0)
	// Warm up timer slot once before measuring steady-state 0-alloc path.
	rec.HandleRaw(ControlKey1, true, 0x70, false)
	rec.HandleRaw(ControlKey1, false, 0x70, false)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec.HandleRaw(ControlKey1, true, 0x70, false)
		rec.HandleRaw(ControlKey1, false, 0x70, false)
	}
}

func BenchmarkVirtualReportRoundTrip(b *testing.B) {
	pt := BuildKeyNotice(ControlKey2, true, 0x71)
	var wire [ReportSize]byte
	var dec [PlaintextSize]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		EncodeReportInto(&wire, &pt)
		_ = DecodeReportInto(&dec, wire[:])
		_, _ = ParseInputNotice(&dec)
	}
}
