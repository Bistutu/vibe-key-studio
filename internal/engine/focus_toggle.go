package engine

import (
	"context"
	"fmt"
	"strings"

	"keymote/internal/macos"
	"keymote/internal/targets"
)

// isValidFrontmostApp 判断前台应用信息是否包含有效的 BundleID 或名称。
func isValidFrontmostApp(app macos.FrontmostApp) bool {
	return strings.TrimSpace(app.BundleID) != "" || strings.TrimSpace(app.Name) != ""
}

// isKeymoteApp 判断前台应用是否为 Keymote 自身窗口。
func isKeymoteApp(app macos.FrontmostApp) bool {
	return strings.EqualFold(strings.TrimSpace(app.BundleID), "dev.keymote.app") ||
		strings.EqualFold(strings.TrimSpace(app.Name), "Keymote")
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

// liveFrontmostProvider 由支持绕过事件缓存实时查询当前前景应用的执行器可选实现。
type liveFrontmostProvider interface {
	FrontmostAppLive(ctx context.Context) (macos.FrontmostApp, error)
}

// queryLiveFrontmost 优先绕过事件缓存实时读取前景应用，防止旋钮第二次按下命中过期缓存。
func (e *ActionEngine) queryLiveFrontmost(ctx context.Context) (macos.FrontmostApp, error) {
	// Step 1: 执行器支持实时查询时直接调用，否则回退标准 FrontmostApp 接口。
	if live, ok := e.exec.(liveFrontmostProvider); ok {
		return live.FrontmostAppLive(ctx)
	}
	return e.exec.FrontmostApp(ctx)
}

// frontmostDisplayName 返回用于活动流提示的应用展示名，缺失时回退 BundleID。
func frontmostDisplayName(app macos.FrontmostApp) string {
	if name := strings.TrimSpace(app.Name); name != "" {
		return name
	}
	return strings.TrimSpace(app.BundleID)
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

	// Step 2: 实时查询当前前景应用，若目标已在前景则执行切回逻辑。
	frontmost, fmErr := e.queryLiveFrontmost(ctx)
	if fmErr == nil && adapterMatchesFrontmost(adapter, frontmost) {
		return e.toggleBackFromTarget(ctx, adapter, frontmost)
	}

	// Step 3: 目标不在前景时记录确切来源（含 Keymote 供全屏兜底）及非 Keymote 返回点，随后激活目标窗口。
	if fmErr == nil && isValidFrontmostApp(frontmost) {
		e.mu.Lock()
		e.lastFocusOrigin[adapter.ID()] = frontmost
		e.mu.Unlock()
		if !isKeymoteApp(frontmost) {
			e.recordPreFocusApp(ctx, adapter.ID(), frontmost)
		}
	}
	if err := adapter.ExecuteAction(ctx, targets.ActionFocus, params); err != nil {
		return "", err
	}
	return fmt.Sprintf("已显示「%s」", adapter.Name()), nil
}

// toggleBackFromTarget 在目标应用已在前景时按优先级切回上一应用，失败时验证隐藏并兜底逃逸全屏。
func (e *ActionEngine) toggleBackFromTarget(ctx context.Context, adapter targets.TargetAdapter, frontmost macos.FrontmostApp) (string, error) {
	// Step 1: 收集按优先级排序的非 Keymote 切回候选以及全屏逃逸起点。
	e.mu.RLock()
	prev := e.lastFocusReturn[adapter.ID()]
	origin := e.lastFocusOrigin[adapter.ID()]
	engineLastNonTarget := e.lastNonTargetApp
	mgr := e.targetMgr
	e.mu.RUnlock()

	var mgrLastPrev, mgrLastNonTarget macos.FrontmostApp
	if mgr != nil {
		mgrLastPrev = mgr.LastPreviousApp()
		mgrLastNonTarget = mgr.LastNonTargetApp()
	}

	// Step 2: 依次尝试激活仍在运行的非 Keymote 候选（返回点 -> 上一应用 -> 非目标应用）。
	candidates := []macos.FrontmostApp{prev, mgrLastPrev, mgrLastNonTarget, engineLastNonTarget}
	for _, cand := range candidates {
		if !isValidFrontmostApp(cand) || isKeymoteApp(cand) || sameFrontmostApp(cand, frontmost) {
			continue
		}
		if !e.isFrontmostAppRunning(ctx, cand) {
			continue
		}
		if err := e.exec.ActivateApp(ctx, cand.BundleID, cand.Name); err == nil {
			return fmt.Sprintf("已切回「%s」", frontmostDisplayName(cand)), nil
		}
	}

	// Step 3: 无可用候选时调用带验证的 HideApp 交由系统回切；若隐藏失败（如全屏）则走兜底逃逸。
	hideErr := e.exec.HideApp(ctx, frontmost.BundleID, frontmost.Name)
	if hideErr == nil {
		return fmt.Sprintf("已隐藏「%s」并切回上一应用", adapter.Name()), nil
	}
	return e.escapeFailedHideToggleBack(ctx, origin, frontmost, hideErr)
}

// escapeFailedHideToggleBack 在 HideApp 无法切离前台（例如全屏空间）时依次切回初始来源应用或 Finder。
func (e *ActionEngine) escapeFailedHideToggleBack(ctx context.Context, origin, frontmost macos.FrontmostApp, hideErr error) (string, error) {
	// Step 1: 优先切回第一次按下时的初始来源应用（允许包含 Keymote），前提是仍在运行且非当前应用。
	if isValidFrontmostApp(origin) && !sameFrontmostApp(origin, frontmost) && e.isFrontmostAppRunning(ctx, origin) {
		if err := e.exec.ActivateApp(ctx, origin.BundleID, origin.Name); err == nil {
			return fmt.Sprintf("已切回「%s」", frontmostDisplayName(origin)), nil
		}
	}
	// Step 2: 最终兜底切回 Finder，避免旋钮第二次按下静默无反应。
	finder := macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"}
	if !sameFrontmostApp(finder, frontmost) {
		if err := e.exec.ActivateApp(ctx, finder.BundleID, finder.Name); err == nil {
			return "已切回「Finder」", nil
		}
	}
	return "", hideErr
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
