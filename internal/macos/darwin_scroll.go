//go:build darwin

package macos

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"
)

// pointInsideRect 判断屏幕坐标点是否落在指定窗口矩形范围内。
func pointInsideRect(pt cgPoint, rectPt cgPoint, rectSz cgSize) bool {
	if rectSz.W <= 0 || rectSz.H <= 0 {
		return false
	}
	return pt.X >= rectPt.X && pt.X <= rectPt.X+rectSz.W &&
		pt.Y >= rectPt.Y && pt.Y <= rectPt.Y+rectSz.H
}

// scrollTargetForWindow 计算窗口主内容区的目标滚动落点，避开左侧栏与标题栏。
func scrollTargetForWindow(winPt cgPoint, winSz cgSize) cgPoint {
	return cgPoint{
		X: winPt.X + winSz.W*0.58,
		Y: winPt.Y + winSz.H*0.50,
	}
}

// pointsNear 判断两个屏幕坐标是否在允许漂移像素阈值之内。
func pointsNear(a, b cgPoint, maxDelta float64) bool {
	return math.Abs(a.X-b.X) <= maxDelta && math.Abs(a.Y-b.Y) <= maxDelta
}

type scrollCursorController struct {
	mu           sync.Mutex
	restoreDelay time.Duration
	getPos       func() (cgPoint, bool)
	warpPos      func(cgPoint)
	hasSaved     bool
	savedPt      cgPoint
	warpedPt     cgPoint
	restoreGen   uint64
	restoreTmr   *time.Timer
}

// newScrollCursorController 构造带防抖还原能力的滚动光标控制器。
func newScrollCursorController(delay time.Duration, getPos func() (cgPoint, bool), warpPos func(cgPoint)) *scrollCursorController {
	return &scrollCursorController{
		restoreDelay: delay,
		getPos:       getPos,
		warpPos:      warpPos,
	}
}

// ensureCursorOverWindow 确保滚轮事件命中活跃窗口：光标在窗口内原地滚动，在窗口外则一次性跳转并在停止滚动后防抖还原。
func (c *scrollCursorController) ensureCursorOverWindow(winPt cgPoint, winSz cgSize) {
	// Step 1: 校验回调与窗口尺寸，获取当前实时鼠标坐标。
	if c == nil || c.getPos == nil || c.warpPos == nil || winSz.W <= 0 || winSz.H <= 0 {
		return
	}
	cur, ok := c.getPos()
	if !ok {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// Step 2: 若光标已在窗口内，则延长防抖或检测到用户手动移动鼠标后取消自动还原。
	if pointInsideRect(cur, winPt, winSz) {
		if c.hasSaved {
			if pointsNear(cur, c.warpedPt, scrollCursorDriftPx) {
				c.armRestoreLocked()
			} else {
				c.clearRestoreLocked()
			}
		}
		return
	}

	// Step 3: 光标在窗口外时记录原始位置，跳转至主内容区并启动防抖还原定时器。
	target := scrollTargetForWindow(winPt, winSz)
	if !c.hasSaved {
		c.savedPt = cur
		c.hasSaved = true
	}
	c.warpedPt = target
	c.warpPos(target)
	c.armRestoreLocked()
}

// armRestoreLocked 在持锁状态下递增代数并重置防抖还原定时器。
func (c *scrollCursorController) armRestoreLocked() {
	// Step 1: 递增定时器代数并重启防抖延迟回调。
	c.restoreGen++
	gen := c.restoreGen
	if c.restoreTmr != nil {
		c.restoreTmr.Stop()
	}
	c.restoreTmr = time.AfterFunc(c.restoreDelay, func() {
		c.finishRestore(gen)
	})
}

// clearRestoreLocked 在持锁状态下取消已排队的自动光标还原任务。
func (c *scrollCursorController) clearRestoreLocked() {
	c.restoreGen++
	c.hasSaved = false
	if c.restoreTmr != nil {
		c.restoreTmr.Stop()
		c.restoreTmr = nil
	}
}

// finishRestore 在滚动停止防抖到期后执行光标还原；若期间用户手动移动了鼠标则放弃还原。
func (c *scrollCursorController) finishRestore(gen uint64) {
	// Step 1: 核对代数并提取原坐标与跳转目标坐标。
	c.mu.Lock()
	if !c.hasSaved || c.restoreGen != gen {
		c.mu.Unlock()
		return
	}
	saved := c.savedPt
	warped := c.warpedPt
	c.hasSaved = false
	c.restoreTmr = nil
	getPos := c.getPos
	warpPos := c.warpPos
	c.mu.Unlock()

	// Step 2: 仅当光标仍停留在跳转落点附近时才安全还原。
	if getPos != nil {
		if cur, ok := getPos(); ok && !pointsNear(cur, warped, scrollCursorDriftPx) {
			return
		}
	}
	if warpPos != nil {
		warpPos(saved)
	}
}

// darwinGetCursorPos 通过 CoreGraphics 读取当前全局鼠标指针位置。
func darwinGetCursorPos() (cgPoint, bool) {
	// Step 1: 创建空 CGEvent 快照并读取鼠标屏幕坐标后释放句柄。
	if darwinLib.cgEventCreate == nil || darwinLib.cgEventGetLocation == nil {
		return cgPoint{}, false
	}
	ev := darwinLib.cgEventCreate(0)
	if ev == 0 {
		return cgPoint{}, false
	}
	pt := darwinLib.cgEventGetLocation(ev)
	darwinLib.cfRelease(ev)
	return pt, true
}

// darwinWarpCursorPos 将鼠标指针移动至目标位置并补发 MouseMoved，促使 WindowServer 立即更新命中窗口。
func darwinWarpCursorPos(pt cgPoint) {
	// Step 1: 移动硬件光标并确保鼠标与光标保持关联。
	if darwinLib.cgWarpMouseCursorPosition == nil {
		return
	}
	_ = darwinLib.cgWarpMouseCursorPosition(pt)
	if darwinLib.cgAssociateMouseAndMouseCursorPosition != nil {
		_ = darwinLib.cgAssociateMouseAndMouseCursorPosition(1)
	}

	// Step 2: 补发一次轻量 MouseMoved 事件以刷新窗口命中测试。
	if darwinLib.cgEventCreateMouseEvent != nil && darwinLib.cgEventPost != nil {
		if mv := darwinLib.cgEventCreateMouseEvent(darwinLib.cgScrollSource, kCGEventMouseMoved, pt, kCGMouseButtonLeft); mv != 0 {
			darwinLib.cgEventPost(kCGHIDEventTap, mv)
			darwinLib.cfRelease(mv)
		}
	}
}

type scrollWindowRectCache struct {
	mu        sync.Mutex
	valid     bool
	pid       int
	winPt     cgPoint
	winSz     cgSize
	expiresAt time.Time
}

// get 查询指定 PID 在 TTL 内的缓存聚焦窗口矩形。
func (c *scrollWindowRectCache) get(pid int, now time.Time) (cgPoint, cgSize, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.valid && c.pid == pid && now.Before(c.expiresAt) {
		return c.winPt, c.winSz, true
	}
	return cgPoint{}, cgSize{}, false
}

// set 写入指定 PID 的聚焦窗口矩形并设置 250ms 有效期。
func (c *scrollWindowRectCache) set(pid int, pt cgPoint, sz cgSize, now time.Time) {
	c.mu.Lock()
	c.valid = true
	c.pid = pid
	c.winPt = pt
	c.winSz = sz
	c.expiresAt = now.Add(scrollWinCacheTTL)
	c.mu.Unlock()
}

// invalidate 立即清空滚动窗口矩形缓存（前景应用切换时调用）。
func (c *scrollWindowRectCache) invalidate() {
	c.mu.Lock()
	c.valid = false
	c.mu.Unlock()
}

// invalidatePID 仅在缓存属于已退出进程时使其失效。
func (c *scrollWindowRectCache) invalidatePID(pid int) {
	c.mu.Lock()
	if c.valid && c.pid == pid {
		c.valid = false
	}
	c.mu.Unlock()
}

// frontmostFocusedWindowRect 获取当前前景应用聚焦窗口的屏幕坐标与尺寸，优先命中 250ms 缓存以消除连续旋转时的 AX IPC。
func (e *DarwinExecutor) frontmostFocusedWindowRect(ctx context.Context) (cgPoint, cgSize, bool) {
	// Step 1: 获取前景应用 PID 并优先查询 250ms 窗口矩形缓存。
	front, err := e.FrontmostApp(ctx)
	if err != nil || front.PID <= 0 {
		return cgPoint{}, cgSize{}, false
	}
	now := time.Now()
	if pt, sz, hit := scrollWinCache.get(front.PID, now); hit {
		return pt, sz, true
	}

	// Step 2: 缓存未命中时通过 AXFocusedWindow（回退 AXMainWindow）查询窗口几何信息并写回缓存。
	axApp := darwinLib.axUIElementCreateApplication(int32(front.PID))
	if axApp == 0 {
		return cgPoint{}, cgSize{}, false
	}
	defer darwinLib.cfRelease(axApp)
	if darwinLib.axUIElementSetMessagingTimeout != nil {
		_ = darwinLib.axUIElementSetMessagingTimeout(axApp, axIPCTimeoutSec)
	}
	win, ok := darwinLib.axCopyAttr(axApp, "AXFocusedWindow")
	if !ok {
		win, ok = darwinLib.axCopyAttr(axApp, "AXMainWindow")
		if !ok {
			return cgPoint{}, cgSize{}, false
		}
	}
	defer darwinLib.cfRelease(win)
	pt, sz, ok := darwinLib.axRect(win)
	if ok {
		scrollWinCache.set(front.PID, pt, sz, now)
	}
	return pt, sz, ok
}

// SendScroll 使用私有 CoreGraphics 事件源发送无修饰键污染的垂直滚轮事件，并自动路由到当前活跃窗口。
func (e *DarwinExecutor) SendScroll(ctx context.Context, deltaY int) error {
	// Step 1: 校验滚动增量、辅助功能权限与滚轮 API 可用性。
	if deltaY == 0 {
		return nil
	}
	if err := darwinLib.load(); err != nil {
		return err
	}
	if darwinLib.axIsProcessTrusted() == 0 {
		return ErrAccessibilityRequired
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if darwinLib.cgEventCreateScrollWheelEvent == nil {
		return errors.New("CGEventCreateScrollWheelEvent2 unavailable")
	}

	// Step 2: 确保光标覆盖当前前景窗口主内容区，避免滚轮误投递到其他屏幕或后台窗口。
	if winPt, winSz, ok := e.frontmostFocusedWindowRect(ctx); ok {
		scrollCursor.ensureCursorOverWindow(winPt, winSz)
	}

	// Step 3: 使用私有事件源创建滚轮事件并清零修饰键位后投递到 HID 事件流。
	ev := darwinLib.cgEventCreateScrollWheelEvent(darwinLib.cgScrollSource, kCGScrollEventUnitLine, 1, int32(deltaY), 0, 0)
	if ev == 0 {
		return errors.New("CGEventCreateScrollWheelEvent2 returned NULL")
	}
	defer darwinLib.cfRelease(ev)
	darwinLib.cgEventSetFlags(ev, 0)
	darwinLib.cgEventPost(kCGHIDEventTap, ev)
	return nil
}
