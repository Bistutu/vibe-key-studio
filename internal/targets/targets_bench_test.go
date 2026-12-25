package targets

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
)

func BenchmarkTargetManagerPollOnce(b *testing.B) {
	mock := macos.NewMockExecutor()
	mock.Running["com.google.antigravity"] = true
	mock.Running["com.t3tools.t3code"] = true
	mock.Running["com.todesktop.230313mzl4w4u92"] = true
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}

	mgr := NewTargetManager(nil, mock)
	mgr.Register(NewProfileAdapter(config.ProfileSpec{
		Version: 1, ID: "antigravity", Name: "Antigravity",
		Match: config.MatchRule{BundleIDs: []string{"com.google.antigravity"}},
	}, "builtin", AdapterCaps{}, mock))
	mgr.Register(NewProfileAdapter(config.ProfileSpec{
		Version: 1, ID: "codex", Name: "Codex",
		Match: config.MatchRule{BundleIDs: []string{"com.openai.codex"}},
	}, "builtin", AdapterCaps{}, mock))
	mgr.RegisterBuiltinPresets()

	// Point t3-code probe to a cached fake DB so benchmark measures pure hot-loop overhead.
	if t3, ok := mgr.Get("t3-code"); ok {
		dbPath := filepath.Join(b.TempDir(), "statev2.sqlite")
		_ = os.WriteFile(dbPath, []byte("bench"), 0o644)
		cache := newT3CodeProbeCache(dbPath, "127.0.0.1:3773")
		cache.queryFn = func(_ context.Context, _ string) (StatusSnapshot, bool, bool) {
			return StatusSnapshot{TargetID: "t3-code", Status: StatusIdle, Source: "sqlite", UpdatedAt: time.Now()}, true, false
		}
		cache.tcpProbeFn = func(_ context.Context, _ string, _ time.Duration) bool { return true }
		t3.(*ProfileAdapter).WithStatusProbe(cache.probe)
		t3.(*ProfileAdapter).WithRunningProbe(cache.isServerAlive)
	}
	// Avoid live OpenCode localhost dial during benchmark.
	if oc, ok := mgr.Get("opencode"); ok {
		oc.(*ProfileAdapter).httpAliveTTL = time.Hour
		oc.(*ProfileAdapter).lastHTTPCheck = time.Now()
		oc.(*ProfileAdapter).lastHTTPAlive = false
	}

	ctx := context.Background()
	mgr.PollOnce(ctx)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mgr.PollOnce(ctx)
	}
}

func BenchmarkHandleFrontmostApp(b *testing.B) {
	mock := macos.NewMockExecutor()
	mgr := NewTargetManager(nil, mock)
	mgr.RegisterBuiltinPresets()
	apps := []macos.FrontmostApp{
		{BundleID: "com.t3tools.t3code", Name: "T3 Code (Beta)"},
		{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"},
		{BundleID: "com.apple.finder", Name: "Finder"},
		{BundleID: "dev.vibekey.studio", Name: "Vibe Key Studio"},
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mgr.HandleFrontmostApp(apps[i%len(apps)])
	}
}

func BenchmarkHookServerDispatch(b *testing.B) {
	mock := macos.NewMockExecutor()
	mgr := NewTargetManager(nil, mock)
	mgr.RegisterBuiltinPresets()
	srv := NewHookServer(17865, mgr.UpdateStatus)
	handler := srv.Handler()
	payload := []byte(`{"hook_event_name":"PreToolUse","tool_name":"Bash","session_id":"s-bench"}`)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/hook/claude-code", bytes.NewReader(payload))
		handler.ServeHTTP(rec, req)
	}
}

func BenchmarkT3CodeProbeCacheHit(b *testing.B) {
	dbPath := filepath.Join(b.TempDir(), "statev2.sqlite")
	if err := os.WriteFile(dbPath, []byte("cached-db"), 0o644); err != nil {
		b.Fatalf("write fake db: %v", err)
	}
	cache := newT3CodeProbeCache(dbPath, "127.0.0.1:3773")
	cache.tcpCooldown = time.Hour
	cache.queryFn = func(_ context.Context, _ string) (StatusSnapshot, bool, bool) {
		return StatusSnapshot{TargetID: "t3-code", Status: StatusIdle, Source: "sqlite", UpdatedAt: time.Now()}, true, false
	}
	cache.tcpProbeFn = func(_ context.Context, _ string, _ time.Duration) bool { return true }

	ctx := context.Background()
	cache.probe(ctx, true) // prime cache
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cache.probe(ctx, true)
	}
}

func TestTargetManagerAndHookServerConcurrentSoak5000(t *testing.T) {
	runtime.GC()
	baselineGoroutines := runtime.NumGoroutine()

	store, err := config.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	mock := macos.NewMockExecutor()
	mock.Running["com.t3tools.t3code"] = true
	mock.Running["com.todesktop.230313mzl4w4u92"] = true
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.t3tools.t3code", Name: "T3 Code (Beta)"}

	mgr := NewTargetManager(store, mock)
	mgr.RegisterBuiltinPresets()
	if t3, ok := mgr.Get("t3-code"); ok {
		t3.(*ProfileAdapter).WithStatusProbe(func(_ context.Context, running bool) (StatusSnapshot, bool) {
			if !running {
				return StatusSnapshot{TargetID: "t3-code", Status: StatusOffline, Source: "process", UpdatedAt: time.Now()}, true
			}
			return StatusSnapshot{TargetID: "t3-code", Status: StatusIdle, Source: "process", UpdatedAt: time.Now()}, true
		})
		t3.(*ProfileAdapter).WithRunningProbe(nil)
	}
	if oc, ok := mgr.Get("opencode"); ok {
		oc.(*ProfileAdapter).httpAliveTTL = time.Hour
		oc.(*ProfileAdapter).lastHTTPCheck = time.Now()
		oc.(*ProfileAdapter).lastHTTPAlive = false
	}

	if _, err := mgr.SaveCustomProfile(config.ProfileSpec{
		ID:   "soak-app",
		Name: "Soak App",
		Match: config.MatchRule{
			BundleIDs: []string{"com.example.soak"},
		},
	}); err != nil {
		t.Fatalf("SaveCustomProfile: %v", err)
	}

	srv := NewHookServer(17865, mgr.UpdateStatus)
	handler := srv.Handler()

	const totalRequests = 5000
	const workers = 10
	perWorker := totalRequests / workers

	targets := []string{"claude-code", "antigravity", "codex", "cursor", "t3-code", "soak-app"}
	payloads := []string{
		`{"hook_event_name":"UserPromptSubmit"}`,
		`{"hook_event_name":"PermissionRequest","tool_name":"Bash"}`,
		`{"hook_event_name":"Stop"}`,
		`{"status":"running","detail":"soak"}`,
	}
	frontApps := []macos.FrontmostApp{
		{BundleID: "com.t3tools.t3code", Name: "T3 Code (Beta)"},
		{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"},
		{BundleID: "com.apple.finder", Name: "Finder"},
		{BundleID: "dev.vibekey.studio", Name: "Vibe Key Studio"},
	}

	var completed atomic.Int64
	var badStatus atomic.Int64
	var wg sync.WaitGroup
	ctx := context.Background()

	// 10 concurrent workers hammering HookServer with 5,000 requests total.
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				tid := targets[(workerID+i)%len(targets)]
				body := payloads[(workerID+i)%len(payloads)]
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/v1/hook/"+tid, bytes.NewBufferString(body))
				handler.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					badStatus.Add(1)
				}
				completed.Add(1)
			}
		}(w)
	}

	// Concurrent readers/mutators exercising TargetManager routing, polling & custom profile reads.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 400; i++ {
			mgr.HandleFrontmostApp(frontApps[i%len(frontApps)])
			if i%20 == 0 {
				mgr.PollOnce(ctx)
			}
			_ = mgr.ListTargets(ctx)
			if _, ok := mgr.Get("soak-app"); !ok {
				badStatus.Add(1)
			}
		}
	}()

	wg.Wait()

	if completed.Load() != totalRequests {
		t.Fatalf("expected %d hook requests completed, got %d", totalRequests, completed.Load())
	}
	if badStatus.Load() != 0 {
		t.Fatalf("unexpected non-200 responses or missing target reads: %d", badStatus.Load())
	}

	// Final deterministic webhook check confirms clean post-soak accuracy.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/hook/soak-app",
		bytes.NewBufferString(`{"status":"waiting_approval","detail":"final-soak-check"}`))
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("final hook returned %d", rec.Code)
	}
	finalSnap := mgr.GetStatus("soak-app")
	if finalSnap.Status != StatusWaitingApproval || finalSnap.Detail != "final-soak-check" {
		t.Fatalf("final soak status mismatch: %+v", finalSnap)
	}

	// Verify zero goroutine leaks.
	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	afterGoroutines := runtime.NumGoroutine()
	if afterGoroutines > baselineGoroutines+2 {
		t.Fatalf("goroutine leak detected: baseline=%d after=%d (%s)",
			baselineGoroutines, afterGoroutines, fmt.Sprintf("delta=+%d", afterGoroutines-baselineGoroutines))
	}
}
