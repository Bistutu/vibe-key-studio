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

	kIOReturnSuccess      int32 = 0
	kIOReturnNotPermitted int32 = -536870174 // 0xe00002e2
)

type darwinHIDAPI struct {
	initErr error

	// libc
	malloc func(uintptr) uintptr
	free   func(uintptr)
	memcpy func(dst unsafe.Pointer, src uintptr, n uintptr) uintptr

	// CoreFoundation
	kCFRunLoopDefaultMode          uintptr
	kCFTypeDictionaryKeyCallBacks  uintptr
	kCFTypeDictionaryValueCallBacks uintptr

	cfStringCreateWithCString func(alloc uintptr, cStr *byte, encoding uint32) uintptr
	cfNumberCreate            func(alloc uintptr, theType int64, valuePtr uintptr) uintptr
	cfNumberGetValue          func(number uintptr, theType int64, valuePtr uintptr) bool
	cfDictionaryCreateMutable func(alloc uintptr, capacity int64, keyCB, valCB uintptr) uintptr
	cfDictionarySetValue      func(dict, key, value uintptr)
	cfRelease                 func(cf uintptr)
	cfRunLoopGetCurrent       func() uintptr
	cfRunLoopRun              func()
	cfRunLoopStop             func(rl uintptr)

	// IOKit HID
	ioHIDManagerCreate                         func(alloc uintptr, options uint32) uintptr
	ioHIDManagerSetDeviceMatching              func(mgr, matching uintptr)
	ioHIDManagerRegisterDeviceMatchingCallback func(mgr, cb, ctx uintptr)
	ioHIDManagerRegisterDeviceRemovalCallback  func(mgr, cb, ctx uintptr)
	ioHIDManagerScheduleWithRunLoop            func(mgr, rl, mode uintptr)
	ioHIDManagerUnscheduleFromRunLoop          func(mgr, rl, mode uintptr)
	ioHIDManagerOpen                           func(mgr uintptr, options uint32) int32
	ioHIDManagerClose                          func(mgr uintptr, options uint32) int32

	ioHIDDeviceGetProperty                  func(dev, key uintptr) uintptr
	ioHIDDeviceOpen                         func(dev uintptr, options uint32) int32
	ioHIDDeviceClose                        func(dev uintptr, options uint32) int32
	ioHIDDeviceRegisterInputReportCallback  func(dev, report uintptr, reportLen int64, cb, ctx uintptr)
	ioHIDDeviceSetReport                    func(dev uintptr, reportType uint32, reportID int64, report uintptr, reportLen int64) int32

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
		// Dereference global CFStringRef symbol to obtain the actual CFStringRef pointer.
		var rlMode uintptr
		api.memcpy(unsafe.Pointer(&rlMode), symRunLoopMode, unsafe.Sizeof(rlMode))
		api.kCFRunLoopDefaultMode = rlMode

		symKeyCB, err := purego.Dlsym(cf, "kCFTypeDictionaryKeyCallBacks")
		if err != nil {
			api.initErr = fmt.Errorf("dlsym kCFTypeDictionaryKeyCallBacks: %w", err)
			hidAPI = api
			return
		}
		api.kCFTypeDictionaryKeyCallBacks = symKeyCB

		symValCB, err := purego.Dlsym(cf, "kCFTypeDictionaryValueCallBacks")
		if err != nil {
			api.initErr = fmt.Errorf("dlsym kCFTypeDictionaryValueCallBacks: %w", err)
			hidAPI = api
			return
		}
		api.kCFTypeDictionaryValueCallBacks = symValCB

		purego.RegisterLibFunc(&api.cfStringCreateWithCString, cf, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&api.cfNumberCreate, cf, "CFNumberCreate")
		purego.RegisterLibFunc(&api.cfNumberGetValue, cf, "CFNumberGetValue")
		purego.RegisterLibFunc(&api.cfDictionaryCreateMutable, cf, "CFDictionaryCreateMutable")
		purego.RegisterLibFunc(&api.cfDictionarySetValue, cf, "CFDictionarySetValue")
		purego.RegisterLibFunc(&api.cfRelease, cf, "CFRelease")
		purego.RegisterLibFunc(&api.cfRunLoopGetCurrent, cf, "CFRunLoopGetCurrent")
		purego.RegisterLibFunc(&api.cfRunLoopRun, cf, "CFRunLoopRun")
		purego.RegisterLibFunc(&api.cfRunLoopStop, cf, "CFRunLoopStop")

		purego.RegisterLibFunc(&api.ioHIDManagerCreate, iokit, "IOHIDManagerCreate")
		purego.RegisterLibFunc(&api.ioHIDManagerSetDeviceMatching, iokit, "IOHIDManagerSetDeviceMatching")
		purego.RegisterLibFunc(&api.ioHIDManagerRegisterDeviceMatchingCallback, iokit, "IOHIDManagerRegisterDeviceMatchingCallback")
		purego.RegisterLibFunc(&api.ioHIDManagerRegisterDeviceRemovalCallback, iokit, "IOHIDManagerRegisterDeviceRemovalCallback")
		purego.RegisterLibFunc(&api.ioHIDManagerScheduleWithRunLoop, iokit, "IOHIDManagerScheduleWithRunLoop")
		purego.RegisterLibFunc(&api.ioHIDManagerUnscheduleFromRunLoop, iokit, "IOHIDManagerUnscheduleFromRunLoop")
		purego.RegisterLibFunc(&api.ioHIDManagerOpen, iokit, "IOHIDManagerOpen")
		purego.RegisterLibFunc(&api.ioHIDManagerClose, iokit, "IOHIDManagerClose")

		purego.RegisterLibFunc(&api.ioHIDDeviceGetProperty, iokit, "IOHIDDeviceGetProperty")
		purego.RegisterLibFunc(&api.ioHIDDeviceOpen, iokit, "IOHIDDeviceOpen")
		purego.RegisterLibFunc(&api.ioHIDDeviceClose, iokit, "IOHIDDeviceClose")
		purego.RegisterLibFunc(&api.ioHIDDeviceRegisterInputReportCallback, iokit, "IOHIDDeviceRegisterInputReportCallback")
		purego.RegisterLibFunc(&api.ioHIDDeviceSetReport, iokit, "IOHIDDeviceSetReport")

		// Optional on older macOS; available since macOS 10.15.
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

func cfInt32(api *darwinHIDAPI, v int32) uintptr {
	return api.cfNumberCreate(0, kCFNumberSInt32Type, uintptr(unsafe.Pointer(&v)))
}

func getDeviceInt32Prop(api *darwinHIDAPI, dev uintptr, keyName string) (int32, bool) {
	k := cfString(api, keyName)
	defer api.cfRelease(k)
	val := api.ioHIDDeviceGetProperty(dev, k)
	if val == 0 {
		return 0, false
	}
	var out int32
	if !api.cfNumberGetValue(val, kCFNumberSInt32Type, uintptr(unsafe.Pointer(&out))) {
		return 0, false
	}
	return out, true
}

// Global callback registry so purego.NewCallback thunks are allocated strictly ONCE
// (purego thunks are never freed and have a process-wide cap).
var (
	hidRegMu    sync.RWMutex
	hidRegNext  uintptr = 1
	hidRegistry         = map[uintptr]*IOKitTransport{}

	hidCallbacksOnce sync.Once
	cbDeviceMatched  uintptr
	cbDeviceRemoved  uintptr
	cbInputReport    uintptr
)

func ensureHIDCallbacks() {
	hidCallbacksOnce.Do(func() {
		cbDeviceMatched = purego.NewCallback(func(ctx uintptr, result int32, sender uintptr, device uintptr) {
			hidRegMu.RLock()
			t := hidRegistry[ctx]
			hidRegMu.RUnlock()
			if t != nil {
				t.handleMatched(device)
			}
		})
		cbDeviceRemoved = purego.NewCallback(func(ctx uintptr, result int32, sender uintptr, device uintptr) {
			hidRegMu.RLock()
			t := hidRegistry[ctx]
			hidRegMu.RUnlock()
			if t != nil {
				t.handleRemoved(device)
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

// IOKitTransport implements DeviceTransport on macOS using purego + IOKit.framework (CGO_ENABLED=0).
// It exclusively opens AU05's Vendor Interface 3 (VID 0xFFF1, PID 0x00DD, Usage Page 0xFFFC).
type IOKitTransport struct {
	mu        sync.Mutex
	api       *darwinHIDAPI
	ctxID     uintptr
	mgr       uintptr
	runLoop   uintptr
	device    uintptr
	reportBuf uintptr // libc-allocated raw buffer pinned outside Go GC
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
	t.doneCh = make(chan struct{})
	t.reportBuf = api.malloc(256)

	hidRegMu.Lock()
	t.ctxID = hidRegNext
	hidRegNext++
	hidRegistry[t.ctxID] = t
	hidRegMu.Unlock()
	t.mu.Unlock()

	readyCh := make(chan error, 1)
	go t.runLoopWorker(readyCh)

	if err := <-readyCh; err != nil {
		_ = t.Close()
		return err
	}
	return nil
}

func (t *IOKitTransport) runLoopWorker(readyCh chan<- error) {
	// IOHIDManager callbacks must execute on a pinned OS thread running its CFRunLoop.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.doneCh)

	api := t.api
	mgr := api.ioHIDManagerCreate(0, kIOHIDOptionsTypeNone)
	if mgr == 0 {
		readyCh <- errors.New("IOHIDManagerCreate returned nil")
		return
	}

	// Match AU05 by VID/PID and filter PrimaryUsagePage == 0xFFFC in handleMatched
	// (IOKit matching dicts use DeviceUsagePage rather than PrimaryUsagePage, and
	// matching VID/PID avoids missing vendor interfaces across macOS versions).
	dict := api.cfDictionaryCreateMutable(0, 2, api.kCFTypeDictionaryKeyCallBacks, api.kCFTypeDictionaryValueCallBacks)
	kVID := cfString(api, "VendorID")
	vVID := cfInt32(api, int32(VendorID))
	kPID := cfString(api, "ProductID")
	vPID := cfInt32(api, int32(ProductID))

	api.cfDictionarySetValue(dict, kVID, vVID)
	api.cfDictionarySetValue(dict, kPID, vPID)
	api.ioHIDManagerSetDeviceMatching(mgr, dict)

	api.cfRelease(kVID)
	api.cfRelease(vVID)
	api.cfRelease(kPID)
	api.cfRelease(vPID)
	api.cfRelease(dict)

	t.mu.Lock()
	ctxID := t.ctxID
	t.mgr = mgr
	t.runLoop = api.cfRunLoopGetCurrent()
	rl := t.runLoop
	t.mu.Unlock()

	api.ioHIDManagerRegisterDeviceMatchingCallback(mgr, cbDeviceMatched, ctxID)
	api.ioHIDManagerRegisterDeviceRemovalCallback(mgr, cbDeviceRemoved, ctxID)
	api.ioHIDManagerScheduleWithRunLoop(mgr, rl, api.kCFRunLoopDefaultMode)

	ret := api.ioHIDManagerOpen(mgr, kIOHIDOptionsTypeNone)
	if ret != kIOReturnSuccess {
		api.ioHIDManagerUnscheduleFromRunLoop(mgr, rl, api.kCFRunLoopDefaultMode)
		api.cfRelease(mgr)
		t.mu.Lock()
		t.mgr = 0
		t.runLoop = 0
		t.mu.Unlock()
		if ret == kIOReturnNotPermitted {
			readyCh <- fmt.Errorf("IOHIDManagerOpen permission denied (0x%08x): grant Input Monitoring in System Settings", uint32(ret))
		} else {
			readyCh <- fmt.Errorf("IOHIDManagerOpen failed: 0x%08x", uint32(ret))
		}
		return
	}

	readyCh <- nil
	api.cfRunLoopRun()

	// Tear down cleanly on the same CFRunLoop thread.
	t.mu.Lock()
	dev := t.device
	t.device = 0
	t.mgr = 0
	t.runLoop = 0
	t.mu.Unlock()

	if dev != 0 {
		api.ioHIDDeviceRegisterInputReportCallback(dev, t.reportBuf, 0, 0, 0)
		api.ioHIDDeviceClose(dev, kIOHIDOptionsTypeNone)
	}
	api.ioHIDManagerUnscheduleFromRunLoop(mgr, rl, api.kCFRunLoopDefaultMode)
	api.ioHIDManagerClose(mgr, kIOHIDOptionsTypeNone)
	api.cfRelease(mgr)
}

func (t *IOKitTransport) handleMatched(device uintptr) {
	t.mu.Lock()
	if t.closed || t.device != 0 {
		t.mu.Unlock()
		return
	}
	api := t.api
	// Double-check PrimaryUsagePage == 0xFFFC so we never touch Interface 2 (keyboard/mouse).
	if up, ok := getDeviceInt32Prop(api, device, "PrimaryUsagePage"); ok && uint16(up) != VendorUsagePage {
		t.mu.Unlock()
		return
	}
	ret := api.ioHIDDeviceOpen(device, kIOHIDOptionsTypeNone)
	if ret != kIOReturnSuccess {
		cb := t.onConn
		t.mu.Unlock()
		if cb != nil {
			var err error
			if ret == kIOReturnNotPermitted {
				err = fmt.Errorf("IOHIDDeviceOpen permission denied (0x%08x): grant Input Monitoring", uint32(ret))
			} else {
				err = fmt.Errorf("IOHIDDeviceOpen failed: 0x%08x", uint32(ret))
			}
			cb(false, err)
		}
		return
	}
	t.device = device
	buf := t.reportBuf
	ctxID := t.ctxID
	cb := t.onConn
	t.mu.Unlock()

	api.ioHIDDeviceRegisterInputReportCallback(device, buf, ReportSize, cbInputReport, ctxID)
	if cb != nil {
		cb(true, nil)
	}
}

func (t *IOKitTransport) handleRemoved(device uintptr) {
	t.mu.Lock()
	if t.device != device {
		t.mu.Unlock()
		return
	}
	api := t.api
	buf := t.reportBuf
	t.device = 0
	cb := t.onConn
	t.mu.Unlock()

	api.ioHIDDeviceRegisterInputReportCallback(device, buf, 0, 0, 0)
	api.ioHIDDeviceClose(device, kIOHIDOptionsTypeNone)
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
