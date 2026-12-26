//go:build darwin

package macos

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// evaluateEditableAX 根据角色、子角色、AXEditable 及可写状态判断 AX 节点是否为可编辑输入框。
func evaluateEditableAX(role, subrole string, hasEditable, editable, valueSettable, valueKnown, selSettable, selKnown bool) bool {
	// Step 1: 过滤搜索框及非文本输入角色。
	if subrole == "AXSearchField" {
		return false
	}
	switch role {
	case "AXTextArea", "AXTextField", "AXComboBox":
	default:
		return false
	}

	// Step 2: 优先采信 AXEditable（适配 Electron contenteditable），否则依据可写属性保守判定。
	if hasEditable {
		return editable
	}
	if (valueKnown && valueSettable) || (selKnown && selSettable) {
		return true
	}
	if valueKnown && !valueSettable && (!selKnown || !selSettable) {
		return false
	}
	if selKnown && !selSettable && !valueKnown {
		return false
	}
	return true
}

// isEditableAXElement 读取 AX 节点属性并判定其是否为可编辑的聊天输入框。
func isEditableAXElement(elem uintptr) bool {
	// Step 1: 先检查角色与搜索框子角色，快速排除容器节点。
	role := darwinLib.axStringAttr(elem, "AXRole")
	subrole := darwinLib.axStringAttr(elem, "AXSubrole")
	if subrole == "AXSearchField" {
		return false
	}
	switch role {
	case "AXTextArea", "AXTextField", "AXComboBox":
	default:
		return false
	}

	// Step 2: 优先查询 AXEditable，缺失时回退检查 AXValue 与 AXSelectedText 可写性。
	editable, hasEditable := darwinLib.axBoolAttr(elem, "AXEditable")
	if hasEditable {
		return editable
	}
	valSet, valKnown := darwinLib.axIsAttrSettable(elem, "AXValue")
	selSet, selKnown := darwinLib.axIsAttrSettable(elem, "AXSelectedText")
	return evaluateEditableAX(role, subrole, false, false, valSet, valKnown, selSet, selKnown)
}

// isFocusedElementEditable 检查当前焦点控件是否可编辑，当 axApp 已返回焦点元素时跳过重复的系统级查询。
func (e *DarwinExecutor) isFocusedElementEditable(axApp uintptr) bool {
	// Step 1: 优先通过目标应用的 AXUIElement 查询焦点控件，有结果则直接判定。
	if axApp != 0 {
		if focused, ok := darwinLib.axCopyAttr(axApp, "AXFocusedUIElement"); ok {
			defer darwinLib.cfRelease(focused)
			return isEditableAXElement(focused)
		}
	}

	// Step 2: 仅当应用级句柄缺失或未返回焦点控件时，回退查询系统级焦点元素。
	sysWide := darwinLib.axUIElementCreateSystemWide()
	if sysWide == 0 {
		return false
	}
	defer darwinLib.cfRelease(sysWide)
	focused, ok := darwinLib.axCopyAttr(sysWide, "AXFocusedUIElement")
	if !ok {
		return false
	}
	defer darwinLib.cfRelease(focused)
	return isEditableAXElement(focused)
}

// clickAndRestore 在指定坐标执行左键单击聚焦，随后将鼠标指针平滑还原到原位。
func (e *DarwinExecutor) clickAndRestore(x, y float64) {
	// Step 1: 记录点击前的当前鼠标坐标。
	var origPt cgPoint
	hasOrig := false
	if curEv := darwinLib.cgEventCreate(0); curEv != 0 {
		origPt = darwinLib.cgEventGetLocation(curEv)
		darwinLib.cfRelease(curEv)
		hasOrig = true
	}

	// Step 2: 在目标坐标投递左键按下与抬起事件。
	targetPt := cgPoint{X: x, Y: y}
	if down := darwinLib.cgEventCreateMouseEvent(0, kCGEventLeftMouseDown, targetPt, kCGMouseButtonLeft); down != 0 {
		darwinLib.cgEventPost(kCGHIDEventTap, down)
		darwinLib.cfRelease(down)
	}
	if up := darwinLib.cgEventCreateMouseEvent(0, kCGEventLeftMouseUp, targetPt, kCGMouseButtonLeft); up != 0 {
		darwinLib.cgEventPost(kCGHIDEventTap, up)
		darwinLib.cfRelease(up)
	}

	// Step 3: 将鼠标光标移回原位并刷新光标关联。
	if hasOrig {
		_ = darwinLib.cgWarpMouseCursorPosition(origPt)
		if darwinLib.cgAssociateMouseAndMouseCursorPosition != nil {
			_ = darwinLib.cgAssociateMouseAndMouseCursorPosition(1)
		}
		if mv := darwinLib.cgEventCreateMouseEvent(0, kCGEventMouseMoved, origPt, kCGMouseButtonLeft); mv != 0 {
			darwinLib.cgEventPost(kCGHIDEventTap, mv)
			darwinLib.cfRelease(mv)
		}
	}
}

// markManualAXEnabled 记录已开启 AXManualAccessibility 的进程 PID，并控制缓存上限。
func markManualAXEnabled(pid int) {
	manualAXEnabledMu.Lock()
	if len(manualAXEnabled) >= maxManualAXCache {
		manualAXEnabled = make(map[int]bool, maxManualAXCache)
	}
	manualAXEnabled[pid] = true
	manualAXEnabledMu.Unlock()
}

type composerCacheKey struct {
	pid      int
	bundleID string
	winW     int
	winH     int
}

type composerCacheEntry struct {
	relX      float64
	relY      float64
	expiresAt time.Time
}

type composerCoordCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	maxSize int
	entries map[composerCacheKey]composerCacheEntry
}

// newComposerCoordCache 创建按 (pid, bundleID, winSz) 索引的输入框相对坐标缓存。
func newComposerCoordCache(ttl time.Duration, maxSize int) *composerCoordCache {
	return &composerCoordCache{
		ttl:     ttl,
		maxSize: maxSize,
		entries: make(map[composerCacheKey]composerCacheEntry, 16),
	}
}

// get 查询指定进程与窗口尺寸下尚未过期的输入框相对坐标。
func (c *composerCoordCache) get(pid int, bundleID string, winSz cgSize, now time.Time) (float64, float64, bool) {
	// Step 1: 组装规范化缓存键并检查条目是否过期。
	key := composerCacheKey{
		pid:      pid,
		bundleID: strings.ToLower(strings.TrimSpace(bundleID)),
		winW:     int(math.Round(winSz.W)),
		winH:     int(math.Round(winSz.H)),
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ent, ok := c.entries[key]
	if !ok {
		return 0, 0, false
	}
	if !now.Before(ent.expiresAt) {
		delete(c.entries, key)
		return 0, 0, false
	}
	return ent.relX, ent.relY, true
}

// set 写入输入框相对坐标并在容量超限时清理过期条目。
func (c *composerCoordCache) set(pid int, bundleID string, winSz cgSize, relX, relY float64, now time.Time) {
	// Step 1: 规范化缓存键，超限时先淘汰过期项再写入新坐标。
	key := composerCacheKey{
		pid:      pid,
		bundleID: strings.ToLower(strings.TrimSpace(bundleID)),
		winW:     int(math.Round(winSz.W)),
		winH:     int(math.Round(winSz.H)),
	}
	c.mu.Lock()
	if len(c.entries) >= c.maxSize {
		for k, v := range c.entries {
			if !now.Before(v.expiresAt) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= c.maxSize {
			clear(c.entries)
		}
	}
	c.entries[key] = composerCacheEntry{
		relX:      relX,
		relY:      relY,
		expiresAt: now.Add(c.ttl),
	}
	c.mu.Unlock()
}

// invalidate 清除指定进程及可选 Bundle ID 对应的输入框坐标缓存。
func (c *composerCoordCache) invalidate(pid int, bundleID string) {
	// Step 1: 在互斥锁下遍历并删除匹配进程和 Bundle ID 的缓存项。
	norm := strings.ToLower(strings.TrimSpace(bundleID))
	c.mu.Lock()
	for k := range c.entries {
		if k.pid == pid && (norm == "" || k.bundleID == norm) {
			delete(c.entries, k)
		}
	}
	c.mu.Unlock()
}

// invalidatePID 清除已退出进程的全部输入框坐标缓存。
func (c *composerCoordCache) invalidatePID(pid int) {
	c.mu.Lock()
	for k := range c.entries {
		if k.pid == pid {
			delete(c.entries, k)
		}
	}
	c.mu.Unlock()
}

// FocusInputBox 执行三层聊天输入框聚焦管线：Tier 0 零延迟已有焦点 -> Tier 1 应用快捷键 -> Tier 2 缓存/有界 AX 遍历。
func (e *DarwinExecutor) FocusInputBox(ctx context.Context, bundleID string, fallbackShortcut []string) (FocusInputResult, error) {
	// Step 1: 校验框架、辅助功能权限与当前前景应用匹配度，终端应用直接返回。
	if err := darwinLib.load(); err != nil {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: err.Error()}, nil
	}
	if darwinLib.axIsProcessTrusted() == 0 {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: "accessibility permission required"}, nil
	}
	front, _ := e.FrontmostApp(ctx)
	if b := strings.TrimSpace(bundleID); b != "" && !strings.EqualFold(strings.TrimSpace(front.BundleID), b) {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: fmt.Sprintf("target %s not frontmost (front=%s)", b, front.BundleID)}, nil
	}
	if IsTerminalBundleID(front.BundleID) {
		return FocusInputResult{Focused: true, Method: "terminal", Detail: front.BundleID}, nil
	}

	// Step 2: 创建应用级 AX 句柄，优先执行 Tier 0 已有焦点检测与 Tier 1 原生聚焦快捷键。
	var axApp uintptr
	if front.PID > 0 {
		axApp = darwinLib.axUIElementCreateApplication(int32(front.PID))
		if axApp != 0 {
			defer darwinLib.cfRelease(axApp)
			if darwinLib.axUIElementSetMessagingTimeout != nil {
				_ = darwinLib.axUIElementSetMessagingTimeout(axApp, axIPCTimeoutSec)
			}
		}
	}
	if e.isFocusedElementEditable(axApp) {
		return FocusInputResult{Focused: true, Method: "already_focused", Detail: front.BundleID}, nil
	}
	if res, ok := e.tryFocusInputTier1Shortcut(ctx, axApp, fallbackShortcut); ok {
		return res, nil
	}

	// Step 3: 回退至 Tier 2（开启 Electron AXManualAccessibility + 缓存点击或有界 BFS 查找）。
	return e.focusInputTier2AX(ctx, front, axApp), nil
}

// tryFocusInputTier1Shortcut 尝试通过目标应用原生聚焦快捷键定位输入框并验证可编辑性。
func (e *DarwinExecutor) tryFocusInputTier1Shortcut(ctx context.Context, axApp uintptr, shortcut []string) (FocusInputResult, bool) {
	// Step 1: 若配置了快捷键，发送后等待 40ms 并复检当前焦点是否可编辑。
	if len(shortcut) == 0 {
		return FocusInputResult{}, false
	}
	if err := e.SendShortcut(ctx, shortcut); err != nil {
		return FocusInputResult{}, false
	}
	select {
	case <-ctx.Done():
		return FocusInputResult{Focused: false, Method: "fallback", Detail: "canceled"}, true
	case <-time.After(40 * time.Millisecond):
	}
	if e.isFocusedElementEditable(axApp) {
		return FocusInputResult{Focused: true, Method: "shortcut", Detail: strings.Join(shortcut, "+")}, true
	}
	return FocusInputResult{}, false
}

// focusInputTier2AX 在 Tier 2 中开启 Electron 辅助树，优先复用缓存输入框坐标，未命中时执行有界 BFS 定位。
func (e *DarwinExecutor) focusInputTier2AX(ctx context.Context, front FrontmostApp, axApp uintptr) FocusInputResult {
	// Step 1: 确保应用句柄有效并为 Electron 应用按需开启 AXManualAccessibility。
	if axApp == 0 {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: "no frontmost PID"}
	}
	if err := ensureManualAXEnabled(ctx, front.PID, axApp); err != nil {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: "canceled"}
	}

	// Step 2: 获取聚焦窗口矩形并优先命中 60 秒相对坐标缓存，跳过 400 节点遍历。
	win, ok := darwinLib.axCopyAttr(axApp, "AXFocusedWindow")
	if !ok {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: "no focused window"}
	}
	defer darwinLib.cfRelease(win)

	winPt, winSz, hasWinRect := darwinLib.axRect(win)
	if hasWinRect {
		if res, hit := e.tryFocusInputCached(ctx, front, axApp, winPt, winSz); hit {
			return res
		}
	}

	// Step 3: 缓存未命中时执行有界 BFS 查找底部最宽输入框，更新缓存并聚焦。
	return e.focusComposerFromBFS(ctx, front, axApp, win, winPt, winSz, hasWinRect)
}

// ensureManualAXEnabled 按 PID 缓存为 Electron/Chromium 进程一次性启用 AXManualAccessibility。
func ensureManualAXEnabled(ctx context.Context, pid int, axApp uintptr) error {
	// Step 1: 若该 PID 尚未开启，则写入 AXManualAccessibility=true 并等待 35ms 让 AX 树生效。
	manualAXEnabledMu.Lock()
	alreadyEnabled := manualAXEnabled[pid]
	manualAXEnabledMu.Unlock()
	if alreadyEnabled {
		return nil
	}
	if darwinLib.axSetBool(axApp, "AXManualAccessibility", true) {
		markManualAXEnabled(pid)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(35 * time.Millisecond):
		}
	}
	return nil
}

// tryFocusInputCached 尝试使用缓存的窗口内相对坐标点击聚焦输入框，验证失败时立即驱逐缓存。
func (e *DarwinExecutor) tryFocusInputCached(ctx context.Context, front FrontmostApp, axApp uintptr, winPt cgPoint, winSz cgSize) (FocusInputResult, bool) {
	// Step 1: 查询相对坐标缓存并校验点击点仍落在窗口边界之内。
	relX, relY, hit := composerCache.get(front.PID, front.BundleID, winSz, time.Now())
	if !hit {
		return FocusInputResult{}, false
	}
	cx := winPt.X + relX
	cy := winPt.Y + relY
	if pointInsideRect(cgPoint{X: cx, Y: cy}, winPt, winSz) {
		// Step 2: 点击缓存坐标并复检焦点可编辑性，命中即直接返回。
		e.clickAndRestore(cx, cy)
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Millisecond):
		}
		if e.isFocusedElementEditable(axApp) {
			return FocusInputResult{
				Focused: true,
				Method:  "ax_cached",
				Detail:  fmt.Sprintf("cached(%.0f,%.0f)", cx, cy),
			}, true
		}
	}
	composerCache.invalidate(front.PID, front.BundleID)
	return FocusInputResult{}, false
}

// focusComposerFromBFS 在聚焦窗口内执行有界 BFS 定位底部输入框，缓存相对坐标并通过 AXFocused 或点击完成聚焦。
func (e *DarwinExecutor) focusComposerFromBFS(ctx context.Context, front FrontmostApp, axApp, win uintptr, winPt cgPoint, winSz cgSize, hasWinRect bool) FocusInputResult {
	// Step 1: 执行有界 BFS 搜索最底部的宽可编辑文本域并更新相对坐标缓存。
	bestElem, bestPt, bestSz := findBottomMostComposer(ctx, win, winPt, winSz, hasWinRect, time.Now().Add(axWalkDeadline))
	if bestElem == 0 {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: "no editable composer found"}
	}
	defer darwinLib.cfRelease(bestElem)

	cx := bestPt.X + bestSz.W/2
	cy := bestPt.Y + bestSz.H/2
	if hasWinRect {
		composerCache.set(front.PID, front.BundleID, winSz, cx-winPt.X, cy-winPt.Y, time.Now())
	}

	// Step 2: 优先尝试无光标移动的 AXFocused=true，失败时回退至点击输入框中心并还原光标。
	if darwinLib.axSetBool(bestElem, "AXFocused", true) && e.isFocusedElementEditable(axApp) {
		return FocusInputResult{
			Focused: true,
			Method:  "ax_focused",
			Detail:  fmt.Sprintf("y=%.0f w=%.0f", bestPt.Y, bestSz.W),
		}
	}
	e.clickAndRestore(cx, cy)
	select {
	case <-ctx.Done():
	case <-time.After(20 * time.Millisecond):
	}
	return FocusInputResult{
		Focused: true,
		Method:  "ax_click",
		Detail:  fmt.Sprintf("click(%.0f,%.0f)", cx, cy),
	}
}

type axQueueItem struct {
	elem  uintptr
	depth int
}

// rectCenterInsideWindow 判断目标控件中心是否严格落在窗口矩形边界之内（含 4px 内缩余量）。
func rectCenterInsideWindow(pt cgPoint, sz cgSize, winPt cgPoint, winSz cgSize) bool {
	if winSz.W <= 0 || winSz.H <= 0 {
		return true
	}
	cx := pt.X + sz.W/2
	cy := pt.Y + sz.H/2
	return cx >= winPt.X+4 && cx <= winPt.X+winSz.W-4 &&
		cy >= winPt.Y+4 && cy <= winPt.Y+winSz.H-4
}

// isCandidateComposer 检查 AX 节点是否可见、启用、可编辑且宽度与位置均符合底部聊天输入框特征。
func isCandidateComposer(elem uintptr, winPt cgPoint, winSz cgSize, hasWinRect bool) (cgPoint, cgSize, bool) {
	// Step 1: 先判断角色与可编辑性，再依次校验可见性、启用状态与窗口内几何尺寸。
	if !isEditableAXElement(elem) {
		return cgPoint{}, cgSize{}, false
	}
	if hidden, hasHidden := darwinLib.axBoolAttr(elem, "AXHidden"); hasHidden && hidden {
		return cgPoint{}, cgSize{}, false
	}
	if enabled, hasEnabled := darwinLib.axBoolAttr(elem, "AXEnabled"); hasEnabled && !enabled {
		return cgPoint{}, cgSize{}, false
	}
	pt, sz, hasRect := darwinLib.axRect(elem)
	if !hasRect || sz.W < axMinInputWidth || sz.H < 16 {
		return cgPoint{}, cgSize{}, false
	}
	if hasWinRect && !rectCenterInsideWindow(pt, sz, winPt, winSz) {
		return cgPoint{}, cgSize{}, false
	}
	return pt, sz, true
}

// findBottomMostComposer 对 AXChildren 执行有界广度优先搜索（<=14 层、<=400 节点、<80ms）定位最底部输入框。
func findBottomMostComposer(ctx context.Context, root uintptr, winPt cgPoint, winSz cgSize, hasWinRect bool, deadline time.Time) (uintptr, cgPoint, cgSize) {
	// Step 1: 初始化 BFS 队列与子数组释放列表，按层遍历受限节点集合。
	queue := []axQueueItem{{elem: root, depth: 0}}
	visited := 0
	var bestElem uintptr
	var bestPt cgPoint
	var bestSz cgSize
	bestBottom := math.Inf(-1)

	var childArrays []uintptr
	defer func() {
		for _, arr := range childArrays {
			darwinLib.cfRelease(arr)
		}
	}()

	for len(queue) > 0 && visited < axWalkMaxNodes {
		if ctx.Err() != nil || time.Now().After(deadline) {
			break
		}
		item := queue[0]
		queue = queue[1:]
		visited++

		// Step 2: 评估当前节点是否为更靠底部的候选输入框，并将子节点入队。
		if pt, sz, ok := isCandidateComposer(item.elem, winPt, winSz, hasWinRect); ok {
			if bottom := pt.Y + sz.H; bottom > bestBottom {
				bestBottom = bottom
				bestElem = item.elem
				bestPt = pt
				bestSz = sz
			}
		}
		if item.depth >= axWalkMaxDepth {
			continue
		}
		children, ok := darwinLib.axCopyAttr(item.elem, "AXChildren")
		if !ok {
			continue
		}
		if darwinLib.cfGetTypeID(children) != darwinLib.cfArrayGetTypeID() {
			darwinLib.cfRelease(children)
			continue
		}
		childArrays = append(childArrays, children)
		count := darwinLib.cfArrayGetCount(children)
		for i := int64(0); i < count && len(queue)+visited < axWalkMaxNodes; i++ {
			if child := darwinLib.cfArrayGetValueAtIndex(children, i); child != 0 {
				queue = append(queue, axQueueItem{elem: child, depth: item.depth + 1})
			}
		}
	}

	// Step 3: 对命中的最优元素执行 CFRetain 后返回，防止子数组释放后悬空。
	if bestElem == 0 || darwinLib.cfRetain == nil {
		return 0, cgPoint{}, cgSize{}
	}
	retained := darwinLib.cfRetain(bestElem)
	if retained == 0 {
		return 0, cgPoint{}, cgSize{}
	}
	return retained, bestPt, bestSz
}
