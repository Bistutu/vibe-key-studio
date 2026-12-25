//go:build darwin

package macos

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"
)

func BenchmarkFrontmostApp(b *testing.B) {
	exec := NewExecutor()
	ctx := context.Background()
	if _, err := exec.FrontmostApp(ctx); err != nil {
		b.Fatalf("warmup FrontmostApp: %v", err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := exec.FrontmostApp(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFrontmostApp_LegacyLSAppInfo(b *testing.B) {
	exec := &DarwinExecutor{}
	ctx := context.Background()
	if _, err := exec.frontmostAppLSAppInfo(ctx); err != nil {
		b.Fatalf("warmup frontmostAppLSAppInfo: %v", err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := exec.frontmostAppLSAppInfo(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRunningApps(b *testing.B) {
	exec := NewExecutor()
	ctx := context.Background()
	if _, err := exec.RunningApps(ctx); err != nil {
		b.Fatalf("warmup RunningApps: %v", err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := exec.RunningApps(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRunningApps_LegacyLSAppInfo(b *testing.B) {
	exec := &DarwinExecutor{}
	ctx := context.Background()
	if _, err := exec.runningAppsLSAppInfo(ctx); err != nil {
		b.Fatalf("warmup runningAppsLSAppInfo: %v", err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := exec.runningAppsLSAppInfo(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func TestDarwinZeroLeak1000Calls(t *testing.T) {
	exec := NewExecutor()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Warmup once so framework loading and Go runtime goroutines stabilize.
	if _, err := exec.FrontmostApp(ctx); err != nil {
		t.Fatalf("warmup FrontmostApp: %v", err)
	}
	if _, err := exec.RunningApps(ctx); err != nil {
		t.Fatalf("warmup RunningApps: %v", err)
	}
	runtime.GC()
	baseGoroutines := runtime.NumGoroutine()

	start := time.Now()
	for i := 0; i < 1000; i++ {
		app, err := exec.FrontmostApp(ctx)
		if err != nil {
			t.Fatalf("iter %d FrontmostApp: %v", i, err)
		}
		if app.BundleID == "" && app.Name == "" {
			t.Fatalf("iter %d FrontmostApp returned empty info", i)
		}
	}
	fmDur := time.Since(start)

	startRun := time.Now()
	for i := 0; i < 200; i++ {
		snap, err := exec.RunningApps(ctx)
		if err != nil {
			t.Fatalf("iter %d RunningApps: %v", i, err)
		}
		if len(snap.BundleIDs) == 0 || len(snap.ProcessNames) == 0 {
			t.Fatalf("iter %d RunningApps returned empty snapshot: bundles=%d procs=%d", i, len(snap.BundleIDs), len(snap.ProcessNames))
		}
	}
	runDur := time.Since(startRun)

	runtime.GC()
	afterGoroutines := runtime.NumGoroutine()
	t.Logf("1000× FrontmostApp: %v (avg %v/op); 200× RunningApps: %v (avg %v/op); goroutines: %d -> %d",
		fmDur, fmDur/1000, runDur, runDur/200, baseGoroutines, afterGoroutines)

	if afterGoroutines > baseGoroutines+2 {
		t.Fatalf("goroutine leak detected: baseline=%d after=%d", baseGoroutines, afterGoroutines)
	}
}

func TestRound2CDarwinTISDroppedCallbackAndEditableAX(t *testing.T) {
	// Force deterministic non-main-thread view so Go test scheduler placement on OS thread 0 cannot flake dispatch tests.
	testIsMainThreadMode.Store(1)
	defer testIsMainThreadMode.Store(0)

	// 1. Dropped main-thread callback must NOT hang forever; returns context.Canceled promptly.
	SetMainThreadDispatcher(func(_ func()) {
		// Intentionally drop callback without running it (simulates quit teardown).
	})
	defer SetMainThreadDispatcher(nil)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := runWithTISLock(ctx, func() {
		t.Error("callback should not have run")
	})
	if err != context.Canceled {
		t.Fatalf("expected context.Canceled on dropped dispatch, got %v", err)
	}

	// 2. Blocked main-thread callback respects ctx cancellation without holding tisMu.
	blockCh := make(chan struct{})
	SetMainThreadDispatcher(func(_ func()) {
		<-blockCh
	})
	ctx2, cancel2 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel2()
	err2 := runWithTISLock(ctx2, func() {})
	close(blockCh)
	if err2 != context.DeadlineExceeded {
		t.Fatalf("expected DeadlineExceeded on blocked dispatch, got %v", err2)
	}

	// 2b. When already on the main thread, runWithTISLock executes inline without re-entering the dispatcher.
	testIsMainThreadMode.Store(2)
	SetMainThreadDispatcher(func(_ func()) {
		t.Error("dispatcher should not be invoked when already on main thread")
	})
	ranInline := false
	if err3 := runWithTISLock(context.Background(), func() { ranInline = true }); err3 != nil || !ranInline {
		t.Fatalf("expected inline execution on main thread, err=%v ranInline=%v", err3, ranInline)
	}
	testIsMainThreadMode.Store(0)

	// 3. evaluateEditableAX trusts AXEditable=true for Electron contenteditable even when AXValue settable is false/unknown.
	if !evaluateEditableAX("AXTextArea", "", true, true, false, true, false, false) {
		t.Fatal("expected Electron contenteditable (AXEditable=true) to be treated as editable")
	}
	if evaluateEditableAX("AXTextArea", "", true, false, true, true, true, true) {
		t.Fatal("expected AXEditable=false to be rejected")
	}
	if evaluateEditableAX("AXTextArea", "AXSearchField", true, true, true, true, true, true) {
		t.Fatal("expected AXSearchField to be rejected")
	}
	if evaluateEditableAX("AXTextArea", "", false, false, false, true, false, false) {
		t.Fatal("expected read-only AXTextArea (AXValue known non-settable) to be rejected")
	}
	if !evaluateEditableAX("AXTextArea", "", false, false, false, false, false, false) {
		t.Fatal("expected unknown settable AXTextArea (unsupported attr) to remain allowed")
	}
	if !evaluateEditableAX("AXTextArea", "", false, false, false, true, true, true) {
		t.Fatal("expected AXSelectedText settable fallback to be treated as editable")
	}
}

func TestScrollCursorTargetingDebounceAndEventSources(t *testing.T) {
	// 1. CoreGraphics private/HID event sources initialize cleanly without error.
	if err := darwinLib.load(); err != nil {
		t.Fatalf("darwinLib.load(): %v", err)
	}
	if darwinLib.cgKeySource == 0 || darwinLib.cgScrollSource == 0 {
		t.Fatalf("expected non-zero CGEventSources: key=%v scroll=%v", darwinLib.cgKeySource, darwinLib.cgScrollSource)
	}

	winPt := cgPoint{X: 500, Y: 100}
	winSz := cgSize{W: 1000, H: 700}
	wantTarget := scrollTargetForWindow(winPt, winSz)
	if wantTarget.X != 1080 || wantTarget.Y != 450 {
		t.Fatalf("scrollTargetForWindow = %+v, want (1080, 450)", wantTarget)
	}

	var mu sync.Mutex
	curPos := cgPoint{X: 800, Y: 400} // inside window
	var warps []cgPoint
	ctrl := newScrollCursorController(
		40*time.Millisecond,
		func() (cgPoint, bool) {
			mu.Lock()
			defer mu.Unlock()
			return curPos, true
		},
		func(pt cgPoint) {
			mu.Lock()
			curPos = pt
			warps = append(warps, pt)
			mu.Unlock()
		},
	)

	// 2. Cursor already inside AXFocusedWindow -> 0 warps, 0 restores.
	ctrl.ensureCursorOverWindow(winPt, winSz)
	time.Sleep(60 * time.Millisecond)
	mu.Lock()
	if len(warps) != 0 {
		mu.Unlock()
		t.Fatalf("expected 0 warps when cursor is already inside window, got %+v", warps)
	}
	mu.Unlock()

	// 3. Cursor outside window -> 1 warp on tick 1, 0 extra warps across rapid ticks, 1 restore after debounce.
	mu.Lock()
	curPos = cgPoint{X: 120, Y: 150}
	warps = nil
	mu.Unlock()

	ctrl.ensureCursorOverWindow(winPt, winSz)
	for i := 0; i < 4; i++ {
		time.Sleep(10 * time.Millisecond)
		ctrl.ensureCursorOverWindow(winPt, winSz)
	}
	mu.Lock()
	if len(warps) != 1 || warps[0] != wantTarget {
		mu.Unlock()
		t.Fatalf("expected exactly 1 warp to %+v during continuous spin, got %+v", wantTarget, warps)
	}
	mu.Unlock()

	// Wait past restore debounce -> cursor restores once back to (120, 150).
	time.Sleep(70 * time.Millisecond)
	mu.Lock()
	if len(warps) != 2 || warps[1] != (cgPoint{X: 120, Y: 150}) {
		mu.Unlock()
		t.Fatalf("expected debounced restore to (120,150), got warps=%+v", warps)
	}
	mu.Unlock()

	// 4. If user manually moves mouse during debounce window, automatic restore MUST be canceled.
	mu.Lock()
	curPos = cgPoint{X: 50, Y: 60}
	warps = nil
	mu.Unlock()
	ctrl.ensureCursorOverWindow(winPt, winSz)
	mu.Lock()
	curPos = cgPoint{X: 700, Y: 300} // user physically moved mouse elsewhere inside window
	mu.Unlock()
	time.Sleep(70 * time.Millisecond)
	mu.Lock()
	if len(warps) != 1 {
		mu.Unlock()
		t.Fatalf("expected restore canceled when user moved mouse manually, got warps=%+v", warps)
	}
	mu.Unlock()
}
