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

// main 运行真实 macOS 诊断工具，依次检查权限、前景应用、AI 目标探测、输入源及可选窗口激活。
func main() {
	// Step 1: 解析命令行参数并初始化无头模式执行器。
	testActivate := flag.String("test-activate", "", "Optional target ID (e.g. antigravity, codex, t3-code) to test real ActivateApp + AX FocusInputBox probe")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	macos.SetHeadlessMode(true)
	exec := macos.NewExecutor()

	// Step 2: 打印权限、前景应用与运行中应用延迟。
	fmt.Println("=== Vibe Key Studio Real macOS Diagnostic ===")
	printPermissionsAndApps(ctx, exec)

	// Step 3: 探测内置 AI 目标、本地 CLI 以及 macOS 输入源。
	mgr := printTargetsAndCLIs(ctx, exec)
	printInputSources(exec)

	// Step 4: 若指定了目标 ID，则执行真实窗口激活与输入框聚焦探测。
	if targetID := strings.TrimSpace(*testActivate); targetID != "" {
		runLiveActivateProbe(ctx, exec, mgr, targetID)
	}
}

// printPermissionsAndApps 输出当前 macOS 权限状态、前景应用延迟以及运行应用扫描耗时。
func printPermissionsAndApps(ctx context.Context, exec macos.Executor) {
	// Step 1: 检查辅助功能与输入监控权限。
	perms := exec.CheckPermissions()
	fmt.Printf("Permissions: accessibility=%v inputMonitoring=%v", perms.Accessibility, perms.InputMonitoring)
	if perms.Details != "" {
		fmt.Printf(" (%s)", perms.Details)
	}
	fmt.Println()

	// Step 2: 测量 FrontmostApp 10 次查询平均延迟。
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

	// Step 3: 测量单次 RunningApps 扫描耗时。
	tRun := time.Now()
	runSnap, runErr := exec.RunningApps(ctx)
	runUS := time.Since(tRun).Microseconds()
	if runErr != nil {
		fmt.Printf("RunningApps: ERROR: %v\n", runErr)
	} else {
		fmt.Printf("RunningApps: guiBundles=%d processes=%d (%d µs / %.2f ms)\n",
			len(runSnap.BundleIDs), len(runSnap.ProcessNames), runUS, float64(runUS)/1000.0)
	}
}

// printTargetsAndCLIs 注册内置 AI 目标并打印实时进程探测与本地 CLI 检测结果。
func printTargetsAndCLIs(ctx context.Context, exec macos.Executor) *targets.TargetManager {
	// Step 1: 注册内置适配器并执行一次全量状态轮询。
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

	// Step 2: 打印全部内置目标的运行状态与路由结果。
	fmt.Printf("\n--- Built-in AI Targets (Real Live Detection, PollOnce=%.2f ms) ---\n", pollMS)
	for _, info := range mgr.ListTargets(ctx) {
		fmt.Printf("  %-15s running=%-5v frontmost=%-5v active=%-5v status=%-16s source=%-8s bundles=%v\n",
			info.ID, info.Running, info.Frontmost, info.Active, info.Status.Status, info.Status.Source, info.BundleIDs)
	}
	fmt.Printf("Active target after PollOnce (routing=%s): %s\n", mgr.RoutingMode(), mgr.ActiveTargetID())

	// Step 3: 输出本地 CLI 工具路径探测结果。
	fmt.Println("\n--- Local CLIs ---")
	fmt.Printf("  agy CLI:   %q\n", agy.DetectCLI())
	fmt.Printf("  codex CLI: %q\n", codex.DetectCLI())
	return mgr
}

// printInputSources 通过 Carbon TIS 枚举当前启用的 macOS 输入源并检查豆包输入法。
func printInputSources(exec macos.Executor) {
	// Step 1: 查询已启用的输入源列表并筛查豆包输入法。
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
}

// runLiveActivateProbe 对指定目标执行真实的窗口激活与三层输入框聚焦测试。
func runLiveActivateProbe(ctx context.Context, exec macos.Executor, mgr *targets.TargetManager, targetID string) {
	// Step 1: 查找目标适配器并提取主 Bundle ID。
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

	// Step 2: 激活目标应用并测量窗口切换耗时。
	start := time.Now()
	actErr := exec.ActivateApp(ctx, bundleID, adapter.Name())
	elapsed := time.Since(start)
	afterFront, _ := exec.FrontmostApp(ctx)
	fmt.Printf("  ActivateApp(bundle=%q, name=%q): err=%v elapsed=%dms frontmostAfter=%q(%q)\n",
		bundleID, adapter.Name(), actErr, elapsed.Milliseconds(), afterFront.Name, afterFront.BundleID)

	// Step 3: 尝试通过原生快捷键提示与 AX 树聚焦输入框。
	var hint []string
	if hp, ok := adapter.(targets.FocusInputHintProvider); ok {
		hint = hp.FocusInputShortcut()
	}
	fres, ferr := exec.FocusInputBox(ctx, bundleID, hint)
	fmt.Printf("  FocusInputBox(hint=%v): result=%+v err=%v\n", hint, fres, ferr)
}
