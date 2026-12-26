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

// HIDDeviceInfo describes a discovered macOS IOKit HID interface (read-only diagnostics).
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
	kCFRunLoopDefaultMode uintptr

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

	// IOKit Service enumeration (avoids IOHIDManagerOpen failing when Interface 2 is blocked)
	ioServiceMatching            func(name *byte) uintptr
	ioServiceGetMatchingServices func(mainPort uint32, matching uintptr, existing *uint32) int32
	ioIteratorNext               func(iterator uint32) uint32
	ioObjectRelease              func(object uint32) int32

	// IOKit HIDDevice (granular per-interface open & runloop scheduling)
	ioHIDDeviceCreate                      func(alloc uintptr, service uint32) uintptr
	ioHIDDeviceGetProperty                 func(dev, key uintptr) uintptr
	ioHIDDeviceOpen                        func(dev uintptr, options uint32) int32
	ioHIDDeviceClose                       func(dev uintptr, options uint32) int32
	ioHIDDeviceScheduleWithRunLoop         func(dev, rl, mode uintptr)
	ioHIDDeviceUnscheduleFromRunLoop       func(dev, rl, mode uintptr)
	ioHIDDeviceRegisterRemovalCallback     func(dev, cb, ctx uintptr)
	ioHIDDeviceRegisterInputReportCallback func(dev, report uintptr, reportLen int64, cb, ctx uintptr)
	ioHIDDeviceSetReport                   func(dev uintptr, reportType uint32, reportID int64, report *byte, reportLen int64) int32

	ioHIDCheckAccess   func(reqType uint32) uint32
	ioHIDRequestAccess func(reqType uint32) bool
}

var (
	hidAPIOnce sync.Once
	hidAPI     *darwinHIDAPI
)

func getDarwinHIDAPI() (*darwinHIDAPI, error) {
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

		symRunLoopMode, err := purego.Dlsym(cf, "kCFRunLoopDefaultMode")
		if err != nil {
			api.initErr = fmt.Errorf("dlsym kCFRunLoopDefaultMode: %w", err)
			hidAPI = api
			return
		}
		var rlMode uintptr
		api.memcpy(unsafe.Pointer(&rlMode), symRunLoopMode, unsafe.Sizeof(rlMode))
		api.kCFRunLoopDefaultMode = rlMode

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

		if _, err := purego.Dlsym(iokit, "IOHIDCheckAccess"); err == nil {
			purego.RegisterLibFunc(&api.ioHIDCheckAccess, iokit, "IOHIDCheckAccess")
		}
		if _, err := purego.Dlsym(iokit, "IOHIDRequestAccess"); err == nil {
			purego.RegisterLibFunc(&api.ioHIDRequestAccess, iokit, "IOHIDRequestAccess")
		}

		hidAPI = api
	})
	return hidAPI, hidAPI.initErr
}

// CheckHIDAccess checks macOS Input Monitoring permission via IOHIDCheckAccess.
func CheckHIDAccess() AccessStatus {
	api, err := getDarwinHIDAPI()
	if err != nil || api.ioHIDCheckAccess == nil {
		return AccessStatus{Granted: false, Status: "unknown"}
	}
	switch api.ioHIDCheckAccess(kIOHIDRequestTypeListenEvent) {
	case kIOHIDAccessTypeGranted:
		return AccessStatus{Granted: true, Status: "granted"}
	case kIOHIDAccessTypeDenied:
		return AccessStatus{Granted: false, Status: "denied"}
	default:
		return AccessStatus{Granted: false, Status: "unknown"}
	}
}

// RequestHIDAccess prompts macOS Input Monitoring permission via IOHIDRequestAccess.
func RequestHIDAccess() bool {
	api, err := getDarwinHIDAPI()
	if err != nil || api.ioHIDRequestAccess == nil {
		return false
	}
	return api.ioHIDRequestAccess(kIOHIDRequestTypeListenEvent)
}

func cfString(api *darwinHIDAPI, s string) uintptr {
	b := append([]byte(s), 0)
	return api.cfStringCreateWithCString(0, &b[0], kCFStringEncodingUTF8)
}

func getDeviceInt32Prop(api *darwinHIDAPI, dev uintptr, keyName string) (int32, bool) {
	k := cfString(api, keyName)
	if k == 0 {
		return 0, false
	}
	defer api.cfRelease(k)
	val := api.ioHIDDeviceGetProperty(dev, k)
	if val == 0 || api.cfGetTypeID(val) != api.cfNumberGetTypeID() {
		return 0, false
	}
	var out int32
	if !api.cfNumberGetValue(val, kCFNumberSInt32Type, &out) {
		return 0, false
	}
	return out, true
}

func getDeviceStringProp(api *darwinHIDAPI, dev uintptr, keyName string) string {
	k := cfString(api, keyName)
	if k == 0 {
		return ""
	}
	defer api.cfRelease(k)
	val := api.ioHIDDeviceGetProperty(dev, k)
	if val == 0 || api.cfGetTypeID(val) != api.cfStringGetTypeID() {
		return ""
	}
	buf := make([]byte, 256)
	if !api.cfStringGetCString(val, &buf[0], int64(len(buf)), kCFStringEncodingUTF8) {
		return ""
	}
	for i, c := range buf {
		if c == 0 {
			return string(buf[:i])
		}
	}
	return string(buf)
}

// ListMatchingHIDDevices enumerates IOHIDDevice services matching filterVID (or all if 0)
// without opening them — useful for read-only diagnostics in au05-probe.
func ListMatchingHIDDevices(filterVID uint16) ([]HIDDeviceInfo, error) {
	api, err := getDarwinHIDAPI()
	if err != nil {
		return nil, err
	}
	className := append([]byte("IOHIDDevice"), 0)
	matching := api.ioServiceMatching(&className[0])
	if matching == 0 {
		return nil, errors.New("IOServiceMatching(IOHIDDevice) returned nil")
	}
	var iter uint32
	ret := api.ioServiceGetMatchingServices(0, matching, &iter)
	if ret != kIOReturnSuccess {
		if iter != 0 {
			api.ioObjectRelease(iter)
		}
		return nil, fmt.Errorf("IOServiceGetMatchingServices failed: 0x%08x", uint32(ret))
	}
	if iter == 0 {
		return nil, nil
	}
	defer api.ioObjectRelease(iter)

	var out []HIDDeviceInfo
	for {
		svc := api.ioIteratorNext(iter)
		if svc == 0 {
			break
		}
		dev := api.ioHIDDeviceCreate(0, svc)
		api.ioObjectRelease(svc)
		if dev == 0 {
			continue
		}
		vid, _ := getDeviceInt32Prop(api, dev, "VendorID")
		if filterVID == 0 || uint16(vid) == filterVID {
			pid, _ := getDeviceInt32Prop(api, dev, "ProductID")
			up, _ := getDeviceInt32Prop(api, dev, "PrimaryUsagePage")
			u, _ := getDeviceInt32Prop(api, dev, "PrimaryUsage")
			maxIn, _ := getDeviceInt32Prop(api, dev, "MaxInputReportSize")
			maxOut, _ := getDeviceInt32Prop(api, dev, "MaxOutputReportSize")
			out = append(out, HIDDeviceInfo{
				VendorID:         uint16(vid),
				ProductID:        uint16(pid),
				PrimaryUsagePage: uint16(up),
				PrimaryUsage:     uint16(u),
				Product:          getDeviceStringProp(api, dev, "Product"),
				Manufacturer:     getDeviceStringProp(api, dev, "Manufacturer"),
				MaxInputReport:   maxIn,
				MaxOutputReport:  maxOut,
			})
		}
		api.cfRelease(dev)
	}
	return out, nil
}

// Global callback registry so purego.NewCallback thunks are allocated strictly ONCE
// (purego thunks are never freed and have a process-wide cap).
var (
	hidRegMu    sync.RWMutex
	hidRegNext  uintptr = 1
	hidRegistry         = map[uintptr]*IOKitTransport{}

	hidCallbacksOnce sync.Once
	cbDeviceRemoved  uintptr
	cbInputReport    uintptr
)

func ensureHIDCallbacks() {
	hidCallbacksOnce.Do(func() {
		// IOHIDCallback: void (*)(void *context, IOReturn result, void *sender)
		cbDeviceRemoved = purego.NewCallback(func(ctx uintptr, result int32, sender uintptr) {
			hidRegMu.RLock()
			t := hidRegistry[ctx]
			hidRegMu.RUnlock()
			if t != nil {
				t.handleRemoved(sender)
			}
		})
		// IOHIDReportCallback: void (*)(void *ctx, IOReturn res, void *sender, IOHIDReportType type, uint32 reportID, uint8 *report, CFIndex len)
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

// IOKitTransport implements DeviceTransport on macOS using purego + IOKit.framework (CGO_ENABLED=0).
// Per MrCroxx/olanzi's macOS findings, it avoids IOHIDManagerOpen (which fails the whole open if
// Interface 2 keyboard lacks Input Monitoring) and instead enumerates IOHIDDevice services via
// IOServiceGetMatchingServices, creating and opening ONLY AU05 Vendor Interface 3
// (VID 0xFFF1, PID 0x00DD, PrimaryUsagePage 0xFFFC) with explicit IOHIDDeviceScheduleWithRunLoop.
type IOKitTransport struct {
	// SkipInterface2Seize disables optional Interface 2 (0x0C) seizing (used by read-only diagnostic probes).
	SkipInterface2Seize bool

	mu   sync.Mutex
	ioMu sync.RWMutex // RLock in SendReport, Lock around IOHIDDeviceClose + CFRelease

	api          *darwinHIDAPI
	ctxID        uintptr
	runLoop      uintptr
	device       uintptr
	seizedIface2 uintptr // optional Interface 2 (0x0C) handle opened with kIOHIDOptionsTypeSeizeDevice
	reportBuf    uintptr // libc-allocated raw buffer pinned outside Go GC; freed only after <-doneCh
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

// NewIOKitTransport creates a pure-Go macOS IOKit HID transport for the AU05 Vibe Key.
func NewIOKitTransport() *IOKitTransport {
	return &IOKitTransport{}
}

func (t *IOKitTransport) Name() string { return "iokit" }

func (t *IOKitTransport) Start(onReport func(report []byte), onConn func(connected bool, err error)) error {
	api, err := getDarwinHIDAPI()
	if err != nil {
		return err
	}
	ensureHIDCallbacks()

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

	t.api = api
	t.onReport = onReport
	t.onConn = onConn
	t.closed = false
	t.started = true
	t.lastErr = ""
	t.reportBuf = buf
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
	dispatchCh := t.dispatchCh
	dispatchDone := t.dispatchDone
	t.mu.Unlock()

	go t.dispatchWorker(dispatchCh, dispatchDone)

	readyCh := make(chan struct{}, 1)
	go t.runLoopWorker(readyCh)
	<-readyCh
	return nil
}

// dispatchWorker delivers onReport and onConn callbacks strictly in FIFO order off
// runLoopWorker, so re-entrant Close() calls from subscribers never self-deadlock.
func (t *IOKitTransport) dispatchWorker(ch <-chan hidDispatchEvent, done chan struct{}) {
	defer close(done)
	for ev := range ch {
		t.mu.Lock()
		closed := t.closed
		onReport := t.onReport
		onConn := t.onConn
		t.mu.Unlock()

		// Suppress stale connected=true or reports after Close().
		if closed {
			continue
		}
		switch ev.kind {
		case hidEventReport:
			if onReport != nil {
				onReport(ev.report)
			}
		case hidEventConn:
			if onConn != nil {
				onConn(ev.connected, ev.err)
			}
		}
	}
}

func (t *IOKitTransport) enqueueEvent(ev hidDispatchEvent) {
	t.mu.Lock()
	if t.closed || t.dispatchCh == nil {
		t.mu.Unlock()
		return
	}
	ch := t.dispatchCh
	stop := t.stopCh
	t.mu.Unlock()

	select {
	case ch <- ev:
		return
	case <-stop:
		return
	default:
	}

	// Channel is full: evict an oldest non-conn report so newest events (e.g. GestureUp
	// PTT release) and connection transitions (USB unplug) are never silently dropped.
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

func (t *IOKitTransport) runLoopWorker(readyCh chan<- struct{}) {
	// IOHIDDevice callbacks must execute on a pinned OS thread running its CFRunLoop.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.doneCh)

	api := t.api
	rl := api.cfRunLoopGetCurrent()

	t.mu.Lock()
	t.runLoop = rl
	stopCh := t.stopCh
	t.mu.Unlock()

	// Perform an immediate initial scan before signaling Start() ready.
	t.scanAndOpenVendorDevice(rl)
	readyCh <- struct{}{}

	// Adaptive backoff when disconnected: 500ms -> 1s -> 1.5s -> 2s via Go timer + stopCh.
	// Never call CFRunLoopRunInMode on an empty background RunLoop (returns immediately & spins 100% CPU).
	// When connected, connectedSec=30s eliminates 4Hz idle wakeups (120x fewer wakeups/hr) while
	// HID input/removal callbacks and Close()->CFRunLoopStop still wake with 0ms latency.
	const (
		minBackoff   = 500 * time.Millisecond
		maxBackoff   = 2 * time.Second
		backoffStep  = 500 * time.Millisecond
		connectedSec = 30.0
	)
	backoff := minBackoff
	wasConnected := t.IsConnected()

	for {
		t.mu.Lock()
		closed := t.closed
		t.mu.Unlock()
		if closed {
			break
		}

		if t.IsConnected() {
			wasConnected = true
			backoff = minBackoff
			// Connected: RunLoop has the scheduled IOHIDDevice source, so CFRunLoopRunInMode
			// genuinely blocks until HID report/removal callback or 250ms timeout.
			api.cfRunLoopRunInMode(api.kCFRunLoopDefaultMode, connectedSec, false)
			continue
		}

		if wasConnected {
			wasConnected = false
			backoff = minBackoff
		}

		timer := time.NewTimer(backoff)
		select {
		case <-stopCh:
			timer.Stop()
			goto teardown
		case <-timer.C:
		}

		t.mu.Lock()
		closed = t.closed
		t.mu.Unlock()
		if closed {
			break
		}

		t.scanAndOpenVendorDevice(rl)
		if !t.IsConnected() && backoff < maxBackoff {
			backoff += backoffStep
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}

teardown:
	// Tear down any open device cleanly on the same CFRunLoop thread, serialized against SendReport.
	t.closeDeviceLocked(rl)

	t.mu.Lock()
	t.runLoop = 0
	t.mu.Unlock()
}

func (t *IOKitTransport) closeDeviceLocked(rl uintptr) {
	t.ioMu.Lock()
	dev := t.device
	t.device = 0
	iface2 := t.seizedIface2
	t.seizedIface2 = 0
	api := t.api
	buf := t.reportBuf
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

// trySeizeInterface2 best-effort seizes AU05 Interface 2 (UsagePage 0x0C, Standard HID)
// with kIOHIDOptionsTypeSeizeDevice so firmware offline hotkeys (e.g. WorkBuddy popup on
// standby wake) never reach macOS AppleUserHIDEventDriver while Vibe Key Studio is active.
// If macOS Input Monitoring permission is absent (0xe00002e2), this degrades gracefully
// without affecting Interface 3 (0xFFFC).
func (t *IOKitTransport) trySeizeInterface2() {
	api := t.api
	if api == nil {
		return
	}
	className := append([]byte("IOHIDDevice"), 0)
	matching := api.ioServiceMatching(&className[0])
	if matching == 0 {
		return
	}
	var iter uint32
	if api.ioServiceGetMatchingServices(0, matching, &iter) != kIOReturnSuccess {
		if iter != 0 {
			api.ioObjectRelease(iter)
		}
		return
	}
	if iter == 0 {
		return
	}
	defer api.ioObjectRelease(iter)

	for {
		svc := api.ioIteratorNext(iter)
		if svc == 0 {
			break
		}
		dev := api.ioHIDDeviceCreate(0, svc)
		api.ioObjectRelease(svc)
		if dev == 0 {
			continue
		}

		vid, okV := getDeviceInt32Prop(api, dev, "VendorID")
		pid, okP := getDeviceInt32Prop(api, dev, "ProductID")
		up, okU := getDeviceInt32Prop(api, dev, "PrimaryUsagePage")
		if !okV || !okP || !okU || uint16(vid) != VendorID || uint16(pid) != ProductID || uint16(up) != standardHIDUsagePage {
			api.cfRelease(dev)
			continue
		}

		if ret := api.ioHIDDeviceOpen(dev, kIOHIDOptionsTypeSeizeDevice); ret != kIOReturnSuccess {
			api.cfRelease(dev)
			continue
		}

		t.mu.Lock()
		closed := t.closed
		t.mu.Unlock()
		if closed {
			api.ioHIDDeviceClose(dev, kIOHIDOptionsTypeNone)
			api.cfRelease(dev)
			return
		}

		t.ioMu.Lock()
		if t.device == 0 || t.seizedIface2 != 0 {
			t.ioMu.Unlock()
			api.ioHIDDeviceClose(dev, kIOHIDOptionsTypeNone)
			api.cfRelease(dev)
			return
		}
		t.seizedIface2 = dev
		t.ioMu.Unlock()
		return
	}
}

// Interface2Seized reports whether AU05 Interface 2 (0x0C) is currently seized to suppress offline hotkeys.
func (t *IOKitTransport) Interface2Seized() bool {
	t.ioMu.RLock()
	seized := t.seizedIface2 != 0
	t.ioMu.RUnlock()
	return seized
}

func (t *IOKitTransport) scanAndOpenVendorDevice(rl uintptr) {
	t.scanCount.Add(1)
	api := t.api
	className := append([]byte("IOHIDDevice"), 0)
	matching := api.ioServiceMatching(&className[0])
	if matching == 0 {
		return
	}
	var iter uint32
	if api.ioServiceGetMatchingServices(0, matching, &iter) != kIOReturnSuccess {
		if iter != 0 {
			api.ioObjectRelease(iter)
		}
		return
	}
	if iter == 0 {
		return
	}
	defer api.ioObjectRelease(iter)

	var lastOpenErr error
	for {
		svc := api.ioIteratorNext(iter)
		if svc == 0 {
			break
		}
		dev := api.ioHIDDeviceCreate(0, svc)
		api.ioObjectRelease(svc)
		if dev == 0 {
			continue
		}

		vid, okV := getDeviceInt32Prop(api, dev, "VendorID")
		pid, okP := getDeviceInt32Prop(api, dev, "ProductID")
		up, okU := getDeviceInt32Prop(api, dev, "PrimaryUsagePage")
		if !okV || !okP || !okU || uint16(vid) != VendorID || uint16(pid) != ProductID || uint16(up) != VendorUsagePage {
			api.cfRelease(dev)
			continue
		}

		ret := api.ioHIDDeviceOpen(dev, kIOHIDOptionsTypeNone)
		if ret != kIOReturnSuccess {
			api.cfRelease(dev)
			switch ret {
			case kIOReturnNotPermitted:
				lastOpenErr = fmt.Errorf("IOHIDDeviceOpen permission denied (0x%08x): grant Input Monitoring", uint32(ret))
			case kIOReturnExclusiveAccess:
				lastOpenErr = fmt.Errorf("IOHIDDeviceOpen exclusive access conflict (0x%08x): quit Ulanzi Studio or another AU05 driver", uint32(ret))
			default:
				lastOpenErr = fmt.Errorf("IOHIDDeviceOpen failed: 0x%08x", uint32(ret))
			}
			// Continue scanning remaining HID interfaces instead of aborting on first open error.
			continue
		}

		t.mu.Lock()
		closed := t.closed
		buf := t.reportBuf
		ctxID := t.ctxID
		if !closed {
			t.lastErr = ""
		}
		t.mu.Unlock()

		if closed {
			api.ioHIDDeviceClose(dev, kIOHIDOptionsTypeNone)
			api.cfRelease(dev)
			return
		}

		t.ioMu.Lock()
		t.device = dev
		api.ioHIDDeviceScheduleWithRunLoop(dev, rl, api.kCFRunLoopDefaultMode)
		api.ioHIDDeviceRegisterRemovalCallback(dev, cbDeviceRemoved, ctxID)
		api.ioHIDDeviceRegisterInputReportCallback(dev, buf, ReportSize, cbInputReport, ctxID)
		t.ioMu.Unlock()

		// Optional non-fatal seize of Interface 2 (0x0C) to suppress offline WorkBuddy hotkeys.
		if !t.SkipInterface2Seize {
			t.trySeizeInterface2()
		}

		t.enqueueEvent(hidDispatchEvent{kind: hidEventConn, connected: true})
		return
	}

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

func (t *IOKitTransport) handleRemoved(device uintptr) {
	if device == 0 {
		return
	}

	t.mu.Lock()
	rl := t.runLoop
	buf := t.reportBuf
	t.mu.Unlock()

	t.ioMu.Lock()
	if t.device != device {
		t.ioMu.Unlock()
		return
	}
	api := t.api
	t.device = 0
	iface2 := t.seizedIface2
	t.seizedIface2 = 0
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

func (t *IOKitTransport) handleInputReport(result int32, reportID uint32, reportPtr uintptr, reportLen int64) {
	if result != kIOReturnSuccess || reportPtr == 0 || reportLen <= 0 {
		return
	}
	// Filter out non-vendor report IDs (only 0x55 or unnumbered 0 allowed).
	if reportID != 0 && reportID != uint32(VendorReportID) {
		return
	}
	if reportLen > 256 {
		reportLen = 256
	}
	// Copy out of libc buffer immediately into a Go slice before leaving the callback.
	cp := make([]byte, int(reportLen))
	t.api.memcpy(unsafe.Pointer(&cp[0]), reportPtr, uintptr(reportLen))
	runtime.KeepAlive(cp)

	// Normalize if macOS stripped the leading Report ID byte (63B or unprefixed 64B payload).
	if reportID == uint32(VendorReportID) && cp[0] != VendorReportID && len(cp) >= ReportSize-1 {
		prefixed := make([]byte, ReportSize)
		prefixed[0] = VendorReportID
		copy(prefixed[1:], cp[:ReportSize-1])
		cp = prefixed
	}

	t.enqueueEvent(hidDispatchEvent{kind: hidEventReport, report: cp})
}

func (t *IOKitTransport) SendReport(report [ReportSize]byte) error {
	t.ioMu.RLock()
	dev := t.device
	api := t.api
	if dev == 0 || api == nil {
		t.ioMu.RUnlock()
		return errors.New("au05 iokit device not connected")
	}
	// Per MrCroxx/olanzi (vibekey.py): pass Report ID 0x55 AND the 64-byte wire buffer
	// starting with 0x55 ([0x55] + ciphertext[:63]). Pass &report[0] as *byte (Rule 4 safe).
	ret := api.ioHIDDeviceSetReport(
		dev,
		kIOHIDReportTypeOutput,
		int64(VendorReportID),
		&report[0],
		int64(len(report)),
	)
	t.ioMu.RUnlock()

	if ret != kIOReturnSuccess {
		if ret == kIOReturnNotPermitted {
			return fmt.Errorf("IOHIDDeviceSetReport permission denied (0x%08x)", uint32(ret))
		}
		return fmt.Errorf("IOHIDDeviceSetReport failed: 0x%08x", uint32(ret))
	}
	return nil
}

func (t *IOKitTransport) IsConnected() bool {
	t.ioMu.RLock()
	connected := t.device != 0
	t.ioMu.RUnlock()
	return connected
}

func (t *IOKitTransport) Close() error {
	t.mu.Lock()
	if t.closed || !t.started {
		t.closed = true
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	rl := t.runLoop
	api := t.api
	stopCh := t.stopCh
	done := t.doneCh
	dispatchCh := t.dispatchCh
	t.dispatchCh = nil
	ctxID := t.ctxID
	t.mu.Unlock()

	if stopCh != nil {
		close(stopCh)
	}
	if rl != 0 && api != nil {
		api.cfRunLoopStop(rl)
	}
	// Wait for runLoopWorker teardown FIRST while t.reportBuf is still valid.
	if done != nil {
		<-done
	}

	hidRegMu.Lock()
	delete(hidRegistry, ctxID)
	hidRegMu.Unlock()

	// Free libc report buffer strictly AFTER runLoopWorker has stopped and unregistered callbacks.
	t.mu.Lock()
	buf := t.reportBuf
	t.reportBuf = 0
	t.started = false
	t.mu.Unlock()
	if buf != 0 && api != nil {
		api.free(buf)
	}

	// Now that runLoopWorker has exited, no further sends to dispatchCh can occur.
	if dispatchCh != nil {
		close(dispatchCh)
	}
	return nil
}
