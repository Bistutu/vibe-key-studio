package engine

import (
	"context"
	"fmt"
	"strings"

	"vibe-key-studio/internal/macos"
	"vibe-key-studio/internal/targets"
)

// isValidFrontmostApp 判断前台应用信息是否包含有效的 BundleID 或名称。
func isValidFrontmostApp(app macos.FrontmostApp) bool {
	return strings.TrimSpace(app.BundleID) != "" || strings.TrimSpace(app.Name) != ""
}

// isVibeKeyStudioApp 判断前台应用是否为 Vibe Key Studio 自身窗口。
func isVibeKeyStudioApp(app macos.FrontmostApp) bool {
	return strings.EqualFold(strings.TrimSpace(app.BundleID), "dev.vibekey.studio") ||
		strings.EqualFold(strings.TrimSpace(app.Name), "Vibe Key Studio")
}

// sameFrontmostApp 比较两个前台应用信息是否指向同一 macOS 应用。
func sameFrontmostApp(a, b macos.FrontmostApp) bool {
	// Step 1: 优先按 BundleID 忽略大小写比对，缺失时退回进程名比对。
	ab := strings.TrimSpace(a.BundleID)
	bb := strings.TrimSpace(b.BundleID)
	if ab != "" && bb != "" {
		return strings.EqualFold(ab, bb)
	}
	an := strings.TrimSpace(a.Name)
	bn := strings.TrimSpace(b.Name)
	if an != "" && bn != "" {
		return strings.EqualFold(an, bn)
	}
	return false
}

// adapterMatchesFrontmost 判断给定适配器规则是否匹配当前前台应用。
func adapterMatchesFrontmost(adapter targets.TargetAdapter, front macos.FrontmostApp) bool {
	// Step 1: 优先匹配 BundleID，再匹配进程名。
	if adapter == nil || !isValidFrontmostApp(front) {
		return false
	}
	rule := adapter.MatchRule()
	if fb := strings.TrimSpace(front.BundleID); fb != "" {
		for _, bid := range rule.BundleIDs {
			if strings.EqualFold(strings.TrimSpace(bid), fb) {
				return true
			}
		}
	}
	if fn := strings.TrimSpace(front.Name); fn != "" {
		for _, proc := range rule.ProcessNames {
			if strings.EqualFold(strings.TrimSpace(proc), fn) {
				return true
			}
		}
	}
	return false
}

// isFrontmostAppRunning 检测候选切回应用当前是否仍在运行。
func (e *ActionEngine) isFrontmostAppRunning(ctx context.Context, app macos.FrontmostApp) bool {
	// Step 1: 构造 BundleID 与进程名过滤条件并询问执行器。
	if e.exec == nil || !isValidFrontmostApp(app) {
		return false
	}
	var bids, procs []string
	if b := strings.TrimSpace(app.BundleID); b != "" {
		bids = []string{b}
	}
	if n := strings.TrimSpace(app.Name); n != "" {
		procs = []string{n}
	}
	running, err := e.exec.IsAppRunning(ctx, bids, procs)
	return err == nil && running
}

// executeFocusToggle 实现 ActionFocus 的“显示目标 / 再次按下切回上一应用”往返切换逻辑。
func (e *ActionEngine) executeFocusToggle(ctx context.Context, adapter targets.TargetAdapter, params map[string]any) (string, error) {
	// Step 1: 无 macOS 执行器时直接委托适配器聚焦。
	if e.exec == nil {
		if err := adapter.ExecuteAction(ctx, targets.ActionFocus, params); err != nil {
			return "", err
		}
		return fmt.Sprintf("已显示「%s」", adapter.Name()), nil
	}

	// Step 2: 若目标已在前景则切回上一非 Studio 应用（或隐藏当前应用）。
	frontmost, fmErr := e.exec.FrontmostApp(ctx)
	if fmErr == nil && adapterMatchesFrontmost(adapter, frontmost) {
		return e.toggleBackFromTarget(ctx, adapter, frontmost)
	}

	// Step 3: 目标不在前景时记录当前来源应用并激活目标窗口。
	if fmErr == nil && isValidFrontmostApp(frontmost) && !isVibeKeyStudioApp(frontmost) {
		e.recordPreFocusApp(ctx, adapter.ID(), frontmost)
	}
	if err := adapter.ExecuteAction(ctx, targets.ActionFocus, params); err != nil {
		return "", err
	}
	return fmt.Sprintf("已显示「%s」", adapter.Name()), nil
}

// toggleBackFromTarget 在目标应用已在前景时按候选优先级切回上一应用，否则隐藏目标窗口。
func (e *ActionEngine) toggleBackFromTarget(ctx context.Context, adapter targets.TargetAdapter, frontmost macos.FrontmostApp) (string, error) {
	// Step 1: 收集按优先级排序的切回候选应用列表（永不切回 Vibe Key Studio）。
	e.mu.RLock()
	prev := e.lastFocusReturn[adapter.ID()]
	engineLastNonTarget := e.lastNonTargetApp
	mgr := e.targetMgr
	e.mu.RUnlock()

	var mgrLastNonTarget macos.FrontmostApp
	if mgr != nil {
		mgrLastNonTarget = mgr.LastNonTargetApp()
	}

	// Step 2: 依次尝试激活仍在运行的候选应用，均不可用时调用 HideApp 交由系统回切。
	candidates := []macos.FrontmostApp{prev, mgrLastNonTarget, engineLastNonTarget}
	for _, cand := range candidates {
		if !isValidFrontmostApp(cand) || isVibeKeyStudioApp(cand) || sameFrontmostApp(cand, frontmost) {
			continue
		}
		if !e.isFrontmostAppRunning(ctx, cand) {
			continue
		}
		if err := e.exec.ActivateApp(ctx, cand.BundleID, cand.Name); err == nil {
			display := strings.TrimSpace(cand.Name)
			if display == "" {
				display = strings.TrimSpace(cand.BundleID)
			}
			return fmt.Sprintf("已切回「%s」", display), nil
		}
	}

	if err := e.exec.HideApp(ctx, frontmost.BundleID, frontmost.Name); err != nil {
		return "", err
	}
	return fmt.Sprintf("已隐藏「%s」并切回上一应用", adapter.Name()), nil
}

// recordPreFocusApp 记录切往目标应用前的前景来源应用，供后续切回使用。
func (e *ActionEngine) recordPreFocusApp(ctx context.Context, targetID string, frontmost macos.FrontmostApp) {
	// Step 1: 判断当前前景应用是否属于已启用的 AI 目标应用。
	isTargetApp := false
	if e.targetMgr != nil {
		for _, info := range e.targetMgr.ListTargets(ctx) {
			if !info.Enabled {
				continue
			}
			if a, ok := e.targetMgr.Get(info.ID); ok && adapterMatchesFrontmost(a, frontmost) {
				isTargetApp = true
				break
			}
		}
	}
	// Step 2: 写入按目标记录的返回点以及全局最近非目标应用。
	e.mu.Lock()
	e.lastFocusReturn[targetID] = frontmost
	if !isTargetApp {
		e.lastNonTargetApp = frontmost
	}
	e.mu.Unlock()
}
