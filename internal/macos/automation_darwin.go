//go:build darwin

package macos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"structs"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	kCGHIDEventTap            uint32 = 0
	kCGEventLeftMouseDown            uint32  = 1
	kCGEventLeftMouseUp              uint32  = 2
	kCGEventMouseMoved               uint32  = 5
	kCGEventFlagsChanged             uint32  = 12
	kCGKeyboardEventKeycode          uint32  = 9
	kCGMouseButtonLeft               uint32  = 0
	kCGScrollEventUnitLine           uint32  = 1
	kCGEventSourceStatePrivate       int32   = -1
	kCGEventSourceStateHIDSystem     int32   = 1
	kIOHIDRequestTypeListen          uint32  = 1
	kIOHIDAccessTypeGranted          uint32  = 0
	kCFAllocatorDefault              uintptr = 0
	kCFStringEncodingUTF8            uint32  = 0x08000100
	kAXErrorSuccess                  int32   = 0
	kAXValueTypeCGPoint              uint32  = 1
	kAXValueTypeCGSize               uint32  = 2
	dictationSymbolicHotkeyKey               = "164"

	activatePollInterval     = 25 * time.Millisecond
	activatePollTimeout      = 650 * time.Millisecond
	activateFallbackAfter    = 225 * time.Millisecond
	activateSettleDelay      = 95 * time.Millisecond
	keyTapHoldDelay          = 8 * time.Millisecond
	scrollCursorRestoreDelay = 350 * time.Millisecond
	scrollCursorDriftPx      = 24.0
	scrollWinCacheTTL        = 250 * time.Millisecond
	composerCacheTTL         = 60 * time.Second
	maxComposerCache         = 64

	nsAppActivateAllWindows        uintptr = 1 << 0 // NSApplicationActivateAllWindows
	nsAppActivateIgnoringOtherApps uintptr = 1 << 1 // NSApplicationActivateIgnoringOtherApps (legacy)

	axIPCTimeoutSec  float32 = 0.25
	axWalkMaxDepth           = 14
	axWalkMaxNodes           = 400
	axWalkDeadline           = 80 * time.Millisecond
	axMinInputWidth          = 160.0
	maxManualAXCache         = 64
	dictationCacheTTL        = 30 * time.Second
	tisDispatchTimeout       = 500 * time.Millisecond
	appleScriptTimeout       = 500 * time.Millisecond
)

type cgPoint struct {
	_ structs.HostLayout
	X float64
	Y float64
}

type cgSize struct {
	_ structs.HostLayout
	W float64
	H float64
}

type darwinAPIs struct {
	initOnce sync.Once
	initErr  error

	// ApplicationServices / AXUIElement
	axIsProcessTrusted             func() uint8
	axIsProcessTrustedWithOptions  func(options uintptr) uint8
	kAXTrustedCheckOptionPrompt    uintptr // CFStringRef
	axUIElementCreateSystemWide    func() uintptr
	axUIElementCreateApplication   func(pid int32) uintptr
	axUIElementCopyAttributeValue  func(element uintptr, attribute uintptr, value *uintptr) int32
	axUIElementSetAttributeValue   func(element uintptr, attribute uintptr, value uintptr) int32
	axUIElementIsAttributeSettable func(element uintptr, attribute uintptr, settable *uint8) int32
	axUIElementSetMessagingTimeout func(element uintptr, timeoutInSeconds float32) int32
	axValueGetValue                func(value uintptr, valueType uint32, valuePtr unsafe.Pointer) uint8

	// CoreFoundation
	cfRetain                        func(cf uintptr) uintptr
	cfRelease                       func(cf uintptr)
	cfDictionaryCreate              func(allocator uintptr, keys *uintptr, values *uintptr, numValues int64, keyCallBacks uintptr, valueCallBacks uintptr) uintptr
	cfStringCreateWithCString       func(alloc uintptr, cStr string, encoding uint32) uintptr
	cfStringGetCString              func(theString uintptr, buffer *byte, bufferSize int64, encoding uint32) uint8
	cfStringGetLength               func(theString uintptr) int64
	cfStringGetMaximumSizeForEnc    func(length int64, encoding uint32) int64
	cfGetTypeID                     func(cf uintptr) uintptr
	cfStringGetTypeID               func() uintptr
	cfArrayGetTypeID                func() uintptr
	cfBooleanGetTypeID              func() uintptr
	cfBooleanGetValue               func(b uintptr) uint8
	cfArrayGetCount                 func(arr uintptr) int64
	cfArrayGetValueAtIndex          func(arr uintptr, idx int64) uintptr
	kCFBooleanTrue                  uintptr // CFBooleanRef
	kCFBooleanFalse                 uintptr // CFBooleanRef
	kCFTypeDictionaryKeyCallbacks   uintptr
	kCFTypeDictionaryValCallbacks   uintptr

	// CoreGraphics
	cgEventSourceCreate                         func(stateID int32) uintptr
	cgEventSourceSetLocalEventsSuppression      func(source uintptr, seconds float64)
	cgKeySource                                 uintptr
	cgScrollSource                              uintptr
	cgEventCreate                               func(source uintptr) uintptr
	cgEventCreateKeyboardEvent             func(source uintptr, virtualKey uint16, keyDown uint8) uintptr
	cgEventSetType                         func(event uintptr, eventType uint32)
	cgEventSetFlags                        func(event uintptr, flags uint64)
	cgEventSetIntegerValueField            func(event uintptr, field uint32, value int64)
	cgEventPost                            func(tap uint32, event uintptr)
	cgEventCreateScrollWheelEvent          func(source uintptr, units uint32, wheelCount uint32, wheel1 int32, wheel2 int32, wheel3 int32) uintptr
	cgEventCreateMouseEvent                func(source uintptr, mouseType uint32, pos cgPoint, mouseButton uint32) uintptr
	cgEventGetLocation                     func(event uintptr) cgPoint
	cgWarpMouseCursorPosition              func(pos cgPoint) int32
	cgAssociateMouseAndMouseCursorPosition func(connected uint32) int32

	// IOKit (optional on older macOS)
	iohidCheckAccess func(requestType uint32) uint32

	// Carbon / HIToolbox TIS (Input Source selection)
	tisCreateInputSourceList         func(properties uintptr, includeAllInstalled uint8) uintptr
	tisGetInputSourceProperty        func(inputSource uintptr, propertyKey uintptr) uintptr
	tisSelectInputSource             func(inputSource uintptr) int32
	kTISPropertyInputSourceID        uintptr // CFStringRef
	kTISPropertyInputSourceSelectCap uintptr // CFStringRef

	// libobjc + AppKit (NSWorkspace / NSRunningApplication — zero-fork <50us queries + event observer)
	objcReady                           bool
	objcGetClass                        func(name string) uintptr
	objcAllocateClassPair               func(superclass uintptr, name string, extraBytes uintptr) uintptr
	objcRegisterClassPair               func(cls uintptr)
	classAddMethod                      func(cls uintptr, sel uintptr, imp uintptr, types string) uint8
	selRegisterName                     func(name string) uintptr
	objcAutoreleasePoolPush             func() uintptr
	objcAutoreleasePoolPop              func(pool uintptr)
	objcMsgSend0                        func(recv, sel uintptr) uintptr
	objcMsgSendInt32                    func(recv, sel uintptr) int32
	objcMsgSendUInt                     func(recv, sel uintptr) uint64
	objcMsgSend1                        func(recv, sel, arg1 uintptr) uintptr
	objcMsgSend4                        func(recv, sel, arg1, arg2, arg3, arg4 uintptr) uintptr
	objcMsgSendBool0                    func(recv, sel uintptr) uint8
	objcMsgSendBool1                    func(recv, sel, arg1 uintptr) uint8
	clsNSObject                         uintptr
	clsNSWorkspace                      uintptr
	clsNSRunningApplication             uintptr
	clsNSThread                         uintptr
	selAlloc                            uintptr
	selInit                             uintptr
	selSharedWorkspace                  uintptr
	selNotificationCenter               uintptr
	selAddObserver                      uintptr
	selUserInfo                         uintptr
	selObjectForKey                     uintptr
	selFrontmostApplication             uintptr
	selRunningApplications              uintptr
	selBundleIdentifier                 uintptr
	selLocalizedName                    uintptr
	selProcessIdentifier                uintptr
	selCount                            uintptr
	selObjectAtIndex                    uintptr
	selRunningAppsWithBundleID          uintptr
	selActivateWithOptions              uintptr
	selUnhide                           uintptr
	selHide                             uintptr
	selIsMainThread                     uintptr
	nsWorkspaceDidActivateNotification  uintptr
	nsWorkspaceDidLaunchNotification    uintptr
	nsWorkspaceDidTerminateNotification uintptr
	nsWorkspaceApplicationKey           uintptr

	// Pre-interned static AX attribute CFStringRefs (0 CFString allocs/releases per AX call).
	axKeys map[string]uintptr

	// libSystem libproc raw symbol addresses for zero-alloc purego.SyscallN enumeration.
	symProcListAllPIDs uintptr
	symProcName        uintptr

	// libc helper for reading exported C symbol pointers without uintptr->unsafe.Pointer casts.
	memcpy func(dst unsafe.Pointer, src uintptr, n uintptr) uintptr
}

var (
	darwinLib darwinAPIs
	tisMu     sync.Mutex

	goStrBufPool = sync.Pool{
		New: func() any {
			return new([512]byte)
		},
	}

	cliScanPool = sync.Pool{
		New: func() any {
			return &cliScanScratch{
				pids: make([]int32, 0, 1024),
			}
		},
	}

	manualAXEnabledMu sync.Mutex
	manualAXEnabled   = map[int]bool{}

	dictationCacheMu  sync.Mutex
	dictationCacheVal SymbolicHotkeyDictation
	dictationCacheOK  bool
	dictationCacheAt  time.Time

	scrollCursor   = newScrollCursorController(scrollCursorRestoreDelay, darwinGetCursorPos, darwinWarpCursorPos)
	scrollWinCache = &scrollWindowRectCache{}
	composerCache  = newComposerCoordCache(composerCacheTTL, maxComposerCache)
	workspaceObs   = newWorkspaceObserverState()
)

type cliScanScratch struct {
	pids    []int32
	nameBuf [64]byte
	args2   [2]uintptr
	args3   [3]uintptr
}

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
		if sym, symErr := purego.Dlsym(libc, "proc_listallpids"); symErr == nil {
			d.symProcListAllPIDs = sym
		}
		if sym, symErr := purego.Dlsym(libc, "proc_name"); symErr == nil {
			d.symProcName = sym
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
		purego.RegisterLibFunc(&d.cfRetain, cfLib, "CFRetain")
		purego.RegisterLibFunc(&d.cfRelease, cfLib, "CFRelease")
		purego.RegisterLibFunc(&d.cfDictionaryCreate, cfLib, "CFDictionaryCreate")
		purego.RegisterLibFunc(&d.cfStringCreateWithCString, cfLib, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&d.cfStringGetCString, cfLib, "CFStringGetCString")
		purego.RegisterLibFunc(&d.cfStringGetLength, cfLib, "CFStringGetLength")
		purego.RegisterLibFunc(&d.cfStringGetMaximumSizeForEnc, cfLib, "CFStringGetMaximumSizeForEncoding")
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
		if sym, symErr := purego.Dlsym(cfLib, "kCFBooleanFalse"); symErr == nil && sym != 0 {
			d.kCFBooleanFalse = d.readGlobalPtr(sym)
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
		purego.RegisterLibFunc(&d.axUIElementIsAttributeSettable, asLib, "AXUIElementIsAttributeSettable")
		purego.RegisterLibFunc(&d.axUIElementSetMessagingTimeout, asLib, "AXUIElementSetMessagingTimeout")
		purego.RegisterLibFunc(&d.axValueGetValue, asLib, "AXValueGetValue")
		if sym, symErr := purego.Dlsym(asLib, "kAXTrustedCheckOptionPrompt"); symErr == nil && sym != 0 {
			d.kAXTrustedCheckOptionPrompt = d.readGlobalPtr(sym)
		}

		// CoreGraphics (non-variadic CGEventCreateScrollWheelEvent2 avoids ARM64 varargs ABI issues)
		if _, symErr := purego.Dlsym(cgLib, "CGEventSourceCreate"); symErr == nil {
			purego.RegisterLibFunc(&d.cgEventSourceCreate, cgLib, "CGEventSourceCreate")
		}
		if _, symErr := purego.Dlsym(cgLib, "CGEventSourceSetLocalEventsSuppressionInterval"); symErr == nil {
			purego.RegisterLibFunc(&d.cgEventSourceSetLocalEventsSuppression, cgLib, "CGEventSourceSetLocalEventsSuppressionInterval")
		}
		if d.cgEventSourceCreate != nil {
			if src := d.cgEventSourceCreate(kCGEventSourceStateHIDSystem); src != 0 {
				if d.cgEventSourceSetLocalEventsSuppression != nil {
					d.cgEventSourceSetLocalEventsSuppression(src, 0.0)
				}
				d.cgKeySource = src
			}
			if src := d.cgEventSourceCreate(kCGEventSourceStatePrivate); src != 0 {
				if d.cgEventSourceSetLocalEventsSuppression != nil {
					d.cgEventSourceSetLocalEventsSuppression(src, 0.0)
				}
				d.cgScrollSource = src
			}
		}
		purego.RegisterLibFunc(&d.cgEventCreate, cgLib, "CGEventCreate")
		purego.RegisterLibFunc(&d.cgEventCreateKeyboardEvent, cgLib, "CGEventCreateKeyboardEvent")
		purego.RegisterLibFunc(&d.cgEventSetType, cgLib, "CGEventSetType")
		purego.RegisterLibFunc(&d.cgEventSetFlags, cgLib, "CGEventSetFlags")
		purego.RegisterLibFunc(&d.cgEventSetIntegerValueField, cgLib, "CGEventSetIntegerValueField")
		purego.RegisterLibFunc(&d.cgEventPost, cgLib, "CGEventPost")
		purego.RegisterLibFunc(&d.cgEventCreateMouseEvent, cgLib, "CGEventCreateMouseEvent")
		purego.RegisterLibFunc(&d.cgEventGetLocation, cgLib, "CGEventGetLocation")
		purego.RegisterLibFunc(&d.cgWarpMouseCursorPosition, cgLib, "CGWarpMouseCursorPosition")
		if _, symErr := purego.Dlsym(cgLib, "CGAssociateMouseAndMouseCursorPosition"); symErr == nil {
			purego.RegisterLibFunc(&d.cgAssociateMouseAndMouseCursorPosition, cgLib, "CGAssociateMouseAndMouseCursorPosition")
		}
		if _, symErr := purego.Dlsym(cgLib, "CGEventCreateScrollWheelEvent2"); symErr == nil {
			purego.RegisterLibFunc(&d.cgEventCreateScrollWheelEvent, cgLib, "CGEventCreateScrollWheelEvent2")
		}

		// IOKit (best-effort; macOS 10.15+)
		if ioLib, ioErr := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL); ioErr == nil {
			if _, symErr := purego.Dlsym(ioLib, "IOHIDCheckAccess"); symErr == nil {
				purego.RegisterLibFunc(&d.iohidCheckAccess, ioLib, "IOHIDCheckAccess")
			}
		}

		// Carbon / HIToolbox TIS (best-effort for SelectInputSource / ListInputSourceIDs)
		if carbonLib, cErr := purego.Dlopen("/System/Library/Frameworks/Carbon.framework/Carbon", purego.RTLD_LAZY|purego.RTLD_GLOBAL); cErr == nil {
			if _, symErr := purego.Dlsym(carbonLib, "TISCreateInputSourceList"); symErr == nil {
				purego.RegisterLibFunc(&d.tisCreateInputSourceList, carbonLib, "TISCreateInputSourceList")
				purego.RegisterLibFunc(&d.tisGetInputSourceProperty, carbonLib, "TISGetInputSourceProperty")
				purego.RegisterLibFunc(&d.tisSelectInputSource, carbonLib, "TISSelectInputSource")
				if sym, kErr := purego.Dlsym(carbonLib, "kTISPropertyInputSourceID"); kErr == nil && sym != 0 {
					d.kTISPropertyInputSourceID = d.readGlobalPtr(sym)
				}
				if sym, kErr := purego.Dlsym(carbonLib, "kTISPropertyInputSourceIsSelectCapable"); kErr == nil && sym != 0 {
					d.kTISPropertyInputSourceSelectCap = d.readGlobalPtr(sym)
				}
			}
		}

		// Pre-intern all static AX attribute CFStringRefs once (eliminates up to 2,400 CFString allocs per walk).
		staticAXAttrs := []string{
			"AXRole",
			"AXSubrole",
			"AXEditable",
			"AXChildren",
			"AXPosition",
			"AXSize",
			"AXFocusedWindow",
			"AXMainWindow",
			"AXFocusedUIElement",
			"AXFocused",
			"AXHidden",
			"AXEnabled",
			"AXValue",
			"AXSelectedText",
			"AXManualAccessibility",
		}
		d.axKeys = make(map[string]uintptr, len(staticAXAttrs))
		for _, k := range staticAXAttrs {
			if ref := d.cfStr(k); ref != 0 {
				d.axKeys[k] = ref
			}
		}

		// libobjc + AppKit (NSWorkspace / NSRunningApplication for zero-fork FrontmostApp/RunningApps/ActivateApp)
		objcLib, objcErr := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		appKitLib, appKitErr := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if objcErr == nil && appKitErr == nil {
			purego.RegisterLibFunc(&d.objcGetClass, objcLib, "objc_getClass")
			purego.RegisterLibFunc(&d.objcAllocateClassPair, objcLib, "objc_allocateClassPair")
			purego.RegisterLibFunc(&d.objcRegisterClassPair, objcLib, "objc_registerClassPair")
			purego.RegisterLibFunc(&d.classAddMethod, objcLib, "class_addMethod")
			purego.RegisterLibFunc(&d.selRegisterName, objcLib, "sel_registerName")
			purego.RegisterLibFunc(&d.objcAutoreleasePoolPush, objcLib, "objc_autoreleasePoolPush")
			purego.RegisterLibFunc(&d.objcAutoreleasePoolPop, objcLib, "objc_autoreleasePoolPop")
			purego.RegisterLibFunc(&d.objcMsgSend0, objcLib, "objc_msgSend")
			purego.RegisterLibFunc(&d.objcMsgSendInt32, objcLib, "objc_msgSend")
			purego.RegisterLibFunc(&d.objcMsgSendUInt, objcLib, "objc_msgSend")
			purego.RegisterLibFunc(&d.objcMsgSend1, objcLib, "objc_msgSend")
			purego.RegisterLibFunc(&d.objcMsgSend4, objcLib, "objc_msgSend")
			purego.RegisterLibFunc(&d.objcMsgSendBool0, objcLib, "objc_msgSend")
			purego.RegisterLibFunc(&d.objcMsgSendBool1, objcLib, "objc_msgSend")

			d.clsNSObject = d.objcGetClass("NSObject")
			d.clsNSWorkspace = d.objcGetClass("NSWorkspace")
			d.clsNSRunningApplication = d.objcGetClass("NSRunningApplication")
			d.clsNSThread = d.objcGetClass("NSThread")
			d.selAlloc = d.selRegisterName("alloc")
			d.selInit = d.selRegisterName("init")
			d.selSharedWorkspace = d.selRegisterName("sharedWorkspace")
			d.selNotificationCenter = d.selRegisterName("notificationCenter")
			d.selAddObserver = d.selRegisterName("addObserver:selector:name:object:")
			d.selUserInfo = d.selRegisterName("userInfo")
			d.selObjectForKey = d.selRegisterName("objectForKey:")
			d.selFrontmostApplication = d.selRegisterName("frontmostApplication")
			d.selRunningApplications = d.selRegisterName("runningApplications")
			d.selBundleIdentifier = d.selRegisterName("bundleIdentifier")
			d.selLocalizedName = d.selRegisterName("localizedName")
			d.selProcessIdentifier = d.selRegisterName("processIdentifier")
			d.selCount = d.selRegisterName("count")
			d.selObjectAtIndex = d.selRegisterName("objectAtIndex:")
			d.selRunningAppsWithBundleID = d.selRegisterName("runningApplicationsWithBundleIdentifier:")
			d.selActivateWithOptions = d.selRegisterName("activateWithOptions:")
			d.selUnhide = d.selRegisterName("unhide")
			d.selHide = d.selRegisterName("hide")
			d.selIsMainThread = d.selRegisterName("isMainThread")

			if sym, err := purego.Dlsym(appKitLib, "NSWorkspaceDidActivateApplicationNotification"); err == nil && sym != 0 {
				d.nsWorkspaceDidActivateNotification = d.readGlobalPtr(sym)
			}
			if sym, err := purego.Dlsym(appKitLib, "NSWorkspaceDidLaunchApplicationNotification"); err == nil && sym != 0 {
				d.nsWorkspaceDidLaunchNotification = d.readGlobalPtr(sym)
			}
			if sym, err := purego.Dlsym(appKitLib, "NSWorkspaceDidTerminateApplicationNotification"); err == nil && sym != 0 {
				d.nsWorkspaceDidTerminateNotification = d.readGlobalPtr(sym)
			}
			if sym, err := purego.Dlsym(appKitLib, "NSWorkspaceApplicationKey"); err == nil && sym != 0 {
				d.nsWorkspaceApplicationKey = d.readGlobalPtr(sym)
			}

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

func (d *darwinAPIs) internAXKey(attrName string) (ref uintptr, owned bool) {
	if ref, ok := d.axKeys[attrName]; ok && ref != 0 {
		return ref, false
	}
	return d.cfStr(attrName), true
}

// goStr extracts a UTF-8 Go string from a CFStringRef/NSString using a pooled 512B buffer
// (eliminating per-call [512]byte heap escapes), falling back to a dynamic buffer for >=512B strings.
func (d *darwinAPIs) goStr(cf uintptr) (string, bool) {
	if cf == 0 || d.cfGetTypeID(cf) != d.cfStringGetTypeID() {
		return "", false
	}
	buf := goStrBufPool.Get().(*[512]byte)
	if d.cfStringGetCString(cf, &buf[0], int64(len(buf)), kCFStringEncodingUTF8) != 0 {
		end := len(buf)
		for i := 0; i < len(buf); i++ {
			if buf[i] == 0 {
				end = i
				break
			}
		}
		s := string(buf[:end])
		goStrBufPool.Put(buf)
		return s, true
	}
	goStrBufPool.Put(buf)
	// Fallback for strings >= 512 UTF-8 bytes.
	charLen := d.cfStringGetLength(cf)
	if charLen <= 0 {
		return "", true
	}
	maxSize := d.cfStringGetMaximumSizeForEnc(charLen, kCFStringEncodingUTF8) + 1
	if maxSize <= 0 || maxSize > 1<<20 {
		return "", false
	}
	dynBuf := make([]byte, maxSize)
	if d.cfStringGetCString(cf, &dynBuf[0], maxSize, kCFStringEncodingUTF8) == 0 {
		return "", false
	}
	for i, b := range dynBuf {
		if b == 0 {
			return string(dynBuf[:i]), true
		}
	}
	return string(dynBuf), true
}

func (d *darwinAPIs) axCopyAttr(elem uintptr, attrName string) (uintptr, bool) {
	if elem == 0 {
		return 0, false
	}
	key, owned := d.internAXKey(attrName)
	if key == 0 {
		return 0, false
	}
	if owned {
		defer d.cfRelease(key)
	}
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

func (d *darwinAPIs) axIsAttrSettable(elem uintptr, attrName string) (settable bool, known bool) {
	if elem == 0 || d.axUIElementIsAttributeSettable == nil {
		return false, false
	}
	key, owned := d.internAXKey(attrName)
	if key == 0 {
		return false, false
	}
	if owned {
		defer d.cfRelease(key)
	}
	var val uint8
	if d.axUIElementIsAttributeSettable(elem, key, &val) != kAXErrorSuccess {
		return false, false
	}
	return val != 0, true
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
	if elem == 0 {
		return false
	}
	cfVal := d.kCFBooleanFalse
	if on {
		cfVal = d.kCFBooleanTrue
	}
	if cfVal == 0 {
		return false
	}
	key, owned := d.internAXKey(attrName)
	if key == 0 {
		return false
	}
	if owned {
		defer d.cfRelease(key)
	}
	return d.axUIElementSetAttributeValue(elem, key, cfVal) == kAXErrorSuccess
}

// evaluateEditableAX decides whether an AX element is an editable text composer.
// Trusts AXEditable when present (critical for Electron/Chromium contenteditable composers where AXValue
// may not report settable); otherwise falls back to AXValue/AXSelectedText settable checks, rejecting only
// when settable is explicitly known to be false.
func evaluateEditableAX(role, subrole string, hasEditable, editable, valueSettable, valueKnown, selSettable, selKnown bool) bool {
	if subrole == "AXSearchField" {
		return false
	}
	switch role {
	case "AXTextArea", "AXTextField", "AXComboBox":
	default:
		return false
	}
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

func isEditableAXElement(elem uintptr) bool {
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
	editable, hasEditable := darwinLib.axBoolAttr(elem, "AXEditable")
	if hasEditable {
		return editable
	}
	valSet, valKnown := darwinLib.axIsAttrSettable(elem, "AXValue")
	selSet, selKnown := darwinLib.axIsAttrSettable(elem, "AXSelectedText")
	return evaluateEditableAX(role, subrole, false, false, valSet, valKnown, selSet, selKnown)
}

func isMainThread() bool {
	switch testIsMainThreadMode.Load() {
	case 1:
		return false
	case 2:
		return true
	}
	if !darwinLib.objcReady || darwinLib.clsNSThread == 0 || darwinLib.selIsMainThread == 0 {
		return false
	}
	return darwinLib.objcMsgSendBool0(darwinLib.clsNSThread, darwinLib.selIsMainThread) != 0
}

// runWithTISLock runs fn synchronized under tisMu, marshaling onto the AppKit main thread
// when a dispatcher is registered and the caller is not already on the main thread.
// Never holds tisMu across main-thread dispatch wait and never blocks forever if dispatch drops the callback or ctx cancels.
func runWithTISLock(ctx context.Context, fn func()) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	execUnderTISLock := func() {
		tisMu.Lock()
		defer tisMu.Unlock()
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if darwinLib.objcReady && darwinLib.objcAutoreleasePoolPush != nil && darwinLib.objcAutoreleasePoolPop != nil {
			pool := darwinLib.objcAutoreleasePoolPush()
			defer darwinLib.objcAutoreleasePoolPop(pool)
		}
		fn()
	}

	if dispatch := getMainThreadDispatcher(); dispatch != nil && !isMainThread() {
		done := make(chan struct{})
		var ran atomic.Bool
		go func() {
			defer close(done)
			dispatch(func() {
				if ctx.Err() != nil {
					return
				}
				ran.Store(true)
				execUnderTISLock()
			})
		}()
		select {
		case <-done:
			if !ran.Load() {
				if err := ctx.Err(); err != nil {
					return err
				}
				return context.Canceled
			}
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	execUnderTISLock()
	return nil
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

// workspaceObserverState maintains an event-driven cache of macOS frontmost & running GUI apps
// driven by NSWorkspaceDidActivate/DidLaunch/DidTerminate notifications.
type workspaceObserverState struct {
	startOnce sync.Once
	active    atomic.Bool
	frontPtr  atomic.Pointer[FrontmostApp]

	mu          sync.RWMutex
	guiBundles  map[string]int
	guiNames    map[string]bool
	pidToBundle map[int]string
	pidToName   map[int]string

	cbMu    sync.RWMutex
	cb      func()
	notifyC chan struct{}

	// Retain ObjC observer & 3 purego callbacks for process lifetime.
	observerObj uintptr
	impActivate uintptr
	impLaunch   uintptr
	impTerm     uintptr
}

func newWorkspaceObserverState() *workspaceObserverState {
	return &workspaceObserverState{
		guiBundles:  make(map[string]int, 96),
		guiNames:    make(map[string]bool, 96),
		pidToBundle: make(map[int]string, 96),
		pidToName:   make(map[int]string, 96),
		notifyC:     make(chan struct{}, 1),
	}
}

func (w *workspaceObserverState) cachedFrontmost() (FrontmostApp, bool) {
	if !w.active.Load() {
		return FrontmostApp{}, false
	}
	if ptr := w.frontPtr.Load(); ptr != nil && (ptr.BundleID != "" || ptr.Name != "" || ptr.PID > 0) {
		return *ptr, true
	}
	return FrontmostApp{}, false
}

func (w *workspaceObserverState) setFrontmost(app FrontmostApp) {
	if app.BundleID == "" && app.Name == "" && app.PID <= 0 {
		return
	}
	cp := app
	w.frontPtr.Store(&cp)
}

func (w *workspaceObserverState) seedRunning(bundles map[string]int, names map[string]bool) {
	w.mu.Lock()
	w.guiBundles = bundles
	w.guiNames = names
	w.pidToBundle = make(map[int]string, len(bundles))
	for bid, pid := range bundles {
		if pid > 0 {
			w.pidToBundle[pid] = bid
		}
	}
	w.mu.Unlock()
}

func (w *workspaceObserverState) recordRunning(app FrontmostApp) {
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

func (w *workspaceObserverState) recordTerminated(app FrontmostApp) {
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

func (w *workspaceObserverState) copyGUIRunning() RunningSnapshot {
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

func (w *workspaceObserverState) notifyAsync() {
	select {
	case w.notifyC <- struct{}{}:
	default:
	}
}

func (w *workspaceObserverState) runNotifyLoop() {
	for range w.notifyC {
		w.cbMu.RLock()
		cb := w.cb
		w.cbMu.RUnlock()
		if cb != nil {
			cb()
		}
	}
}

func extractRunningAppInfo(app uintptr) (FrontmostApp, bool) {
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

func extractNotificationAppInfo(note uintptr) (FrontmostApp, bool) {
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

func (w *workspaceObserverState) start() bool {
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

	w.startOnce.Do(func() {
		go w.runNotifyLoop()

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
			cls = darwinLib.objcAllocateClassPair(darwinLib.clsNSObject, className, 0)
			if cls == 0 {
				return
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

			darwinLib.classAddMethod(cls, selAct, w.impActivate, "v@:@")
			darwinLib.classAddMethod(cls, selLaunch, w.impLaunch, "v@:@")
			darwinLib.classAddMethod(cls, selTerm, w.impTerm, "v@:@")
			darwinLib.objcRegisterClassPair(cls)
		}

		obj := darwinLib.objcMsgSend0(darwinLib.objcMsgSend0(cls, darwinLib.selAlloc), darwinLib.selInit)
		if obj == 0 {
			return
		}
		w.observerObj = obj

		ws := darwinLib.objcMsgSend0(darwinLib.clsNSWorkspace, darwinLib.selSharedWorkspace)
		if ws == 0 {
			return
		}
		nc := darwinLib.objcMsgSend0(ws, darwinLib.selNotificationCenter)
		if nc == 0 {
			return
		}

		if darwinLib.nsWorkspaceDidActivateNotification != 0 {
			darwinLib.objcMsgSend4(nc, darwinLib.selAddObserver, obj, selAct, darwinLib.nsWorkspaceDidActivateNotification, 0)
		}
		if darwinLib.nsWorkspaceDidLaunchNotification != 0 {
			darwinLib.objcMsgSend4(nc, darwinLib.selAddObserver, obj, selLaunch, darwinLib.nsWorkspaceDidLaunchNotification, 0)
		}
		if darwinLib.nsWorkspaceDidTerminateNotification != 0 {
			darwinLib.objcMsgSend4(nc, darwinLib.selAddObserver, obj, selTerm, darwinLib.nsWorkspaceDidTerminateNotification, 0)
		}

		// Seed initial frontmost & GUI running app caches immediately.
		exec := &DarwinExecutor{}
		if fm, ok := exec.frontmostAppObjC(); ok {
			w.setFrontmost(fm)
		}
		if bundles, names, ok := exec.snapshotGUIRunningObjC(); ok {
			w.seedRunning(bundles, names)
		}
		w.active.Store(true)
	})
	return w.active.Load()
}

// StartWorkspaceObserver registers the AppKit NSWorkspace notification observer once (GUI mode).
// Returns true when the event-driven frontmost & running GUI app cache is active.
func StartWorkspaceObserver() bool {
	return workspaceObs.start()
}

// HasWorkspaceObserver reports whether the event-driven NSWorkspace observer is active.
func HasWorkspaceObserver() bool {
	return workspaceObs.active.Load() && !IsHeadlessMode()
}

// SetWorkspaceChangeCallback registers an async listener invoked whenever macOS reports an app
// activation, launch, or termination via NSWorkspace notifications (never blocks AppKit thread).
func SetWorkspaceChangeCallback(fn func()) {
	workspaceObs.cbMu.Lock()
	workspaceObs.cb = fn
	workspaceObs.cbMu.Unlock()
	if fn != nil {
		workspaceObs.start()
	}
}

// ClearWorkspaceChangeCallback detaches the workspace change callback cleanly without re-entering AppKit.
func ClearWorkspaceChangeCallback() {
	workspaceObs.cbMu.Lock()
	workspaceObs.cb = nil
	workspaceObs.cbMu.Unlock()
}

// frontmostAppObjC queries NSWorkspace.sharedWorkspace.frontmostApplication in <5us with zero subprocess forks.
// Only valid when an AppKit main NSRunLoop is running; headless mode bypasses this cache.
func (e *DarwinExecutor) frontmostAppObjC() (FrontmostApp, bool) {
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

func (e *DarwinExecutor) frontmostAppLive(ctx context.Context) (FrontmostApp, error) {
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

func bytesEqualString(b []byte, s string) bool {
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

func (e *DarwinExecutor) fillCLIProcesses(names map[string]bool) bool {
	filtered, watched := getWatchedCLIProcesses()
	if filtered && len(watched) == 0 {
		return true
	}
	if darwinLib.symProcListAllPIDs == 0 || darwinLib.symProcName == 0 {
		return false
	}
	scratch := cliScanPool.Get().(*cliScanScratch)
	defer cliScanPool.Put(scratch)

	scratch.args2[0] = 0
	scratch.args2[1] = 0
	estR1, _, _ := purego.SyscallN(darwinLib.symProcListAllPIDs, scratch.args2[:]...)
	est := int32(estR1)
	if est <= 0 {
		return false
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
			return false
		}
		if int(n) < len(scratch.pids) {
			break
		}
		capPIDs *= 2
	}
	if int(n) > len(scratch.pids) {
		n = int32(len(scratch.pids))
	}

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
		end := int(length)
		for j := 0; j < end; j++ {
			c := scratch.nameBuf[j]
			if c == 0 {
				end = j
				break
			}
			if c >= 'A' && c <= 'Z' {
				scratch.nameBuf[j] = c + ('a' - 'A')
			}
		}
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

func (e *DarwinExecutor) snapshotGUIRunningObjC() (map[string]int, map[string]bool, bool) {
	if err := darwinLib.load(); err != nil || !darwinLib.objcReady {
		return nil, nil, false
	}
	bundles := make(map[string]int, 96)
	names := make(map[string]bool, 128)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := darwinLib.objcAutoreleasePoolPush()
	defer darwinLib.objcAutoreleasePoolPop(pool)

	ws := darwinLib.objcMsgSend0(darwinLib.clsNSWorkspace, darwinLib.selSharedWorkspace)
	if ws == 0 {
		return nil, nil, false
	}
	arr := darwinLib.objcMsgSend0(ws, darwinLib.selRunningApplications)
	if arr == 0 {
		return nil, nil, false
	}
	count := darwinLib.objcMsgSendUInt(arr, darwinLib.selCount)
	for i := uint64(0); i < count; i++ {
		app := darwinLib.objcMsgSend1(arr, darwinLib.selObjectAtIndex, uintptr(i))
		if app == 0 {
			continue
		}
		pid := int(darwinLib.objcMsgSendInt32(app, darwinLib.selProcessIdentifier))
		if bid, ok := darwinLib.goStr(darwinLib.objcMsgSend0(app, darwinLib.selBundleIdentifier)); ok && bid != "" {
			bundles[strings.ToLower(bid)] = pid
		}
		if name, ok := darwinLib.goStr(darwinLib.objcMsgSend0(app, darwinLib.selLocalizedName)); ok && name != "" {
			names[strings.ToLower(name)] = true
		}
	}
	return bundles, names, true
}

func (e *DarwinExecutor) runningAppsObjCAndProc() (RunningSnapshot, bool) {
	if workspaceObs.active.Load() {
		snap := workspaceObs.copyGUIRunning()
		_ = e.fillCLIProcesses(snap.ProcessNames)
		return snap, true
	}
	bundles, names, ok := e.snapshotGUIRunningObjC()
	if !ok {
		return RunningSnapshot{}, false
	}
	snap := RunningSnapshot{
		BundleIDs:    bundles,
		ProcessNames: names,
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

// RunningApps enumerates all running GUI apps and CLI processes in one pass.
func (e *DarwinExecutor) RunningApps(ctx context.Context) (RunningSnapshot, error) {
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

func (e *DarwinExecutor) IsAppRunning(ctx context.Context, bundleIDs []string, processNames []string) (bool, error) {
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

func (e *DarwinExecutor) activateViaObjC(bundleID string) bool {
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
		if darwinLib.selUnhide != 0 {
			_ = darwinLib.objcMsgSendBool0(app, darwinLib.selUnhide)
		}
		if darwinLib.objcMsgSendBool1(app, darwinLib.selActivateWithOptions, nsAppActivateAllWindows|nsAppActivateIgnoringOtherApps) != 0 {
			activated = true
		}
	}
	return activated
}

func (e *DarwinExecutor) hideViaObjC(bundleID string, appName string) bool {
	if (bundleID == "" && appName == "") || darwinLib.load() != nil || !darwinLib.objcReady || darwinLib.selHide == 0 {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := darwinLib.objcAutoreleasePoolPush()
	defer darwinLib.objcAutoreleasePoolPop(pool)

	hidden := false
	if bundleID != "" {
		cfBid := darwinLib.cfStr(bundleID)
		if cfBid != 0 {
			defer darwinLib.cfRelease(cfBid)
			arr := darwinLib.objcMsgSend1(darwinLib.clsNSRunningApplication, darwinLib.selRunningAppsWithBundleID, cfBid)
			if arr != 0 {
				count := darwinLib.objcMsgSendUInt(arr, darwinLib.selCount)
				for i := uint64(0); i < count; i++ {
					app := darwinLib.objcMsgSend1(arr, darwinLib.selObjectAtIndex, uintptr(i))
					if app != 0 && darwinLib.objcMsgSendBool0(app, darwinLib.selHide) != 0 {
						hidden = true
					}
				}
			}
		}
	}
	if hidden || appName == "" {
		return hidden
	}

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

// HideApp hides a running macOS application using zero-fork AppKit NSRunningApplication.hide
// (with a bounded System Events AppleScript fallback).
func (e *DarwinExecutor) HideApp(ctx context.Context, bundleID string, appName string) error {
	b := strings.TrimSpace(bundleID)
	a := strings.TrimSpace(appName)
	if b == "" && a == "" {
		return errors.New("HideApp requires bundleID or appName")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.hideViaObjC(b, a) {
		return nil
	}
	subCtx, cancel := context.WithTimeout(ctx, appleScriptTimeout)
	defer cancel()
	if b != "" {
		script := "on run argv\ntell application \"System Events\" to set visible of every process whose bundle identifier is (item 1 of argv) to false\nend run"
		if err := exec.CommandContext(subCtx, "/usr/bin/osascript", "-e", script, "--", b).Run(); err == nil {
			return nil
		}
	}
	if a != "" {
		script := "on run argv\ntell application \"System Events\" to set visible of every process whose name is (item 1 of argv) to false\nend run"
		if err := exec.CommandContext(subCtx, "/usr/bin/osascript", "-e", script, "--", a).Run(); err == nil {
			return nil
		}
	}
	target := b
	if target == "" {
		target = a
	}
	return fmt.Errorf("failed to hide app %q", target)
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

func activateViaAppleScriptArgv(ctx context.Context, bundleID, appName string) error {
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

func (e *DarwinExecutor) ActivateApp(ctx context.Context, bundleID string, appName string) error {
	b := strings.TrimSpace(bundleID)
	a := strings.TrimSpace(appName)
	if b == "" && a == "" {
		return errors.New("ActivateApp requires bundleID or appName")
	}

	// Fast path 1: target is already frontmost.
	if front, err := e.frontmostAppLive(ctx); err == nil && matchesTargetFrontmost(front, b, a) {
		return nil
	}

	// Fast path 2: Activate already-running app via NSRunningApplication (unhide + AllWindows).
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
			scrollWinCache.invalidate()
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
			_ = activateViaAppleScriptArgv(ctx, b, a)
			// Re-check immediately after AppleScript returns (even if osascript ran past deadline).
			if front, err := e.frontmostAppLive(ctx); err == nil && matchesTargetFrontmost(front, b, a) {
				scrollWinCache.invalidate()
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(activateSettleDelay):
				}
				return nil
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

	target := b
	if target == "" {
		target = a
	}
	if openErr != nil {
		return fmt.Errorf("activate %q: %w", target, openErr)
	}
	return fmt.Errorf("%w: %s", ErrActivateTimeout, target)
}

func (e *DarwinExecutor) postKeyEvent(keyCode uint16, flags uint64, down bool) error {
	var downVal uint8
	if down {
		downVal = 1
	}
	ev := darwinLib.cgEventCreateKeyboardEvent(darwinLib.cgKeySource, keyCode, downVal)
	if ev == 0 {
		return errors.New("CGEventCreateKeyboardEvent returned NULL")
	}
	defer darwinLib.cfRelease(ev)
	if darwinLib.cgEventSetIntegerValueField != nil {
		darwinLib.cgEventSetIntegerValueField(ev, kCGKeyboardEventKeycode, int64(keyCode))
	}
	// Always explicitly set flags (even when flags == 0) so WindowServer never merges physically held user modifiers.
	darwinLib.cgEventSetFlags(ev, flags|FlagNonCoalesced)
	darwinLib.cgEventPost(kCGHIDEventTap, ev)
	return nil
}

func (e *DarwinExecutor) postFlagsChanged(keyCode uint16, flags uint64, down bool) error {
	var downVal uint8
	if down {
		downVal = 1
	}
	ev := darwinLib.cgEventCreateKeyboardEvent(darwinLib.cgKeySource, keyCode, downVal)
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

func (e *DarwinExecutor) postKeyTap(keyCode uint16, flags uint64, soloModifier bool) error {
	if soloModifier {
		if err := e.postFlagsChanged(keyCode, flags, true); err != nil {
			return err
		}
		time.Sleep(keyTapHoldDelay)
		return e.postFlagsChanged(keyCode, flags, false)
	}
	if err := e.postKeyEvent(keyCode, flags, true); err != nil {
		return err
	}
	time.Sleep(keyTapHoldDelay)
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

// HoldKeyUp NEVER aborts on ctx.Err() so a held modifier (e.g. Right Option) can never stay stuck on shutdown/cancel.
func (e *DarwinExecutor) HoldKeyUp(_ context.Context, keys []string) error {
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

	if err := e.postKeyTap(sc.KeyCode, sc.Flags, sc.IsSoloModifier); err != nil {
		return err
	}
	if sc.IsDoubleTap {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(65 * time.Millisecond):
		}
		if err := e.postKeyTap(sc.KeyCode, sc.Flags, sc.IsSoloModifier); err != nil {
			return err
		}
	}
	return nil
}

func pointInsideRect(pt cgPoint, rectPt cgPoint, rectSz cgSize) bool {
	if rectSz.W <= 0 || rectSz.H <= 0 {
		return false
	}
	return pt.X >= rectPt.X && pt.X <= rectPt.X+rectSz.W &&
		pt.Y >= rectPt.Y && pt.Y <= rectPt.Y+rectSz.H
}

func scrollTargetForWindow(winPt cgPoint, winSz cgSize) cgPoint {
	return cgPoint{
		X: winPt.X + winSz.W*0.58,
		Y: winPt.Y + winSz.H*0.50,
	}
}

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

func newScrollCursorController(delay time.Duration, getPos func() (cgPoint, bool), warpPos func(cgPoint)) *scrollCursorController {
	return &scrollCursorController{
		restoreDelay: delay,
		getPos:       getPos,
		warpPos:      warpPos,
	}
}

// ensureCursorOverWindow keeps the cursor in place if already inside the active window;
// if outside, warps once to the window's main content area and debounces restoring the
// original cursor position until restoreDelay elapses after the last scroll tick.
func (c *scrollCursorController) ensureCursorOverWindow(winPt cgPoint, winSz cgSize) {
	if c == nil || c.getPos == nil || c.warpPos == nil || winSz.W <= 0 || winSz.H <= 0 {
		return
	}
	cur, ok := c.getPos()
	if !ok {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if pointInsideRect(cur, winPt, winSz) {
		if c.hasSaved {
			if pointsNear(cur, c.warpedPt, scrollCursorDriftPx) {
				// Still inside a continuous scroll burst after our own warp: extend restore debounce.
				c.armRestoreLocked()
			} else {
				// User physically moved the mouse inside the window; cancel automatic restore.
				c.clearRestoreLocked()
			}
		}
		return
	}

	target := scrollTargetForWindow(winPt, winSz)
	if !c.hasSaved {
		c.savedPt = cur
		c.hasSaved = true
	}
	c.warpedPt = target
	c.warpPos(target)
	c.armRestoreLocked()
}

func (c *scrollCursorController) armRestoreLocked() {
	c.restoreGen++
	gen := c.restoreGen
	if c.restoreTmr != nil {
		c.restoreTmr.Stop()
	}
	c.restoreTmr = time.AfterFunc(c.restoreDelay, func() {
		c.finishRestore(gen)
	})
}

func (c *scrollCursorController) clearRestoreLocked() {
	c.restoreGen++
	c.hasSaved = false
	if c.restoreTmr != nil {
		c.restoreTmr.Stop()
		c.restoreTmr = nil
	}
}

func (c *scrollCursorController) finishRestore(gen uint64) {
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

	// Only restore if the user did not manually move the mouse elsewhere during the debounce window.
	if getPos != nil {
		if cur, ok := getPos(); ok && !pointsNear(cur, warped, scrollCursorDriftPx) {
			return
		}
	}
	if warpPos != nil {
		warpPos(saved)
	}
}

func darwinGetCursorPos() (cgPoint, bool) {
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

func darwinWarpCursorPos(pt cgPoint) {
	if darwinLib.cgWarpMouseCursorPosition == nil {
		return
	}
	_ = darwinLib.cgWarpMouseCursorPosition(pt)
	if darwinLib.cgAssociateMouseAndMouseCursorPosition != nil {
		_ = darwinLib.cgAssociateMouseAndMouseCursorPosition(1)
	}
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

func (c *scrollWindowRectCache) get(pid int, now time.Time) (cgPoint, cgSize, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.valid && c.pid == pid && now.Before(c.expiresAt) {
		return c.winPt, c.winSz, true
	}
	return cgPoint{}, cgSize{}, false
}

func (c *scrollWindowRectCache) set(pid int, pt cgPoint, sz cgSize, now time.Time) {
	c.mu.Lock()
	c.valid = true
	c.pid = pid
	c.winPt = pt
	c.winSz = sz
	c.expiresAt = now.Add(scrollWinCacheTTL)
	c.mu.Unlock()
}

func (c *scrollWindowRectCache) invalidate() {
	c.mu.Lock()
	c.valid = false
	c.mu.Unlock()
}

func (c *scrollWindowRectCache) invalidatePID(pid int) {
	c.mu.Lock()
	if c.valid && c.pid == pid {
		c.valid = false
	}
	c.mu.Unlock()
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

func newComposerCoordCache(ttl time.Duration, maxSize int) *composerCoordCache {
	return &composerCoordCache{
		ttl:     ttl,
		maxSize: maxSize,
		entries: make(map[composerCacheKey]composerCacheEntry, 16),
	}
}

func (c *composerCoordCache) get(pid int, bundleID string, winSz cgSize, now time.Time) (float64, float64, bool) {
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

func (c *composerCoordCache) set(pid int, bundleID string, winSz cgSize, relX, relY float64, now time.Time) {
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

func (c *composerCoordCache) invalidate(pid int, bundleID string) {
	norm := strings.ToLower(strings.TrimSpace(bundleID))
	c.mu.Lock()
	for k := range c.entries {
		if k.pid == pid && (norm == "" || k.bundleID == norm) {
			delete(c.entries, k)
		}
	}
	c.mu.Unlock()
}

func (c *composerCoordCache) invalidatePID(pid int) {
	c.mu.Lock()
	for k := range c.entries {
		if k.pid == pid {
			delete(c.entries, k)
		}
	}
	c.mu.Unlock()
}

func (e *DarwinExecutor) frontmostFocusedWindowRect(ctx context.Context) (cgPoint, cgSize, bool) {
	front, err := e.FrontmostApp(ctx)
	if err != nil || front.PID <= 0 {
		return cgPoint{}, cgSize{}, false
	}
	now := time.Now()
	if pt, sz, hit := scrollWinCache.get(front.PID, now); hit {
		return pt, sz, true
	}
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

	// Route scroll to the active AI app's focused window if the mouse cursor is currently outside it.
	if winPt, winSz, ok := e.frontmostFocusedWindowRect(ctx); ok {
		scrollCursor.ensureCursorOverWindow(winPt, winSz)
	}

	ev := darwinLib.cgEventCreateScrollWheelEvent(darwinLib.cgScrollSource, kCGScrollEventUnitLine, 1, int32(deltaY), 0, 0)
	if ev == 0 {
		return errors.New("CGEventCreateScrollWheelEvent2 returned NULL")
	}
	defer darwinLib.cfRelease(ev)
	// Explicitly clear modifier flags so physically held Cmd/Shift/Ctrl never turn scrolling into zoom/horizontal scroll.
	darwinLib.cgEventSetFlags(ev, 0)
	darwinLib.cgEventPost(kCGHIDEventTap, ev)
	return nil
}

func (e *DarwinExecutor) isFocusedElementEditable(axApp uintptr) bool {
	if axApp != 0 {
		if focused, ok := darwinLib.axCopyAttr(axApp, "AXFocusedUIElement"); ok {
			defer darwinLib.cfRelease(focused)
			// Skip duplicate AXUIElementCreateSystemWide() pass when axApp already reported its focused element.
			return isEditableAXElement(focused)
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
	return isEditableAXElement(focused)
}

func (e *DarwinExecutor) clickAndRestore(x, y float64) {
	var origPt cgPoint
	hasOrig := false
	if curEv := darwinLib.cgEventCreate(0); curEv != 0 {
		origPt = darwinLib.cgEventGetLocation(curEv)
		darwinLib.cfRelease(curEv)
		hasOrig = true
	}

	targetPt := cgPoint{X: x, Y: y}
	if down := darwinLib.cgEventCreateMouseEvent(0, kCGEventLeftMouseDown, targetPt, kCGMouseButtonLeft); down != 0 {
		darwinLib.cgEventPost(kCGHIDEventTap, down)
		darwinLib.cfRelease(down)
	}
	if up := darwinLib.cgEventCreateMouseEvent(0, kCGEventLeftMouseUp, targetPt, kCGMouseButtonLeft); up != 0 {
		darwinLib.cgEventPost(kCGHIDEventTap, up)
		darwinLib.cfRelease(up)
	}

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

func markManualAXEnabled(pid int) {
	manualAXEnabledMu.Lock()
	if len(manualAXEnabled) >= maxManualAXCache {
		manualAXEnabled = make(map[int]bool, maxManualAXCache)
	}
	manualAXEnabled[pid] = true
	manualAXEnabledMu.Unlock()
}

// FocusInputBox implements the 3-tier macOS chat composer focus pipeline:
// Tier 0: Already focused editable AX element or terminal emulator (0ms)
// Tier 1: Optional app-native focus shortcut + verify
// Tier 2: AXManualAccessibility + bounded BFS for bottom-most wide visible AXTextArea -> AXFocused or click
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

	// Verify frontmost app actually matches requested bundleID before sending shortcuts or clicking.
	if b := strings.TrimSpace(bundleID); b != "" && !strings.EqualFold(strings.TrimSpace(front.BundleID), b) {
		return FocusInputResult{
			Focused: false,
			Method:  "fallback",
			Detail:  fmt.Sprintf("target %s not frontmost (front=%s)", b, front.BundleID),
		}, nil
	}

	if IsTerminalBundleID(front.BundleID) {
		return FocusInputResult{Focused: true, Method: "terminal", Detail: front.BundleID}, nil
	}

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

	// Tier 0: Already focused on an editable text input -> zero latency.
	if e.isFocusedElementEditable(axApp) {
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

	// Tier 2: Enable AXManualAccessibility for Electron apps (bounded per-PID cache), then bounded BFS.
	if axApp == 0 {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: "no frontmost PID"}, nil
	}

	manualAXEnabledMu.Lock()
	alreadyEnabled := manualAXEnabled[front.PID]
	manualAXEnabledMu.Unlock()
	if !alreadyEnabled {
		if darwinLib.axSetBool(axApp, "AXManualAccessibility", true) {
			markManualAXEnabled(front.PID)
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

	winPt, winSz, hasWinRect := darwinLib.axRect(win)

	// Tier 2a: Fast-path relative composer coordinate cache (60s TTL, keyed by pid/bundleID/winSz)
	// bypasses the 400-node AX BFS on repeat PTT presses (~40x faster).
	if hasWinRect {
		if relX, relY, hit := composerCache.get(front.PID, front.BundleID, winSz, time.Now()); hit {
			cx := winPt.X + relX
			cy := winPt.Y + relY
			if pointInsideRect(cgPoint{X: cx, Y: cy}, winPt, winSz) {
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
					}, nil
				}
			}
			composerCache.invalidate(front.PID, front.BundleID)
		}
	}

	bestElem, bestPt, bestSz := findBottomMostComposer(ctx, win, winPt, winSz, hasWinRect, time.Now().Add(axWalkDeadline))
	if bestElem == 0 {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: "no editable composer found"}, nil
	}
	defer darwinLib.cfRelease(bestElem)

	cx := bestPt.X + bestSz.W/2
	cy := bestPt.Y + bestSz.H/2
	if hasWinRect {
		composerCache.set(front.PID, front.BundleID, winSz, cx-winPt.X, cy-winPt.Y, time.Now())
	}

	if darwinLib.axSetBool(bestElem, "AXFocused", true) {
		if e.isFocusedElementEditable(axApp) {
			return FocusInputResult{
				Focused: true,
				Method:  "ax_focused",
				Detail:  fmt.Sprintf("y=%.0f w=%.0f", bestPt.Y, bestSz.W),
			}, nil
		}
	}

	// Fallback click at composer center (strictly inside window bounds) and restore cursor.
	e.clickAndRestore(cx, cy)
	select {
	case <-ctx.Done():
	case <-time.After(20 * time.Millisecond):
	}
	return FocusInputResult{
		Focused: true,
		Method:  "ax_click",
		Detail:  fmt.Sprintf("click(%.0f,%.0f)", cx, cy),
	}, nil
}

type axQueueItem struct {
	elem  uintptr
	depth int
}

func rectCenterInsideWindow(pt cgPoint, sz cgSize, winPt cgPoint, winSz cgSize) bool {
	if winSz.W <= 0 || winSz.H <= 0 {
		return true
	}
	cx := pt.X + sz.W/2
	cy := pt.Y + sz.H/2
	return cx >= winPt.X+4 && cx <= winPt.X+winSz.W-4 &&
		cy >= winPt.Y+4 && cy <= winPt.Y+winSz.H-4
}

// findBottomMostComposer performs a bounded BFS over AXChildren (<=14 deep, <=400 nodes, <80ms)
// to locate the bottom-most wide, visible, editable AXTextArea/AXTextField inside window bounds.
// Caller must CFRelease the returned elem.
func findBottomMostComposer(ctx context.Context, root uintptr, winPt cgPoint, winSz cgSize, hasWinRect bool, deadline time.Time) (uintptr, cgPoint, cgSize) {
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

		// Check AXRole/editable first before AXHidden to minimize AX IPC overhead on container nodes.
		if isEditableAXElement(item.elem) {
			hidden, hasHidden := darwinLib.axBoolAttr(item.elem, "AXHidden")
			if !hasHidden || !hidden {
				enabled, hasEnabled := darwinLib.axBoolAttr(item.elem, "AXEnabled")
				if !hasEnabled || enabled {
					if pt, sz, hasRect := darwinLib.axRect(item.elem); hasRect && sz.W >= axMinInputWidth && sz.H >= 16 {
						if !hasWinRect || rectCenterInsideWindow(pt, sz, winPt, winSz) {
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

	if bestElem == 0 || darwinLib.cfRetain == nil {
		return 0, cgPoint{}, cgSize{}
	}
	retained := darwinLib.cfRetain(bestElem)
	if retained == 0 {
		return 0, cgPoint{}, cgSize{}
	}
	return retained, bestPt, bestSz
}

// ListInputSourceIDs returns all enabled macOS TIS input source IDs (thread-safe & autorelease-pooled).
func ListInputSourceIDs() ([]string, error) {
	if err := darwinLib.load(); err != nil {
		return nil, err
	}
	if darwinLib.tisCreateInputSourceList == nil || darwinLib.kTISPropertyInputSourceID == 0 {
		return nil, errors.New("Carbon TIS APIs unavailable")
	}

	ctx, cancel := context.WithTimeout(context.Background(), tisDispatchTimeout)
	defer cancel()

	var out []string
	if err := runWithTISLock(ctx, func() {
		// includeAllInstalled = 0 returns only enabled input sources (matches SelectInputSource).
		list := darwinLib.tisCreateInputSourceList(0, 0)
		if list == 0 {
			return
		}
		defer darwinLib.cfRelease(list)

		count := darwinLib.cfArrayGetCount(list)
		out = make([]string, 0, count)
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
	}); err != nil {
		return nil, err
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

func isTISSourceSelectCapable(src uintptr) bool {
	if darwinLib.kTISPropertyInputSourceSelectCap == 0 {
		return true
	}
	val := darwinLib.tisGetInputSourceProperty(src, darwinLib.kTISPropertyInputSourceSelectCap)
	if val == 0 || darwinLib.cfGetTypeID(val) != darwinLib.cfBooleanGetTypeID() {
		return true
	}
	return darwinLib.cfBooleanGetValue(val) != 0
}

// SelectInputSource switches macOS active input source to sourceID (e.g. "com.bytedance.inputmethod.doubaoime").
// Thread-safe (main-thread marshaled in GUI mode, locked+pooled in headless mode) and checks
// kTISPropertyInputSourceIsSelectCapable across exact and ALL matching child modes (e.g. ".pinyin").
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

	subCtx, cancel := context.WithTimeout(ctx, tisDispatchTimeout)
	defer cancel()

	var selectErr error
	if err := runWithTISLock(subCtx, func() {
		list := darwinLib.tisCreateInputSourceList(0, 0)
		if list == 0 {
			selectErr = fmt.Errorf("%w: %s", ErrInputSourceNotFound, want)
			return
		}
		defer darwinLib.cfRelease(list)

		wantLower := strings.ToLower(want)
		prefixLower := wantLower + "."

		type candidate struct {
			src uintptr
			id  string
		}
		var exact []candidate
		var children []candidate

		count := darwinLib.cfArrayGetCount(list)
		for i := int64(0); i < count; i++ {
			src := darwinLib.cfArrayGetValueAtIndex(list, i)
			if src == 0 || !isTISSourceSelectCapable(src) {
				continue
			}
			idRef := darwinLib.tisGetInputSourceProperty(src, darwinLib.kTISPropertyInputSourceID)
			idStr, ok := darwinLib.goStr(idRef)
			if !ok || idStr == "" {
				continue
			}
			lower := strings.ToLower(idStr)
			if lower == wantLower {
				exact = append(exact, candidate{src: src, id: idStr})
			} else if strings.HasPrefix(lower, prefixLower) {
				children = append(children, candidate{src: src, id: idStr})
			}
		}

		all := append(exact, children...)
		if len(all) == 0 {
			selectErr = fmt.Errorf("%w: %s", ErrInputSourceNotFound, want)
			return
		}
		var lastStatus int32
		var lastID string
		for _, c := range all {
			status := darwinLib.tisSelectInputSource(c.src)
			if status == 0 {
				return
			}
			lastStatus = status
			lastID = c.id
		}
		selectErr = fmt.Errorf("TISSelectInputSource(%q) failed with OSStatus %d", lastID, lastStatus)
	}); err != nil {
		return err
	}
	return selectErr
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

// readDictationSymbolicHotkey inspects ~/Library/Preferences/com.apple.symbolichotkeys.plist (entry 164)
// with a 30s in-memory cache to avoid spawning plutil on every dictation trigger.
func readDictationSymbolicHotkey(ctx context.Context) (SymbolicHotkeyDictation, bool) {
	dictationCacheMu.Lock()
	if !dictationCacheAt.IsZero() && time.Since(dictationCacheAt) < dictationCacheTTL {
		val, ok := dictationCacheVal, dictationCacheOK
		dictationCacheMu.Unlock()
		return val, ok
	}
	dictationCacheMu.Unlock()

	val, ok := loadDictationSymbolicHotkeyUncached(ctx)
	// Skip caching if the caller's context was canceled/timed out so we don't poison the cache.
	if ctx.Err() != nil {
		return val, ok
	}
	dictationCacheMu.Lock()
	dictationCacheVal = val
	dictationCacheOK = ok
	dictationCacheAt = time.Now()
	dictationCacheMu.Unlock()
	return val, ok
}

func loadDictationSymbolicHotkeyUncached(ctx context.Context) (SymbolicHotkeyDictation, bool) {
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
		return e.postKeyTap(hk.KeyCode, hk.Modifiers, false)
	}
	// macOS default dictation shortcut: double-tap Fn/Globe (dispatched as kCGEventFlagsChanged).
	return e.SendShortcut(ctx, []string{"fn", "fn"})
}

func (e *DarwinExecutor) OpenURL(ctx context.Context, rawURL string) error {
	trimmed, err := ValidateOpenURL(rawURL)
	if err != nil {
		return err
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" {
		return fmt.Errorf("invalid URL %q", rawURL)
	}
	return exec.CommandContext(ctx, "/usr/bin/open", "--", trimmed).Run()
}
