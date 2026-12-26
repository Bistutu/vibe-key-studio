//go:build darwin

package macos

import (
	"fmt"
	"structs"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	kCGHIDEventTap                   uint32  = 0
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

	activatePollInterval          = 25 * time.Millisecond
	activatePollTimeout           = 1200 * time.Millisecond
	activateFallbackAfter         = 70 * time.Millisecond
	activateOpenPollTimeout       = 300 * time.Millisecond
	activateSettleDelay           = 95 * time.Millisecond
	hideVerifyInterval            = 25 * time.Millisecond
	hideVerifyTimeout             = 250 * time.Millisecond
	workspaceObserverStartTimeout = 3 * time.Second
	keyTapHoldDelay               = 8 * time.Millisecond
	scrollCursorRestoreDelay = 350 * time.Millisecond
	scrollCursorDriftPx      = 24.0
	scrollWinCacheTTL        = 250 * time.Millisecond
	composerCacheTTL         = 60 * time.Second
	maxComposerCache         = 64

	nsAppActivateAllWindows        uintptr = 1 << 0 // NSApplicationActivateAllWindows
	nsAppActivateIgnoringOtherApps uintptr = 1 << 1 // NSApplicationActivateIgnoringOtherApps (legacy)

	axIPCTimeoutSec    float32 = 0.25
	axWalkMaxDepth             = 14
	axWalkMaxNodes             = 400
	axWalkDeadline             = 80 * time.Millisecond
	axMinInputWidth            = 160.0
	maxManualAXCache           = 64
	dictationCacheTTL          = 30 * time.Second
	tisDispatchTimeout         = 500 * time.Millisecond
	appleScriptTimeout         = 500 * time.Millisecond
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
	cfRetain                      func(cf uintptr) uintptr
	cfRelease                     func(cf uintptr)
	cfDictionaryCreate            func(allocator uintptr, keys *uintptr, values *uintptr, numValues int64, keyCallBacks uintptr, valueCallBacks uintptr) uintptr
	cfStringCreateWithCString     func(alloc uintptr, cStr string, encoding uint32) uintptr
	cfStringGetCString            func(theString uintptr, buffer *byte, bufferSize int64, encoding uint32) uint8
	cfStringGetLength             func(theString uintptr) int64
	cfStringGetMaximumSizeForEnc  func(length int64, encoding uint32) int64
	cfGetTypeID                   func(cf uintptr) uintptr
	cfStringGetTypeID             func() uintptr
	cfArrayGetTypeID              func() uintptr
	cfBooleanGetTypeID            func() uintptr
	cfBooleanGetValue             func(b uintptr) uint8
	cfArrayGetCount               func(arr uintptr) int64
	cfArrayGetValueAtIndex        func(arr uintptr, idx int64) uintptr
	kCFBooleanTrue                uintptr // CFBooleanRef
	kCFBooleanFalse               uintptr // CFBooleanRef
	kCFTypeDictionaryKeyCallbacks uintptr
	kCFTypeDictionaryValCallbacks uintptr

	// CoreGraphics
	cgEventSourceCreate                    func(stateID int32) uintptr
	cgEventSourceSetLocalEventsSuppression func(source uintptr, seconds float64)
	cgKeySource                            uintptr
	cgScrollSource                         uintptr
	cgEventCreate                          func(source uintptr) uintptr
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

type cliScanScratch struct {
	pids    []int32
	nameBuf [64]byte
	args2   [2]uintptr
	args3   [3]uintptr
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

// readGlobalPtr 通过 memcpy 解引用导出的 C 全局指针符号，避免触发 go vet 的 unsafe.Pointer 告警。
func (d *darwinAPIs) readGlobalPtr(sym uintptr) uintptr {
	if sym == 0 || d.memcpy == nil {
		return 0
	}
	var out uintptr
	d.memcpy(unsafe.Pointer(&out), sym, unsafe.Sizeof(out))
	return out
}

// load 按需一次性加载 macOS 系统框架、绑定底层 FFI 符号并预驻留静态 AX 属性键。
func (d *darwinAPIs) load() error {
	// Step 1: 在 sync.Once 内按依赖顺序加载必需的 macOS 核心框架。
	d.initOnce.Do(func() {
		if err := d.loadLibSystem(); err != nil {
			d.initErr = err
			return
		}
		if err := d.loadCoreFoundation(); err != nil {
			d.initErr = err
			return
		}
		if err := d.loadApplicationServices(); err != nil {
			d.initErr = err
			return
		}
		if err := d.loadCoreGraphics(); err != nil {
			d.initErr = err
			return
		}

		// Step 2: 尽最大努力加载可选框架（IOKit/Carbon/AppKit）并预驻留 AX 字符串常量。
		d.loadOptionalIOKitAndCarbon()
		d.internStaticAXKeys()
		d.loadObjCAndAppKit()
	})
	return d.initErr
}

// loadLibSystem 加载 libSystem 并解析 memcpy 及 libproc 原始函数地址。
func (d *darwinAPIs) loadLibSystem() error {
	// Step 1: 打开 libSystem 并注册 memcpy 与 libproc 符号地址。
	libc, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return fmt.Errorf("dlopen libSystem: %w", err)
	}
	purego.RegisterLibFunc(&d.memcpy, libc, "memcpy")
	if sym, symErr := purego.Dlsym(libc, "proc_listallpids"); symErr == nil {
		d.symProcListAllPIDs = sym
	}
	if sym, symErr := purego.Dlsym(libc, "proc_name"); symErr == nil {
		d.symProcName = sym
	}
	return nil
}

// loadCoreFoundation 加载 CoreFoundation 并注册 CFString/CFArray/CFBoolean/CFDictionary 符号。
func (d *darwinAPIs) loadCoreFoundation() error {
	// Step 1: 打开 CoreFoundation 并绑定基础对象生命周期与读取函数。
	cfLib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return fmt.Errorf("dlopen CoreFoundation: %w", err)
	}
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

	// Step 2: 读取导出全局常量指针与字典回调结构体地址。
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
	return nil
}

// loadApplicationServices 加载 ApplicationServices 并注册 AXUIElement 权限与树操作函数。
func (d *darwinAPIs) loadApplicationServices() error {
	// Step 1: 打开 ApplicationServices 并绑定辅助功能 API 与权限选项键。
	asLib, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return fmt.Errorf("dlopen ApplicationServices: %w", err)
	}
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
	return nil
}

// loadCoreGraphics 加载 CoreGraphics、初始化独立事件源并注册键鼠与滚轮事件函数。
func (d *darwinAPIs) loadCoreGraphics() error {
	// Step 1: 打开 CoreGraphics 并初始化独立的键盘与私有滚轮 CGEventSource。
	cgLib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return fmt.Errorf("dlopen CoreGraphics: %w", err)
	}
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

	// Step 2: 注册键盘、鼠标与非变参滚轮（CGEventCreateScrollWheelEvent2）核心符号。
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
	return nil
}

// loadOptionalIOKitAndCarbon 尽最大努力加载 IOKit 输入监控检查与 Carbon TIS 输入源切换符号。
func (d *darwinAPIs) loadOptionalIOKitAndCarbon() {
	// Step 1: 尝试加载 IOKit 的 IOHIDCheckAccess。
	if ioLib, ioErr := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL); ioErr == nil {
		if _, symErr := purego.Dlsym(ioLib, "IOHIDCheckAccess"); symErr == nil {
			purego.RegisterLibFunc(&d.iohidCheckAccess, ioLib, "IOHIDCheckAccess")
		}
	}

	// Step 2: 尝试加载 Carbon HIToolbox TIS 输入源查询与选择符号。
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
}

// internStaticAXKeys 预驻留全部静态 AX 属性 CFStringRef，避免每次 AX 遍历反复分配与释放字符串。
func (d *darwinAPIs) internStaticAXKeys() {
	// Step 1: 一次性创建全部常用 AX 属性键的 CFStringRef 并缓存在映射表中。
	staticAXAttrs := []string{
		"AXRole", "AXSubrole", "AXEditable", "AXChildren", "AXPosition", "AXSize",
		"AXFocusedWindow", "AXMainWindow", "AXFocusedUIElement", "AXFocused",
		"AXHidden", "AXEnabled", "AXValue", "AXSelectedText", "AXManualAccessibility",
	}
	d.axKeys = make(map[string]uintptr, len(staticAXAttrs))
	for _, k := range staticAXAttrs {
		if ref := d.cfStr(k); ref != 0 {
			d.axKeys[k] = ref
		}
	}
}

// loadObjCAndAppKit 加载 libobjc 与 AppKit，解析 NSWorkspace / NSRunningApplication 类、选择器与通知常量。
func (d *darwinAPIs) loadObjCAndAppKit() {
	// Step 1: 打开 libobjc 与 AppKit 并绑定运行时函数。
	objcLib, objcErr := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	appKitLib, appKitErr := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if objcErr != nil || appKitErr != nil {
		return
	}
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

	// Step 2: 缓存常用 ObjC 类、选择器以及 NSWorkspace 通知名称常量。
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
	d.loadWorkspaceConstants(appKitLib)

	d.objcReady = d.clsNSWorkspace != 0 && d.clsNSRunningApplication != 0 &&
		d.selSharedWorkspace != 0 && d.selFrontmostApplication != 0 &&
		d.selRunningApplications != 0
}

// loadWorkspaceConstants 从 AppKit 符号表读取 NSWorkspace 通知名与用户信息键常量。
func (d *darwinAPIs) loadWorkspaceConstants(appKitLib uintptr) {
	// Step 1: 读取激活、启动、退出通知名称以及 NSWorkspaceApplicationKey 指针。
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
}

// cfStr 创建一个以 UTF-8 编码的 CFStringRef，调用方负责释放。
func (d *darwinAPIs) cfStr(s string) uintptr {
	return d.cfStringCreateWithCString(kCFAllocatorDefault, s, kCFStringEncodingUTF8)
}

// internAXKey 优先返回已预驻留的 AX 属性 CFStringRef，未命中时再动态创建并标记需由调用方释放。
func (d *darwinAPIs) internAXKey(attrName string) (ref uintptr, owned bool) {
	if ref, ok := d.axKeys[attrName]; ok && ref != 0 {
		return ref, false
	}
	return d.cfStr(attrName), true
}

// goStr 将 CFStringRef/NSString 提取为 UTF-8 Go 字符串，使用 512B 缓冲池消除常规调用的堆逃逸。
func (d *darwinAPIs) goStr(cf uintptr) (string, bool) {
	// Step 1: 校验句柄类型为 CFString，并优先使用 512B 池化缓冲区快速拷贝。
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

	// Step 2: 超过 512 字节的长字符串回退到按最大编码长度动态分配的切片。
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

// axCopyAttr 读取 AXUIElement 的指定属性句柄，调用方需在返回 ok=true 时释放返回句柄。
func (d *darwinAPIs) axCopyAttr(elem uintptr, attrName string) (uintptr, bool) {
	// Step 1: 获取预驻留属性键并执行 AXUIElementCopyAttributeValue。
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

// axStringAttr 读取 AXUIElement 的字符串属性值，失败时返回空字符串。
func (d *darwinAPIs) axStringAttr(elem uintptr, attrName string) string {
	val, ok := d.axCopyAttr(elem, attrName)
	if !ok {
		return ""
	}
	defer d.cfRelease(val)
	s, _ := d.goStr(val)
	return s
}

// axBoolAttr 读取 AXUIElement 的布尔属性值并返回属性是否存在。
func (d *darwinAPIs) axBoolAttr(elem uintptr, attrName string) (bool, bool) {
	// Step 1: 拷贝属性句柄并确认其类型为 CFBoolean 后解包布尔值。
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

// axIsAttrSettable 检查 AXUIElement 的指定属性是否可写，同时返回查询结果是否明确。
func (d *darwinAPIs) axIsAttrSettable(elem uintptr, attrName string) (settable bool, known bool) {
	// Step 1: 获取属性键并调用 AXUIElementIsAttributeSettable 查询可写状态。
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

// axRect 提取 AXUIElement 的 AXPosition 与 AXSize 并解码为 cgPoint 与 cgSize。
func (d *darwinAPIs) axRect(elem uintptr) (cgPoint, cgSize, bool) {
	// Step 1: 读取位置与尺寸 AXValue 句柄。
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

	// Step 2: 通过 AXValueGetValue 解包坐标点与尺寸结构体。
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

// axSetBool 为 AXUIElement 的指定属性写入 CFBooleanTrue 或 CFBooleanFalse。
func (d *darwinAPIs) axSetBool(elem uintptr, attrName string, on bool) bool {
	// Step 1: 选择目标 CFBoolean 常量与预驻留属性键，写入属性值。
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
