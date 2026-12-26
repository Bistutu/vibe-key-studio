//go:build darwin

package au05

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	kCFStringEncodingUTF8        uint32 = 0x08000100
	kCFNumberSInt32Type          int64  = 3
	kIOHIDOptionsTypeNone        uint32 = 0
	kIOHIDOptionsTypeSeizeDevice uint32 = 0x01
	kIOHIDReportTypeOutput       uint32 = 1
	kIOHIDRequestTypeListenEvent uint32 = 1

	standardHIDUsagePage uint16 = 0x0C

	kIOHIDAccessTypeGranted uint32 = 0
	kIOHIDAccessTypeDenied  uint32 = 1
	kIOHIDAccessTypeUnknown uint32 = 2

	kIOReturnSuccess         int32 = 0
	kIOReturnExclusiveAccess int32 = -536870203 // 0xe00002c5
	kIOReturnNotPermitted    int32 = -536870174 // 0xe00002e2
)

// HIDDeviceInfo 描述 macOS IOKit 枚举到的 HID 接口元数据（只读诊断用）。
type HIDDeviceInfo struct {
	VendorID         uint16 `json:"vendorId"`
	ProductID        uint16 `json:"productId"`
	PrimaryUsagePage uint16 `json:"primaryUsagePage"`
	PrimaryUsage     uint16 `json:"primaryUsage"`
	Product          string `json:"product"`
	Manufacturer     string `json:"manufacturer"`
	MaxInputReport   int32  `json:"maxInputReport"`
	MaxOutputReport  int32  `json:"maxOutputReport"`
}

type darwinHIDAPI struct {
	initErr error

	// libc
	malloc func(uintptr) uintptr
	free   func(uintptr)
	memcpy func(dst unsafe.Pointer, src uintptr, n uintptr) uintptr

	// CoreFoundation
	kCFRunLoopDefaultMode     uintptr
	cfStringCreateWithCString func(alloc uintptr, cStr *byte, encoding uint32) uintptr
	cfStringGetCString        func(theString uintptr, buffer *byte, bufferSize int64, encoding uint32) bool
	cfNumberGetValue          func(number uintptr, theType int64, valuePtr *int32) bool
	cfGetTypeID               func(cf uintptr) uintptr
	cfStringGetTypeID         func() uintptr
	cfNumberGetTypeID         func() uintptr
	cfRelease                 func(cf uintptr)
	cfRunLoopGetCurrent       func() uintptr
	cfRunLoopRunInMode        func(mode uintptr, seconds float64, returnAfterSourceHandled bool) int32
	cfRunLoopStop             func(rl uintptr)

	// IOKit 服务枚举与 HID 设备接口
	ioServiceMatching                      func(name *byte) uintptr
	ioServiceGetMatchingServices           func(mainPort uint32, matching uintptr, existing *uint32) int32
	ioIteratorNext                         func(iterator uint32) uint32
	ioObjectRelease                        func(object uint32) int32
	ioHIDDeviceCreate                      func(alloc uintptr, service uint32) uintptr
	ioHIDDeviceGetProperty                 func(dev, key uintptr) uintptr
	ioHIDDeviceOpen                        func(dev uintptr, options uint32) int32
	ioHIDDeviceClose                       func(dev uintptr, options uint32) int32
	ioHIDDeviceScheduleWithRunLoop         func(dev, rl, mode uintptr)
	ioHIDDeviceUnscheduleFromRunLoop       func(dev, rl, mode uintptr)
	ioHIDDeviceRegisterRemovalCallback     func(dev, cb, ctx uintptr)
	ioHIDDeviceRegisterInputReportCallback func(dev, report uintptr, reportLen int64, cb, ctx uintptr)
	ioHIDDeviceSetReport                   func(dev uintptr, reportType uint32, reportID int64, report *byte, reportLen int64) int32
	ioHIDCheckAccess                       func(reqType uint32) uint32
	ioHIDRequestAccess                     func(reqType uint32) bool
}

var (
	hidAPIOnce sync.Once
	hidAPI     *darwinHIDAPI
)

// getDarwinHIDAPI 懒加载并缓存 macOS libSystem、CoreFoundation 与 IOKit 动态库符号。
func getDarwinHIDAPI() (*darwinHIDAPI, error) {
	// Step 1: 通过 sync.Once 仅初始化一次所有系统框架句柄与函数指针。
	hidAPIOnce.Do(func() {
		api := &darwinHIDAPI{}
		libc, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			api.initErr = fmt.Errorf("dlopen libSystem: %w", err)
			hidAPI = api
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			api.initErr = fmt.Errorf("dlopen CoreFoundation: %w", err)
			hidAPI = api
			return
		}
		iokit, err := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			api.initErr = fmt.Errorf("dlopen IOKit: %w", err)
			hidAPI = api
			return
		}

		purego.RegisterLibFunc(&api.malloc, libc, "malloc")
		purego.RegisterLibFunc(&api.free, libc, "free")
		purego.RegisterLibFunc(&api.memcpy, libc, "memcpy")
		if err := registerCoreFoundationFuncs(api, cf); err != nil {
			api.initErr = err
			hidAPI = api
			return
		}
		registerIOKitFuncs(api, iokit)
		hidAPI = api
	})
	return hidAPI, hidAPI.initErr
}

// registerCoreFoundationFuncs 注册 CoreFoundation 字符串、数值与 RunLoop 符号。
func registerCoreFoundationFuncs(api *darwinHIDAPI, cf uintptr) error {
	// Step 1: 解析 kCFRunLoopDefaultMode 全局符号并解引用得到实际 CFStringRef。
	symRunLoopMode, err := purego.Dlsym(cf, "kCFRunLoopDefaultMode")
	if err != nil {
		return fmt.Errorf("dlsym kCFRunLoopDefaultMode: %w", err)
	}
	var rlMode uintptr
	api.memcpy(unsafe.Pointer(&rlMode), symRunLoopMode, unsafe.Sizeof(rlMode))
	api.kCFRunLoopDefaultMode = rlMode

	// Step 2: 注册所有 CoreFoundation C API 包装器。
	purego.RegisterLibFunc(&api.cfStringCreateWithCString, cf, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&api.cfStringGetCString, cf, "CFStringGetCString")
	purego.RegisterLibFunc(&api.cfNumberGetValue, cf, "CFNumberGetValue")
	purego.RegisterLibFunc(&api.cfGetTypeID, cf, "CFGetTypeID")
	purego.RegisterLibFunc(&api.cfStringGetTypeID, cf, "CFStringGetTypeID")
	purego.RegisterLibFunc(&api.cfNumberGetTypeID, cf, "CFNumberGetTypeID")
	purego.RegisterLibFunc(&api.cfRelease, cf, "CFRelease")
	purego.RegisterLibFunc(&api.cfRunLoopGetCurrent, cf, "CFRunLoopGetCurrent")
	purego.RegisterLibFunc(&api.cfRunLoopRunInMode, cf, "CFRunLoopRunInMode")
	purego.RegisterLibFunc(&api.cfRunLoopStop, cf, "CFRunLoopStop")
	return nil
}

// registerIOKitFuncs 注册 IOKit 服务枚举、HID 设备读写与权限查询符号。
func registerIOKitFuncs(api *darwinHIDAPI, iokit uintptr) {
	// Step 1: 注册核心服务匹配与 HID 设备生命周期符号。
	purego.RegisterLibFunc(&api.ioServiceMatching, iokit, "IOServiceMatching")
	purego.RegisterLibFunc(&api.ioServiceGetMatchingServices, iokit, "IOServiceGetMatchingServices")
	purego.RegisterLibFunc(&api.ioIteratorNext, iokit, "IOIteratorNext")
	purego.RegisterLibFunc(&api.ioObjectRelease, iokit, "IOObjectRelease")
	purego.RegisterLibFunc(&api.ioHIDDeviceCreate, iokit, "IOHIDDeviceCreate")
	purego.RegisterLibFunc(&api.ioHIDDeviceGetProperty, iokit, "IOHIDDeviceGetProperty")
	purego.RegisterLibFunc(&api.ioHIDDeviceOpen, iokit, "IOHIDDeviceOpen")
	purego.RegisterLibFunc(&api.ioHIDDeviceClose, iokit, "IOHIDDeviceClose")
	purego.RegisterLibFunc(&api.ioHIDDeviceScheduleWithRunLoop, iokit, "IOHIDDeviceScheduleWithRunLoop")
	purego.RegisterLibFunc(&api.ioHIDDeviceUnscheduleFromRunLoop, iokit, "IOHIDDeviceUnscheduleFromRunLoop")
	purego.RegisterLibFunc(&api.ioHIDDeviceRegisterRemovalCallback, iokit, "IOHIDDeviceRegisterRemovalCallback")
	purego.RegisterLibFunc(&api.ioHIDDeviceRegisterInputReportCallback, iokit, "IOHIDDeviceRegisterInputReportCallback")
	purego.RegisterLibFunc(&api.ioHIDDeviceSetReport, iokit, "IOHIDDeviceSetReport")

	// Step 2: 可选注册 macOS 10.15+ 输入监控权限查询与申请接口。
	if _, err := purego.Dlsym(iokit, "IOHIDCheckAccess"); err == nil {
		purego.RegisterLibFunc(&api.ioHIDCheckAccess, iokit, "IOHIDCheckAccess")
	}
	if _, err := purego.Dlsym(iokit, "IOHIDRequestAccess"); err == nil {
		purego.RegisterLibFunc(&api.ioHIDRequestAccess, iokit, "IOHIDRequestAccess")
	}
}

// 全局回调注册表：确保 purego.NewCallback 仅分配一次（进程级有数量上限且不释放）。
var (
	hidRegMu         sync.RWMutex
	hidRegNext       uintptr = 1
	hidRegistry              = map[uintptr]*IOKitTransport{}
	hidCallbacksOnce sync.Once
	cbDeviceRemoved  uintptr
	cbInputReport    uintptr
)

// ensureHIDCallbacks 仅初始化一次 IOKit 设备拔出与输入报文 C 回调桥接函数。
func ensureHIDCallbacks() {
	// Step 1: 使用 sync.Once 创建两个全局复用的 purego 回调句柄。
	hidCallbacksOnce.Do(func() {
		cbDeviceRemoved = purego.NewCallback(func(ctx uintptr, result int32, sender uintptr) {
			hidRegMu.RLock()
			t := hidRegistry[ctx]
			hidRegMu.RUnlock()
			if t != nil {
				t.handleRemoved(sender)
			}
		})
		cbInputReport = purego.NewCallback(func(ctx uintptr, result int32, sender uintptr, reportType uint32, reportID uint32, report uintptr, reportLen int64) {
			hidRegMu.RLock()
			t := hidRegistry[ctx]
			hidRegMu.RUnlock()
			if t != nil {
				t.handleInputReport(result, reportID, report, reportLen)
			}
		})
	})
}

type hidEventKind uint8

const (
	hidEventReport hidEventKind = iota + 1
	hidEventConn
)

type hidDispatchEvent struct {
	kind      hidEventKind
	report    []byte
	connected bool
	err       error
}

// IOKitTransport 通过 purego + IOKit.framework 实现纯 Go（CGO_ENABLED=0）macOS AU05 HID 驱动。
type IOKitTransport struct {
	// SkipInterface2Seize 禁用接口 2（0x0C）独占抓取（供只读诊断探针使用）。
	SkipInterface2Seize bool

	mu   sync.Mutex
	ioMu sync.RWMutex // SendReport 持读锁，设备关闭/释放持写锁，彻底消除 UAF

	api          *darwinHIDAPI
	ctxID        uintptr
	runLoop      uintptr
	device       uintptr
	seizedIface2 uintptr // 可选接口 2（0x0C）独占句柄，用于拦截离线 WorkBuddy 快捷键
	reportBuf    uintptr // libc 分配的非 GC 原始报文缓冲区，仅在 <-doneCh 后释放
	lastErr      string
	closed       bool
	started      bool
	stopCh       chan struct{}
	doneCh       chan struct{}
	dispatchCh   chan hidDispatchEvent
	dispatchDone chan struct{}
	scanCount    atomic.Int64

	onReport func([]byte)
	onConn   func(bool, error)
}

// NewIOKitTransport 创建 macOS 实机 AU05 IOKit HID 传输实例。
func NewIOKitTransport() *IOKitTransport {
	return &IOKitTransport{}
}

// Name 返回实机 IOKit 传输层名称。
func (t *IOKitTransport) Name() string { return "iokit" }

// Start 初始化 libc 缓冲区、异步事件分发协程与绑定 OS 线程的 CFRunLoop 工作线程。
func (t *IOKitTransport) Start(onReport func(report []byte), onConn func(connected bool, err error)) error {
	// Step 1: 加载系统框架符号并确保全局回调已注册。
	api, err := getDarwinHIDAPI()
	if err != nil {
		return err
	}
	ensureHIDCallbacks()

	// Step 2: 在互斥锁下分配非 GC 缓冲区、初始化通道并注册到全局路由表。
	t.mu.Lock()
	if t.started {
		t.mu.Unlock()
		return errors.New("au05 iokit transport already started")
	}
	buf := api.malloc(256)
	if buf == 0 {
		t.mu.Unlock()
		return errors.New("au05 iokit: libc malloc(256) returned NULL")
	}
	t.api, t.onReport, t.onConn = api, onReport, onConn
	t.closed, t.started, t.lastErr, t.reportBuf = false, true, "", buf
	t.stopCh = make(chan struct{})
	t.doneCh = make(chan struct{})
	t.dispatchCh = make(chan hidDispatchEvent, 128)
	t.dispatchDone = make(chan struct{})
	t.scanCount.Store(0)

	hidRegMu.Lock()
	t.ctxID = hidRegNext
	hidRegNext++
	hidRegistry[t.ctxID] = t
	hidRegMu.Unlock()
	dispatchCh, dispatchDone := t.dispatchCh, t.dispatchDone
	t.mu.Unlock()

	// Step 3: 启动 FIFO 回调派发协程与固定 OS 线程的 RunLoop 协程并等待首次扫描完成。
	go t.dispatchWorker(dispatchCh, dispatchDone)
	readyCh := make(chan struct{}, 1)
	go t.runLoopWorker(readyCh)
	<-readyCh
	return nil
}

// dispatchWorker 按严格 FIFO 顺序在独立协程中投递回调，避免订阅方重入 Close 造成自死锁。
func (t *IOKitTransport) dispatchWorker(ch <-chan hidDispatchEvent, done chan struct{}) {
	// Step 1: 持续消费事件通道直至 Close 释放，关闭后自动忽略过期事件。
	defer close(done)
	for ev := range ch {
		t.mu.Lock()
		closed, onReport, onConn := t.closed, t.onReport, t.onConn
		t.mu.Unlock()
		if closed {
			continue
		}
		if ev.kind == hidEventReport && onReport != nil {
			onReport(ev.report)
		} else if ev.kind == hidEventConn && onConn != nil {
			onConn(ev.connected, ev.err)
		}
	}
}

// enqueueEvent 将报文或连接事件写入分发通道；满载时淘汰最旧非连接报文以保全最新抬起与拔出事件。
func (t *IOKitTransport) enqueueEvent(ev hidDispatchEvent) {
	// Step 1: 尝试快速非阻塞入队，若已关闭则直接返回。
	t.mu.Lock()
	if t.closed || t.dispatchCh == nil {
		t.mu.Unlock()
		return
	}
	ch, stop := t.dispatchCh, t.stopCh
	t.mu.Unlock()

	select {
	case ch <- ev:
		return
	case <-stop:
		return
	default:
	}

	// Step 2: 通道满时循环淘汰一条最旧的非连接事件并重试入队。
	for range 4 {
		select {
		case old, ok := <-ch:
			if !ok {
				return
			}
			if old.kind == hidEventConn && ev.kind != hidEventConn {
				select {
				case ch <- old:
				default:
				}
				continue
			}
		case <-stop:
			return
		default:
		}
		select {
		case ch <- ev:
			return
		case <-stop:
			return
		default:
		}
	}
}

// runLoopWorker 在锁定 OS 线程上驱动 IOKit HID 事件循环并在断连时以退避定时器扫描热插拔。
func (t *IOKitTransport) runLoopWorker(readyCh chan<- struct{}) {
	// Step 1: 绑定当前协程到固定 OS 线程，保存 CFRunLoop 句柄并执行首次设备扫描。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.doneCh)

	api := t.api
	rl := api.cfRunLoopGetCurrent()
	t.mu.Lock()
	t.runLoop = rl
	stopCh := t.stopCh
	t.mu.Unlock()

	t.scanAndOpenVendorDevice(rl)
	readyCh <- struct{}{}

	// Step 2: 已连接时通过 30s CFRunLoopRunInMode 零延迟响应 HID 回调；断连时退避扫描。
	const (
		minBackoff   = 500 * time.Millisecond
		maxBackoff   = 2 * time.Second
		backoffStep  = 500 * time.Millisecond
		connectedSec = 30.0
	)
	backoff, wasConnected := minBackoff, t.IsConnected()
	for !t.isClosed() {
		if t.IsConnected() {
			wasConnected, backoff = true, minBackoff
			api.cfRunLoopRunInMode(api.kCFRunLoopDefaultMode, connectedSec, false)
			continue
		}
		if wasConnected {
			wasConnected, backoff = false, minBackoff
		}
		if !waitReconnectBackoff(stopCh, backoff) || t.isClosed() {
			break
		}
		t.scanAndOpenVendorDevice(rl)
		if !t.IsConnected() && backoff < maxBackoff {
			backoff = min(backoff+backoffStep, maxBackoff)
		}
	}

	// Step 3: 退出前在同一线程安全释放 HID 设备与接口 2 句柄。
	t.closeDeviceLocked(rl)
	t.mu.Lock()
	t.runLoop = 0
	t.mu.Unlock()
}

// waitReconnectBackoff 使用 Go 定时器等待断连重扫退避时间，并在 stopCh 关闭时立即唤醒。
func waitReconnectBackoff(stopCh <-chan struct{}, d time.Duration) bool {
	// Step 1: 创建单次定时器并确保函数退出时停止，避免泄漏定时器资源。
	timer := time.NewTimer(d)
	defer timer.Stop()
	// Step 2: 阻塞等待退避到期或传输层停止信号。
	select {
	case <-stopCh:
		return false
	case <-timer.C:
		return true
	}
}

// isClosed 返回传输层是否已收到关闭信号。
func (t *IOKitTransport) isClosed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

// closeDeviceLocked 在 ioMu 写锁下注销回调、反调度、关闭并释放接口 3 与接口 2 句柄。
func (t *IOKitTransport) closeDeviceLocked(rl uintptr) {
	// Step 1: 持 ioMu 写锁原子取走设备句柄，阻止并发 SendReport 访问已释放对象。
	t.ioMu.Lock()
	dev, iface2, api, buf := t.device, t.seizedIface2, t.api, t.reportBuf
	t.device, t.seizedIface2 = 0, 0

	// Step 2: 依次释放接口 3（厂商通道）与接口 2（可选独占句柄）。
	if dev != 0 && api != nil {
		api.ioHIDDeviceRegisterInputReportCallback(dev, buf, 0, 0, 0)
		api.ioHIDDeviceRegisterRemovalCallback(dev, 0, 0)
		if rl != 0 {
			api.ioHIDDeviceUnscheduleFromRunLoop(dev, rl, api.kCFRunLoopDefaultMode)
		}
		api.ioHIDDeviceClose(dev, kIOHIDOptionsTypeNone)
		api.cfRelease(dev)
	}
	if iface2 != 0 && api != nil {
		api.ioHIDDeviceClose(iface2, kIOHIDOptionsTypeNone)
		api.cfRelease(iface2)
	}
	t.ioMu.Unlock()
}

// scanAndOpenVendorDevice 枚举 IOHIDDevice 服务并仅打开 AU05 厂商接口 3（0xFFFC）。
func (t *IOKitTransport) scanAndOpenVendorDevice(rl uintptr) {
	// Step 1: 创建 IOHIDDevice 服务迭代器用于逐接口精确匹配。
	t.scanCount.Add(1)
	api := t.api
	className := append([]byte("IOHIDDevice"), 0)
	matching := api.ioServiceMatching(&className[0])
	if matching == 0 {
		return
	}
	var iter uint32
	if api.ioServiceGetMatchingServices(0, matching, &iter) != kIOReturnSuccess || iter == 0 {
		if iter != 0 {
			api.ioObjectRelease(iter)
		}
		return
	}
	defer api.ioObjectRelease(iter)

	// Step 2: 遍历全部 HID 接口，找到第一个成功打开的 AU05 接口 3 即完成连接。
	var lastOpenErr error
	for {
		svc := api.ioIteratorNext(iter)
		if svc == 0 {
			break
		}
		opened, openErr := t.tryOpenVendorService(rl, svc)
		if opened {
			return
		}
		if openErr != nil {
			lastOpenErr = openErr
		}
	}

	// Step 3: 若全部匹配接口均打开失败，仅在错误信息变化时向上层去重上报。
	if lastOpenErr != nil {
		t.mu.Lock()
		changed := t.lastErr != lastOpenErr.Error()
		t.lastErr = lastOpenErr.Error()
		t.mu.Unlock()
		if changed {
			t.enqueueEvent(hidDispatchEvent{kind: hidEventConn, connected: false, err: lastOpenErr})
		}
	}
}

// tryOpenVendorService 检查单个 IOKit 服务是否为 AU05 接口 3，并尝试打开、绑定 RunLoop 与可选抓取接口 2。
func (t *IOKitTransport) tryOpenVendorService(rl uintptr, svc uint32) (bool, error) {
	// Step 1: 创建 IOHIDDevice 句柄并立即释放底层 IOService 引用，核验 VID/PID/UsagePage。
	api := t.api
	dev := api.ioHIDDeviceCreate(0, svc)
	api.ioObjectRelease(svc)
	if dev == 0 {
		return false, nil
	}
	vid, okV := getDeviceInt32Prop(api, dev, "VendorID")
	pid, okP := getDeviceInt32Prop(api, dev, "ProductID")
	up, okU := getDeviceInt32Prop(api, dev, "PrimaryUsagePage")
	if !okV || !okP || !okU || uint16(vid) != VendorID || uint16(pid) != ProductID || uint16(up) != VendorUsagePage {
		api.cfRelease(dev)
		return false, nil
	}

	// Step 2: 打开接口 3 并处理权限拒绝或冲突错误。
	if ret := api.ioHIDDeviceOpen(dev, kIOHIDOptionsTypeNone); ret != kIOReturnSuccess {
		api.cfRelease(dev)
		return false, classifyHIDOpenError(ret)
	}
	t.mu.Lock()
	closed, buf, ctxID := t.closed, t.reportBuf, t.ctxID
	if !closed {
		t.lastErr = ""
	}
	t.mu.Unlock()
	if closed {
		api.ioHIDDeviceClose(dev, kIOHIDOptionsTypeNone)
		api.cfRelease(dev)
		return true, nil
	}

	// Step 3: 持 ioMu 写锁绑定 RunLoop 与输入/拔出回调，并可选独占接口 2 拦截离线快捷键。
	t.ioMu.Lock()
	t.device = dev
	api.ioHIDDeviceScheduleWithRunLoop(dev, rl, api.kCFRunLoopDefaultMode)
	api.ioHIDDeviceRegisterRemovalCallback(dev, cbDeviceRemoved, ctxID)
	api.ioHIDDeviceRegisterInputReportCallback(dev, buf, ReportSize, cbInputReport, ctxID)
	t.ioMu.Unlock()

	if !t.SkipInterface2Seize {
		t.trySeizeInterface2()
	}
	t.enqueueEvent(hidDispatchEvent{kind: hidEventConn, connected: true})
	return true, nil
}

// classifyHIDOpenError 将 IOHIDDeviceOpen 返回的 IOReturn 映射为可读诊断错误。
func classifyHIDOpenError(ret int32) error {
	// Step 1: 根据权限拒绝、独占冲突与其他 IOReturn 错误码返回清晰中文/英文诊断信息。
	switch ret {
	case kIOReturnNotPermitted:
		return fmt.Errorf("IOHIDDeviceOpen permission denied (0x%08x): grant Input Monitoring", uint32(ret))
	case kIOReturnExclusiveAccess:
		return fmt.Errorf("IOHIDDeviceOpen exclusive access conflict (0x%08x): quit Ulanzi Studio or another AU05 driver", uint32(ret))
	default:
		return fmt.Errorf("IOHIDDeviceOpen failed: 0x%08x", uint32(ret))
	}
}

// handleRemoved 在 USB 接收器拔出时安全关闭接口 3 与接口 2 句柄并派发断连通知。
func (t *IOKitTransport) handleRemoved(device uintptr) {
	// Step 1: 读取当前 RunLoop 与缓冲区指针，并在 ioMu 写锁下校验句柄匹配。
	if device == 0 {
		return
	}
	t.mu.Lock()
	rl, buf := t.runLoop, t.reportBuf
	t.mu.Unlock()

	t.ioMu.Lock()
	if t.device != device {
		t.ioMu.Unlock()
		return
	}
	api, iface2 := t.api, t.seizedIface2
	t.device, t.seizedIface2 = 0, 0

	// Step 2: 依次反注册回调、关闭并释放接口 3 及接口 2，随后通知上层断连。
	api.ioHIDDeviceRegisterInputReportCallback(device, buf, 0, 0, 0)
	api.ioHIDDeviceRegisterRemovalCallback(device, 0, 0)
	if rl != 0 {
		api.ioHIDDeviceUnscheduleFromRunLoop(device, rl, api.kCFRunLoopDefaultMode)
	}
	api.ioHIDDeviceClose(device, kIOHIDOptionsTypeNone)
	api.cfRelease(device)
	if iface2 != 0 {
		api.ioHIDDeviceClose(iface2, kIOHIDOptionsTypeNone)
		api.cfRelease(iface2)
	}
	t.ioMu.Unlock()
	t.enqueueEvent(hidDispatchEvent{kind: hidEventConn, connected: false})
}

// handleInputReport 从非 GC 缓冲区复制入站厂商 HID 报文，标准化 0x55 前缀后入队分发。
func (t *IOKitTransport) handleInputReport(result int32, reportID uint32, reportPtr uintptr, reportLen int64) {
	// Step 1: 过滤错误状态、空指针及非 0x55 厂商 Report ID。
	if result != kIOReturnSuccess || reportPtr == 0 || reportLen <= 0 {
		return
	}
	if reportID != 0 && reportID != uint32(VendorReportID) {
		return
	}
	if reportLen > 256 {
		reportLen = 256
	}

	// Step 2: 立即将 C 缓冲区数据拷贝至 Go 切片并在需要时补齐 0x55 Report ID 头。
	cp := make([]byte, int(reportLen))
	t.api.memcpy(unsafe.Pointer(&cp[0]), reportPtr, uintptr(reportLen))
	runtime.KeepAlive(cp)
	if reportID == uint32(VendorReportID) && cp[0] != VendorReportID && len(cp) >= ReportSize-1 {
		prefixed := make([]byte, ReportSize)
		prefixed[0] = VendorReportID
		copy(prefixed[1:], cp[:ReportSize-1])
		cp = prefixed
	}
	t.enqueueEvent(hidDispatchEvent{kind: hidEventReport, report: cp})
}

// SendReport 在 ioMu 读锁保护下通过 IOHIDDeviceSetReport 发送 64 字节 0x55 加密报文。
func (t *IOKitTransport) SendReport(report [ReportSize]byte) error {
	// Step 1: 持 ioMu 读锁检查设备有效性并直接传递 *byte 指针调用 IOKit 写入接口。
	t.ioMu.RLock()
	dev, api := t.device, t.api
	if dev == 0 || api == nil {
		t.ioMu.RUnlock()
		return errors.New("au05 iokit device not connected")
	}
	ret := api.ioHIDDeviceSetReport(dev, kIOHIDReportTypeOutput, int64(VendorReportID), &report[0], int64(len(report)))
	t.ioMu.RUnlock()

	// Step 2: 转换 IOKit 返回码为明确的错误提示。
	if ret != kIOReturnSuccess {
		if ret == kIOReturnNotPermitted {
			return fmt.Errorf("IOHIDDeviceSetReport permission denied (0x%08x)", uint32(ret))
		}
		return fmt.Errorf("IOHIDDeviceSetReport failed: 0x%08x", uint32(ret))
	}
	return nil
}

// IsConnected 返回接口 3 设备句柄当前是否已打开。
func (t *IOKitTransport) IsConnected() bool {
	t.ioMu.RLock()
	connected := t.device != 0
	t.ioMu.RUnlock()
	return connected
}

// Close 停止 RunLoop、等待设备句柄释放后清理 libc 缓冲区并关闭事件分发通道。
func (t *IOKitTransport) Close() error {
	// Step 1: 原子标记关闭并取出同步句柄（保留 reportBuf 直到 RunLoop 线程彻底退出）。
	t.mu.Lock()
	if t.closed || !t.started {
		t.closed = true
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	rl, api, stopCh, done, dispatchCh, ctxID := t.runLoop, t.api, t.stopCh, t.doneCh, t.dispatchCh, t.ctxID
	t.dispatchCh = nil
	t.mu.Unlock()

	// Step 2: 唤醒退避定时器与 CFRunLoop，并等待 runLoopWorker 完成设备关闭。
	if stopCh != nil {
		close(stopCh)
	}
	if rl != 0 && api != nil {
		api.cfRunLoopStop(rl)
	}
	if done != nil {
		<-done
	}

	// Step 3: 从全局注册表摘除、释放 libc 缓冲区并关闭 FIFO 事件通道。
	hidRegMu.Lock()
	delete(hidRegistry, ctxID)
	hidRegMu.Unlock()

	t.mu.Lock()
	buf := t.reportBuf
	t.reportBuf = 0
	t.started = false
	t.mu.Unlock()
	if buf != 0 && api != nil {
		api.free(buf)
	}
	if dispatchCh != nil {
		close(dispatchCh)
	}
	return nil
}
