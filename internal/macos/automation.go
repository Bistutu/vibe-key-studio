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

// ValidateOpenURL 校验待传递给 `/usr/bin/open --` 的 URL 非空且不包含危险协议。
func ValidateOpenURL(rawURL string) (string, error) {
	// Step 1: 提取协议头并拦截本地文件、终端、脚本及远程桌面等高危协议。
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
	// testIsMainThreadMode 在单元测试中覆写 isMainThread()，防止 Go 调度器落到 OS 线程 0 引发抖动：
	// 0 = 真实 NSThread.isMainThread（默认），1 = 强制非主线程，2 = 强制主线程。
	testIsMainThreadMode atomic.Int32

	watchedCLIMu     sync.RWMutex
	watchedCLIActive bool
	watchedCLINames  []string
)

// SetWatchedCLIProcesses 限制 RunningApps 仅扫描指定的 CLI 进程名（空非 nil 切片表示跳过扫描，nil 恢复全量扫描）。
func SetWatchedCLIProcesses(names []string) {
	// Step 1: 在写锁下更新过滤模式与去重小写后的关注进程名切片。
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

// getWatchedCLIProcesses 读取当前是否开启 CLI 进程白名单过滤及其目标名称切片。
func getWatchedCLIProcesses() (filtered bool, names []string) {
	watchedCLIMu.RLock()
	filtered = watchedCLIActive
	names = watchedCLINames
	watchedCLIMu.RUnlock()
	return filtered, names
}

// SetHeadlessMode 控制是否禁用 AppKit NSWorkspace 运行循环缓存（供无头 CLI 与桥接模式使用）。
func SetHeadlessMode(headless bool) {
	headlessMode.Store(headless)
}

// IsHeadlessMode 返回当前是否处于无头运行模式。
func IsHeadlessMode() bool {
	return headlessMode.Load()
}

// SetMainThreadDispatcher 注册可选的 AppKit 主线程同步派发器（满足 Carbon TIS 与 NSWorkspace 注册线程要求）。
func SetMainThreadDispatcher(fn func(func())) {
	mainThreadDispatchMu.Lock()
	mainThreadDispatchFn = fn
	mainThreadDispatchMu.Unlock()
}

// getMainThreadDispatcher 在读锁下获取当前注册的主线程派发器。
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

// HasMatch 检查给定 Bundle ID 或进程名列表是否存在于当前运行快照中。
func (s RunningSnapshot) HasMatch(bundleIDs []string, processNames []string) bool {
	// Step 1: 依次在 BundleID 映射与进程名集合中执行大小写不敏感匹配。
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
	Method  string `json:"method"` // "already_focused" | "shortcut" | "ax_focused" | "ax_cached" | "ax_click" | "terminal" | "fallback"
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

// implicitKeyFlags 返回 macOS 硬件键盘为方向键、导航键及功能键附加的隐式修饰位，提升 Electron/AppKit 识别率。
func implicitKeyFlags(keyName string, keyCode uint16) uint64 {
	// Step 1: 方向键附加 NumericPad+SecondaryFn，导航键与 F1..F20 附加 SecondaryFn。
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
	"return": 0x24, "tab": 0x30, "space": 0x31, "backspace": 0x33,
	"escape": 0x35, "capslock": 0x39, "fn": 0x3F,
	"home": 0x73, "pageup": 0x74, "forwarddelete": 0x75,
	"end": 0x77, "pagedown": 0x79,
	"left": 0x7B, "right": 0x7C, "down": 0x7D, "up": 0x7E,

	// Function keys (F1-F20)
	"f1": 0x7A, "f2": 0x78, "f3": 0x63, "f4": 0x76, "f5": 0x60,
	"f6": 0x61, "f7": 0x62, "f8": 0x64, "f9": 0x65, "f10": 0x6D,
	"f11": 0x67, "f12": 0x6F, "f13": 0x69, "f14": 0x6B, "f15": 0x71,
	"f16": 0x6A, "f17": 0x40, "f18": 0x4F, "f19": 0x50, "f20": 0x5A,
}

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

var keyNameAliases = map[string]string{
	"command": "cmd", "meta": "cmd", "super": "cmd", "⌘": "cmd",
	"left_command": "left_cmd", "lcmd": "left_cmd", "lcommand": "left_cmd",
	"right_command": "right_cmd", "rcmd": "right_cmd", "rcommand": "right_cmd",
	"control": "ctrl", "ctl": "ctrl", "⌃": "ctrl",
	"left_control": "left_ctrl", "lctrl": "left_ctrl", "lcontrol": "left_ctrl",
	"right_control": "right_ctrl", "rctrl": "right_ctrl", "rcontrol": "right_ctrl",
	"option": "opt", "alt": "opt", "⌥": "opt",
	"left_option": "left_opt", "left_alt": "left_opt", "lopt": "left_opt", "lalt": "left_opt",
	"right_option": "right_opt", "right_alt": "right_opt", "ropt": "right_opt", "ralt": "right_opt", "右option": "right_opt",
	"⇧": "shift", "lshift": "left_shift", "rshift": "right_shift",
	"globe": "fn",
	"enter": "return", "cr": "return", "↩": "return", "⏎": "return",
	"esc": "escape", "⎋": "escape",
	"⇥": "tab", "spacebar": "space",
	"delete": "backspace", "del": "backspace", "bksp": "backspace", "⌫": "backspace",
	"fwddelete": "forwarddelete", "⌦": "forwarddelete",
	"caps": "capslock", "caps_lock": "capslock", "⇪": "capslock",
	"arrowup": "up", "↑": "up", "arrowdown": "down", "↓": "down",
	"arrowleft": "left", "←": "left", "arrowright": "right", "→": "right",
	"page_up": "pageup", "pgup": "pageup", "page_down": "pagedown", "pgdn": "pagedown",
	"period": ".", "dot": ".", "comma": ",", "slash": "/", "backslash": "\\",
	"backtick": "`", "grave": "`", "minus": "-", "dash": "-",
	"equal": "=", "equals": "=", "plus": "=",
	"lbracket": "[", "bracketleft": "[", "rbracket": "]", "bracketright": "]",
	"semicolon": ";", "quote": "'", "apostrophe": "'",
}

// IsTerminalBundleID 判断给定 Bundle ID 是否属于常见 macOS 终端模拟器。
func IsTerminalBundleID(bundleID string) bool {
	return terminalBundleIDs[strings.ToLower(strings.TrimSpace(bundleID))]
}

// NormalizeKeyName 将修饰键与按键别名（如 "⌘"、"right_option"、"↑"）规范化为统一键名。
func NormalizeKeyName(raw string) string {
	// Step 1: 单独处理字面空格与正负号，避免被 TrimSpace 或分隔符替换破坏。
	if raw == " " {
		return "space"
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	switch trimmed {
	case "-":
		return "-"
	case "+":
		return "="
	}

	// Step 2: 统一转为下划线小写并查静态别名表。
	k := strings.ToLower(trimmed)
	k = strings.ReplaceAll(k, "-", "_")
	k = strings.ReplaceAll(k, " ", "_")
	if canonical, ok := keyNameAliases[k]; ok {
		return canonical
	}
	return k
}

// expandKeyTokens 将 "cmd+shift+p"、"cmd++"、"cmd + -" 与 "cmd+ " 等组合写法拆分为规范按键序列。
func expandKeyTokens(keys []string) []string {
	// Step 1: 逐个拆分输入串，妥善保留末尾字面加号（cmd++）与末尾空格（cmd+ ）。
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
			hasTrailingPlus := strings.HasSuffix(trimmed, "++") || strings.HasSuffix(trimmed, "+ +")
			hasTrailingSpace := !hasTrailingPlus && strings.HasSuffix(token, "+ ")
			work := token
			if hasTrailingPlus {
				work = strings.TrimSuffix(trimmed, "+")
			} else if hasTrailingSpace {
				work = strings.TrimSuffix(token, " ")
			}
			for _, p := range strings.Split(work, "+") {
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

// ParseHoldKey 解析 Push-to-Talk 按住触发键（独立修饰键或常规组合键），拒绝不支持长按的双击配置。
func ParseHoldKey(keys []string) (HoldSpec, error) {
	// Step 1: 展开键位并优先匹配独立修饰键（如 right_opt）。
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

	// Step 2: 拦截双击写法并复用 ParseShortcut 解析常规组合键。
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

// ParseShortcut 将按键名序列解析为带虚拟键码、设备修饰位与隐式键位的 macOS Shortcut。
func ParseShortcut(keys []string) (Shortcut, error) {
	// Step 1: 展开按键词元并优先识别双击修饰键或双击常规键（如 ["fn","fn"]）。
	tokens := expandKeyTokens(keys)
	if len(tokens) == 0 {
		return Shortcut{}, fmt.Errorf("%w: empty key list", ErrInvalidShortcut)
	}
	if len(tokens) == 2 && tokens[0] == tokens[1] {
		tok := tokens[0]
		if mod, ok := soloModifiers[tok]; ok {
			return Shortcut{
				KeyCode: mod.keyCode, Flags: mod.flags,
				IsDoubleTap: true, IsSoloModifier: true, KeyName: tok,
			}, nil
		}
		if code, ok := keyCodes[tok]; ok {
			return Shortcut{
				KeyCode: code, Flags: modifierFlags[tok] | implicitKeyFlags(tok, code),
				IsDoubleTap: true, KeyName: tok,
			}, nil
		}
	}

	// Step 2: 累积修饰位并校验存在唯一主按键。
	var flags uint64
	var mods []string
	var mainKey string
	seenMod := make(map[string]bool)
	for i, tok := range tokens {
		if mask, isMod := modifierFlags[tok]; isMod {
			if i == len(tokens)-1 && mainKey == "" && tok == "fn" {
				return Shortcut{
					KeyCode: soloModifiers["fn"].keyCode, Flags: FlagSecondaryFn,
					IsSoloModifier: true, KeyName: "fn",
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

	// Step 3: 查找主按键虚拟键码并叠加方向/导航/功能键的隐式修饰位。
	if mainKey == "" {
		return Shortcut{}, fmt.Errorf("%w: no primary key in %v", ErrInvalidShortcut, keys)
	}
	code, ok := keyCodes[mainKey]
	if !ok {
		return Shortcut{}, fmt.Errorf("%w: unknown key %q", ErrInvalidShortcut, mainKey)
	}
	return Shortcut{
		KeyCode:   code,
		Flags:     flags | implicitKeyFlags(mainKey, code),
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

// ParseLSAppInfo 解析 `lsappinfo info -only bundleid,name,pid` 命令输出为 FrontmostApp 结构。
func ParseLSAppInfo(raw string) FrontmostApp {
	// Step 1: 使用正则依次提取应用名、Bundle ID 与整型 PID。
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

// MatchLSAppList 判断 `lsappinfo list` 原始文本中是否包含目标 Bundle ID 或应用名。
func MatchLSAppList(raw string, bundleIDs []string, processNames []string) bool {
	// Step 1: 构建大小写不敏感的目标集合。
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

	// Step 2: 扫描 lsappinfo 文本，命中任意 Bundle ID 或应用名即返回 true。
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

// NewMockExecutor 创建默认已授予辅助功能与输入监控权限的线程安全测试替身。
func NewMockExecutor() *MockExecutor {
	// Step 1: 初始化默认权限、运行应用映射与豆包示例输入源。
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

// record 在互斥锁保护下追加方法调用记录，并在配置了注入错误时返回对应错误。
func (m *MockExecutor) record(method string, args ...any) error {
	// Step 1: 记录调用轨迹并返回预设的模拟错误（若有）。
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

// RecordedCalls 返回已记录调用列表的快照拷贝。
func (m *MockExecutor) RecordedCalls() []RecordedCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]RecordedCall, len(m.Calls))
	copy(cp, m.Calls)
	return cp
}

// ResetCalls 清空测试替身已记录的全部方法调用。
func (m *MockExecutor) ResetCalls() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = nil
}

// SetPermissions 在互斥锁下更新模拟权限状态，供并发与 -race 测试安全调用。
func (m *MockExecutor) SetPermissions(p PermissionStatus) {
	m.mu.Lock()
	m.Permissions = p
	m.mu.Unlock()
}

// CheckPermissions 返回模拟的权限状态并记录本次调用。
func (m *MockExecutor) CheckPermissions() PermissionStatus {
	_ = m.record("CheckPermissions")
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Permissions
}

// RequestAccessibility 记录请求辅助功能权限的模拟调用。
func (m *MockExecutor) RequestAccessibility() error {
	return m.record("RequestAccessibility")
}

// OpenSystemSettings 记录打开系统设置面板的模拟调用。
func (m *MockExecutor) OpenSystemSettings(pane string) error {
	return m.record("OpenSystemSettings", pane)
}

// SetFrontmost 在互斥锁下更新模拟前景应用，供并发与 -race 测试安全调用。
func (m *MockExecutor) SetFrontmost(app FrontmostApp) {
	m.mu.Lock()
	m.Frontmost = app
	m.mu.Unlock()
}

// FrontmostApp 返回当前模拟前景应用信息。
func (m *MockExecutor) FrontmostApp(_ context.Context) (FrontmostApp, error) {
	if err := m.record("FrontmostApp"); err != nil {
		return FrontmostApp{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Frontmost, nil
}

// RunningApps 根据 m.Running 构造包含 BundleIDs 与 ProcessNames 的模拟运行快照。
func (m *MockExecutor) RunningApps(_ context.Context) (RunningSnapshot, error) {
	// Step 1: 记录调用并在持锁状态下将模拟运行表拆分为 BundleID 与进程名。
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

// IsAppRunning 检查模拟运行表中是否命中任意给定 Bundle ID 或进程名。
func (m *MockExecutor) IsAppRunning(_ context.Context, bundleIDs []string, processNames []string) (bool, error) {
	// Step 1: 记录调用并检查 Bundle ID 与进程名是否在 m.Running 中为真。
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

// ActivateApp 记录激活应用的模拟调用。
func (m *MockExecutor) ActivateApp(_ context.Context, bundleID string, appName string) error {
	return m.record("ActivateApp", bundleID, appName)
}

// HideApp 记录隐藏应用的模拟调用。
func (m *MockExecutor) HideApp(_ context.Context, bundleID string, appName string) error {
	return m.record("HideApp", bundleID, appName)
}

// SendShortcut 校验快捷键语法、记录调用并在缺少模拟辅助功能权限时返回错误。
func (m *MockExecutor) SendShortcut(_ context.Context, keys []string) error {
	// Step 1: 先校验快捷键合法性，再记录调用并检查模拟权限。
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

// SendScroll 记录滚轮事件并在缺少模拟辅助功能权限时返回错误。
func (m *MockExecutor) SendScroll(_ context.Context, deltaY int) error {
	// Step 1: 读取模拟权限、记录调用并返回权限校验结果。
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

// RunAppleScript 记录脚本执行并返回预设的模拟输出。
func (m *MockExecutor) RunAppleScript(_ context.Context, script string) (string, error) {
	if err := m.record("RunAppleScript", script); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.AppleScriptResult, nil
}

// TriggerDictation 记录触发系统听写并在缺少模拟辅助功能权限时返回错误。
func (m *MockExecutor) TriggerDictation(_ context.Context) error {
	// Step 1: 读取模拟权限并记录调用结果。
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

// OpenURL 记录打开链接的模拟调用。
func (m *MockExecutor) OpenURL(_ context.Context, rawURL string) error {
	return m.record("OpenURL", rawURL)
}

// HoldKeyDown 校验按住触发键语法、记录调用并校验模拟辅助功能权限。
func (m *MockExecutor) HoldKeyDown(_ context.Context, keys []string) error {
	// Step 1: 校验触发键规格后记录按下事件并检查模拟权限。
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

// HoldKeyUp 校验按住触发键语法、记录释放调用并校验模拟辅助功能权限。
func (m *MockExecutor) HoldKeyUp(_ context.Context, keys []string) error {
	// Step 1: 校验触发键规格后记录抬起事件并检查模拟权限。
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

// FocusInputBox 模拟三层输入框聚焦行为（无权限降级、自定义结果、终端、快捷键或 AX 聚焦）。
func (m *MockExecutor) FocusInputBox(_ context.Context, bundleID string, fallbackShortcut []string) (FocusInputResult, error) {
	// Step 1: 记录调用并读取当前模拟权限与自定义聚焦配置。
	if err := m.record("FocusInputBox", bundleID, append([]string(nil), fallbackShortcut...)); err != nil {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: err.Error()}, err
	}
	m.mu.Lock()
	hasAX := m.Permissions.Accessibility
	customSet := m.FocusResultSet
	customRes := m.FocusResult
	m.mu.Unlock()

	// Step 2: 按权限、自定义结果、终端、快捷键及默认 AX 顺序返回聚焦结果。
	if !hasAX {
		return FocusInputResult{Focused: false, Method: "fallback", Detail: "accessibility permission required"}, nil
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

// SelectInputSource 校验输入源 ID 非空并记录模拟切换调用。
func (m *MockExecutor) SelectInputSource(_ context.Context, sourceID string) error {
	if strings.TrimSpace(sourceID) == "" {
		return ErrInputSourceNotFound
	}
	return m.record("SelectInputSource", sourceID)
}

// ListInputSourceIDs 返回模拟已启用输入源 ID 列表的拷贝。
func (m *MockExecutor) ListInputSourceIDs() []string {
	_ = m.record("ListInputSourceIDs")
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.InputSources))
	copy(out, m.InputSources)
	return out
}
