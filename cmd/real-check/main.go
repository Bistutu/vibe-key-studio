package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/engine"
	"vibe-key-studio/internal/macos"
	"vibe-key-studio/internal/targets"
)

func main() {
	testActivate := flag.String("test-activate", "", "Optional target ID (e.g. antigravity, codex, t3-code) to test real ActivateApp + AX FocusInputBox probe")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	// Disable NSWorkspace runloop cache in headless CLI mode so FrontmostApp/RunningApps are always fresh.
	macos.SetHeadlessMode(true)
	exec := macos.NewExecutor()

	fmt.Println("=== Vibe Key Studio Real macOS Diagnostic ===")

	// 1. Permissions
	perms := exec.CheckPermissions()
	fmt.Printf("Permissions: accessibility=%v inputMonitoring=%v", perms.Accessibility, perms.InputMonitoring)
	if perms.Details != "" {
		fmt.Printf(" (%s)", perms.Details)
	}
	fmt.Println()

	// 2. Frontmost App + measured latency (warmup + 10-call average)
	front, err := exec.FrontmostApp(ctx)
	if err != nil {
		fmt.Printf("FrontmostApp: ERROR: %v\n", err)
	} else {
		t0 := time.Now()
		for i := 0; i < 10; i++ {
			front, _ = exec.FrontmostApp(ctx)
		}
		avgUS := float64(time.Since(t0).Microseconds()) / 10.0
		fmt.Printf("FrontmostApp: name=%q bundleId=%q pid=%d (avg %.1f µs)\n", front.Name, front.BundleID, front.PID, avgUS)
	}

	// 3. RunningApps single-pass latency
	tRun := time.Now()
	runSnap, runErr := exec.RunningApps(ctx)
	runUS := time.Since(tRun).Microseconds()
	if runErr != nil {
		fmt.Printf("RunningApps: ERROR: %v\n", runErr)
	} else {
		fmt.Printf("RunningApps: guiBundles=%d processes=%d (%d µs / %.2f ms)\n",
			len(runSnap.BundleIDs), len(runSnap.ProcessNames), runUS, float64(runUS)/1000.0)
	}

	// 4. Target detection (real process/bundle checks)
	cfg := config.DefaultConfig()
	mgr := targets.NewTargetManager(nil, exec)
	agy := engine.NewAntigravityAdapter(exec, nil)
	codex := engine.NewCodexAdapter(exec, nil)
	mgr.Register(agy)
	mgr.Register(codex)
	mgr.RegisterBuiltinPresets()
	mgr.ApplyConfig(cfg)
	tPoll := time.Now()
	mgr.PollOnce(ctx)
	pollMS := float64(time.Since(tPoll).Microseconds()) / 1000.0

	fmt.Printf("\n--- Built-in AI Targets (Real Live Detection, PollOnce=%.2f ms) ---\n", pollMS)
	for _, info := range mgr.ListTargets(ctx) {
		fmt.Printf("  %-15s running=%-5v frontmost=%-5v active=%-5v status=%-16s source=%-8s bundles=%v\n",
			info.ID, info.Running, info.Frontmost, info.Active, info.Status.Status, info.Status.Source, info.BundleIDs)
	}
	fmt.Printf("Active target after PollOnce (routing=%s): %s\n", mgr.RoutingMode(), mgr.ActiveTargetID())

	// 5. Local CLIs
	fmt.Println("\n--- Local CLIs ---")
	fmt.Printf("  agy CLI:   %q\n", agy.DetectCLI())
	fmt.Printf("  codex CLI: %q\n", codex.DetectCLI())

	// 6. Doubao Input Source lookup via Carbon TIS
	fmt.Println("\n--- macOS Input Sources (Carbon TIS) ---")
	sources := exec.ListInputSourceIDs()
	doubaoFound := false
	for _, id := range sources {
		if strings.Contains(strings.ToLower(id), "doubao") {
			doubaoFound = true
			fmt.Printf("  FOUND Doubao input source: %s\n", id)
		}
	}
	fmt.Printf("  Total input sources=%d, doubaoFound=%v\n", len(sources), doubaoFound)

	// 7. Optional real window activation + AX FocusInputBox probe
	if targetID := strings.TrimSpace(*testActivate); targetID != "" {
		fmt.Printf("\n--- Live Activate & FocusInputBox Probe (%s) ---\n", targetID)
		adapter, ok := mgr.Get(targetID)
		if !ok {
			fmt.Fprintf(os.Stderr, "Unknown target %q\n", targetID)
			os.Exit(1)
		}
		rule := adapter.MatchRule()
		bundleID := ""
		if len(rule.BundleIDs) > 0 {
			bundleID = rule.BundleIDs[0]
		}
		start := time.Now()
		actErr := exec.ActivateApp(ctx, bundleID, adapter.Name())
		elapsed := time.Since(start)
		afterFront, _ := exec.FrontmostApp(ctx)
		fmt.Printf("  ActivateApp(bundle=%q, name=%q): err=%v elapsed=%dms frontmostAfter=%q(%q)\n",
			bundleID, adapter.Name(), actErr, elapsed.Milliseconds(), afterFront.Name, afterFront.BundleID)

		var hint []string
		if hp, ok := adapter.(targets.FocusInputHintProvider); ok {
			hint = hp.FocusInputShortcut()
		}
		fres, ferr := exec.FocusInputBox(ctx, bundleID, hint)
		fmt.Printf("  FocusInputBox(hint=%v): result=%+v err=%v\n", hint, fres, ferr)
	}
}
