//go:build darwin

package au05

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	kCFStringEncodingUTF8        uint32 = 0x08000100
	kCFNumberSInt32Type          int64  = 3
	kIOHIDOptionsTypeNone        uint32 = 0
	kIOHIDReportTypeOutput       uint32 = 1
	kIOHIDRequestTypeListenEvent uint32 = 1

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
	cfNumberGetValue          func(number uintptr, theType int64, valuePtr uintptr) bool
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
	ioHIDDeviceSetReport                   func(dev uintptr, reportType uint32, reportID int64, report uintptr, reportLen int64) int32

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
	defer api.cfRelease(k)
	val := api.ioHIDDeviceGetProperty(dev, k)
	if val == 0 || api.cfGetTypeID(val) != api.cfNumberGetTypeID() {
		return 0, false
	}
	var out int32
	if !api.cfNumberGetValue(val, kCFNumberSInt32Type, uintptr(unsafe.Pointer(&out))) {
		return 0, false
	}
	return out, true
}

func getDeviceStringProp(api *darwinHIDAPI, dev uintptr, keyName string) string {
	k := cfString(api, keyName)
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
		return nil, fmt.Errorf("IOServiceGetMatchingServices failed: 0x%08x", uint32(ret))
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

// IOKitTransport implements DeviceTransport on macOS using purego + IOKit.framework (CGO_ENABLED=0).
// Per MrCroxx/olanzi's macOS findings, it avoids IOHIDManagerOpen (which fails the whole open if
// Interface 2 keyboard lacks Input Monitoring) and instead enumerates IOHIDDevice services via
// IOServiceGetMatchingServices, creating and opening ONLY AU05 Vendor Interface 3
// (VID 0xFFF1, PID 0x00DD, PrimaryUsagePage 0xFFFC) with explicit IOHIDDeviceScheduleWithRunLoop.
type IOKitTransport struct {
	mu        sync.Mutex
	api       *darwinHIDAPI
	ctxID     uintptr
	runLoop   uintptr
	device    uintptr
	reportBuf uintptr // libc-allocated raw buffer pinned outside Go GC
	lastErr   string
	closed    bool
	started   bool
	doneCh    chan struct{}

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
	t.api = api
	t.onReport = onReport
	t.onConn = onConn
	t.closed = false
	t.started = true
	t.lastErr = ""
	t.doneCh = make(chan struct{})
	t.reportBuf = api.malloc(256)

	hidRegMu.Lock()
	t.ctxID = hidRegNext
	hidRegNext++
	hidRegistry[t.ctxID] = t
	hidRegMu.Unlock()
	t.mu.Unlock()

	readyCh := make(chan struct{}, 1)
	go t.runLoopWorker(readyCh)
	<-readyCh
	return nil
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
	t.mu.Unlock()

	// Perform an immediate initial scan before signaling Start() ready.
	t.scanAndOpenVendorDevice(rl)
	readyCh <- struct{}{}

	// Adaptive backoff when disconnected: 0.5s -> 1.0s -> 1.5s -> 2.0s (near-0% idle CPU).
	// When connected, CFRunLoopRunInMode dispatches HID callbacks immediately (0ms latency).
	const (
		minBackoffSec = 0.5
		maxBackoffSec = 2.0
		connectedSec  = 0.25
	)
	backoffSec := minBackoffSec
	wasConnected := t.IsConnected()

	for {
		t.mu.Lock()
		closed := t.closed
		connected := t.device != 0
		t.mu.Unlock()
		if closed {
			break
		}

		if connected {
			wasConnected = true
			backoffSec = minBackoffSec
			api.cfRunLoopRunInMode(api.kCFRunLoopDefaultMode, connectedSec, false)
			continue
		}

		// If device just disconnected, reset backoff to 500ms for snappy cable reconnect.
		if wasConnected {
			wasConnected = false
			backoffSec = minBackoffSec
		}

		// Sleep on CFRunLoop (wakes immediately on Close -> CFRunLoopStop) before next scan.
		api.cfRunLoopRunInMode(api.kCFRunLoopDefaultMode, backoffSec, false)

		t.mu.Lock()
		closed = t.closed
		connected = t.device != 0
		t.mu.Unlock()
		if closed {
			break
		}
		if !connected {
			t.scanAndOpenVendorDevice(rl)
			if !t.IsConnected() && backoffSec < maxBackoffSec {
				backoffSec += 0.5
				if backoffSec > maxBackoffSec {
					backoffSec = maxBackoffSec
				}
			}
		}
	}

	// Tear down cleanly on the same CFRunLoop thread.
	t.mu.Lock()
	dev := t.device
	t.device = 0
	t.runLoop = 0
	buf := t.reportBuf
	t.mu.Unlock()

	if dev != 0 {
		api.ioHIDDeviceRegisterInputReportCallback(dev, buf, 0, 0, 0)
		api.ioHIDDeviceRegisterRemovalCallback(dev, 0, 0)
		api.ioHIDDeviceUnscheduleFromRunLoop(dev, rl, api.kCFRunLoopDefaultMode)
		api.ioHIDDeviceClose(dev, kIOHIDOptionsTypeNone)
		api.cfRelease(dev)
	}
}

func (t *IOKitTransport) scanAndOpenVendorDevice(rl uintptr) {
	api := t.api
	className := append([]byte("IOHIDDevice"), 0)
	matching := api.ioServiceMatching(&className[0])
	if matching == 0 {
		return
	}
	var iter uint32
	if api.ioServiceGetMatchingServices(0, matching, &iter) != kIOReturnSuccess {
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
		if !okV || !okP || !okU || uint16(vid) != VendorID || uint16(pid) != ProductID || uint16(up) != VendorUsagePage {
			api.cfRelease(dev)
			continue
		}

		ret := api.ioHIDDeviceOpen(dev, kIOHIDOptionsTypeNone)
		if ret != kIOReturnSuccess {
			api.cfRelease(dev)
			var err error
			switch ret {
			case kIOReturnNotPermitted:
				err = fmt.Errorf("IOHIDDeviceOpen permission denied (0x%08x): grant Input Monitoring", uint32(ret))
			case kIOReturnExclusiveAccess:
				err = fmt.Errorf("IOHIDDeviceOpen exclusive access conflict (0x%08x): quit Ulanzi Studio or another AU05 driver", uint32(ret))
			default:
				err = fmt.Errorf("IOHIDDeviceOpen failed: 0x%08x", uint32(ret))
			}
			t.mu.Lock()
			changed := t.lastErr != err.Error()
			t.lastErr = err.Error()
			cb := t.onConn
			t.mu.Unlock()
			if changed && cb != nil {
				cb(false, err)
			}
			return
		}

		t.mu.Lock()
		if t.closed {
			t.mu.Unlock()
			api.ioHIDDeviceClose(dev, kIOHIDOptionsTypeNone)
			api.cfRelease(dev)
			return
		}
		t.device = dev
		t.lastErr = ""
		buf := t.reportBuf
		ctxID := t.ctxID
		cb := t.onConn
		t.mu.Unlock()

		api.ioHIDDeviceScheduleWithRunLoop(dev, rl, api.kCFRunLoopDefaultMode)
		api.ioHIDDeviceRegisterRemovalCallback(dev, cbDeviceRemoved, ctxID)
		api.ioHIDDeviceRegisterInputReportCallback(dev, buf, ReportSize, cbInputReport, ctxID)

		if cb != nil {
			cb(true, nil)
		}
		return
	}
}

func (t *IOKitTransport) handleRemoved(device uintptr) {
	t.mu.Lock()
	if t.device != device || device == 0 {
		t.mu.Unlock()
		return
	}
	api := t.api
	buf := t.reportBuf
	rl := t.runLoop
	t.device = 0
	cb := t.onConn
	t.mu.Unlock()

	api.ioHIDDeviceRegisterInputReportCallback(device, buf, 0, 0, 0)
	api.ioHIDDeviceRegisterRemovalCallback(device, 0, 0)
	if rl != 0 {
		api.ioHIDDeviceUnscheduleFromRunLoop(device, rl, api.kCFRunLoopDefaultMode)
	}
	api.ioHIDDeviceClose(device, kIOHIDOptionsTypeNone)
	api.cfRelease(device)

	if cb != nil {
		cb(false, nil)
	}
}

func (t *IOKitTransport) handleInputReport(result int32, reportID uint32, reportPtr uintptr, reportLen int64) {
	if result != kIOReturnSuccess || reportPtr == 0 || reportLen <= 0 {
		return
	}
	if reportLen > 256 {
		reportLen = 256
	}
	// Copy out of libc buffer immediately into a Go slice before leaving the callback.
	cp := make([]byte, int(reportLen))
	t.api.memcpy(unsafe.Pointer(&cp[0]), reportPtr, uintptr(reportLen))
	runtime.KeepAlive(cp)

	// Normalize if macOS stripped the leading Report ID byte.
	if reportID == uint32(VendorReportID) && len(cp) == ReportSize-1 {
		prefixed := make([]byte, ReportSize)
		prefixed[0] = VendorReportID
		copy(prefixed[1:], cp)
		cp = prefixed
	}

	t.mu.Lock()
	cb := t.onReport
	t.mu.Unlock()
	if cb != nil {
		cb(cp)
	}
}

func (t *IOKitTransport) SendReport(report [ReportSize]byte) error {
	t.mu.Lock()
	dev := t.device
	api := t.api
	t.mu.Unlock()

	if dev == 0 || api == nil {
		return errors.New("au05 iokit device not connected")
	}
	// Per MrCroxx/olanzi (vibekey.py): pass Report ID 0x55 AND the 64-byte wire buffer
	// starting with 0x55 ([0x55] + ciphertext[:63]).
	ret := api.ioHIDDeviceSetReport(
		dev,
		kIOHIDReportTypeOutput,
		int64(VendorReportID),
		uintptr(unsafe.Pointer(&report[0])),
		int64(len(report)),
	)
	runtime.KeepAlive(&report)
	if ret != kIOReturnSuccess {
		if ret == kIOReturnNotPermitted {
			return fmt.Errorf("IOHIDDeviceSetReport permission denied (0x%08x)", uint32(ret))
		}
		return fmt.Errorf("IOHIDDeviceSetReport failed: 0x%08x", uint32(ret))
	}
	return nil
}

func (t *IOKitTransport) IsConnected() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.device != 0
}

func (t *IOKitTransport) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	rl := t.runLoop
	api := t.api
	done := t.doneCh
	ctxID := t.ctxID
	buf := t.reportBuf
	t.reportBuf = 0
	t.mu.Unlock()

	if rl != 0 && api != nil {
		api.cfRunLoopStop(rl)
	}
	if done != nil {
		<-done
	}

	hidRegMu.Lock()
	delete(hidRegistry, ctxID)
	hidRegMu.Unlock()

	if buf != 0 && api != nil {
		api.free(buf)
	}
	return nil
}
