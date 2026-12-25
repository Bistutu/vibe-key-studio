//go:build darwin

package macos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	kCGHIDEventTap            uint32 = 0
	kCGEventLeftMouseDown     uint32 = 1
	kCGEventLeftMouseUp       uint32 = 2
	kCGEventMouseMoved        uint32 = 5
	kCGEventFlagsChanged      uint32 = 12
	kCGKeyboardEventKeycode   uint32 = 9
	kCGMouseButtonLeft        uint32 = 0
	kCGScrollEventUnitLine    uint32 = 1
	kIOHIDRequestTypeListen   uint32 = 1
	kIOHIDAccessTypeGranted   uint32 = 0
	kCFAllocatorDefault       uintptr = 0
	kCFStringEncodingUTF8     uint32  = 0x08000100
	kAXErrorSuccess           int32   = 0
	kAXValueTypeCGPoint       uint32  = 1
	kAXValueTypeCGSize        uint32  = 2
	dictationSymbolicHotkeyKey        = "164"

	activatePollInterval   = 25 * time.Millisecond
	activatePollTimeout    = 650 * time.Millisecond
	activateFallbackAfter  = 225 * time.Millisecond
	activateSettleDelay    = 60 * time.Millisecond

	nsAppActivateIgnoringOtherApps uintptr = 1 << 1 // NSApplicationActivateIgnoringOtherApps

	axWalkMaxDepth  = 14
	axWalkMaxNodes  = 400
	axWalkDeadline  = 80 * time.Millisecond
	axMinInputWidth = 160.0
)

type cgPoint struct {
	X float64
	Y float64
}

type cgSize struct {
	W float64
	H float64
}

type darwinAPIs struct {
	initOnce sync.Once
	initErr  error

	// ApplicationServices / AXUIElement
	axIsProcessTrusted            func() uint8
	axIsProcessTrustedWithOptions func(options uintptr) uint8
	kAXTrustedCheckOptionPrompt   uintptr // CFStringRef
	axUIElementCreateSystemWide   func() uintptr
	axUIElementCreateApplication  func(pid int32) uintptr
	axUIElementCopyAttributeValue func(element uintptr, attribute uintptr, value *uintptr) int32
	axUIElementSetAttributeValue  func(element uintptr, attribute uintptr, value uintptr) int32
	axValueGetValue               func(value uintptr, valueType uint32, valuePtr unsafe.Pointer) uint8

	// CoreFoundation
	cfRelease                     func(cf uintptr)
	cfDictionaryCreate            func(allocator uintptr, keys *uintptr, values *uintptr, numValues int64, keyCallBacks uintptr, valueCallBacks uintptr) uintptr
	cfStringCreateWithCString     func(alloc uintptr, cStr string, encoding uint32) uintptr
	cfStringGetCString            func(theString uintptr, buffer *byte, bufferSize int64, encoding uint32) uint8
	cfGetTypeID                   func(cf uintptr) uintptr
	cfStringGetTypeID             func() uintptr
	cfArrayGetTypeID              func() uintptr
	cfBooleanGetTypeID            func() uintptr
	cfBooleanGetValue             func(b uintptr) uint8
	cfArrayGetCount               func(arr uintptr) int64
	cfArrayGetValueAtIndex        func(arr uintptr, idx int64) uintptr
	kCFBooleanTrue                uintptr // CFBooleanRef
	kCFTypeDictionaryKeyCallbacks uintptr
	kCFTypeDictionaryValCallbacks uintptr

	// CoreGraphics
	cgEventCreate                 func(source uintptr) uintptr
	cgEventCreateKeyboardEvent    func(source uintptr, virtualKey uint16, keyDown uint8) uintptr
	cgEventSetType                func(event uintptr, eventType uint32)
	cgEventSetFlags               func(event uintptr, flags uint64)
	cgEventSetIntegerValueField   func(event uintptr, field uint32, value int64)
	cgEventPost                   func(tap uint32, event uintptr)
	cgEventCreateScrollWheelEvent func(source uintptr, units uint32, wheelCount uint32, wheel1 int32, wheel2 int32, wheel3 int32) uintptr
	cgEventCreateMouseEvent       func(source uintptr, mouseType uint32, x, y float64, mouseButton uint32) uintptr
	cgEventGetLocation            func(event uintptr) cgPoint
	cgWarpMouseCursorPosition     func(x, y float64) int32

	// IOKit (optional on older macOS)
	iohidCheckAccess func(requestType uint32) uint32

	// Carbon / HIToolbox TIS (Input Source selection)
	tisCreateInputSourceList  func(properties uintptr, includeAllInstalled uint8) uintptr
	tisGetInputSourceProperty func(inputSource uintptr, propertyKey uintptr) uintptr
	tisSelectInputSource      func(inputSource uintptr) int32
	kTISPropertyInputSourceID uintptr // CFStringRef

	// libobjc + AppKit (NSWorkspace / NSRunningApplication — zero-fork <50us queries)
	objcReady                   bool
	objcGetClass                func(name string) uintptr
	selRegisterName             func(name string) uintptr
	objcAutoreleasePoolPush     func() uintptr
	objcAutoreleasePoolPop      func(pool uintptr)
	objcMsgSend0                func(recv, sel uintptr) uintptr
	objcMsgSendInt32            func(recv, sel uintptr) int32
	objcMsgSendUInt             func(recv, sel uintptr) uint64
	objcMsgSend1                func(recv, sel, arg1 uintptr) uintptr
	objcMsgSendBool1            func(recv, sel, arg1 uintptr) uint8
	clsNSWorkspace              uintptr
	clsNSRunningApplication     uintptr
	selSharedWorkspace          uintptr
	selFrontmostApplication     uintptr
	selRunningApplications      uintptr
	selBundleIdentifier         uintptr
	selLocalizedName            uintptr
	selProcessIdentifier        uintptr
	selCount                    uintptr
	selObjectAtIndex            uintptr
	selRunningAppsWithBundleID  uintptr
	selActivateWithOptions      uintptr

	// libSystem libproc (zero-fork CLI process enumeration)
	procListAllPIDs func(buffer unsafe.Pointer, buffersize int32) int32
	procName        func(pid int32, buffer unsafe.Pointer, buffersize uint32) int32

	// libc helper for reading exported C symbol pointers without uintptr->unsafe.Pointer casts.
	memcpy func(dst unsafe.Pointer, src uintptr, n uintptr) uintptr
}

var (
	darwinLib         darwinAPIs
	manualAXEnabledMu sync.Mutex
	manualAXEnabled   = map[int]bool{}
)

func (d *darwinAPIs) readGlobalPtr(sym uintptr) uintptr {
	if sym == 0 || d.memcpy == nil {
		return 0
	}
	var out uintptr
	d.memcpy(unsafe.Pointer(&out), sym, unsafe.Sizeof(out))
	return out
}

func (d *darwinAPIs) load() error {
	d.initOnce.Do(func() {
		libc, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			d.initErr = fmt.Errorf("dlopen libSystem: %w", err)
			return
		}
		purego.RegisterLibFunc(&d.memcpy, libc, "memcpy")
		if _, symErr := purego.Dlsym(libc, "proc_listallpids"); symErr == nil {
			purego.RegisterLibFunc(&d.procListAllPIDs, libc, "proc_listallpids")
		}
		if _, symErr := purego.Dlsym(libc, "proc_name"); symErr == nil {
			purego.RegisterLibFunc(&d.procName, libc, "proc_name")
		}

		cfLib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			d.initErr = fmt.Errorf("dlopen CoreFoundation: %w", err)
			return
		}
		cgLib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			d.initErr = fmt.Errorf("dlopen CoreGraphics: %w", err)
			return
		}
		asLib, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			d.initErr = fmt.Errorf("dlopen ApplicationServices: %w", err)
			return
		}

		// CoreFoundation
		purego.RegisterLibFunc(&d.cfRelease, cfLib, "CFRelease")
		purego.RegisterLibFunc(&d.cfDictionaryCreate, cfLib, "CFDictionaryCreate")
		purego.RegisterLibFunc(&d.cfStringCreateWithCString, cfLib, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&d.cfStringGetCString, cfLib, "CFStringGetCString")
		purego.RegisterLibFunc(&d.cfGetTypeID, cfLib, "CFGetTypeID")
		purego.RegisterLibFunc(&d.cfStringGetTypeID, cfLib, "CFStringGetTypeID")
		purego.RegisterLibFunc(&d.cfArrayGetTypeID, cfLib, "CFArrayGetTypeID")
		purego.RegisterLibFunc(&d.cfBooleanGetTypeID, cfLib, "CFBooleanGetTypeID")
		purego.RegisterLibFunc(&d.cfBooleanGetValue, cfLib, "CFBooleanGetValue")
		purego.RegisterLibFunc(&d.cfArrayGetCount, cfLib, "CFArrayGetCount")
		purego.RegisterLibFunc(&d.cfArrayGetValueAtIndex, cfLib, "CFArrayGetValueAtIndex")
		if sym, symErr := purego.Dlsym(cfLib, "kCFBooleanTrue"); symErr == nil && sym != 0 {
			d.kCFBooleanTrue = d.readGlobalPtr(sym)
		}
		if sym, symErr := purego.Dlsym(cfLib, "kCFTypeDictionaryKeyCallBacks"); symErr == nil {
			d.kCFTypeDictionaryKeyCallbacks = sym
		}
		if sym, symErr := purego.Dlsym(cfLib, "kCFTypeDictionaryValueCallBacks"); symErr == nil {
			d.kCFTypeDictionaryValCallbacks = sym
		}

		// ApplicationServices / AXUIElement
		purego.RegisterLibFunc(&d.axIsProcessTrusted, asLib, "AXIsProcessTrusted")
		purego.RegisterLibFunc(&d.axIsProcessTrustedWithOptions, asLib, "AXIsProcessTrustedWithOptions")
		purego.RegisterLibFunc(&d.axUIElementCreateSystemWide, asLib, "AXUIElementCreateSystemWide")
		purego.RegisterLibFunc(&d.axUIElementCreateApplication, asLib, "AXUIElementCreateApplication")
		purego.RegisterLibFunc(&d.axUIElementCopyAttributeValue, asLib, "AXUIElementCopyAttributeValue")
		purego.RegisterLibFunc(&d.axUIElementSetAttributeValue, asLib, "AXUIElementSetAttributeValue")
		purego.RegisterLibFunc(&d.axValueGetValue, asLib, "AXValueGetValue")
		if sym, symErr := purego.Dlsym(asLib, "kAXTrustedCheckOptionPrompt"); symErr == nil && sym != 0 {
			d.kAXTrustedCheckOptionPrompt = d.readGlobalPtr(sym)
		}

		// CoreGraphics (non-variadic CGEventCreateScrollWheelEvent2 avoids ARM64 varargs ABI issues)
		purego.RegisterLibFunc(&d.cgEventCreate, cgLib, "CGEventCreate")
		purego.RegisterLibFunc(&d.cgEventCreateKeyboardEvent, cgLib, "CGEventCreateKeyboardEvent")
		purego.RegisterLibFunc(&d.cgEventSetType, cgLib, "CGEventSetType")
		purego.RegisterLibFunc(&d.cgEventSetFlags, cgLib, "CGEventSetFlags")
		purego.RegisterLibFunc(&d.cgEventSetIntegerValueField, cgLib, "CGEventSetIntegerValueField")
		purego.RegisterLibFunc(&d.cgEventPost, cgLib, "CGEventPost")
		purego.RegisterLibFunc(&d.cgEventCreateMouseEvent, cgLib, "CGEventCreateMouseEvent")
		purego.RegisterLibFunc(&d.cgEventGetLocation, cgLib, "CGEventGetLocation")
		purego.RegisterLibFunc(&d.cgWarpMouseCursorPosition, cgLib, "CGWarpMouseCursorPosition")
		if _, symErr := purego.Dlsym(cgLib, "CGEventCreateScrollWheelEvent2"); symErr == nil {
			purego.RegisterLibFunc(&d.cgEventCreateScrollWheelEvent, cgLib, "CGEventCreateScrollWheelEvent2")
		}

		// IOKit (best-effort; macOS 10.15+)
		if ioLib, ioErr := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL); ioErr == nil {
			if _, symErr := purego.Dlsym(ioLib, "IOHIDCheckAccess"); symErr == nil {
				purego.RegisterLibFunc(&d.iohidCheckAccess, ioLib, "IOHIDCheckAccess")
			}
		}

		// Carbon / HIToolbox TIS (best-effort for SelectInputSource)
		if carbonLib, cErr := purego.Dlopen("/System/Library/Frameworks/Carbon.framework/Carbon", purego.RTLD_LAZY|purego.RTLD_GLOBAL); cErr == nil {
			if _, symErr := purego.Dlsym(carbonLib, "TISCreateInputSourceList"); symErr == nil {
				purego.RegisterLibFunc(&d.tisCreateInputSourceList, carbonLib, "TISCreateInputSourceList")
				purego.RegisterLibFunc(&d.tisGetInputSourceProperty, carbonLib, "TISGetInputSourceProperty")
				purego.RegisterLibFunc(&d.tisSelectInputSource, carbonLib, "TISSelectInputSource")
				if sym, kErr := purego.Dlsym(carbonLib, "kTISPropertyInputSourceID"); kErr == nil && sym != 0 {
					d.kTISPropertyInputSourceID = d.readGlobalPtr(sym)
				}
			}
		}

		// libobjc + AppKit (NSWorkspace / NSRunningApplication for zero-fork FrontmostApp/RunningApps/ActivateApp)
		objcLib, objcErr := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		_, appKitErr := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if objcErr == nil && appKitErr == nil {
			purego.RegisterLibFunc(&d.objcGetClass, objcLib, "objc_getClass")
			purego.RegisterLibFunc(&d.selRegisterName, objcLib, "sel_registerName")
			purego.RegisterLibFunc(&d.objcAutoreleasePoolPush, objcLib, "objc_autoreleasePoolPush")
			purego.RegisterLibFunc(&d.objcAutoreleasePoolPop, objcLib, "objc_autoreleasePoolPop")
			purego.RegisterLibFunc(&d.objcMsgSend0, objcLib, "objc_msgSend")
			purego.RegisterLibFunc(&d.objcMsgSendInt32, objcLib, "objc_msgSend")
			purego.RegisterLibFunc(&d.objcMsgSendUInt, objcLib, "objc_msgSend")
			purego.RegisterLibFunc(&d.objcMsgSend1, objcLib, "objc_msgSend")
			purego.RegisterLibFunc(&d.objcMsgSendBool1, objcLib, "objc_msgSend")

			d.clsNSWorkspace = d.objcGetClass("NSWorkspace")
			d.clsNSRunningApplication = d.objcGetClass("NSRunningApplication")
			d.selSharedWorkspace = d.selRegisterName("sharedWorkspace")
			d.selFrontmostApplication = d.selRegisterName("frontmostApplication")
			d.selRunningApplications = d.selRegisterName("runningApplications")
			d.selBundleIdentifier = d.selRegisterName("bundleIdentifier")
			d.selLocalizedName = d.selRegisterName("localizedName")
			d.selProcessIdentifier = d.selRegisterName("processIdentifier")
			d.selCount = d.selRegisterName("count")
			d.selObjectAtIndex = d.selRegisterName("objectAtIndex:")
			d.selRunningAppsWithBundleID = d.selRegisterName("runningApplicationsWithBundleIdentifier:")
			d.selActivateWithOptions = d.selRegisterName("activateWithOptions:")

			d.objcReady = d.clsNSWorkspace != 0 && d.clsNSRunningApplication != 0 &&
				d.selSharedWorkspace != 0 && d.selFrontmostApplication != 0 &&
				d.selRunningApplications != 0
		}
	})
	return d.initErr
}

func (d *darwinAPIs) cfStr(s string) uintptr {
	return d.cfStringCreateWithCString(kCFAllocatorDefault, s, kCFStringEncodingUTF8)
}

func (d *darwinAPIs) goStr(cf uintptr) (string, bool) {
	if cf == 0 || d.cfGetTypeID(cf) != d.cfStringGetTypeID() {
		return "", false
	}
	var buf [512]byte
	if d.cfStringGetCString(cf, &buf[0], int64(len(buf)), kCFStringEncodingUTF8) == 0 {
		return "", false
	}
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i]), true
		}
	}
	return string(buf[:]), true
}

func (d *darwinAPIs) axCopyAttr(elem uintptr, attrName string) (uintptr, bool) {
	if elem == 0 {
		return 0, false
	}
	key := d.cfStr(attrName)
	if key == 0 {
		return 0, false
	}
	defer d.cfRelease(key)
	var val uintptr
	if d.axUIElementCopyAttributeValue(elem, key, &val) != kAXErrorSuccess || val == 0 {
		return 0, false
	}
	return val, true
}

func (d *darwinAPIs) axStringAttr(elem uintptr, attrName string) string {
	val, ok := d.axCopyAttr(elem, attrName)
	if !ok {
		return ""
	}
	defer d.cfRelease(val)
	s, _ := d.goStr(val)
	return s
}

func (d *darwinAPIs) axBoolAttr(elem uintptr, attrName string) (bool, bool) {
	val, ok := d.axCopyAttr(elem, attrName)
	if !ok {
		return false, false
	}
	defer d.cfRelease(val)
	if d.cfGetTypeID(val) != d.cfBooleanGetTypeID() {
		return false, false
	}
	return d.cfBooleanGetValue(val) != 0, true
}

func (d *darwinAPIs) axRect(elem uintptr) (cgPoint, cgSize, bool) {
	posVal, ok := d.axCopyAttr(elem, "AXPosition")
	if !ok {
		return cgPoint{}, cgSize{}, false
	}
	defer d.cfRelease(posVal)
	sizeVal, ok := d.axCopyAttr(elem, "AXSize")
	if !ok {
		return cgPoint{}, cgSize{}, false
	}
	defer d.cfRelease(sizeVal)

	var pt cgPoint
	var sz cgSize
	if d.axValueGetValue(posVal, kAXValueTypeCGPoint, unsafe.Pointer(&pt)) == 0 {
		return cgPoint{}, cgSize{}, false
	}
	if d.axValueGetValue(sizeVal, kAXValueTypeCGSize, unsafe.Pointer(&sz)) == 0 {
		return cgPoint{}, cgSize{}, false
	}
	return pt, sz, true
}

func (d *darwinAPIs) axSetBool(elem uintptr, attrName string, on bool) bool {
	if elem == 0 || !on || d.kCFBooleanTrue == 0 {
		return false
	}
	key := d.cfStr(attrName)
	if key == 0 {
		return false
	}
	defer d.cfRelease(key)
	return d.axUIElementSetAttributeValue(elem, key, d.kCFBooleanTrue) == kAXErrorSuccess
}

func isEditableAXRole(role, subrole string) bool {
	if subrole == "AXSearchField" {
		return false
	}
	switch role {
	case "AXTextArea", "AXTextField", "AXComboBox":
		return true
	default:
		return false
	}
}

// DarwinExecutor implements Executor on macOS using purego (CGO_ENABLED=0).
type DarwinExecutor struct{}

// NewExecutor returns the platform-native Executor.
func NewExecutor() Executor {
	return &DarwinExecutor{}
}

func (e *DarwinExecutor) CheckPermissions() PermissionStatus {
	if err := darwinLib.load(); err != nil {
		return PermissionStatus{
			Details: fmt.Sprintf("failed to load macOS frameworks: %v", err),
		}
	}

	ax := darwinLib.axIsProcessTrusted() != 0
	inputMon := false
	var notes []string

	if !ax {
		notes = append(notes, "Accessibility not granted (required for keyboard shortcuts, PTT & knob scroll)")
	}
	if darwinLib.iohidCheckAccess != nil {
		access := darwinLib.iohidCheckAccess(kIOHIDRequestTypeListen)
		inputMon = access == kIOHIDAccessTypeGranted
		if !inputMon {
			notes = append(notes, "Input Monitoring not granted (may be required for USB HID input reports)")
		}
	}

	return PermissionStatus{
		Accessibility:   ax,
		InputMonitoring: inputMon,
		Details:         strings.Join(notes, "; "),
	}
}

func (e *DarwinExecutor) RequestAccessibility() error {
	if err := darwinLib.load(); err != nil {
		return err
	}
	if darwinLib.kAXTrustedCheckOptionPrompt == 0 || darwinLib.kCFBooleanTrue == 0 {
		return e.OpenSystemSettings("accessibility")
	}
	key := darwinLib.kAXTrustedCheckOptionPrompt
	val := darwinLib.kCFBooleanTrue
	dict := darwinLib.cfDictionaryCreate(
		kCFAllocatorDefault,
		&key,
		&val,
		1,
		darwinLib.kCFTypeDictionaryKeyCallbacks,
		darwinLib.kCFTypeDictionaryValCallbacks,
	)
	if dict == 0 {
		return e.OpenSystemSettings("accessibility")
	}
	defer darwinLib.cfRelease(dict)
	_ = darwinLib.axIsProcessTrustedWithOptions(dict)
	return nil
}

func (e *DarwinExecutor) OpenSystemSettings(pane string) error {
	var target string
	switch strings.ToLower(strings.TrimSpace(pane)) {
	case "accessibility", "":
		target = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
	case "input_monitoring", "input-monitoring", "listen_event":
		target = "x-apple.systempreferences:com.apple.preference.security?Privacy_ListenEvent"
	default:
		return fmt.Errorf("unknown system settings pane %q", pane)
	}
	return exec.Command("/usr/bin/open", target).Run()
}

// frontmostAppObjC queries NSWorkspace.sharedWorkspace.frontmostApplication in <50us with zero subprocess forks.
func (e *DarwinExecutor) frontmostAppObjC() (FrontmostApp, bool) {
	if err := darwinLib.load(); err != nil || !darwinLib.objcReady {
		return FrontmostApp{}, false
	}
	// Pin goroutine to one OS pthread while an ObjC autorelease pool is active (pools live in pthread TLS).
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := darwinLib.objcAutoreleasePoolPush()
	defer darwinLib.objcAutoreleasePoolPop(pool)

	ws := darwinLib.objcMsgSend0(darwinLib.clsNSWorkspace, darwinLib.selSharedWorkspace)
	if ws == 0 {
		return FrontmostApp{}, false
	}
	app := darwinLib.objcMsgSend0(ws, darwinLib.selFrontmostApplication)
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
	return FrontmostApp{
		BundleID: bid,
		Name:     name,
		PID:      int(pid),
	}, true
}

func (e *DarwinExecutor) frontmostAppLSAppInfo(ctx context.Context) (FrontmostApp, error) {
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

func (e *DarwinExecutor) FrontmostApp(ctx context.Context) (FrontmostApp, error) {
	if err := ctx.Err(); err != nil {
		return FrontmostApp{}, err
	}
	if app, ok := e.frontmostAppObjC(); ok {
		return app, nil
	}
	return e.frontmostAppLSAppInfo(ctx)
}

func (e *DarwinExecutor) fillCLIProcesses(names map[string]bool) bool {
	if darwinLib.procListAllPIDs == nil || darwinLib.procName == nil {
		return false
	}
	est := darwinLib.procListAllPIDs(nil, 0)
	if est <= 0 {
		return false
	}
	capPIDs := int(est) + 128
	pids := make([]int32, capPIDs)
	n := darwinLib.procListAllPIDs(unsafe.Pointer(&pids[0]), int32(len(pids)*4))
	if n <= 0 {
		return false
	}
	if int(n) > len(pids) {
		n = int32(len(pids))
	}
	var nameBuf [64]byte
	for i := int32(0); i < n; i++ {
		pid := pids[i]
		if pid <= 0 {
			continue
		}
		length := darwinLib.procName(pid, unsafe.Pointer(&nameBuf[0]), uint32(len(nameBuf)))
		if length <= 0 {
			continue
		}
		if int(length) > len(nameBuf) {
			length = int32(len(nameBuf))
		}
		// Strip trailing NULs if present.
		end := int(length)
		for j := 0; j < end; j++ {
			if nameBuf[j] == 0 {
				end = j
				break
			}
		}
		if end > 0 {
			names[strings.ToLower(string(nameBuf[:end]))] = true
		}
	}
	return true
}

func (e *DarwinExecutor) runningAppsObjCAndProc() (RunningSnapshot, bool) {
	if err := darwinLib.load(); err != nil || !darwinLib.objcReady {
		return RunningSnapshot{}, false
	}
	snap := RunningSnapshot{
		BundleIDs:    make(map[string]int, 96),
		ProcessNames: make(map[string]bool, 256),
	}

	// Pin goroutine to one OS pthread while an ObjC autorelease pool is active (pools live in pthread TLS).
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := darwinLib.objcAutoreleasePoolPush()
	defer darwinLib.objcAutoreleasePoolPop(pool)

	ws := darwinLib.objcMsgSend0(darwinLib.clsNSWorkspace, darwinLib.selSharedWorkspace)
	if ws == 0 {
		return RunningSnapshot{}, false
	}
	arr := darwinLib.objcMsgSend0(ws, darwinLib.selRunningApplications)
	if arr == 0 {
		return RunningSnapshot{}, false
	}
	count := darwinLib.objcMsgSendUInt(arr, darwinLib.selCount)
	for i := uint64(0); i < count; i++ {
		app := darwinLib.objcMsgSend1(arr, darwinLib.selObjectAtIndex, uintptr(i))
		if app == 0 {
			continue
		}
		pid := int(darwinLib.objcMsgSendInt32(app, darwinLib.selProcessIdentifier))
		if bid, ok := darwinLib.goStr(darwinLib.objcMsgSend0(app, darwinLib.selBundleIdentifier)); ok && bid != "" {
			snap.BundleIDs[strings.ToLower(bid)] = pid
		}
		if name, ok := darwinLib.goStr(darwinLib.objcMsgSend0(app, darwinLib.selLocalizedName)); ok && name != "" {
			snap.ProcessNames[strings.ToLower(name)] = true
		}
	}

	_ = e.fillCLIProcesses(snap.ProcessNames)
	return snap, true
}

func (e *DarwinExecutor) runningAppsLSAppInfo(ctx context.Context) (RunningSnapshot, error) {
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

// RunningApps enumerates all running GUI apps and CLI processes in one zero-fork pass.
func (e *DarwinExecutor) RunningApps(ctx context.Context) (RunningSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return RunningSnapshot{}, err
	}
	if snap, ok := e.runningAppsObjCAndProc(); ok {
		return snap, nil
	}
	return e.runningAppsLSAppInfo(ctx)
}

func (e *DarwinExecutor) IsAppRunning(ctx context.Context, bundleIDs []string, processNames []string) (bool, error) {
	if len(bundleIDs) == 0 && len(processNames) == 0 {
		return false, nil
	}
	if snap, err := e.RunningApps(ctx); err == nil {
		return snap.HasMatch(bundleIDs, processNames), nil
	}
	// Rare fallback if both ObjC and lsappinfo failed.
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

func (e *DarwinExecutor) activateViaObjC(bundleID string) bool {
	if bundleID == "" || darwinLib.load() != nil || !darwinLib.objcReady {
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

	arr := darwinLib.objcMsgSend1(darwinLib.clsNSRunningApplication, darwinLib.selRunningAppsWithBundleID, cfBid)
	if arr == 0 {
		return false
	}
	count := darwinLib.objcMsgSendUInt(arr, darwinLib.selCount)
	if count == 0 {
		return false
	}
	activated := false
	for i := uint64(0); i < count; i++ {
		app := darwinLib.objcMsgSend1(arr, darwinLib.selObjectAtIndex, uintptr(i))
		if app == 0 {
			continue
		}
		if darwinLib.objcMsgSendBool1(app, darwinLib.selActivateWithOptions, nsAppActivateIgnoringOtherApps) != 0 {
			activated = true
		}
	}
	return activated
}

func matchesTargetFrontmost(front FrontmostApp, bundleID string, appName string) bool {
	if b := strings.TrimSpace(bundleID); b != "" && strings.EqualFold(strings.TrimSpace(front.BundleID), b) {
		return true
	}
	if a := strings.TrimSpace(appName); a != "" && strings.EqualFold(strings.TrimSpace(front.Name), a) {
		return true
	}
	return false
}

func (e *DarwinExecutor) ActivateApp(ctx context.Context, bundleID string, appName string) error {
	b := strings.TrimSpace(bundleID)
	a := strings.TrimSpace(appName)
	if b == "" && a == "" {
		return errors.New("ActivateApp requires bundleID or appName")
	}

	// Fast path 1: target is already frontmost (<50us via NSWorkspace).
	if front, err := e.FrontmostApp(ctx); err == nil && matchesTargetFrontmost(front, b, a) {
		return nil
	}

	// Fast path 2: Activate already-running app directly via NSRunningApplication (<2ms, zero fork).
	var openErr error
	usedObjC := b != "" && e.activateViaObjC(b)
	if !usedObjC {
		if b != "" {
			openErr = exec.CommandContext(ctx, "/usr/bin/open", "-b", b).Run()
			if openErr != nil && a != "" {
				openErr = exec.CommandContext(ctx, "/usr/bin/open", "-a", a).Run()
			}
		} else {
			openErr = exec.CommandContext(ctx, "/usr/bin/open", "-a", a).Run()
		}
	}

	// Actively poll FrontmostApp until the target genuinely becomes frontmost (up to 650ms).
	// If NSRunningApplication/open hasn't raised a minimized/hidden window by 225ms, run open -b + AppleScript fallback.
	start := time.Now()
	deadline := start.Add(activatePollTimeout)
	triedFallback := false

	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if front, err := e.FrontmostApp(ctx); err == nil && matchesTargetFrontmost(front, b, a) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(activateSettleDelay):
			}
			return nil
		}
		if !triedFallback && time.Since(start) >= activateFallbackAfter {
			triedFallback = true
			if usedObjC && b != "" {
				_ = exec.CommandContext(ctx, "/usr/bin/open", "-b", b).Run()
			}
			if b != "" {
				_, _ = e.RunAppleScript(ctx, fmt.Sprintf(`tell application id %q to activate`, b))
			} else if a != "" {
				_, _ = e.RunAppleScript(ctx, fmt.Sprintf(`tell application %q to activate`, a))
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(activatePollInterval):
		}
	}

	if openErr != nil {
		if b != "" {
			return fmt.Errorf("activate %q: %w", b, openErr)
		}
		return fmt.Errorf("activate %q: %w", a, openErr)
	}
	return nil
}

func (e *DarwinExecutor) postKeyEvent(keyCode uint16, flags uint64, down bool) error {
	var downVal uint8
	if down {
		downVal = 1
	}
	ev := darwinLib.cgEventCreateKeyboardEvent(0, keyCode, downVal)
	if ev == 0 {
		return errors.New("CGEventCreateKeyboardEvent returned NULL")
	}
	defer darwinLib.cfRelease(ev)
	if darwinLib.cgEventSetIntegerValueField != nil {
		darwinLib.cgEventSetIntegerValueField(ev, kCGKeyboardEventKeycode, int64(keyCode))
	}
	if flags != 0 {
		darwinLib.cgEventSetFlags(ev, flags|FlagNonCoalesced)
	}
	darwinLib.cgEventPost(kCGHIDEventTap, ev)
	return nil
}

func (e *DarwinExecutor) postFlagsChanged(keyCode uint16, flags uint64, down bool) error {
	var downVal uint8
	if down {
		downVal = 1
	}
	ev := darwinLib.cgEventCreateKeyboardEvent(0, keyCode, downVal)
	if ev == 0 {
		return errors.New("CGEventCreateKeyboardEvent(flagsChanged) returned NULL")
	}
	defer darwinLib.cfRelease(ev)
	darwinLib.cgEventSetType(ev, kCGEventFlagsChanged)
	if darwinLib.cgEventSetIntegerValueField != nil {
		darwinLib.cgEventSetIntegerValueField(ev, kCGKeyboardEventKeycode, int64(keyCode))
	}
	if down {
		darwinLib.cgEventSetFlags(ev, flags|FlagNonCoalesced)
	} else {
		darwinLib.cgEventSetFlags(ev, FlagNonCoalesced)
	}
	darwinLib.cgEventPost(kCGHIDEventTap, ev)
	return nil
}

func (e *DarwinExecutor) postKeyTap(keyCode uint16, flags uint64) error {
	if err := e.postKeyEvent(keyCode, flags, true); err != nil {
		return err
	}
	return e.postKeyEvent(keyCode, flags, false)
}

func (e *DarwinExecutor) HoldKeyDown(ctx context.Context, keys []string) error {
	spec, err := ParseHoldKey(keys)
	if err != nil {
		return err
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
	if spec.IsSoloModifier {
		return e.postFlagsChanged(spec.KeyCode, spec.Flags, true)
	}
	return e.postKeyEvent(spec.KeyCode, spec.Flags, true)
}

func (e *DarwinExecutor) HoldKeyUp(ctx context.Context, keys []string) error {
	spec, err := ParseHoldKey(keys)
	if err != nil {
		return err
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
	if spec.IsSoloModifier {
		return e.postFlagsChanged(spec.KeyCode, spec.Flags, false)
	}
	return e.postKeyEvent(spec.KeyCode, spec.Flags, false)
}

func (e *DarwinExecutor) SendShortcut(ctx context.Context, keys []string) error {
	sc, err := ParseShortcut(keys)
	if err != nil {
		return err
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

	if err := e.postKeyTap(sc.KeyCode, sc.Flags); err != nil {
		return err
	}
	if sc.IsDoubleTap {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(65 * time.Millisecond):
		}
		if err := e.postKeyTap(sc.KeyCode, sc.Flags); err != nil {
			return err
		}
	}
	return nil
}

func (e *DarwinExecutor) SendScroll(ctx context.Context, deltaY int) error {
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

	ev := darwinLib.cgEventCreateScrollWheelEvent(0, kCGScrollEventUnitLine, 1, int32(deltaY), 0, 0)
	if ev == 0 {
		return errors.New("CGEventCreateScrollWheelEvent2 returned NULL")
	}
	defer darwinLib.cfRelease(ev)
	darwinLib.cgEventPost(kCGHIDEventTap, ev)
	return nil
}

func (e *DarwinExecutor) isFocusedElementEditable(axApp uintptr) bool {
	if axApp != 0 {
		if focused, ok := darwinLib.axCopyAttr(axApp, "AXFocusedUIElement"); ok {
			defer darwinLib.cfRelease(focused)
			role := darwinLib.axStringAttr(focused, "AXRole")
			subrole := darwinLib.axStringAttr(focused, "AXSubrole")
			if isEditableAXRole(role, subrole) {
				return true
			}
		}
	}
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
	role := darwinLib.axStringAttr(focused, "AXRole")
	subrole := darwinLib.axStringAttr(focused, "AXSubrole")
	return isEditableAXRole(role, subrole)
}

func (e *DarwinExecutor) clickAndRestore(x, y float64) {
	var origPt cgPoint
	hasOrig := false
	if curEv := darwinLib.cgEventCreate(0); curEv != 0 {
		origPt = darwinLib.cgEventGetLocation(curEv)
		darwinLib.cfRelease(curEv)
		hasOrig = true
	}

	if down := darwinLib.cgEventCreateMouseEvent(0, kCGEventLeftMouseDown, x, y, kCGMouseButtonLeft); down != 0 {
		darwinLib.cgEventPost(kCGHIDEventTap, down)
		darwinLib.cfRelease(down)
	}
	if up := darwinLib.cgEventCreateMouseEvent(0, kCGEventLeftMouseUp, x, y, kCGMouseButtonLeft); up != 0 {
		darwinLib.cgEventPost(kCGHIDEventTap, up)
		darwinLib.cfRelease(up)
	}

	if hasOrig {
		_ = darwinLib.cgWarpMouseCursorPosition(origPt.X, origPt.Y)
		if mv := darwinLib.cgEventCreateMouseEvent(0, kCGEventMouseMoved, origPt.X, origPt.Y, kCGMouseButtonLeft); mv != 0 {
			darwinLib.cgEventPost(kCGHIDEventTap, mv)
			darwinLib.cfRelease(mv)
		}
	}
}

// FocusInputBox implements the 3-tier macOS chat composer focus pipeline:
// Tier 0: Already focused editable AX element or terminal emulator (0ms)
// Tier 1: Optional app-native focus shortcut + verify
// Tier 2: AXManualAccessibility + bounded BFS for bottom-most wide AXTextArea -> AXFocused or click
// Tier 3: Graceful non-failing fallback so PTT always proceeds
func (e *DarwinExecutor) FocusInputBox(ctx context.Context, bundleID string, fallbackShortcut []string) (FocusInputResult, error) {
	if err := darwinLib.load(); err != nil {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: err.Error()}, nil
	}
	if darwinLib.axIsProcessTrusted() == 0 {
		return FocusInputResult{
			Focused: false,
			Method:  "fallback",
			Detail:  "accessibility permission required",
		}, nil
	}

	front, _ := e.FrontmostApp(ctx)
	if IsTerminalBundleID(bundleID) || IsTerminalBundleID(front.BundleID) {
		return FocusInputResult{Focused: true, Method: "terminal", Detail: front.BundleID}, nil
	}

	var axApp uintptr
	if front.PID > 0 {
		axApp = darwinLib.axUIElementCreateApplication(int32(front.PID))
		if axApp != 0 {
			defer darwinLib.cfRelease(axApp)
		}
	}

	// Tier 0: Already focused on an editable text input -> zero latency.
	if (bundleID == "" || strings.EqualFold(front.BundleID, bundleID)) && e.isFocusedElementEditable(axApp) {
		return FocusInputResult{Focused: true, Method: "already_focused", Detail: front.BundleID}, nil
	}

	// Tier 1: App-native focus composer shortcut (e.g. Cursor Cmd+L, Windsurf Cmd+L, Zed Ctrl+Shift+A).
	if len(fallbackShortcut) > 0 {
		if err := e.SendShortcut(ctx, fallbackShortcut); err == nil {
			select {
			case <-ctx.Done():
				return FocusInputResult{Focused: false, Method: "fallback", Detail: "canceled"}, nil
			case <-time.After(40 * time.Millisecond):
			}
			if e.isFocusedElementEditable(axApp) {
				return FocusInputResult{
					Focused: true,
					Method:  "shortcut",
					Detail:  strings.Join(fallbackShortcut, "+"),
				}, nil
			}
		}
	}

	// Tier 2: Enable AXManualAccessibility for Electron apps (cached per PID), then bounded BFS.
	if axApp == 0 {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: "no frontmost PID"}, nil
	}

	manualAXEnabledMu.Lock()
	alreadyEnabled := manualAXEnabled[front.PID]
	manualAXEnabledMu.Unlock()
	if !alreadyEnabled {
		if darwinLib.axSetBool(axApp, "AXManualAccessibility", true) {
			manualAXEnabledMu.Lock()
			manualAXEnabled[front.PID] = true
			manualAXEnabledMu.Unlock()
			select {
			case <-ctx.Done():
				return FocusInputResult{Focused: false, Method: "fallback", Detail: "canceled"}, nil
			case <-time.After(35 * time.Millisecond):
			}
		}
	}

	win, ok := darwinLib.axCopyAttr(axApp, "AXFocusedWindow")
	if !ok {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: "no focused window"}, nil
	}
	defer darwinLib.cfRelease(win)

	bestElem, bestPt, bestSz := findBottomMostComposer(win, time.Now().Add(axWalkDeadline))
	if bestElem == 0 {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: "no editable composer found"}, nil
	}
	defer darwinLib.cfRelease(bestElem)

	if darwinLib.axSetBool(bestElem, "AXFocused", true) {
		if e.isFocusedElementEditable(axApp) {
			return FocusInputResult{
				Focused: true,
				Method:  "ax_focused",
				Detail:  fmt.Sprintf("y=%.0f w=%.0f", bestPt.Y, bestSz.W),
			}, nil
		}
	}

	// Fallback click at composer center and restore cursor.
	cx := bestPt.X + bestSz.W/2
	cy := bestPt.Y + bestSz.H/2
	e.clickAndRestore(cx, cy)
	return FocusInputResult{
		Focused: true,
		Method:  "ax_click",
		Detail:  fmt.Sprintf("click(%.0f,%.0f)", cx, cy),
	}, nil
}

type axQueueItem struct {
	elem  uintptr
	depth int
	owned bool
}

// findBottomMostComposer performs a bounded BFS over AXChildren (<=14 deep, <=400 nodes, <80ms)
// to locate the bottom-most wide editable AXTextArea/AXTextField. Caller must CFRelease the returned elem.
func findBottomMostComposer(root uintptr, deadline time.Time) (uintptr, cgPoint, cgSize) {
	queue := []axQueueItem{{elem: root, depth: 0, owned: false}}
	visited := 0

	var bestElem uintptr
	var bestPt cgPoint
	var bestSz cgSize
	bestBottom := -1.0

	// Retain a CF reference by reading it from a freshly copied array slot: since CFArrayGetValueAtIndex
	// returns a borrowed ref owned by the array, we keep child arrays alive until BFS completes.
	var childArrays []uintptr
	defer func() {
		for _, arr := range childArrays {
			darwinLib.cfRelease(arr)
		}
	}()

	var bestOwnedSource uintptr // we retain the specific array holding bestElem via copy-attr below
	_ = bestOwnedSource

	for len(queue) > 0 && visited < axWalkMaxNodes {
		if time.Now().After(deadline) {
			break
		}
		item := queue[0]
		queue = queue[1:]
		visited++

		role := darwinLib.axStringAttr(item.elem, "AXRole")
		subrole := darwinLib.axStringAttr(item.elem, "AXSubrole")
		if isEditableAXRole(role, subrole) {
			enabled, hasEnabled := darwinLib.axBoolAttr(item.elem, "AXEnabled")
			if !hasEnabled || enabled {
				if pt, sz, hasRect := darwinLib.axRect(item.elem); hasRect && sz.W >= axMinInputWidth && sz.H >= 16 {
					bottom := pt.Y + sz.H
					if bottom > bestBottom {
						bestBottom = bottom
						bestElem = item.elem
						bestPt = pt
						bestSz = sz
					}
				}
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
			child := darwinLib.cfArrayGetValueAtIndex(children, i)
			if child != 0 {
				queue = append(queue, axQueueItem{elem: child, depth: item.depth + 1})
			}
		}
	}

	if bestElem == 0 {
		return 0, cgPoint{}, cgSize{}
	}
	// Promote bestElem with CFRetain via a dedicated copy or direct CFRetain before childArrays release.
	// Since bestElem may belong to one of childArrays, retain it explicitly before returning!
	if retained := retainCF(bestElem); retained != 0 {
		return retained, bestPt, bestSz
	}
	return 0, cgPoint{}, cgSize{}
}

var (
	cfRetainOnce sync.Once
	cfRetainFn   func(cf uintptr) uintptr
)

func retainCF(cf uintptr) uintptr {
	if cf == 0 {
		return 0
	}
	cfRetainOnce.Do(func() {
		if cfLib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err == nil {
			purego.RegisterLibFunc(&cfRetainFn, cfLib, "CFRetain")
		}
	})
	if cfRetainFn == nil {
		return 0
	}
	return cfRetainFn(cf)
}

// ListInputSourceIDs returns all enabled macOS TIS input source IDs (read-only diagnostic).
func ListInputSourceIDs() ([]string, error) {
	if err := darwinLib.load(); err != nil {
		return nil, err
	}
	if darwinLib.tisCreateInputSourceList == nil || darwinLib.kTISPropertyInputSourceID == 0 {
		return nil, errors.New("Carbon TIS APIs unavailable")
	}
	list := darwinLib.tisCreateInputSourceList(0, 1)
	if list == 0 {
		return nil, nil
	}
	defer darwinLib.cfRelease(list)

	count := darwinLib.cfArrayGetCount(list)
	out := make([]string, 0, count)
	for i := int64(0); i < count; i++ {
		src := darwinLib.cfArrayGetValueAtIndex(list, i)
		if src == 0 {
			continue
		}
		idRef := darwinLib.tisGetInputSourceProperty(src, darwinLib.kTISPropertyInputSourceID)
		if idStr, ok := darwinLib.goStr(idRef); ok && idStr != "" {
			out = append(out, idStr)
		}
	}
	return out, nil
}

// ListInputSourceIDs implements Executor.ListInputSourceIDs on darwin.
func (e *DarwinExecutor) ListInputSourceIDs() []string {
	ids, err := ListInputSourceIDs()
	if err != nil {
		return nil
	}
	return ids
}

// SelectInputSource switches macOS active input source to sourceID (e.g. "com.bytedance.inputmethod.doubaoime").
// For InputMethodKit bundles whose parent ID isn't directly selectable (e.g. Doubao's selectable mode
// is "com.bytedance.inputmethod.doubaoime.pinyin"), falls back to matching child modes prefixed by sourceID+".".
func (e *DarwinExecutor) SelectInputSource(ctx context.Context, sourceID string) error {
	want := strings.TrimSpace(sourceID)
	if want == "" {
		return ErrInputSourceNotFound
	}
	if err := darwinLib.load(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if darwinLib.tisCreateInputSourceList == nil || darwinLib.kTISPropertyInputSourceID == 0 {
		return errors.New("Carbon TIS APIs unavailable")
	}

	list := darwinLib.tisCreateInputSourceList(0, 0)
	if list == 0 {
		return fmt.Errorf("%w: %s", ErrInputSourceNotFound, want)
	}
	defer darwinLib.cfRelease(list)

	wantLower := strings.ToLower(want)
	prefixLower := wantLower + "."

	var exactMatch uintptr
	var childMatch uintptr
	var childID string

	count := darwinLib.cfArrayGetCount(list)
	for i := int64(0); i < count; i++ {
		src := darwinLib.cfArrayGetValueAtIndex(list, i)
		if src == 0 {
			continue
		}
		idRef := darwinLib.tisGetInputSourceProperty(src, darwinLib.kTISPropertyInputSourceID)
		idStr, ok := darwinLib.goStr(idRef)
		if !ok || idStr == "" {
			continue
		}
		lower := strings.ToLower(idStr)
		if lower == wantLower {
			exactMatch = src
		} else if childMatch == 0 && strings.HasPrefix(lower, prefixLower) {
			childMatch = src
			childID = idStr
		}
	}

	if exactMatch != 0 {
		if status := darwinLib.tisSelectInputSource(exactMatch); status == 0 {
			return nil
		} else if childMatch == 0 {
			return fmt.Errorf("TISSelectInputSource(%q) failed with OSStatus %d", want, status)
		}
	}
	if childMatch != 0 {
		if status := darwinLib.tisSelectInputSource(childMatch); status != 0 {
			return fmt.Errorf("TISSelectInputSource(%q) failed with OSStatus %d", childID, status)
		}
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInputSourceNotFound, want)
}

func (e *DarwinExecutor) RunAppleScript(ctx context.Context, script string) (string, error) {
	if strings.TrimSpace(script) == "" {
		return "", errors.New("empty AppleScript")
	}
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script).CombinedOutput()
	trimmed := strings.TrimSpace(string(out))
	if err != nil {
		return trimmed, fmt.Errorf("osascript: %w (%s)", err, trimmed)
	}
	return trimmed, nil
}

// readDictationSymbolicHotkey inspects ~/Library/Preferences/com.apple.symbolichotkeys.plist (entry 164).
func readDictationSymbolicHotkey(ctx context.Context) (SymbolicHotkeyDictation, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return SymbolicHotkeyDictation{}, false
	}
	plistPath := filepath.Join(home, "Library", "Preferences", "com.apple.symbolichotkeys.plist")
	out, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", plistPath).Output()
	if err != nil {
		return SymbolicHotkeyDictation{}, false
	}

	var parsed struct {
		AppleSymbolicHotKeys map[string]struct {
			Enabled bool `json:"enabled"`
			Value   struct {
				Parameters []int64 `json:"parameters"`
			} `json:"value"`
		} `json:"AppleSymbolicHotKeys"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return SymbolicHotkeyDictation{}, false
	}
	entry, ok := parsed.AppleSymbolicHotKeys[dictationSymbolicHotkeyKey]
	if !ok || !entry.Enabled || len(entry.Value.Parameters) < 3 {
		return SymbolicHotkeyDictation{}, false
	}
	// parameters = [ascii, virtualKeyCode, modifierFlags]; 65535 means unassigned/Fn double-tap.
	keyCode := entry.Value.Parameters[1]
	modFlags := entry.Value.Parameters[2]
	if keyCode < 0 || keyCode >= 0xFFFF {
		return SymbolicHotkeyDictation{}, false
	}
	return SymbolicHotkeyDictation{
		Enabled:   true,
		KeyCode:   uint16(keyCode),
		Modifiers: uint64(modFlags),
	}, true
}

func (e *DarwinExecutor) TriggerDictation(ctx context.Context) error {
	if err := darwinLib.load(); err != nil {
		return err
	}
	if darwinLib.axIsProcessTrusted() == 0 {
		return ErrAccessibilityRequired
	}
	if hk, ok := readDictationSymbolicHotkey(ctx); ok && hk.Enabled {
		return e.postKeyTap(hk.KeyCode, hk.Modifiers)
	}
	// macOS default dictation shortcut: double-tap Fn/Globe.
	return e.SendShortcut(ctx, []string{"fn", "fn"})
}

func (e *DarwinExecutor) OpenURL(ctx context.Context, rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return errors.New("empty URL")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" {
		return fmt.Errorf("invalid URL %q", rawURL)
	}
	return exec.CommandContext(ctx, "/usr/bin/open", trimmed).Run()
}
