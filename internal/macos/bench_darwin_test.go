//go:build darwin

package macos

import (
	"context"
	"runtime"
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
