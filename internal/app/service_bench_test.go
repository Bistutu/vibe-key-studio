package app

import (
	"context"
	"testing"
	"time"

	"vibe-key-studio/internal/au05"
	"vibe-key-studio/internal/engine"
	"vibe-key-studio/internal/macos"
)

func newBenchStudioService(b *testing.B) *StudioService {
	b.Helper()
	tmpDir := b.TempDir()
	mockExec := macos.NewMockExecutor()
	mockExec.Permissions = macos.PermissionStatus{
		Accessibility:   true,
		InputMonitoring: true,
	}
	mockExec.Frontmost = macos.FrontmostApp{
		BundleID: "com.google.antigravity",
		Name:     "Antigravity",
	}

	svc, err := NewStudioService(ServiceOptions{
		Version:          "0.1.0-bench",
		ConfigDir:        tmpDir,
		HookHomeDir:      tmpDir,
		HookPort:         0,
		Executor:         mockExec,
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
		EmitMyGoEvents:   false,
		AntigravityOpts:  &engine.AntigravityOptions{BrainDir: tmpDir, ActivationDelay: 0},
		CodexOpts:        &engine.CodexOptions{SessionsDir: tmpDir, BridgeURL: "-", ActivationDelay: 0},
	})
	if err != nil {
		b.Fatalf("NewStudioService: %v", err)
	}
	if err := StartService(svc, context.Background()); err != nil {
		b.Fatalf("StartService: %v", err)
	}
	b.Cleanup(func() {
		_ = CloseService(svc)
	})
	return svc
}

func BenchmarkGetSnapshot(b *testing.B) {
	svc := newBenchStudioService(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = svc.GetSnapshot()
	}
}

func BenchmarkBroadcastDirtyCheckSkip(b *testing.B) {
	svc := newBenchStudioService(b)
	emitted := 0
	unsub := SubscribeState(svc, func(StudioState) {
		emitted++
	})
	defer unsub()

	// Allow initial async VirtualTransport telemetry refresh to settle, then prime broadcast state once.
	time.Sleep(30 * time.Millisecond)
	svc.broadcastState()
	emitted = 0

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if svc.broadcastState() {
			b.Fatal("expected idle broadcastState to skip unchanged snapshot")
		}
	}
	if emitted != 0 {
		b.Fatalf("expected 0 emitted broadcasts while idle, got %d", emitted)
	}
}

func BenchmarkBroadcastHiddenWindowSkip(b *testing.B) {
	svc := newBenchStudioService(b)
	SetWindowVisible(svc, false)
	svc.broadcastState() // settle initial rev

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if svc.broadcastState() {
			b.Fatal("expected hidden window broadcastState to skip full snapshot")
		}
	}
}
