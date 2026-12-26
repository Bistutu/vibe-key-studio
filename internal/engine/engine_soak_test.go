package engine

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/macos"
	"keymote/internal/targets"
)

func TestResolveKeyPreviewAndResetLayer(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	// Use an in-memory persister during the 10,000-event CPU/concurrency soak so we don't fsync SSD 2,500×.
	eng.SetConfigPersister(func(func(*config.AppConfig)) error { return nil })
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	_ = mgr.SetLockedTarget("antigravity")

	// Default Layer 0 Key 1 = Push-to-Talk idle -> "按住说话" / "accent".
	p0 := eng.ResolveKeyPreview(0, 0)
	if p0.Label != "按住说话" || p0.Tone != "accent" || p0.ActionID != targets.ActionPushToTalk {
		t.Fatalf("unexpected idle PTT preview: %+v", p0)
	}

	// While PTT is held -> "正在录音..." / "success".
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	p0Held := eng.ResolveKeyPreview(0, 0)
	if p0Held.Label != "正在录音..." || p0Held.Tone != "success" {
		t.Fatalf("unexpected held PTT preview: %+v", p0Held)
	}
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})

	// Default classic_three_layer preset: Key 2 & Key 3 dynamically reflect live AgentStatus (idle cancel -> stop, never new_chat).
	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusWaitingApproval, Source: "hook"})
	p1 := eng.ResolveKeyPreview(0, 1)
	p2 := eng.ResolveKeyPreview(0, 2)
	if p1.Label != "批准操作" || p1.Tone != "warning" || p1.ActionID != targets.ActionApprove {
		t.Fatalf("expected classic waiting_approval Key 2 preview = 批准操作/warning, got %+v", p1)
	}
	if p2.Label != "拒绝操作" || p2.Tone != "danger" || p2.ActionID != targets.ActionReject {
		t.Fatalf("expected classic waiting_approval Key 3 preview = 拒绝操作/danger, got %+v", p2)
	}

	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusRunning, Source: "hook"})
	if p := eng.ResolveKeyPreview(0, 2); p.Label != "停止生成" || p.Tone != "warning" || p.ActionID != targets.ActionStop {
		t.Fatalf("expected classic running Key 3 preview = 停止生成/warning, got %+v", p)
	}
	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusIdle, Source: "hook"})
	if p := eng.ResolveKeyPreview(0, 2); p.Label != "取消 / 停止" || p.Tone != "neutral" || p.ActionID != targets.ActionStop {
		t.Fatalf("expected classic idle Key 3 preview = 取消 / 停止/stop, got %+v", p)
	}

	// K3 mode-switch preset surfaces double-tap cancel hint on Key 2 & "切换模式" on Key 3.
	if err := eng.ApplyKeymapPreset(config.PresetK3ModeSwitch); err != nil {
		t.Fatalf("ApplyKeymapPreset(k3_mode_switch): %v", err)
	}
	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusWaitingApproval, Source: "hook"})
	p1 = eng.ResolveKeyPreview(0, 1)
	p2 = eng.ResolveKeyPreview(0, 2)
	if p1.Label != "批准操作" || p1.Sublabel != "等待审批 · 双击拒绝" || p1.Tone != "warning" || p1.ActionID != targets.ActionApprove {
		t.Fatalf("expected k3 waiting_approval Key 2 preview with double reject hint, got %+v", p1)
	}
	if p2.Label != "切换模式" || p2.Tone != "neutral" || p2.ActionID != targets.ActionNextLayer {
		t.Fatalf("expected k3 Key 3 preview = 切换模式/next_layer, got %+v", p2)
	}
	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusRunning, Source: "hook"})
	if p := eng.ResolveKeyPreview(0, 1); p.Label != "发送消息" || p.Sublabel != "双击取消" || p.Tone != "accent" {
		t.Fatalf("expected k3 running Key 2 preview = 发送消息/双击取消/accent, got %+v", p)
	}
	if err := eng.ApplyKeymapPreset(config.PresetClassicThreeLayer); err != nil {
		t.Fatalf("ApplyKeymapPreset(classic): %v", err)
	}

	// Mutate Layer 0 Key 2 and verify ResetLayer restores factory default.
	layers := eng.Layers()
	layers[0].Keys[1].Short = string(targets.ActionToggleSidebar)
	if err := eng.UpdateLayers(layers); err != nil {
		t.Fatalf("UpdateLayers: %v", err)
	}
	if got := eng.Layers()[0].Keys[1].Short; got != string(targets.ActionToggleSidebar) {
		t.Fatalf("expected mutated key, got %q", got)
	}
	if err := eng.ResetLayer(0); err != nil {
		t.Fatalf("ResetLayer: %v", err)
	}
	if got := eng.Layers()[0].Keys[1].Short; got != string(targets.ActionSmartConfirm) {
		t.Fatalf("expected ResetLayer to restore smart_confirm, got %q", got)
	}

	// ResetAllLayers also resets activeLayer to 0.
	_ = eng.SetActiveLayer(2)
	if err := eng.ResetAllLayers(); err != nil {
		t.Fatalf("ResetAllLayers: %v", err)
	}
	if eng.ActiveLayer() != 0 {
		t.Fatalf("expected ResetAllLayers to set activeLayer=0, got %d", eng.ActiveLayer())
	}
}

func TestIncrementalJSONLTailerReadsOnlyAppendedBytes(t *testing.T) {
	brainDir := t.TempDir()
	logDir := filepath.Join(brainDir, "conv-1", ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	logPath := filepath.Join(logDir, "transcript.jsonl")
	if err := os.WriteFile(logPath, []byte(`{"type":"PreToolUse","toolCall":{"name":"read_file"}}`+"\n"), 0o644); err != nil {
		t.Fatalf("write initial: %v", err)
	}

	mock := macos.NewMockExecutor()
	mock.Running["com.google.antigravity"] = true
	adapter := NewAntigravityAdapter(mock, &AntigravityOptions{
		BrainDir:        brainDir,
		ActivationDelay: 0,
	})

	// 1. Initial read -> running.
	snap1, err := adapter.GetStatus(context.Background())
	if err != nil || snap1.Status != targets.StatusRunning {
		t.Fatalf("initial snap = (%+v, %v), want running", snap1, err)
	}

	// 2. Unchanged file -> zero-read cache hit, still running.
	snap2, err := adapter.GetStatus(context.Background())
	if err != nil || snap2.Status != targets.StatusRunning {
		t.Fatalf("cached snap = (%+v, %v), want running", snap2, err)
	}

	// 3. Append approval event -> incremental offset read picks it up immediately.
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open append: %v", err)
	}
	_, _ = f.WriteString(`{"type":"tool_call","toolCall":{"name":"ask_custom_permission"},"waitingApproval":true}` + "\n")
	_ = f.Close()

	snap3, err := adapter.GetStatus(context.Background())
	if err != nil || snap3.Status != targets.StatusWaitingApproval {
		t.Fatalf("appended snap = (%+v, %v), want waiting_approval", snap3, err)
	}
}

func TestActionEngineSoak10000Events(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	// Use an in-memory persister during the 10,000-event CPU/concurrency soak so we don't fsync SSD 2,500×.
	eng.SetConfigPersister(func(func(*config.AppConfig)) error { return nil })
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	_ = mgr.SetLockedTarget("antigravity")

	// Disable call slice growth overhead in MockExecutor during 10,000 events?
	// Keep recording HoldKeyDown/HoldKeyUp accurately by checking counts via periodic resets.
	var totalDown, totalUp int
	drainCounts := func() {
		for _, c := range mock.RecordedCalls() {
			switch c.Method {
			case "HoldKeyDown":
				totalDown++
			case "HoldKeyUp":
				totalUp++
			}
		}
		mock.ResetCalls()
	}

	runtime.GC()
	baseGoroutines := runtime.NumGoroutine()

	allStatuses := []targets.AgentStatus{
		targets.StatusIdle,
		targets.StatusRunning,
		targets.StatusWaitingApproval,
		targets.StatusDone,
		targets.StatusError,
		targets.StatusOffline,
	}

	const totalEvents = 10000
	for i := 0; i < totalEvents; i++ {
		switch i % 16 {
		case 0:
			// Flip live target status.
			mgr.UpdateStatus(targets.StatusSnapshot{
				TargetID: "antigravity",
				Status:   allStatuses[(i/16)%len(allStatuses)],
				Source:   "hook",
			})
		case 1:
			// PTT press on Key 1 (when on Layer 0).
			_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown, Simulated: true})
		case 2:
			// Simulate long-press firing while PTT held (must be suppressed cleanly).
			_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureLongPress, Simulated: true})
		case 3:
			// Normal PTT release.
			_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp, Simulated: true})
		case 4:
			// Trailing short_press suppression check.
			_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress, Simulated: true})
		case 5:
			// Key 2 smart_confirm.
			_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
		case 6:
			// Key 3 smart_cancel.
			_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureShortPress})
		case 7:
			// Knob CW scroll.
			_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
		case 8:
			// Knob CCW scroll.
			_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCCW, Gesture: au05.GestureRotateCCW})
		case 9:
			// Start PTT and interrupt it mid-hold via layer switch!
			_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
			_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureLongPress})
		case 10:
			// Layer 1/2 key press.
			_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
		case 11:
			// Start PTT and interrupt via explicit ReleaseActivePTT (disconnect simulation).
			_ = eng.SetActiveLayer(0)
			_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
			eng.ReleaseActivePTT(ctx)
		case 12:
			// Live UI preview resolution under load.
			_ = eng.ResolveLayerKeyPreviews(-1)
		case 13:
			// Toggle follow mode & restore lock.
			_ = eng.ExecuteAction(ctx, "ui", "key3", "long_press", targets.ActionToggleFollowMode, "", nil)
			_ = mgr.SetLockedTarget("antigravity")
		case 14:
			// Hook activity recording.
			eng.RecordHookActivity(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusRunning, Source: "hook"})
		case 15:
			// Cycle layer back to 0.
			_ = eng.SetActiveLayer(0)
		}

		if i%500 == 499 {
			drainCounts()
		}
	}

	eng.ReleaseActivePTT(ctx)
	drainCounts()

	if eng.PTTActive() {
		t.Fatalf("PTTActive() remained true after soak cleanup")
	}
	if totalDown == 0 || totalDown != totalUp {
		t.Fatalf("stuck modifier mismatch: HoldKeyDown=%d HoldKeyUp=%d", totalDown, totalUp)
	}
	if got := len(eng.Activities()); got != maxActivityEntries {
		t.Fatalf("activity ring buffer len = %d, want %d", got, maxActivityEntries)
	}

	runtime.GC()
	time.Sleep(10 * time.Millisecond)
	afterGoroutines := runtime.NumGoroutine()
	t.Logf("10,000-event soak PASS: HoldKeyDown=%d HoldKeyUp=%d activities=%d goroutines=%d->%d",
		totalDown, totalUp, len(eng.Activities()), baseGoroutines, afterGoroutines)
	if afterGoroutines > baseGoroutines+2 {
		t.Fatalf("goroutine leak after 10,000-event soak: baseline=%d after=%d", baseGoroutines, afterGoroutines)
	}
}

func BenchmarkHandleInputEvent(b *testing.B) {
	ctx := context.Background()
	store, _ := config.NewStore(b.TempDir())
	cfg := config.DefaultConfig()
	mockExec := macos.NewMockExecutor()
	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	mockExec.Running["com.google.antigravity"] = true
	mgr := targets.NewTargetManager(store, mockExec)
	mgr.Register(NewAntigravityAdapter(mockExec, &AntigravityOptions{BrainDir: b.TempDir(), ActivationDelay: 0}))
	mgr.ApplyConfig(cfg)
	eng := NewActionEngine(cfg, nil, mgr, mockExec)
	ev := au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = eng.HandleInputEvent(ctx, ev)
		if i&255 == 255 {
			mockExec.ResetCalls()
		}
	}
}

func BenchmarkGlobalForegroundPTTAndScroll(b *testing.B) {
	ctx := context.Background()
	cfg := config.DefaultConfig() // AutoJumpOnKey=false (Global Foreground Mode)
	mockExec := macos.NewMockExecutor()
	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"}
	mgr := targets.NewTargetManager(nil, mockExec)
	mgr.Register(NewAntigravityAdapter(mockExec, &AntigravityOptions{BrainDir: b.TempDir(), ActivationDelay: 0}))
	mgr.ApplyConfig(cfg)
	eng := NewActionEngine(cfg, nil, mgr, mockExec)

	scrollEv := au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = eng.HandleInputEvent(ctx, scrollEv)
		if i&255 == 255 {
			mockExec.ResetCalls()
		}
	}
}

func BenchmarkResolveSmartAction(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = ResolveSmartAction(targets.ActionSmartConfirm, targets.StatusWaitingApproval)
		_ = ResolveSmartAction(targets.ActionSmartCancel, targets.StatusRunning)
	}
}

func BenchmarkResolveKeyPreview(b *testing.B) {
	cfg := config.DefaultConfig()
	mockExec := macos.NewMockExecutor()
	mgr := targets.NewTargetManager(nil, mockExec)
	mgr.Register(NewAntigravityAdapter(mockExec, &AntigravityOptions{BrainDir: b.TempDir(), ActivationDelay: 0}))
	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusWaitingApproval, Source: "hook"})
	eng := NewActionEngine(cfg, nil, mgr, mockExec)

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = eng.ResolveKeyPreview(0, 1)
	}
}

func BenchmarkIncrementalJSONLTail(b *testing.B) {
	brainDir := b.TempDir()
	logDir := filepath.Join(brainDir, "conv-bench", ".system_generated", "logs")
	_ = os.MkdirAll(logDir, 0o755)
	logPath := filepath.Join(logDir, "transcript.jsonl")
	_ = os.WriteFile(logPath, []byte(`{"type":"PreToolUse","toolCall":{"name":"run_command"}}`+"\n"), 0o644)

	mock := macos.NewMockExecutor()
	mock.Running["com.google.antigravity"] = true
	adapter := NewAntigravityAdapter(mock, &AntigravityOptions{
		BrainDir:        brainDir,
		ActivationDelay: 0,
	})
	now := time.Now()
	_, _ = adapter.probeLatestTranscript(now)

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = adapter.probeLatestTranscript(now)
	}
}
