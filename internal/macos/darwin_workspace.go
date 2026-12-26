//go:build darwin

package macos

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// workspaceObserverState 维护由 NSWorkspace 激活/启动/退出通知驱动的前景与运行中 GUI 应用缓存。
type workspaceObserverState struct {
	startMu    sync.Mutex
	notifyOnce sync.Once
	registered atomic.Bool
	active     atomic.Bool
	frontPtr   atomic.Pointer[FrontmostApp]

	mu          sync.RWMutex
	guiBundles  map[string]int
	guiNames    map[string]bool
	pidToBundle map[int]string
	pidToName   map[int]string

	cbMu    sync.RWMutex
	cb      func()
	notifyC chan struct{}

	// 进程生命周期内保活 ObjC 观察者对象与 3 个 purego 回调句柄。
	observerObj uintptr
	impActivate uintptr
	impLaunch   uintptr
	impTerm     uintptr
}

// newWorkspaceObserverState 初始化事件驱动的工作区观察者状态容器。
func newWorkspaceObserverState() *workspaceObserverState {
	return &workspaceObserverState{
		guiBundles:  make(map[string]int, 96),
		guiNames:    make(map[string]bool, 96),
		pidToBundle: make(map[int]string, 96),
		pidToName:   make(map[int]string, 96),
		notifyC:     make(chan struct{}, 1),
	}
}

// cachedFrontmost 以无锁原子读取方式返回观察者缓存的当前前景应用（~4ns / 0 allocs）。
func (w *workspaceObserverState) cachedFrontmost() (FrontmostApp, bool) {
	if !w.active.Load() {
		return FrontmostApp{}, false
	}
	if ptr := w.frontPtr.Load(); ptr != nil && (ptr.BundleID != "" || ptr.Name != "" || ptr.PID > 0) {
		return *ptr, true
	}
	return FrontmostApp{}, false
}

// setFrontmost 原子更新观察者缓存的当前前景应用信息。
func (w *workspaceObserverState) setFrontmost(app FrontmostApp) {
	if app.BundleID == "" && app.Name == "" && app.PID <= 0 {
		return
	}
	cp := app
	w.frontPtr.Store(&cp)
}

// seedRunning 根据逐 PID 采集的运行中 GUI 应用元组同时填充 guiBundles、guiNames、pidToBundle 与 pidToName。
func (w *workspaceObserverState) seedRunning(apps []FrontmostApp) {
	// Step 1: 按每条运行中进程的 (pid, bundleID, name) 重建正向表与 PID 反查表，避免退出时残留幽灵名称。
	bundles := make(map[string]int, len(apps))
	names := make(map[string]bool, len(apps))
	pidToBundle := make(map[int]string, len(apps))
	pidToName := make(map[int]string, len(apps))

	for _, app := range apps {
		bid := strings.ToLower(strings.TrimSpace(app.BundleID))
		name := strings.ToLower(strings.TrimSpace(app.Name))
		if bid != "" {
			bundles[bid] = app.PID
			if app.PID > 0 {
				pidToBundle[app.PID] = bid
			}
		}
		if name != "" {
			names[name] = true
			if app.PID > 0 {
				pidToName[app.PID] = name
			}
		}
	}

	// Step 2: 在写锁下原子替换缓存快照。
	w.mu.Lock()
	w.guiBundles = bundles
	w.guiNames = names
	w.pidToBundle = pidToBundle
	w.pidToName = pidToName
	w.mu.Unlock()
}

// recordRunning 将新启动或被激活的 GUI 应用增量写入运行缓存与 PID 反查表。
func (w *workspaceObserverState) recordRunning(app FrontmostApp) {
	// Step 1: 规范化 Bundle ID 与名称，在写锁下同时更新正向表与 PID 反查映射。
	bid := strings.ToLower(strings.TrimSpace(app.BundleID))
	name := strings.ToLower(strings.TrimSpace(app.Name))
	if bid == "" && name == "" {
		return
	}
	w.mu.Lock()
	if bid != "" {
		w.guiBundles[bid] = app.PID
		if app.PID > 0 {
			w.pidToBundle[app.PID] = bid
		}
	}
	if name != "" {
		w.guiNames[name] = true
		if app.PID > 0 {
			w.pidToName[app.PID] = name
		}
	}
	w.mu.Unlock()
}

// recordTerminated 移除已退出进程记录，仅在无其他同 Bundle/同名存活进程时清理 guiBundles 与 guiNames。
func (w *workspaceObserverState) recordTerminated(app FrontmostApp) {
	// Step 1: 结合 PID 反查表补齐退出进程的 Bundle ID 与名称，并移除该 PID 记录。
	bid := strings.ToLower(strings.TrimSpace(app.BundleID))
	name := strings.ToLower(strings.TrimSpace(app.Name))
	w.mu.Lock()
	if app.PID > 0 {
		if bid == "" {
			bid = w.pidToBundle[app.PID]
		}
		if name == "" {
			name = w.pidToName[app.PID]
		}
		delete(w.pidToBundle, app.PID)
		delete(w.pidToName, app.PID)
	}

	// Step 2: 仅当不再存在同 Bundle 或同名称的其他存活 PID 时，才从运行集合中删除。
	if bid != "" {
		stillHasBundle := false
		for pid, b := range w.pidToBundle {
			if b == bid && pid > 0 {
				w.guiBundles[bid] = pid
				stillHasBundle = true
				break
			}
		}
		if !stillHasBundle {
			delete(w.guiBundles, bid)
		}
	}
	if name != "" {
		stillHasName := false
		for _, n := range w.pidToName {
			if n == name {
				stillHasName = true
				break
			}
		}
		if !stillHasName {
			delete(w.guiNames, name)
		}
	}
	w.mu.Unlock()
}

// copyGUIRunning 拷贝一份缓存的运行中 GUI 应用快照供 RunningApps 合并 CLI 进程结果。
func (w *workspaceObserverState) copyGUIRunning() RunningSnapshot {
	// Step 1: 在读锁下复制 Bundle ID 与进程名称表。
	w.mu.RLock()
	snap := RunningSnapshot{
		BundleIDs:    make(map[string]int, len(w.guiBundles)),
		ProcessNames: make(map[string]bool, len(w.guiNames)+4),
	}
	for k, v := range w.guiBundles {
		snap.BundleIDs[k] = v
	}
	for k, v := range w.guiNames {
		snap.ProcessNames[k] = v
	}
	w.mu.RUnlock()
	return snap
}

// notifyAsync 以非阻塞合并信号唤醒独立 Go 协程执行工作区变更回调，永不阻塞 AppKit 主线程。
func (w *workspaceObserverState) notifyAsync() {
	select {
	case w.notifyC <- struct{}{}:
	default:
	}
}

// runNotifyLoop 消费合并后的工作区变更信号并调用外部注册的回调函数。
func (w *workspaceObserverState) runNotifyLoop() {
	// Step 1: 持续消费合并通道并在读锁下获取最新回调函数执行。
	for range w.notifyC {
		w.cbMu.RLock()
		cb := w.cb
		w.cbMu.RUnlock()
		if cb != nil {
			cb()
		}
	}
}

// extractRunningAppInfo 从 NSRunningApplication 句柄提取 BundleID、LocalizedName 与 PID。
func extractRunningAppInfo(app uintptr) (FrontmostApp, bool) {
	// Step 1: 依次调用 ObjC 只读属性并解码为 FrontmostApp 结构。
	if app == 0 {
		return FrontmostApp{}, false
	}
	bidRef := darwinLib.objcMsgSend0(app, darwinLib.selBundleIdentifier)
	nameRef := darwinLib.objcMsgSend0(app, darwinLib.selLocalizedName)
	pid := darwinLib.objcMsgSendInt32(app, darwinLib.selProcessIdentifier)
	bid, _ := darwinLib.goStr(bidRef)
	name, _ := darwinLib.goStr(nameRef)
	if bid == "" && name == "" && pid <= 0 {
		return FrontmostApp{}, false
	}
	return FrontmostApp{BundleID: bid, Name: name, PID: int(pid)}, true
}

// extractNotificationAppInfo 从 NSWorkspace NSNotification 的 userInfo 提取目标应用信息。
func extractNotificationAppInfo(note uintptr) (FrontmostApp, bool) {
	// Step 1: 从通知 userInfo 中读取 NSWorkspaceApplicationKey 对应的 NSRunningApplication。
	if note == 0 || darwinLib.selUserInfo == 0 || darwinLib.selObjectForKey == 0 || darwinLib.nsWorkspaceApplicationKey == 0 {
		return FrontmostApp{}, false
	}
	userInfo := darwinLib.objcMsgSend0(note, darwinLib.selUserInfo)
	if userInfo == 0 {
		return FrontmostApp{}, false
	}
	app := darwinLib.objcMsgSend1(userInfo, darwinLib.selObjectForKey, darwinLib.nsWorkspaceApplicationKey)
	return extractRunningAppInfo(app)
}

// registerObjCObserver 在当前线程（GUI 模式下为主线程）注册 NSWorkspace 通知观察者并填充初始缓存。
func (w *workspaceObserverState) registerObjCObserver() bool {
	// Step 1: 防重入检查，避免超时的启动重试重复注册 ObjC 观察者。
	if w.registered.Load() {
		w.active.Store(true)
		return true
	}

	// Step 2: 锁定 OS 线程并建立自动释放池，按需动态创建 VibeKeyWorkspaceObserver ObjC 类。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := darwinLib.objcAutoreleasePoolPush()
	defer darwinLib.objcAutoreleasePoolPop(pool)

	const className = "VibeKeyWorkspaceObserver"
	selAct := darwinLib.selRegisterName("onWorkspaceActivate:")
	selLaunch := darwinLib.selRegisterName("onWorkspaceLaunch:")
	selTerm := darwinLib.selRegisterName("onWorkspaceTerminate:")

	cls := darwinLib.objcGetClass(className)
	if cls == 0 {
		cls = w.allocateObserverClass(className, selAct, selLaunch, selTerm)
		if cls == 0 {
			return false
		}
	}

	// Step 3: 实例化观察者并向 NSWorkspace.sharedWorkspace.notificationCenter 注册三类事件。
	obj := darwinLib.objcMsgSend0(darwinLib.objcMsgSend0(cls, darwinLib.selAlloc), darwinLib.selInit)
	ws := darwinLib.objcMsgSend0(darwinLib.clsNSWorkspace, darwinLib.selSharedWorkspace)
	if obj == 0 || ws == 0 {
		return false
	}
	nc := darwinLib.objcMsgSend0(ws, darwinLib.selNotificationCenter)
	if nc == 0 {
		return false
	}
	w.observerObj = obj

	if darwinLib.nsWorkspaceDidActivateNotification != 0 {
		darwinLib.objcMsgSend4(nc, darwinLib.selAddObserver, obj, selAct, darwinLib.nsWorkspaceDidActivateNotification, 0)
	}
	if darwinLib.nsWorkspaceDidLaunchNotification != 0 {
		darwinLib.objcMsgSend4(nc, darwinLib.selAddObserver, obj, selLaunch, darwinLib.nsWorkspaceDidLaunchNotification, 0)
	}
	if darwinLib.nsWorkspaceDidTerminateNotification != 0 {
		darwinLib.objcMsgSend4(nc, darwinLib.selAddObserver, obj, selTerm, darwinLib.nsWorkspaceDidTerminateNotification, 0)
	}

	// Step 4: 标记已注册并立即写入初始前景应用与逐 PID 运行应用快照。
	w.registered.Store(true)
	w.active.Store(true)
	exec := &DarwinExecutor{}
	if fm, ok := exec.frontmostAppObjC(); ok {
		w.setFrontmost(fm)
	}
	if apps, ok := exec.snapshotGUIRunningObjC(); ok {
		w.seedRunning(apps)
	}
	return true
}

// allocateObserverClass 动态声明继承自 NSObject 的观察者类并绑定 3 个 purego 回调方法。
func (w *workspaceObserverState) allocateObserverClass(className string, selAct, selLaunch, selTerm uintptr) uintptr {
	// Step 1: 分配 ObjC 类对并注册激活、启动、退出三个回调实现。
	cls := darwinLib.objcAllocateClassPair(darwinLib.clsNSObject, className, 0)
	if cls == 0 {
		return 0
	}
	w.impActivate = purego.NewCallback(func(_, _, note uintptr) uintptr {
		if info, ok := extractNotificationAppInfo(note); ok {
			w.setFrontmost(info)
			w.recordRunning(info)
			scrollWinCache.invalidate()
			w.notifyAsync()
		}
		return 0
	})
	w.impLaunch = purego.NewCallback(func(_, _, note uintptr) uintptr {
		if info, ok := extractNotificationAppInfo(note); ok {
			w.recordRunning(info)
			w.notifyAsync()
		}
		return 0
	})
	w.impTerm = purego.NewCallback(func(_, _, note uintptr) uintptr {
		if info, ok := extractNotificationAppInfo(note); ok {
			w.recordTerminated(info)
			scrollWinCache.invalidatePID(info.PID)
			composerCache.invalidatePID(info.PID)
			w.notifyAsync()
		}
		return 0
	})

	// Step 2: 将方法挂载到类对并完成 ObjC 运行时注册。
	darwinLib.classAddMethod(cls, selAct, w.impActivate, "v@:@")
	darwinLib.classAddMethod(cls, selLaunch, w.impLaunch, "v@:@")
	darwinLib.classAddMethod(cls, selTerm, w.impTerm, "v@:@")
	darwinLib.objcRegisterClassPair(cls)
	return cls
}

// start 幂等启动 NSWorkspace 事件观察者，主线程超时时允许后续安全重试而非永久失效。
func (w *workspaceObserverState) start() bool {
	// Step 1: 已活跃时快速返回，否则校验非无头模式且 ObjC/AppKit 通知符号就绪。
	if w.active.Load() {
		return true
	}
	if IsHeadlessMode() {
		return false
	}
	if err := darwinLib.load(); err != nil || !darwinLib.objcReady {
		return false
	}
	if darwinLib.clsNSObject == 0 || darwinLib.selAlloc == 0 || darwinLib.selInit == 0 ||
		darwinLib.selNotificationCenter == 0 || darwinLib.selAddObserver == 0 ||
		darwinLib.objcAllocateClassPair == nil || darwinLib.objcRegisterClassPair == nil ||
		darwinLib.classAddMethod == nil || darwinLib.nsWorkspaceDidActivateNotification == 0 {
		return false
	}

	// Step 2: 在互斥锁保护下启动通知协程，并以 3s 超时在 AppKit 主线程注册 NSNotificationCenter。
	w.startMu.Lock()
	defer w.startMu.Unlock()
	if w.active.Load() {
		return true
	}
	w.notifyOnce.Do(func() {
		go w.runNotifyLoop()
	})
	ctx, cancel := context.WithTimeout(context.Background(), workspaceObserverStartTimeout)
	defer cancel()
	registered := false
	err := runOnMainThreadIfAvailable(ctx, func() {
		registered = w.registerObjCObserver()
	})
	if err == nil && registered {
		w.active.Store(true)
	}
	return w.active.Load()
}

// StartWorkspaceObserver 在 GUI 模式下一次性注册 AppKit NSWorkspace 事件观察者。
func StartWorkspaceObserver() bool {
	return workspaceObs.start()
}

// HasWorkspaceObserver 返回事件驱动的 NSWorkspace 观察者缓存是否处于活跃状态。
func HasWorkspaceObserver() bool {
	return workspaceObs.active.Load() && !IsHeadlessMode()
}

// SetWorkspaceChangeCallback 注册工作区应用切换/启停的异步监听器，并在非空时自动启动观察者。
func SetWorkspaceChangeCallback(fn func()) {
	workspaceObs.cbMu.Lock()
	workspaceObs.cb = fn
	workspaceObs.cbMu.Unlock()
	if fn != nil {
		workspaceObs.start()
	}
}

// ClearWorkspaceChangeCallback 清空工作区变更回调，供应用退出阶段安全清理且不重入 AppKit。
func ClearWorkspaceChangeCallback() {
	workspaceObs.cbMu.Lock()
	workspaceObs.cb = nil
	workspaceObs.cbMu.Unlock()
}

// frontmostAppObjC 通过 NSWorkspace.sharedWorkspace.frontmostApplication 零派生查询当前前景应用。
func (e *DarwinExecutor) frontmostAppObjC() (FrontmostApp, bool) {
	// Step 1: 在 OS 线程锁定与自动释放池中读取 frontmostApplication 属性。
	if err := darwinLib.load(); err != nil || !darwinLib.objcReady {
		return FrontmostApp{}, false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := darwinLib.objcAutoreleasePoolPush()
	defer darwinLib.objcAutoreleasePoolPop(pool)

	ws := darwinLib.objcMsgSend0(darwinLib.clsNSWorkspace, darwinLib.selSharedWorkspace)
	if ws == 0 {
		return FrontmostApp{}, false
	}
	app := darwinLib.objcMsgSend0(ws, darwinLib.selFrontmostApplication)
	return extractRunningAppInfo(app)
}

// FrontmostAppLive 绕过事件观察者缓存实时查询当前前景应用，并同步回写观察者缓存。
func (e *DarwinExecutor) FrontmostAppLive(ctx context.Context) (FrontmostApp, error) {
	return e.frontmostAppLive(ctx)
}

// frontmostAppLive 绕过事件缓存实时查询前景应用，并同步回写观察者缓存（供 ActivateApp 与焦点切换确认使用）。
func (e *DarwinExecutor) frontmostAppLive(ctx context.Context) (FrontmostApp, error) {
	// Step 1: 优先通过 ObjC 实时读取前景应用，无头或失败时回退 lsappinfo。
	if err := ctx.Err(); err != nil {
		return FrontmostApp{}, err
	}
	if !IsHeadlessMode() {
		if app, ok := e.frontmostAppObjC(); ok {
			if workspaceObs.active.Load() {
				workspaceObs.setFrontmost(app)
			}
			return app, nil
		}
	}
	return e.frontmostAppLSAppInfo(ctx)
}

// frontmostAppLSAppInfo 通过 /usr/bin/lsappinfo 命令行回退获取前景应用信息（用于无头模式）。
func (e *DarwinExecutor) frontmostAppLSAppInfo(ctx context.Context) (FrontmostApp, error) {
	// Step 1: 先获取前景应用 ASN，再查询其 bundleid/name/pid。
	frontCmd := exec.CommandContext(ctx, "/usr/bin/lsappinfo", "front")
	frontOut, err := frontCmd.Output()
	if err != nil {
		return FrontmostApp{}, fmt.Errorf("lsappinfo front: %w", err)
	}
	asn := strings.TrimSpace(string(frontOut))
	if asn == "" {
		return FrontmostApp{}, errors.New("lsappinfo front returned empty ASN")
	}

	infoCmd := exec.CommandContext(ctx, "/usr/bin/lsappinfo", "info", "-only", "bundleid,name,pid", asn)
	infoOut, err := infoCmd.Output()
	if err != nil {
		return FrontmostApp{}, fmt.Errorf("lsappinfo info: %w", err)
	}
	return ParseLSAppInfo(string(infoOut)), nil
}

// FrontmostApp 返回当前前景应用，优先命中 NSWorkspace 事件观察者的无锁原子缓存。
func (e *DarwinExecutor) FrontmostApp(ctx context.Context) (FrontmostApp, error) {
	// Step 1: 非无头模式下依次尝试事件缓存与实时 ObjC，否则回退 lsappinfo。
	if err := ctx.Err(); err != nil {
		return FrontmostApp{}, err
	}
	if !IsHeadlessMode() {
		if app, ok := workspaceObs.cachedFrontmost(); ok {
			return app, nil
		}
		if app, ok := e.frontmostAppObjC(); ok {
			return app, nil
		}
	}
	return e.frontmostAppLSAppInfo(ctx)
}

// bytesEqualString 零分配比较字节切片与目标字符串是否完全相等。
func bytesEqualString(b []byte, s string) bool {
	// Step 1: 先比长度再逐字节比较，全程避免 string 转换分配。
	if len(b) != len(s) {
		return false
	}
	for i := 0; i < len(b); i++ {
		if b[i] != s[i] {
			return false
		}
	}
	return true
}

// fetchAllPIDs 使用 purego.SyscallN 和池化缓冲切片零分配枚举当前系统全部 PID。
func fetchAllPIDs(scratch *cliScanScratch) (int32, bool) {
	// Step 1: 先探测系统进程总数，再按需扩容 scratch.pids 并读取全部 PID。
	scratch.args2[0] = 0
	scratch.args2[1] = 0
	estR1, _, _ := purego.SyscallN(darwinLib.symProcListAllPIDs, scratch.args2[:]...)
	est := int32(estR1)
	if est <= 0 {
		return 0, false
	}

	capPIDs := int(est) + 128
	var n int32
	for attempt := 0; attempt < 3; attempt++ {
		if cap(scratch.pids) < capPIDs {
			scratch.pids = make([]int32, capPIDs)
		} else {
			scratch.pids = scratch.pids[:capPIDs]
		}
		scratch.args2[0] = uintptr(unsafe.Pointer(&scratch.pids[0]))
		scratch.args2[1] = uintptr(int32(len(scratch.pids) * 4))
		r1, _, _ := purego.SyscallN(darwinLib.symProcListAllPIDs, scratch.args2[:]...)
		runtime.KeepAlive(scratch)
		n = int32(r1)
		if n <= 0 {
			return 0, false
		}
		if int(n) < len(scratch.pids) {
			break
		}
		capPIDs *= 2
	}
	if int(n) > len(scratch.pids) {
		n = int32(len(scratch.pids))
	}
	return n, true
}

// fillCLIProcesses 使用 purego.SyscallN 按关注列表零分配扫描 CLI 进程名称。
func (e *DarwinExecutor) fillCLIProcesses(names map[string]bool) bool {
	// Step 1: 若关注列表已启用且为空，则零系统调用直接返回。
	filtered, watched := getWatchedCLIProcesses()
	if filtered && len(watched) == 0 {
		return true
	}
	if darwinLib.symProcListAllPIDs == 0 || darwinLib.symProcName == 0 {
		return false
	}

	// Step 2: 从对象池借用缓冲结构并拉取全部活跃 PID。
	scratch := cliScanPool.Get().(*cliScanScratch)
	defer cliScanPool.Put(scratch)
	n, ok := fetchAllPIDs(scratch)
	if !ok {
		return false
	}

	// Step 3: 逐个查询进程名并原地转小写，在过滤模式下零堆分配匹配关注进程。
	scratch.args3[1] = uintptr(unsafe.Pointer(&scratch.nameBuf[0]))
	scratch.args3[2] = uintptr(len(scratch.nameBuf))
	for i := int32(0); i < n; i++ {
		pid := scratch.pids[i]
		if pid <= 0 {
			continue
		}
		scratch.args3[0] = uintptr(pid)
		r1, _, _ := purego.SyscallN(darwinLib.symProcName, scratch.args3[:]...)
		length := int32(r1)
		if length <= 0 {
			continue
		}
		if int(length) > len(scratch.nameBuf) {
			length = int32(len(scratch.nameBuf))
		}
		end := lowercaseInPlace(scratch.nameBuf[:length])
		if end == 0 {
			continue
		}
		if filtered {
			for _, w := range watched {
				if bytesEqualString(scratch.nameBuf[:end], w) {
					names[w] = true
					break
				}
			}
		} else {
			names[string(scratch.nameBuf[:end])] = true
		}
	}
	runtime.KeepAlive(scratch)
	return true
}

// lowercaseInPlace 在字节缓冲区内原地将 ASCII 大写转为小写，并返回首个 NUL 终止符前的有效长度。
func lowercaseInPlace(buf []byte) int {
	// Step 1: 单遍扫描缓冲区，遇到 NUL 立即截断并将 A-Z 原地转为 a-z。
	end := len(buf)
	for j := 0; j < end; j++ {
		c := buf[j]
		if c == 0 {
			return j
		}
		if c >= 'A' && c <= 'Z' {
			buf[j] = c + ('a' - 'A')
		}
	}
	return end
}

// snapshotGUIRunningObjC 通过 NSWorkspace.runningApplications 采集全部运行中 GUI 应用的逐 PID 元组。
func (e *DarwinExecutor) snapshotGUIRunningObjC() ([]FrontmostApp, bool) {
	// Step 1: 在线程锁定与自动释放池中读取 NSWorkspace.sharedWorkspace.runningApplications。
	if err := darwinLib.load(); err != nil || !darwinLib.objcReady {
		return nil, false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := darwinLib.objcAutoreleasePoolPush()
	defer darwinLib.objcAutoreleasePoolPop(pool)

	ws := darwinLib.objcMsgSend0(darwinLib.clsNSWorkspace, darwinLib.selSharedWorkspace)
	if ws == 0 {
		return nil, false
	}
	arr := darwinLib.objcMsgSend0(ws, darwinLib.selRunningApplications)
	if arr == 0 {
		return nil, false
	}

	// Step 2: 逐项提取 (PID, BundleID, Name) 元组以精确支撑多进程同名应用管理。
	count := darwinLib.objcMsgSendUInt(arr, darwinLib.selCount)
	apps := make([]FrontmostApp, 0, count)
	for i := uint64(0); i < count; i++ {
		app := darwinLib.objcMsgSend1(arr, darwinLib.selObjectAtIndex, uintptr(i))
		if info, ok := extractRunningAppInfo(app); ok {
			apps = append(apps, info)
		}
	}
	return apps, true
}

// runningAppsObjCAndProc 合并 GUI 运行应用（优先命中观察者缓存）与按需过滤的 CLI 进程快照。
func (e *DarwinExecutor) runningAppsObjCAndProc() (RunningSnapshot, bool) {
	// Step 1: 观察者活跃时直接拷贝缓存的 GUI 应用表，避免遍历 NSWorkspace。
	if workspaceObs.active.Load() {
		snap := workspaceObs.copyGUIRunning()
		_ = e.fillCLIProcesses(snap.ProcessNames)
		return snap, true
	}

	// Step 2: 观察者未启动时通过 ObjC 采集一次性快照并合并 CLI 进程。
	apps, ok := e.snapshotGUIRunningObjC()
	if !ok {
		return RunningSnapshot{}, false
	}
	snap := RunningSnapshot{
		BundleIDs:    make(map[string]int, len(apps)),
		ProcessNames: make(map[string]bool, len(apps)+8),
	}
	for _, app := range apps {
		if bid := strings.ToLower(strings.TrimSpace(app.BundleID)); bid != "" {
			snap.BundleIDs[bid] = app.PID
		}
		if name := strings.ToLower(strings.TrimSpace(app.Name)); name != "" {
			snap.ProcessNames[name] = true
		}
	}
	_ = e.fillCLIProcesses(snap.ProcessNames)
	return snap, true
}

// runningAppsLSAppInfo 通过 /usr/bin/lsappinfo list 回退枚举全部运行中的应用与 CLI 进程。
func (e *DarwinExecutor) runningAppsLSAppInfo(ctx context.Context) (RunningSnapshot, error) {
	// Step 1: 调用 lsappinfo list 解析 GUI 应用 BundleID 与名称，并合并 CLI 进程。
	out, err := exec.CommandContext(ctx, "/usr/bin/lsappinfo", "list").Output()
	if err != nil {
		return RunningSnapshot{}, fmt.Errorf("lsappinfo list: %w", err)
	}
	raw := string(out)
	snap := RunningSnapshot{
		BundleIDs:    make(map[string]int, 96),
		ProcessNames: make(map[string]bool, 128),
	}
	for _, m := range reLSAppBundle.FindAllStringSubmatch(raw, -1) {
		if len(m) > 1 && m[1] != "" {
			snap.BundleIDs[strings.ToLower(m[1])] = 1
		}
	}
	for _, m := range reLSAppName.FindAllStringSubmatch(raw, -1) {
		if len(m) > 1 && m[1] != "" {
			snap.ProcessNames[strings.ToLower(m[1])] = true
		}
	}
	_ = e.fillCLIProcesses(snap.ProcessNames)
	return snap, nil
}

// RunningApps 单次返回全部运行中的 GUI 应用与 CLI 进程快照。
func (e *DarwinExecutor) RunningApps(ctx context.Context) (RunningSnapshot, error) {
	// Step 1: 非无头模式下优先使用 ObjC 缓存/直查，失败或无头模式回退 lsappinfo。
	if err := ctx.Err(); err != nil {
		return RunningSnapshot{}, err
	}
	if !IsHeadlessMode() {
		if snap, ok := e.runningAppsObjCAndProc(); ok {
			return snap, nil
		}
	}
	return e.runningAppsLSAppInfo(ctx)
}

// IsAppRunning 检查给定 Bundle ID 或进程名称列表是否有任意一项正在运行。
func (e *DarwinExecutor) IsAppRunning(ctx context.Context, bundleIDs []string, processNames []string) (bool, error) {
	// Step 1: 优先复用单次 RunningApps 快照匹配，失败时回退 pgrep 逐进程检测。
	if len(bundleIDs) == 0 && len(processNames) == 0 {
		return false, nil
	}
	if snap, err := e.RunningApps(ctx); err == nil {
		return snap.HasMatch(bundleIDs, processNames), nil
	}
	for _, proc := range processNames {
		p := strings.TrimSpace(proc)
		if p == "" {
			continue
		}
		if err := exec.CommandContext(ctx, "/usr/bin/pgrep", "-x", p).Run(); err == nil {
			return true, nil
		}
	}
	return false, nil
}

// activateViaObjC 通过 NSRunningApplication 取消隐藏并激活已运行的指定 Bundle ID 应用。
func (e *DarwinExecutor) activateViaObjC(bundleID string) bool {
	// Step 1: 校验非无头模式与 ObjC 环境，并在自动释放池中查找匹配进程。
	if bundleID == "" || IsHeadlessMode() || darwinLib.load() != nil || !darwinLib.objcReady {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := darwinLib.objcAutoreleasePoolPush()
	defer darwinLib.objcAutoreleasePoolPop(pool)

	cfBid := darwinLib.cfStr(bundleID)
	if cfBid == 0 {
		return false
	}
	defer darwinLib.cfRelease(cfBid)

	// Step 2: 对所有匹配实例执行 unhide 与 activateWithOptions。
	arr := darwinLib.objcMsgSend1(darwinLib.clsNSRunningApplication, darwinLib.selRunningAppsWithBundleID, cfBid)
	if arr == 0 {
		return false
	}
	count := darwinLib.objcMsgSendUInt(arr, darwinLib.selCount)
	activated := false
	for i := uint64(0); i < count; i++ {
		app := darwinLib.objcMsgSend1(arr, darwinLib.selObjectAtIndex, uintptr(i))
		if app == 0 {
			continue
		}
		if darwinLib.selUnhide != 0 {
			_ = darwinLib.objcMsgSendBool0(app, darwinLib.selUnhide)
		}
		if darwinLib.objcMsgSendBool1(app, darwinLib.selActivateWithOptions, nsAppActivateAllWindows|nsAppActivateIgnoringOtherApps) != 0 {
			activated = true
		}
	}
	return activated
}

// hideViaObjC 通过 NSRunningApplication.hide 零派生隐藏指定 Bundle ID 或名称的运行中应用。
func (e *DarwinExecutor) hideViaObjC(bundleID string, appName string) bool {
	// Step 1: 校验参数与 ObjC hide 选择器，并在自动释放池中优先按 Bundle ID 隐藏。
	if (bundleID == "" && appName == "") || darwinLib.load() != nil || !darwinLib.objcReady || darwinLib.selHide == 0 {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := darwinLib.objcAutoreleasePoolPush()
	defer darwinLib.objcAutoreleasePoolPop(pool)

	hidden := hideAppsByBundleID(bundleID)
	if hidden || appName == "" {
		return hidden
	}

	// Step 2: 未按 Bundle ID 命中时，遍历 NSWorkspace.runningApplications 按名称匹配隐藏。
	ws := darwinLib.objcMsgSend0(darwinLib.clsNSWorkspace, darwinLib.selSharedWorkspace)
	if ws == 0 {
		return false
	}
	arr := darwinLib.objcMsgSend0(ws, darwinLib.selRunningApplications)
	if arr == 0 {
		return false
	}
	count := darwinLib.objcMsgSendUInt(arr, darwinLib.selCount)
	for i := uint64(0); i < count; i++ {
		app := darwinLib.objcMsgSend1(arr, darwinLib.selObjectAtIndex, uintptr(i))
		if app == 0 {
			continue
		}
		nameRef := darwinLib.objcMsgSend0(app, darwinLib.selLocalizedName)
		if name, ok := darwinLib.goStr(nameRef); ok && strings.EqualFold(strings.TrimSpace(name), appName) {
			if darwinLib.objcMsgSendBool0(app, darwinLib.selHide) != 0 {
				hidden = true
			}
		}
	}
	return hidden
}

// hideAppsByBundleID 在当前自动释放池中查找指定 Bundle ID 的全部运行实例并调用 hide。
func hideAppsByBundleID(bundleID string) bool {
	// Step 1: 构造 CFString 并遍历 runningApplicationsWithBundleIdentifier 结果逐个隐藏。
	if bundleID == "" {
		return false
	}
	cfBid := darwinLib.cfStr(bundleID)
	if cfBid == 0 {
		return false
	}
	defer darwinLib.cfRelease(cfBid)

	arr := darwinLib.objcMsgSend1(darwinLib.clsNSRunningApplication, darwinLib.selRunningAppsWithBundleID, cfBid)
	if arr == 0 {
		return false
	}
	count := darwinLib.objcMsgSendUInt(arr, darwinLib.selCount)
	hidden := false
	for i := uint64(0); i < count; i++ {
		app := darwinLib.objcMsgSend1(arr, darwinLib.selObjectAtIndex, uintptr(i))
		if app != 0 && darwinLib.objcMsgSendBool0(app, darwinLib.selHide) != 0 {
			hidden = true
		}
	}
	return hidden
}

// waitUntilNotFrontmost 在有界窗口内轮询实时前景应用，确认目标应用已真正离开前台并同步缓存。
func (e *DarwinExecutor) waitUntilNotFrontmost(ctx context.Context, bundleID, appName string) (bool, error) {
	// Step 1: 立即采样一次，若前台已切离目标应用则失效滚动缓存并成功返回。
	deadline := time.Now().Add(hideVerifyTimeout)
	ticker := time.NewTicker(hideVerifyInterval)
	defer ticker.Stop()

	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if front, err := e.frontmostAppLive(ctx); err == nil && !matchesTargetFrontmost(front, bundleID, appName) {
			scrollWinCache.invalidate()
			return true, nil
		}
		if time.Now().After(deadline) {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-ticker.C:
		}
	}
}

// hideViaAppleScript 通过有界 System Events AppleScript 隐藏指定 Bundle ID 或名称的目标进程。
func hideViaAppleScript(ctx context.Context, bundleID, appName string) bool {
	// Step 1: 在有界超时上下文下依次尝试按 Bundle ID 与进程名称隐藏。
	subCtx, cancel := context.WithTimeout(ctx, appleScriptTimeout)
	defer cancel()
	if bundleID != "" {
		script := "on run argv\ntell application \"System Events\" to set visible of every process whose bundle identifier is (item 1 of argv) to false\nend run"
		if err := exec.CommandContext(subCtx, "/usr/bin/osascript", "-e", script, "--", bundleID).Run(); err == nil {
			return true
		}
	}
	if appName != "" {
		script := "on run argv\ntell application \"System Events\" to set visible of every process whose name is (item 1 of argv) to false\nend run"
		if err := exec.CommandContext(subCtx, "/usr/bin/osascript", "-e", script, "--", appName).Run(); err == nil {
			return true
		}
	}
	return false
}

// HideApp 隐藏指定的运行中 macOS 应用并轮询验证前景已真正切离，防止全屏空间静默无响应。
func (e *DarwinExecutor) HideApp(ctx context.Context, bundleID string, appName string) error {
	// Step 1: 校验参数与上下文，优先使用零派生 NSRunningApplication.hide 并验证前景变化。
	b := strings.TrimSpace(bundleID)
	a := strings.TrimSpace(appName)
	if b == "" && a == "" {
		return errors.New("HideApp requires bundleID or appName")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.hideViaObjC(b, a) {
		if left, err := e.waitUntilNotFrontmost(ctx, b, a); err != nil {
			return err
		} else if left {
			return nil
		}
	}

	// Step 2: ObjC 未生效或前景未切离时回退至 System Events AppleScript 并再次验证。
	if hideViaAppleScript(ctx, b, a) {
		if left, err := e.waitUntilNotFrontmost(ctx, b, a); err != nil {
			return err
		} else if left {
			return nil
		}
	}

	// Step 3: 前景仍停留在目标应用（如 macOS 全屏空间）时明确返回错误，触发上层切回兜底。
	target := b
	if target == "" {
		target = a
	}
	return fmt.Errorf("failed to hide app %q (still frontmost)", target)
}

// matchesTargetFrontmost 判断当前前景应用是否与指定的 Bundle ID 或应用名称大小写不敏感匹配。
func matchesTargetFrontmost(front FrontmostApp, bundleID string, appName string) bool {
	if b := strings.TrimSpace(bundleID); b != "" && strings.EqualFold(strings.TrimSpace(front.BundleID), b) {
		return true
	}
	if a := strings.TrimSpace(appName); a != "" && strings.EqualFold(strings.TrimSpace(front.Name), a) {
		return true
	}
	return false
}

// activateViaAppleScriptArgv 通过带 argv 参数与 500ms 超时的 AppleScript 唤起目标应用。
func activateViaAppleScriptArgv(ctx context.Context, bundleID, appName string) error {
	// Step 1: 构造有界超时子上下文，按 Bundle ID 或应用名触发 activate。
	subCtx, cancel := context.WithTimeout(ctx, appleScriptTimeout)
	defer cancel()
	if bundleID != "" {
		script := "on run argv\ntell application id (item 1 of argv) to activate\nend run"
		return exec.CommandContext(subCtx, "/usr/bin/osascript", "-e", script, "--", bundleID).Run()
	}
	if appName != "" {
		script := "on run argv\ntell application (item 1 of argv) to activate\nend run"
		return exec.CommandContext(subCtx, "/usr/bin/osascript", "-e", script, "--", appName).Run()
	}
	return nil
}

// triggerAppActivation 执行目标应用的初始唤醒动作：优先 ObjC 激活，未命中时调用 /usr/bin/open。
func (e *DarwinExecutor) triggerAppActivation(ctx context.Context, bundleID, appName string) (usedObjC bool, openErr error) {
	// Step 1: 优先对已运行应用执行零派生 ObjC 唤醒，否则回退 /usr/bin/open 启动。
	if bundleID != "" && e.activateViaObjC(bundleID) {
		return true, nil
	}
	if bundleID != "" {
		openErr = exec.CommandContext(ctx, "/usr/bin/open", "-b", bundleID).Run()
		if openErr != nil && appName != "" {
			openErr = exec.CommandContext(ctx, "/usr/bin/open", "-a", appName).Run()
		}
		return false, openErr
	}
	return false, exec.CommandContext(ctx, "/usr/bin/open", "-a", appName).Run()
}

// settleAfterActivation 在目标成为前景后失效滚动窗口缓存并等待 Electron/AppKit 完成焦点稳定。
func settleAfterActivation(ctx context.Context) error {
	scrollWinCache.invalidate()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(activateSettleDelay):
		return nil
	}
}

// runOpenActivationFallback 通过 /usr/bin/open 唤起目标应用并在短窗口内轮询确认前景切换。
func (e *DarwinExecutor) runOpenActivationFallback(ctx context.Context, bundleID, appName string, overallDeadline time.Time) (bool, error) {
	// Step 1: 优先按 Bundle ID 执行 /usr/bin/open -b，失败时按应用名回退 /usr/bin/open -a。
	if bundleID != "" {
		if err := exec.CommandContext(ctx, "/usr/bin/open", "-b", bundleID).Run(); err != nil && appName != "" {
			_ = exec.CommandContext(ctx, "/usr/bin/open", "-a", appName).Run()
		}
	} else if appName != "" {
		_ = exec.CommandContext(ctx, "/usr/bin/open", "-a", appName).Run()
	}

	// Step 2: 在 300ms 窗口内轮询实时前景状态，命中后直接返回以避免多余 AppleScript 阻塞。
	openDeadline := time.Now().Add(activateOpenPollTimeout)
	if overallDeadline.Before(openDeadline) {
		openDeadline = overallDeadline
	}
	ticker := time.NewTicker(activatePollInterval)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if front, err := e.frontmostAppLive(ctx); err == nil && matchesTargetFrontmost(front, bundleID, appName) {
			return true, nil
		}
		if time.Now().After(openDeadline) {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-ticker.C:
		}
	}
}

// runActivationFallback 在 macOS 14+ 协作激活未立即生效时，先尝试 /usr/bin/open 验证，必要时再回退 AppleScript。
func (e *DarwinExecutor) runActivationFallback(ctx context.Context, bundleID, appName string, usedObjC bool, overallDeadline time.Time) (bool, error) {
	// Step 1: 若初始路径仅调用了 ObjC，则先通过 /usr/bin/open 唤起并等待最多 300ms 确认前景切换。
	if usedObjC {
		matched, err := e.runOpenActivationFallback(ctx, bundleID, appName, overallDeadline)
		if err != nil || matched {
			return matched, err
		}
	}

	// Step 2: 仅当 /usr/bin/open 未将目标切至前景时，才执行有界 AppleScript 回退。
	_ = activateViaAppleScriptArgv(ctx, bundleID, appName)
	if front, err := e.frontmostAppLive(ctx); err == nil && matchesTargetFrontmost(front, bundleID, appName) {
		return true, nil
	}
	return false, nil
}

// ActivateApp 唤醒指定 macOS 应用并轮询确认其成为前景窗口，70ms 后先升级 open 验证再按需回退 AppleScript。
func (e *DarwinExecutor) ActivateApp(ctx context.Context, bundleID string, appName string) error {
	// Step 1: 校验参数，若目标已在前景则零延迟直接返回。
	b := strings.TrimSpace(bundleID)
	a := strings.TrimSpace(appName)
	if b == "" && a == "" {
		return errors.New("ActivateApp requires bundleID or appName")
	}
	if front, err := e.frontmostAppLive(ctx); err == nil && matchesTargetFrontmost(front, b, a) {
		return nil
	}

	// Step 2: 触发初始唤醒并在 1200ms 截止时间内轮询前景状态，70ms 后触发分级回退路径。
	usedObjC, openErr := e.triggerAppActivation(ctx, b, a)
	start := time.Now()
	deadline := start.Add(activatePollTimeout)
	triedFallback := false
	ticker := time.NewTicker(activatePollInterval)
	defer ticker.Stop()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if front, err := e.frontmostAppLive(ctx); err == nil && matchesTargetFrontmost(front, b, a) {
			return settleAfterActivation(ctx)
		}
		if !triedFallback && time.Since(start) >= activateFallbackAfter {
			triedFallback = true
			matched, err := e.runActivationFallback(ctx, b, a, usedObjC, deadline)
			if err != nil {
				return err
			}
			if matched {
				return settleAfterActivation(ctx)
			}
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}

	// Step 3: 超时未切至前景时返回可诊断错误。
	target := b
	if target == "" {
		target = a
	}
	if openErr != nil {
		return fmt.Errorf("activate %q: %w", target, openErr)
	}
	return fmt.Errorf("%w: %s", ErrActivateTimeout, target)
}
