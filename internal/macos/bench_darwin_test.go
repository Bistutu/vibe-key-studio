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

func TestWorkspaceObserverAXInterningAndCaches(t *testing.T) {
	if err := darwinLib.load(); err != nil {
		t.Fatalf("darwinLib.load(): %v", err)
	}

	// 1. All 15 static AX CFStringRef keys are pre-interned at load time.
	for _, attr := range []string{
		"AXRole", "AXSubrole", "AXEditable", "AXChildren", "AXPosition", "AXSize",
		"AXFocusedWindow", "AXMainWindow", "AXFocusedUIElement", "AXFocused",
		"AXHidden", "AXEnabled", "AXValue", "AXSelectedText", "AXManualAccessibility",
	} {
		ref, owned := darwinLib.internAXKey(attr)
		if ref == 0 || owned {
			t.Fatalf("expected pre-interned non-owned CFStringRef for %q, got ref=%v owned=%v", attr, ref, owned)
		}
	}

	// 2. scrollWindowRectCache hit, TTL expiry, invalidate, and invalidatePID.
	sc := &scrollWindowRectCache{}
	now := time.Now()
	sc.set(42, cgPoint{X: 100, Y: 200}, cgSize{W: 900, H: 600}, now)
	if pt, sz, ok := sc.get(42, now.Add(100*time.Millisecond)); !ok || pt.X != 100 || sz.W != 900 {
		t.Fatalf("expected cache hit within 250ms, got (%+v, %+v, %v)", pt, sz, ok)
	}
	if _, _, ok := sc.get(42, now.Add(300*time.Millisecond)); ok {
		t.Fatal("expected cache miss past 250ms TTL")
	}
	sc.set(42, cgPoint{X: 100, Y: 200}, cgSize{W: 900, H: 600}, now)
	sc.invalidatePID(99)
	if _, _, ok := sc.get(42, now.Add(50*time.Millisecond)); !ok {
		t.Fatal("invalidatePID for different pid should not clear pid 42")
	}
	sc.invalidatePID(42)
	if _, _, ok := sc.get(42, now.Add(50*time.Millisecond)); ok {
		t.Fatal("expected cache miss after invalidatePID(42)")
	}
	sc.set(42, cgPoint{X: 100, Y: 200}, cgSize{W: 900, H: 600}, now)
	sc.invalidate()
	if _, _, ok := sc.get(42, now.Add(50*time.Millisecond)); ok {
		t.Fatal("expected cache miss after invalidate()")
	}

	// 3. composerCoordCache hit, resize miss, TTL expiry, and invalidatePID.
	cc := newComposerCoordCache(60*time.Second, 8)
	cc.set(77, "com.google.antigravity", cgSize{W: 1200, H: 800}, 600, 740, now)
	if rx, ry, ok := cc.get(77, "COM.GOOGLE.ANTIGRAVITY", cgSize{W: 1200, H: 800}, now.Add(10*time.Second)); !ok || rx != 600 || ry != 740 {
		t.Fatalf("expected composer cache hit, got (%v, %v, %v)", rx, ry, ok)
	}
	if _, _, ok := cc.get(77, "com.google.antigravity", cgSize{W: 1100, H: 800}, now.Add(10*time.Second)); ok {
		t.Fatal("expected composer cache miss after window resize")
	}
	if _, _, ok := cc.get(77, "com.google.antigravity", cgSize{W: 1200, H: 800}, now.Add(61*time.Second)); ok {
		t.Fatal("expected composer cache miss past 60s TTL")
	}
	cc.set(77, "com.google.antigravity", cgSize{W: 1200, H: 800}, 600, 740, now)
	cc.invalidatePID(77)
	if _, _, ok := cc.get(77, "com.google.antigravity", cgSize{W: 1200, H: 800}, now.Add(time.Second)); ok {
		t.Fatal("expected composer cache miss after invalidatePID")
	}

	// 4. Filtered CLI process enumeration (empty watched = 0 syscalls; watched list = only matching names).
	exec := &DarwinExecutor{}
	SetWatchedCLIProcesses([]string{})
	defer SetWatchedCLIProcesses(nil)
	names := make(map[string]bool)
	if !exec.fillCLIProcesses(names) || len(names) != 0 {
		t.Fatalf("expected empty watched list to skip CLI scan cleanly, got %v", names)
	}
	SetWatchedCLIProcesses([]string{"claude", "opencode", "launchd"})
	if !exec.fillCLIProcesses(names) {
		t.Fatal("expected filtered fillCLIProcesses to succeed")
	}
	for k := range names {
		if k != "claude" && k != "opencode" && k != "launchd" {
			t.Fatalf("unexpected non-watched process name %q in filtered scan", k)
		}
	}

	// 5. NSWorkspace observer registration, cached FrontmostApp, and safe callback teardown.
	notified := make(chan struct{}, 1)
	SetWorkspaceChangeCallback(func() {
		select {
		case notified <- struct{}{}:
		default:
		}
	})
	defer ClearWorkspaceChangeCallback()

	if !HasWorkspaceObserver() {
		t.Fatal("expected HasWorkspaceObserver() == true after SetWorkspaceChangeCallback")
	}
	app, err := exec.FrontmostApp(context.Background())
	if err != nil || (app.BundleID == "" && app.Name == "" && app.PID <= 0) {
		t.Fatalf("expected cached FrontmostApp to succeed, got (%+v, %v)", app, err)
	}
	workspaceObs.notifyAsync()
	select {
	case <-notified:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("expected workspace change callback to fire asynchronously")
	}
	ClearWorkspaceChangeCallback()
}

func TestWorkspaceObserverSeedRunningPerPIDAndMainThreadDispatch(t *testing.T) {
	// 1. Bug #6: seedRunning must populate both pidToBundle and pidToName across multi-PID apps,
	// so terminating one PID never leaves ghost names or prematurely removes still-running siblings.
	obs := newWorkspaceObserverState()
	obs.seedRunning([]FrontmostApp{
		{PID: 101, BundleID: "com.google.Chrome", Name: "Google Chrome"},
		{PID: 102, BundleID: "com.google.Chrome", Name: "Google Chrome"},
		{PID: 201, BundleID: "com.openai.codex", Name: "ChatGPT"},
	})

	snap := obs.copyGUIRunning()
	if snap.BundleIDs["com.google.chrome"] == 0 || !snap.ProcessNames["google chrome"] || !snap.ProcessNames["chatgpt"] {
		t.Fatalf("unexpected seeded GUI snapshot: %+v", snap)
	}

	// Terminate PID 201 with only PID populated (simulating sparse termination info): must clean BOTH bundle & name.
	obs.recordTerminated(FrontmostApp{PID: 201})
	snap = obs.copyGUIRunning()
	if _, ok := snap.BundleIDs["com.openai.codex"]; ok {
		t.Fatalf("expected com.openai.codex removed after PID 201 terminated: %+v", snap.BundleIDs)
	}
	if snap.ProcessNames["chatgpt"] {
		t.Fatalf("expected chatgpt removed from guiNames (no ghost running app!): %+v", snap.ProcessNames)
	}

	// Terminate one of two Chrome PIDs (101) -> PID 102 must keep Chrome in both maps.
	obs.recordTerminated(FrontmostApp{PID: 101, BundleID: "com.google.Chrome", Name: "Google Chrome"})
	snap = obs.copyGUIRunning()
	if snap.BundleIDs["com.google.chrome"] != 102 || !snap.ProcessNames["google chrome"] {
		t.Fatalf("expected Chrome kept alive by PID 102, got %+v", snap)
	}

	// Terminate last Chrome PID (102) -> Chrome removed from both maps cleanly.
	obs.recordTerminated(FrontmostApp{PID: 102})
	snap = obs.copyGUIRunning()
	if _, ok := snap.BundleIDs["com.google.chrome"]; ok || snap.ProcessNames["google chrome"] {
		t.Fatalf("expected Chrome completely removed after PID 102 terminated, got %+v", snap)
	}

	// 2. Bug #6: runOnMainThreadIfAvailable marshals registration onto mainThreadDispatcher when off main thread.
	testIsMainThreadMode.Store(1)
	defer testIsMainThreadMode.Store(0)

	dispatched := false
	ranBody := false
	SetMainThreadDispatcher(func(fn func()) {
		dispatched = true
		fn()
	})
	defer SetMainThreadDispatcher(nil)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := runOnMainThreadIfAvailable(ctx, func() { ranBody = true }); err != nil {
		t.Fatalf("runOnMainThreadIfAvailable: %v", err)
	}
	if !dispatched || !ranBody {
		t.Fatalf("expected main-thread dispatch (dispatched=%v ranBody=%v)", dispatched, ranBody)
	}
}

func BenchmarkFrontmostAppCached(b *testing.B) {
	if !StartWorkspaceObserver() {
		b.Skip("NSWorkspace observer unavailable")
	}
	exec := &DarwinExecutor{}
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

func BenchmarkFillCLIProcessesFiltered(b *testing.B) {
	if err := darwinLib.load(); err != nil {
		b.Fatalf("darwinLib.load(): %v", err)
	}
	SetWatchedCLIProcesses([]string{"claude", "opencode"})
	defer SetWatchedCLIProcesses(nil)

	exec := &DarwinExecutor{}
	names := make(map[string]bool, 4)
	// Warmup pool.
	_ = exec.fillCLIProcesses(names)

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		clear(names)
		if !exec.fillCLIProcesses(names) {
			b.Fatal("fillCLIProcesses returned false")
		}
	}
}

func BenchmarkScrollWindowRectCacheHit(b *testing.B) {
	if !StartWorkspaceObserver() {
		b.Skip("NSWorkspace observer unavailable")
	}
	exec := &DarwinExecutor{}
	ctx := context.Background()
	front, err := exec.FrontmostApp(ctx)
	if err != nil || front.PID <= 0 {
		b.Fatalf("FrontmostApp: %+v, %v", front, err)
	}
	scrollWinCache.set(front.PID, cgPoint{X: 100, Y: 100}, cgSize{W: 1200, H: 800}, time.Now().Add(time.Hour))
	defer scrollWinCache.invalidate()

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, _, ok := exec.frontmostFocusedWindowRect(ctx); !ok {
			b.Fatal("expected scroll window rect cache hit")
		}
	}
}

func BenchmarkFocusInputBoxCacheHit(b *testing.B) {
	cc := newComposerCoordCache(60*time.Second, 64)
	now := time.Now()
	winSz := cgSize{W: 1200, H: 800}
	cc.set(1234, "com.google.antigravity", winSz, 600, 720, now)

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, _, ok := cc.get(1234, "com.google.antigravity", winSz, now); !ok {
			b.Fatal("expected composer cache hit")
		}
	}
}
