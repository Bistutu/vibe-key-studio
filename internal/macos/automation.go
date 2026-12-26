package macos

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Common errors returned by Executor implementations.
var (
	ErrAccessibilityRequired = errors.New("macOS Accessibility permission is required for keyboard/scroll automation")
	ErrUnsupportedPlatform   = errors.New("macOS automation is only supported on darwin")
	ErrInvalidShortcut       = errors.New("invalid keyboard shortcut")
	ErrInputSourceNotFound   = errors.New("macOS input source not found")
	ErrActivateTimeout       = errors.New("timed out waiting for target app to become frontmost")
	ErrBlockedURLScheme      = errors.New("blocked URL scheme")
)

var blockedOpenURLSchemes = map[string]bool{
	"file":        true,
	"smb":         true,
	"ssh":         true,
	"javascript":  true,
	"data":        true,
	"applescript": true,
	"terminal":    true,
	"vnc":         true,
	"rdp":         true,
	"x-man-page":  true,
}

// ValidateOpenURL ensures rawURL has a non-empty, non-blocked scheme safe to pass to `/usr/bin/open --`.
func ValidateOpenURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("empty URL")
	}
	idx := strings.IndexByte(trimmed, ':')
	if idx <= 0 {
		return "", fmt.Errorf("invalid URL %q", rawURL)
	}
	scheme := strings.ToLower(strings.TrimSpace(trimmed[:idx]))
	if scheme == "" {
		return "", fmt.Errorf("invalid URL %q", rawURL)
	}
	if blockedOpenURLSchemes[scheme] {
		return "", fmt.Errorf("%w: %s", ErrBlockedURLScheme, scheme)
	}
	return trimmed, nil
}

var (
	headlessMode         atomic.Bool
	mainThreadDispatchMu sync.RWMutex
	mainThreadDispatchFn func(func())
	// testIsMainThreadMode overrides isMainThread() in unit tests so Go scheduler
	// placement on OS thread 0 cannot flake main-thread dispatcher tests:
	// 0 = real NSThread.isMainThread (default), 1 = force non-main, 2 = force main.
	testIsMainThreadMode atomic.Int32

	watchedCLIMu     sync.RWMutex
	watchedCLIActive bool
	watchedCLINames  []string
)

// SetWatchedCLIProcesses restricts RunningApps CLI process enumeration to only the given
// process names (case-insensitive, e.g. []string{"claude", "opencode"}).
// Passing an empty non-nil slice disables CLI scanning completely (0 syscalls).
// Passing nil clears the filter and restores full CLI process enumeration.
func SetWatchedCLIProcesses(names []string) {
	watchedCLIMu.Lock()
	defer watchedCLIMu.Unlock()
	if names == nil {
		watchedCLIActive = false
		watchedCLINames = nil
		return
	}
	watchedCLIActive = true
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, len(names))
	for _, raw := range names {
		if norm := strings.ToLower(strings.TrimSpace(raw)); norm != "" {
			if _, ok := seen[norm]; !ok {
				seen[norm] = struct{}{}
				out = append(out, norm)
			}
		}
	}
	watchedCLINames = out
}

func getWatchedCLIProcesses() (filtered bool, names []string) {
	watchedCLIMu.RLock()
	filtered = watchedCLIActive
	names = watchedCLINames
	watchedCLIMu.RUnlock()
	return filtered, names
}

// SetHeadlessMode disables AppKit NSWorkspace caching (which requires a running main NSRunLoop)
// so headless CLI daemons (--headless-bridge, cmd/real-check) always observe fresh frontmost/running apps.
func SetHeadlessMode(headless bool) {
	headlessMode.Store(headless)
}

// IsHeadlessMode reports whether headless mode is enabled.
func IsHeadlessMode() bool {
	return headlessMode.Load()
}

// SetMainThreadDispatcher registers an optional synchronous main-thread marshal hook
// (used in AppKit GUI mode to satisfy Carbon HIToolbox TIS main-thread requirements).
func SetMainThreadDispatcher(fn func(func())) {
	mainThreadDispatchMu.Lock()
	mainThreadDispatchFn = fn
	mainThreadDispatchMu.Unlock()
}

func getMainThreadDispatcher() func(func()) {
	mainThreadDispatchMu.RLock()
	defer mainThreadDispatchMu.RUnlock()
	return mainThreadDispatchFn
}

// CoreGraphics CGEventFlags modifier masks and device-specific left/right masks (IOLLEvent.h).
const (
	FlagNonCoalesced uint64 = 0x00000100 // kCGEventFlagMaskNonCoalesced
	FlagShift        uint64 = 0x00020000 // kCGEventFlagMaskShift
	FlagControl      uint64 = 0x00040000 // kCGEventFlagMaskControl
	FlagAlternate    uint64 = 0x00080000 // kCGEventFlagMaskAlternate (Option)
	FlagCommand      uint64 = 0x00100000 // kCGEventFlagMaskCommand
	FlagNumericPad   uint64 = 0x00200000 // kCGEventFlagMaskNumericPad
	FlagSecondaryFn  uint64 = 0x00800000 // kCGEventFlagMaskSecondaryFn

	DeviceMaskLeftCtrl   uint64 = 0x00000001 // NX_DEVICELCTLKEYMASK
	DeviceMaskLeftShift  uint64 = 0x00000002 // NX_DEVICELSHIFTKEYMASK
	DeviceMaskRightShift uint64 = 0x00000004 // NX_DEVICERSHIFTKEYMASK
	DeviceMaskLeftCmd    uint64 = 0x00000008 // NX_DEVICELCMDKEYMASK
	DeviceMaskRightCmd   uint64 = 0x00000010 // NX_DEVICERCMDKEYMASK
	DeviceMaskLeftOpt    uint64 = 0x00000020 // NX_DEVICELALTKEYMASK
	DeviceMaskRightOpt   uint64 = 0x00000040 // NX_DEVICERALTKEYMASK
	DeviceMaskRightCtrl  uint64 = 0x00002000 // NX_DEVICERCTLKEYMASK
)

// PermissionStatus captures macOS TCC permissions needed by Vibe Key Studio.
type PermissionStatus struct {
	Accessibility   bool   `json:"accessibility"`
	InputMonitoring bool   `json:"inputMonitoring"`
	Details         string `json:"details,omitempty"`
}

// FrontmostApp identifies the currently active macOS application.
type FrontmostApp struct {
	BundleID string `json:"bundleId"`
	Name     string `json:"name"`
	PID      int    `json:"pid"`
}

// RunningSnapshot is a single-pass snapshot of all currently running GUI apps and CLI processes.
type RunningSnapshot struct {
	BundleIDs    map[string]int  // lowercase bundleID -> PID
	ProcessNames map[string]bool // lowercase process name -> running
}

// HasMatch reports whether any bundleID or processName is present in the snapshot.
func (s RunningSnapshot) HasMatch(bundleIDs []string, processNames []string) bool {
	for _, b := range bundleIDs {
		if lb := strings.ToLower(strings.TrimSpace(b)); lb != "" {
			if _, ok := s.BundleIDs[lb]; ok {
				return true
			}
		}
	}
	for _, p := range processNames {
		if lp := strings.ToLower(strings.TrimSpace(p)); lp != "" {
			if s.ProcessNames[lp] {
				return true
			}
		}
	}
	return false
}

// FocusInputResult reports how FocusInputBox focused (or fell back from focusing) the chat composer.
type FocusInputResult struct {
	Focused bool   `json:"focused"`
	Method  string `json:"method"` // "already_focused" | "shortcut" | "ax_focused" | "ax_click" | "terminal" | "fallback"
	Detail  string `json:"detail,omitempty"`
}

// Executor abstracts macOS window management, permission checks, and synthetic input.
type Executor interface {
	CheckPermissions() PermissionStatus
	RequestAccessibility() error
	OpenSystemSettings(pane string) error // "accessibility" | "input_monitoring"
	FrontmostApp(ctx context.Context) (FrontmostApp, error)
	RunningApps(ctx context.Context) (RunningSnapshot, error)
	IsAppRunning(ctx context.Context, bundleIDs []string, processNames []string) (bool, error)
	ActivateApp(ctx context.Context, bundleID string, appName string) error
	HideApp(ctx context.Context, bundleID string, appName string) error
	SendShortcut(ctx context.Context, keys []string) error
	SendScroll(ctx context.Context, deltaY int) error
	RunAppleScript(ctx context.Context, script string) (string, error)
	TriggerDictation(ctx context.Context) error
	OpenURL(ctx context.Context, rawURL string) error
	HoldKeyDown(ctx context.Context, keys []string) error
	HoldKeyUp(ctx context.Context, keys []string) error
	FocusInputBox(ctx context.Context, bundleID string, fallbackShortcut []string) (FocusInputResult, error)
	SelectInputSource(ctx context.Context, sourceID string) error
	ListInputSourceIDs() []string
}

// Shortcut is a normalized macOS virtual keycode + modifier flag combination.
type Shortcut struct {
	KeyCode        uint16
	Flags          uint64
	IsDoubleTap    bool
	IsSoloModifier bool
	KeyName        string
	Modifiers      []string
}

// HoldSpec describes a holdable trigger key for Push-to-Talk (either a solo modifier key
// emitted via kCGEventFlagsChanged or a regular/combo key emitted via KeyDown/KeyUp).
type HoldSpec struct {
	KeyCode        uint16
	Flags          uint64
	IsSoloModifier bool
	KeyName        string
}

type soloModDef struct {
	keyCode uint16
	flags   uint64
}

var soloModifiers = map[string]soloModDef{
	"right_opt":   {keyCode: 0x3D, flags: FlagAlternate | DeviceMaskRightOpt},
	"left_opt":    {keyCode: 0x3A, flags: FlagAlternate | DeviceMaskLeftOpt},
	"opt":         {keyCode: 0x3A, flags: FlagAlternate | DeviceMaskLeftOpt},
	"right_cmd":   {keyCode: 0x36, flags: FlagCommand | DeviceMaskRightCmd},
	"left_cmd":    {keyCode: 0x37, flags: FlagCommand | DeviceMaskLeftCmd},
	"cmd":         {keyCode: 0x37, flags: FlagCommand | DeviceMaskLeftCmd},
	"right_ctrl":  {keyCode: 0x3E, flags: FlagControl | DeviceMaskRightCtrl},
	"left_ctrl":   {keyCode: 0x3B, flags: FlagControl | DeviceMaskLeftCtrl},
	"ctrl":        {keyCode: 0x3B, flags: FlagControl | DeviceMaskLeftCtrl},
	"right_shift": {keyCode: 0x3C, flags: FlagShift | DeviceMaskRightShift},
	"left_shift":  {keyCode: 0x38, flags: FlagShift | DeviceMaskLeftShift},
	"shift":       {keyCode: 0x38, flags: FlagShift | DeviceMaskLeftShift},
	"fn":          {keyCode: 0x3F, flags: FlagSecondaryFn},
}

var modifierFlags = map[string]uint64{
	"cmd":         FlagCommand | DeviceMaskLeftCmd,
	"left_cmd":    FlagCommand | DeviceMaskLeftCmd,
	"right_cmd":   FlagCommand | DeviceMaskRightCmd,
	"ctrl":        FlagControl | DeviceMaskLeftCtrl,
	"left_ctrl":   FlagControl | DeviceMaskLeftCtrl,
	"right_ctrl":  FlagControl | DeviceMaskRightCtrl,
	"opt":         FlagAlternate | DeviceMaskLeftOpt,
	"left_opt":    FlagAlternate | DeviceMaskLeftOpt,
	"right_opt":   FlagAlternate | DeviceMaskRightOpt,
	"shift":       FlagShift | DeviceMaskLeftShift,
	"left_shift":  FlagShift | DeviceMaskLeftShift,
	"right_shift": FlagShift | DeviceMaskRightShift,
	"fn":          FlagSecondaryFn,
}

// implicitKeyFlags returns the hardware-matching CGEventFlags macOS attaches to arrow,
// navigation, and function keys so Electron/AppKit shortcut matchers recognize them reliably.
func implicitKeyFlags(keyName string, keyCode uint16) uint64 {
	// Arrow keys (left=0x7B, right=0x7C, down=0x7D, up=0x7E) carry NumericPad + SecondaryFn on macOS.
	if keyCode >= 0x7B && keyCode <= 0x7E {
		return FlagNumericPad | FlagSecondaryFn
	}
	switch keyName {
	case "home", "end", "pageup", "pagedown", "forwarddelete":
		return FlagSecondaryFn
	}
	if len(keyName) >= 2 && keyName[0] == 'f' {
		if n, err := strconv.Atoi(keyName[1:]); err == nil && n >= 1 && n <= 20 {
			return FlagSecondaryFn
		}
	}
	return 0
}

// macOS Carbon virtual keycodes (HIToolbox/Events.h).
var keyCodes = map[string]uint16{
	// Letters
	"a": 0x00, "s": 0x01, "d": 0x02, "f": 0x03, "h": 0x04, "g": 0x05,
	"z": 0x06, "x": 0x07, "c": 0x08, "v": 0x09, "b": 0x0B, "q": 0x0C,
	"w": 0x0D, "e": 0x0E, "r": 0x0F, "y": 0x10, "t": 0x11, "o": 0x1F,
	"u": 0x20, "i": 0x22, "p": 0x23, "l": 0x25, "j": 0x26, "k": 0x28,
	"n": 0x2D, "m": 0x2E,

	// Digits
	"1": 0x12, "2": 0x13, "3": 0x14, "4": 0x15, "6": 0x16,
	"5": 0x17, "9": 0x19, "7": 0x1A, "8": 0x1C, "0": 0x1D,

	// Punctuation
	"=": 0x18, "-": 0x1B, "]": 0x1E, "[": 0x21, "'": 0x27,
	";": 0x29, "\\": 0x2A, ",": 0x2B, "/": 0x2C, ".": 0x2F, "`": 0x32,

	// Control & Navigation
	"return":        0x24,
	"tab":           0x30,
	"space":         0x31,
	"backspace":     0x33,
	"escape":        0x35,
	"capslock":      0x39,
	"fn":            0x3F,
	"home":          0x73,
	"pageup":        0x74,
	"forwarddelete": 0x75,
	"end":           0x77,
	"pagedown":      0x79,
	"left":          0x7B,
	"right":         0x7C,
	"down":          0x7D,
	"up":            0x7E,

	// Function keys (F1-F20)
	"f1":  0x7A,
	"f2":  0x78,
	"f3":  0x63,
	"f4":  0x76,
	"f5":  0x60,
	"f6":  0x61,
	"f7":  0x62,
	"f8":  0x64,
	"f9":  0x65,
	"f10": 0x6D,
	"f11": 0x67,
	"f12": 0x6F,
	"f13": 0x69,
	"f14": 0x6B,
	"f15": 0x71,
	"f16": 0x6A,
	"f17": 0x40,
	"f18": 0x4F,
	"f19": 0x50,
	"f20": 0x5A,
}

// Known terminal macOS bundle IDs where activating the window already focuses the CLI prompt.
var terminalBundleIDs = map[string]bool{
	"com.googlecode.iterm2":  true,
	"com.apple.terminal":     true,
	"com.mitchellh.ghostty":  true,
	"dev.warp.warp-stable":   true,
	"dev.warp.warp-preview":  true,
	"org.tabby":              true,
	"net.kovidgoyal.kitty":   true,
	"com.github.wez.wezterm": true,
	"org.alacritty":          true,
	"io.alacritty":           true,
	"co.zeit.hyper":          true,
}

// IsTerminalBundleID reports whether bundleID belongs to a known macOS terminal emulator.
func IsTerminalBundleID(bundleID string) bool {
	return terminalBundleIDs[strings.ToLower(strings.TrimSpace(bundleID))]
}

// NormalizeKeyName canonicalizes modifier and key aliases (e.g. "⌘" -> "cmd", "right_option" -> "right_opt").
func NormalizeKeyName(raw string) string {
	if raw == " " {
		return "space"
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	// Preserve literal punctuation keys before replacing "-" with "_".
	switch trimmed {
	case "-":
		return "-"
	case "+":
		return "="
	}
	k := strings.ToLower(trimmed)
	k = strings.ReplaceAll(k, "-", "_")
	k = strings.ReplaceAll(k, " ", "_")
	switch k {
	case "command", "meta", "super", "⌘":
		return "cmd"
	case "left_command", "lcmd", "lcommand":
		return "left_cmd"
	case "right_command", "rcmd", "rcommand":
		return "right_cmd"
	case "control", "ctl", "⌃":
		return "ctrl"
	case "left_control", "lctrl", "lcontrol":
		return "left_ctrl"
	case "right_control", "rctrl", "rcontrol":
		return "right_ctrl"
	case "option", "alt", "⌥":
		return "opt"
	case "left_option", "left_alt", "lopt", "lalt":
		return "left_opt"
	case "right_option", "right_alt", "ropt", "ralt", "右option":
		return "right_opt"
	case "⇧":
		return "shift"
	case "lshift":
		return "left_shift"
	case "rshift":
		return "right_shift"
	case "globe":
		return "fn"
	case "enter", "cr", "↩", "⏎":
		return "return"
	case "esc", "⎋":
		return "escape"
	case "⇥":
		return "tab"
	case "spacebar":
		return "space"
	case "delete", "del", "bksp", "⌫":
		return "backspace"
	case "fwddelete", "⌦":
		return "forwarddelete"
	case "caps", "caps_lock", "⇪":
		return "capslock"
	case "arrowup", "↑":
		return "up"
	case "arrowdown", "↓":
		return "down"
	case "arrowleft", "←":
		return "left"
	case "arrowright", "→":
		return "right"
	case "page_up", "pgup":
		return "pageup"
	case "page_down", "pgdn":
		return "pagedown"
	case "period", "dot":
		return "."
	case "comma":
		return ","
	case "slash":
		return "/"
	case "backslash":
		return "\\"
	case "backtick", "grave":
		return "`"
	case "minus", "dash":
		return "-"
	case "equal", "equals", "plus":
		return "="
	case "lbracket", "bracketleft":
		return "["
	case "rbracket", "bracketright":
		return "]"
	case "semicolon":
		return ";"
	case "quote", "apostrophe":
		return "'"
	default:
		return k
	}
}

// expandKeyTokens splits combined strings like "cmd+shift+p", "cmd++", "cmd + -", and "cmd+ " cleanly.
func expandKeyTokens(keys []string) []string {
	var out []string
	for _, token := range keys {
		if token == " " {
			out = append(out, "space")
			continue
		}
		trimmed := strings.TrimSpace(token)
		if trimmed == "" {
			continue
		}
		if trimmed == "+" {
			out = append(out, "=")
			continue
		}
		if strings.Contains(token, "+") {
			// Handle trailing literal "+" (e.g. "cmd++" or "cmd + +") and trailing space ("cmd+ ").
			hasTrailingPlus := strings.HasSuffix(trimmed, "++") || strings.HasSuffix(trimmed, "+ +")
			hasTrailingSpace := !hasTrailingPlus && strings.HasSuffix(token, "+ ")
			work := token
			if hasTrailingPlus {
				work = strings.TrimSuffix(trimmed, "+")
			} else if hasTrailingSpace {
				work = strings.TrimSuffix(token, " ")
			}

			parts := strings.Split(work, "+")
			for _, p := range parts {
				if np := NormalizeKeyName(p); np != "" {
					out = append(out, np)
				}
			}
			if hasTrailingPlus {
				out = append(out, "=")
			} else if hasTrailingSpace {
				out = append(out, "space")
			}
			continue
		}
		if np := NormalizeKeyName(trimmed); np != "" {
			out = append(out, np)
		}
	}
	return out
}

// ParseHoldKey parses a Push-to-Talk trigger key spec (solo modifier like ["right_opt"] or
// a standard key/combo like ["ctrl", "opt", "space"] / ["f18"]). Double-tap specs are rejected.
func ParseHoldKey(keys []string) (HoldSpec, error) {
	tokens := expandKeyTokens(keys)
	if len(tokens) == 0 {
		return HoldSpec{}, fmt.Errorf("%w: empty hold key list", ErrInvalidShortcut)
	}
	if len(tokens) == 1 {
		if mod, ok := soloModifiers[tokens[0]]; ok {
			return HoldSpec{
				KeyCode:        mod.keyCode,
				Flags:          mod.flags,
				IsSoloModifier: true,
				KeyName:        tokens[0],
			}, nil
		}
	}
	if len(tokens) == 2 && tokens[0] == tokens[1] {
		return HoldSpec{}, fmt.Errorf("%w: double-tap %v is not a holdable PTT key", ErrInvalidShortcut, keys)
	}
	sc, err := ParseShortcut(tokens)
	if err != nil {
		return HoldSpec{}, err
	}
	if sc.IsDoubleTap {
		return HoldSpec{}, fmt.Errorf("%w: double-tap %v is not a holdable PTT key", ErrInvalidShortcut, keys)
	}
	return HoldSpec{
		KeyCode:        sc.KeyCode,
		Flags:          sc.Flags,
		IsSoloModifier: sc.IsSoloModifier,
		KeyName:        sc.KeyName,
	}, nil
}

// ParseShortcut converts key names (e.g. ["cmd", "shift", "o"] or ["fn", "fn"]) into a macOS Shortcut.
func ParseShortcut(keys []string) (Shortcut, error) {
	tokens := expandKeyTokens(keys)
	if len(tokens) == 0 {
		return Shortcut{}, fmt.Errorf("%w: empty key list", ErrInvalidShortcut)
	}

	// Special double-tap detection (e.g. ["fn", "fn"], ["escape", "escape"], ["opt", "opt"]).
	if len(tokens) == 2 && tokens[0] == tokens[1] {
		tok := tokens[0]
		if mod, ok := soloModifiers[tok]; ok {
			return Shortcut{
				KeyCode:        mod.keyCode,
				Flags:          mod.flags,
				IsDoubleTap:    true,
				IsSoloModifier: true,
				KeyName:        tok,
			}, nil
		}
		if code, ok := keyCodes[tok]; ok {
			return Shortcut{
				KeyCode:     code,
				Flags:       modifierFlags[tok] | implicitKeyFlags(tok, code),
				IsDoubleTap: true,
				KeyName:     tok,
			}, nil
		}
	}

	var flags uint64
	var mods []string
	var mainKey string
	seenMod := make(map[string]bool)

	for i, tok := range tokens {
		isLast := i == len(tokens)-1
		if mask, isMod := modifierFlags[tok]; isMod {
			// Allow "fn" as the sole/final key if no other non-modifier key exists.
			if isLast && mainKey == "" && tok == "fn" {
				return Shortcut{
					KeyCode:        soloModifiers["fn"].keyCode,
					Flags:          FlagSecondaryFn,
					IsSoloModifier: true,
					KeyName:        "fn",
				}, nil
			}
			if !seenMod[tok] {
				seenMod[tok] = true
				flags |= mask
				mods = append(mods, tok)
			}
			continue
		}
		if mainKey != "" {
			return Shortcut{}, fmt.Errorf("%w: multiple non-modifier keys (%q and %q)", ErrInvalidShortcut, mainKey, tok)
		}
		mainKey = tok
	}

	if mainKey == "" {
		return Shortcut{}, fmt.Errorf("%w: no primary key in %v", ErrInvalidShortcut, keys)
	}

	code, ok := keyCodes[mainKey]
	if !ok {
		return Shortcut{}, fmt.Errorf("%w: unknown key %q", ErrInvalidShortcut, mainKey)
	}
	flags |= implicitKeyFlags(mainKey, code)

	return Shortcut{
		KeyCode:   code,
		Flags:     flags,
		KeyName:   mainKey,
		Modifiers: mods,
	}, nil
}

// SymbolicHotkeyDictation holds the parsed dictation hotkey from com.apple.symbolichotkeys.plist.
type SymbolicHotkeyDictation struct {
	Enabled   bool
	KeyCode   uint16
	Modifiers uint64
}

var (
	reLSAppName   = regexp.MustCompile(`"([^"]+)"\s+ASN:`)
	reLSAppBundle = regexp.MustCompile(`bundleID="([^"]+)"`)
	reLSAppPID    = regexp.MustCompile(`\bpid\s*=\s*(\d+)`)
)

// ParseLSAppInfo parses the output of `lsappinfo info -only bundleid,name,pid <asn>`.
func ParseLSAppInfo(raw string) FrontmostApp {
	var app FrontmostApp
	if m := reLSAppName.FindStringSubmatch(raw); len(m) > 1 {
		app.Name = m[1]
	}
	if m := reLSAppBundle.FindStringSubmatch(raw); len(m) > 1 {
		app.BundleID = m[1]
	}
	if m := reLSAppPID.FindStringSubmatch(raw); len(m) > 1 {
		if pid, err := strconv.Atoi(m[1]); err == nil {
			app.PID = pid
		}
	}
	return app
}

// MatchLSAppList checks whether any bundleID or app/process name appears in `lsappinfo list` output.
func MatchLSAppList(raw string, bundleIDs []string, processNames []string) bool {
	if raw == "" {
		return false
	}
	wantBundles := make(map[string]bool, len(bundleIDs))
	for _, b := range bundleIDs {
		if lb := strings.ToLower(strings.TrimSpace(b)); lb != "" {
			wantBundles[lb] = true
		}
	}
	wantNames := make(map[string]bool, len(processNames))
	for _, n := range processNames {
		if ln := strings.ToLower(strings.TrimSpace(n)); ln != "" {
			wantNames[ln] = true
		}
	}

	for _, m := range reLSAppBundle.FindAllStringSubmatch(raw, -1) {
		if len(m) > 1 && wantBundles[strings.ToLower(m[1])] {
			return true
		}
	}
	for _, m := range reLSAppName.FindAllStringSubmatch(raw, -1) {
		if len(m) > 1 && wantNames[strings.ToLower(m[1])] {
			return true
		}
	}
	return false
}

// RecordedCall stores a single invocation recorded by MockExecutor.
type RecordedCall struct {
	Method string
	Args   []any
}

// MockExecutor is a thread-safe test double for Executor.
type MockExecutor struct {
	mu                sync.Mutex
	Permissions       PermissionStatus
	Frontmost         FrontmostApp
	Running           map[string]bool
	InputSources      []string
	AppleScriptResult string
	FocusResult       FocusInputResult
	FocusResultSet    bool
	Errors            map[string]error
	Calls             []RecordedCall
}

// NewMockExecutor creates a MockExecutor with Accessibility and InputMonitoring enabled by default.
func NewMockExecutor() *MockExecutor {
	return &MockExecutor{
		Permissions: PermissionStatus{
			Accessibility:   true,
			InputMonitoring: true,
		},
		Running: make(map[string]bool),
		InputSources: []string{
			"com.apple.keylayout.ABC",
			"com.bytedance.inputmethod.doubaoime",
			"com.bytedance.inputmethod.doubaoime.pinyin",
		},
		Errors: make(map[string]error),
	}
}

func (m *MockExecutor) record(method string, args ...any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = append(m.Calls, RecordedCall{Method: method, Args: args})
	if m.Errors != nil {
		if err, ok := m.Errors[method]; ok {
			return err
		}
	}
	return nil
}

// RecordedCalls returns a snapshot copy of all recorded calls.
func (m *MockExecutor) RecordedCalls() []RecordedCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]RecordedCall, len(m.Calls))
	copy(cp, m.Calls)
	return cp
}

// ResetCalls clears recorded calls.
func (m *MockExecutor) ResetCalls() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = nil
}

func (m *MockExecutor) CheckPermissions() PermissionStatus {
	_ = m.record("CheckPermissions")
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Permissions
}

func (m *MockExecutor) RequestAccessibility() error {
	return m.record("RequestAccessibility")
}

func (m *MockExecutor) OpenSystemSettings(pane string) error {
	return m.record("OpenSystemSettings", pane)
}

// SetFrontmost updates MockExecutor.Frontmost safely under m.mu for concurrent/-race tests.
func (m *MockExecutor) SetFrontmost(app FrontmostApp) {
	m.mu.Lock()
	m.Frontmost = app
	m.mu.Unlock()
}

func (m *MockExecutor) FrontmostApp(_ context.Context) (FrontmostApp, error) {
	if err := m.record("FrontmostApp"); err != nil {
		return FrontmostApp{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Frontmost, nil
}

func (m *MockExecutor) RunningApps(_ context.Context) (RunningSnapshot, error) {
	if err := m.record("RunningApps"); err != nil {
		return RunningSnapshot{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	snap := RunningSnapshot{
		BundleIDs:    make(map[string]int, len(m.Running)),
		ProcessNames: make(map[string]bool, len(m.Running)),
	}
	pid := 1000
	for k, ok := range m.Running {
		if !ok {
			continue
		}
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "" {
			continue
		}
		pid++
		if strings.Contains(lk, ".") {
			snap.BundleIDs[lk] = pid
		} else {
			snap.ProcessNames[lk] = true
		}
	}
	return snap, nil
}

func (m *MockExecutor) IsAppRunning(_ context.Context, bundleIDs []string, processNames []string) (bool, error) {
	if err := m.record("IsAppRunning", bundleIDs, processNames); err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, b := range bundleIDs {
		if m.Running[b] || m.Running[strings.ToLower(b)] {
			return true, nil
		}
	}
	for _, p := range processNames {
		if m.Running[p] || m.Running[strings.ToLower(p)] {
			return true, nil
		}
	}
	return false, nil
}

func (m *MockExecutor) ActivateApp(_ context.Context, bundleID string, appName string) error {
	return m.record("ActivateApp", bundleID, appName)
}

func (m *MockExecutor) HideApp(_ context.Context, bundleID string, appName string) error {
	return m.record("HideApp", bundleID, appName)
}

func (m *MockExecutor) SendShortcut(_ context.Context, keys []string) error {
	if _, err := ParseShortcut(keys); err != nil {
		return err
	}
	m.mu.Lock()
	hasAX := m.Permissions.Accessibility
	m.mu.Unlock()
	if err := m.record("SendShortcut", keys); err != nil {
		return err
	}
	if !hasAX {
		return ErrAccessibilityRequired
	}
	return nil
}

func (m *MockExecutor) SendScroll(_ context.Context, deltaY int) error {
	m.mu.Lock()
	hasAX := m.Permissions.Accessibility
	m.mu.Unlock()
	if err := m.record("SendScroll", deltaY); err != nil {
		return err
	}
	if !hasAX {
		return ErrAccessibilityRequired
	}
	return nil
}

func (m *MockExecutor) RunAppleScript(_ context.Context, script string) (string, error) {
	if err := m.record("RunAppleScript", script); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.AppleScriptResult, nil
}

func (m *MockExecutor) TriggerDictation(_ context.Context) error {
	m.mu.Lock()
	hasAX := m.Permissions.Accessibility
	m.mu.Unlock()
	if err := m.record("TriggerDictation"); err != nil {
		return err
	}
	if !hasAX {
		return ErrAccessibilityRequired
	}
	return nil
}

func (m *MockExecutor) OpenURL(_ context.Context, rawURL string) error {
	return m.record("OpenURL", rawURL)
}

func (m *MockExecutor) HoldKeyDown(_ context.Context, keys []string) error {
	if _, err := ParseHoldKey(keys); err != nil {
		return err
	}
	m.mu.Lock()
	hasAX := m.Permissions.Accessibility
	m.mu.Unlock()
	if err := m.record("HoldKeyDown", append([]string(nil), keys...)); err != nil {
		return err
	}
	if !hasAX {
		return ErrAccessibilityRequired
	}
	return nil
}

func (m *MockExecutor) HoldKeyUp(_ context.Context, keys []string) error {
	if _, err := ParseHoldKey(keys); err != nil {
		return err
	}
	m.mu.Lock()
	hasAX := m.Permissions.Accessibility
	m.mu.Unlock()
	if err := m.record("HoldKeyUp", append([]string(nil), keys...)); err != nil {
		return err
	}
	if !hasAX {
		return ErrAccessibilityRequired
	}
	return nil
}

func (m *MockExecutor) FocusInputBox(_ context.Context, bundleID string, fallbackShortcut []string) (FocusInputResult, error) {
	if err := m.record("FocusInputBox", bundleID, append([]string(nil), fallbackShortcut...)); err != nil {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: err.Error()}, err
	}
	m.mu.Lock()
	hasAX := m.Permissions.Accessibility
	customSet := m.FocusResultSet
	customRes := m.FocusResult
	m.mu.Unlock()

	if !hasAX {
		return FocusInputResult{
			Focused: false,
			Method:  "fallback",
			Detail:  "accessibility permission required",
		}, nil
	}
	if customSet {
		return customRes, nil
	}
	if IsTerminalBundleID(bundleID) {
		return FocusInputResult{Focused: true, Method: "terminal", Detail: bundleID}, nil
	}
	if len(fallbackShortcut) > 0 {
		return FocusInputResult{Focused: true, Method: "shortcut", Detail: strings.Join(fallbackShortcut, "+")}, nil
	}
	return FocusInputResult{Focused: true, Method: "ax_focused", Detail: bundleID}, nil
}

func (m *MockExecutor) SelectInputSource(_ context.Context, sourceID string) error {
	if strings.TrimSpace(sourceID) == "" {
		return ErrInputSourceNotFound
	}
	return m.record("SelectInputSource", sourceID)
}

func (m *MockExecutor) ListInputSourceIDs() []string {
	_ = m.record("ListInputSourceIDs")
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.InputSources))
	copy(out, m.InputSources)
	return out
}
