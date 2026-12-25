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
