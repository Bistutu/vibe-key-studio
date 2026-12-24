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
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	kCGHIDEventTap              uint32 = 0
	kCGScrollEventUnitLine      uint32 = 1
	kIOHIDRequestTypeListen     uint32 = 1
	kIOHIDAccessTypeGranted     uint32 = 0
	kIOHIDAccessTypeDenied      uint32 = 1
	kIOHIDAccessTypeUnknown     uint32 = 2
	kCFAllocatorDefault         uintptr = 0
	dictationSymbolicHotkeyKey         = "164"
)

type darwinAPIs struct {
	initOnce sync.Once
	initErr  error

	// ApplicationServices
	axIsProcessTrusted            func() uint8
	axIsProcessTrustedWithOptions func(options uintptr) uint8
	kAXTrustedCheckOptionPrompt   uintptr // CFStringRef

	// CoreFoundation
	cfRelease                     func(cf uintptr)
	cfDictionaryCreate            func(allocator uintptr, keys *uintptr, values *uintptr, numValues int64, keyCallBacks uintptr, valueCallBacks uintptr) uintptr
	kCFBooleanTrue                uintptr // CFBooleanRef
	kCFTypeDictionaryKeyCallbacks uintptr
	kCFTypeDictionaryValCallbacks uintptr

	// CoreGraphics
	cgEventCreateKeyboardEvent    func(source uintptr, virtualKey uint16, keyDown uint8) uintptr
	cgEventSetFlags               func(event uintptr, flags uint64)
	cgEventPost                   func(tap uint32, event uintptr)
	cgEventCreateScrollWheelEvent func(source uintptr, units uint32, wheelCount uint32, wheel1 int32, wheel2 int32, wheel3 int32) uintptr

	// IOKit (optional on older macOS)
	iohidCheckAccess func(requestType uint32) uint32
	// libc helper for reading exported C symbol pointers without uintptr->unsafe.Pointer casts.
	memcpy func(dst unsafe.Pointer, src uintptr, n uintptr) uintptr
}

var darwinLib darwinAPIs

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
		if sym, symErr := purego.Dlsym(cfLib, "kCFBooleanTrue"); symErr == nil && sym != 0 {
			d.kCFBooleanTrue = d.readGlobalPtr(sym)
		}
		if sym, symErr := purego.Dlsym(cfLib, "kCFTypeDictionaryKeyCallBacks"); symErr == nil {
			d.kCFTypeDictionaryKeyCallbacks = sym
		}
		if sym, symErr := purego.Dlsym(cfLib, "kCFTypeDictionaryValueCallBacks"); symErr == nil {
			d.kCFTypeDictionaryValCallbacks = sym
		}

		// ApplicationServices
		purego.RegisterLibFunc(&d.axIsProcessTrusted, asLib, "AXIsProcessTrusted")
		purego.RegisterLibFunc(&d.axIsProcessTrustedWithOptions, asLib, "AXIsProcessTrustedWithOptions")
		if sym, symErr := purego.Dlsym(asLib, "kAXTrustedCheckOptionPrompt"); symErr == nil && sym != 0 {
			d.kAXTrustedCheckOptionPrompt = d.readGlobalPtr(sym)
		}

		// CoreGraphics (non-variadic CGEventCreateScrollWheelEvent2 avoids ARM64 varargs ABI issues)
		purego.RegisterLibFunc(&d.cgEventCreateKeyboardEvent, cgLib, "CGEventCreateKeyboardEvent")
		purego.RegisterLibFunc(&d.cgEventSetFlags, cgLib, "CGEventSetFlags")
		purego.RegisterLibFunc(&d.cgEventPost, cgLib, "CGEventPost")
		if _, symErr := purego.Dlsym(cgLib, "CGEventCreateScrollWheelEvent2"); symErr == nil {
			purego.RegisterLibFunc(&d.cgEventCreateScrollWheelEvent, cgLib, "CGEventCreateScrollWheelEvent2")
		}

		// IOKit (best-effort; macOS 10.15+)
		if ioLib, ioErr := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL); ioErr == nil {
			if _, symErr := purego.Dlsym(ioLib, "IOHIDCheckAccess"); symErr == nil {
				purego.RegisterLibFunc(&d.iohidCheckAccess, ioLib, "IOHIDCheckAccess")
			}
		}
	})
	return d.initErr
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
		notes = append(notes, "Accessibility not granted (required for keyboard shortcuts & knob scroll)")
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

func (e *DarwinExecutor) FrontmostApp(ctx context.Context) (FrontmostApp, error) {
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

func (e *DarwinExecutor) IsAppRunning(ctx context.Context, bundleIDs []string, processNames []string) (bool, error) {
	if len(bundleIDs) == 0 && len(processNames) == 0 {
		return false, nil
	}

	// Primary: `lsappinfo list` covers all macOS GUI applications by bundle ID and display name.
	if out, err := exec.CommandContext(ctx, "/usr/bin/lsappinfo", "list").Output(); err == nil {
		if MatchLSAppList(string(out), bundleIDs, processNames) {
			return true, nil
		}
	}

	// Secondary: `pgrep -x` covers terminal/CLI processes (e.g. claude, codex, opencode).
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

func (e *DarwinExecutor) ActivateApp(ctx context.Context, bundleID string, appName string) error {
	if b := strings.TrimSpace(bundleID); b != "" {
		if err := exec.CommandContext(ctx, "/usr/bin/open", "-b", b).Run(); err == nil {
			return nil
		} else if strings.TrimSpace(appName) == "" {
			return fmt.Errorf("open -b %q: %w", b, err)
		}
	}
	if a := strings.TrimSpace(appName); a != "" {
		if err := exec.CommandContext(ctx, "/usr/bin/open", "-a", a).Run(); err != nil {
			return fmt.Errorf("open -a %q: %w", a, err)
		}
		return nil
	}
	return errors.New("ActivateApp requires bundleID or appName")
}

func (e *DarwinExecutor) postKeyTap(keyCode uint16, flags uint64) error {
	down := darwinLib.cgEventCreateKeyboardEvent(0, keyCode, 1)
	if down == 0 {
		return errors.New("CGEventCreateKeyboardEvent(down) returned NULL")
	}
	defer darwinLib.cfRelease(down)
	if flags != 0 {
		darwinLib.cgEventSetFlags(down, flags)
	}
	darwinLib.cgEventPost(kCGHIDEventTap, down)

	up := darwinLib.cgEventCreateKeyboardEvent(0, keyCode, 0)
	if up == 0 {
		return errors.New("CGEventCreateKeyboardEvent(up) returned NULL")
	}
	defer darwinLib.cfRelease(up)
	if flags != 0 {
		darwinLib.cgEventSetFlags(up, flags)
	}
	darwinLib.cgEventPost(kCGHIDEventTap, up)
	return nil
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
