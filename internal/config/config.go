package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	CurrentConfigVersion  = 1
	CurrentProfileVersion = 1
	DefaultHookPort       = 17865
	DefaultLongPressMs    = 450
	DefaultDoublePressMs  = 260
	DefaultScrollStep     = 3
	DefaultPTTDelayMs     = 260
	DefaultPTTMaxHoldSec  = 60
	DefaultDoubaoSourceID = "com.bytedance.inputmethod.doubaoime"

	MaxSequenceDepth  = 4
	MaxSequenceSteps  = 16
	MaxActionDelayMs  = 5000
	MaxTriggerKeyLen  = 4
)

// KeySlotMode constants define how a physical key triggers actions.
const (
	KeyModeTapHold    = "tap_hold"
	KeyModePushToTalk = "push_to_talk"
)

// Theme constants define supported UI color themes.
const (
	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"
)

// WindowStyle constants define supported Meso-inspired macOS window backdrop styles.
const (
	WindowStyleSolid       = "solid"
	WindowStyleGlass       = "glass"
	WindowStyleTranslucent = "translucent"
)

// RoutingMode controls how Vibe Key selects which AI app receives hardware events.
type RoutingMode string

const (
	RoutingAutoFollow RoutingMode = "auto_follow"
	RoutingLocked     RoutingMode = "locked"
)

// reservedBuiltinIDs enumerates built-in target IDs that custom profiles/imports may never overwrite.
var reservedBuiltinIDs = map[string]struct{}{
	"antigravity":    {},
	"codex":          {},
	"claude-desktop": {},
	"t3-code":        {},
	"claude-code":    {},
	"cursor":         {},
	"windsurf":       {},
	"zed":            {},
	"opencode":       {},
}

// IsReservedBuiltinID reports whether id belongs to a built-in target adapter.
func IsReservedBuiltinID(id string) bool {
	_, ok := reservedBuiltinIDs[strings.ToLower(strings.TrimSpace(id))]
	return ok
}

// ActionSpec describes how a declarative action (in built-in or user-created profiles) executes.
type ActionSpec struct {
	Type     string            `json:"type"` // activate | shortcut | scroll | applescript | cli | http | url | dictation | sequence | smart_confirm | smart_cancel
	Keys     []string          `json:"keys,omitempty"`
	DeltaY   int               `json:"deltaY,omitempty"`
	Script   string            `json:"script,omitempty"`
	Command  string            `json:"command,omitempty"`
	Args     []string          `json:"args,omitempty"`
	Method   string            `json:"method,omitempty"`
	URL      string            `json:"url,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Body     string            `json:"body,omitempty"`
	TargetID string            `json:"targetId,omitempty"`
	DelayMs  int               `json:"delayMs,omitempty"`
	Steps    []ActionSpec      `json:"steps,omitempty"`
}

// KeySlotConfig binds one physical AU05 key (short, double, & long press, or push-to-talk) on a layer.
type KeySlotConfig struct {
	Label        string `json:"label"`
	Mode         string `json:"mode,omitempty"` // "tap_hold" | "push_to_talk"
	Short        string `json:"short"`
	Double       string `json:"double,omitempty"`
	Long         string `json:"long,omitempty"`
	ShortTarget  string `json:"shortTarget,omitempty"`
	DoubleTarget string `json:"doubleTarget,omitempty"`
	LongTarget   string `json:"longTarget,omitempty"`
}

// EffectiveDouble returns the bound double-press action ID for a key, or "" if disabled ("none" or empty).
func (k KeySlotConfig) EffectiveDouble() string {
	d := strings.TrimSpace(k.Double)
	if d == "" || strings.EqualFold(d, "none") {
		return ""
	}
	return d
}

// KnobConfig binds the AU05 rotary encoder (CW, CCW, Press, DoublePress, LongPress) on a layer.
type KnobConfig struct {
	CW          string `json:"cw"`
	CCW         string `json:"ccw"`
	Press       string `json:"press"`
	DoublePress string `json:"doublePress,omitempty"`
	LongPress   string `json:"longPress"`
}

// EffectiveDoublePress returns the bound double-press action ID, or "" if disabled ("none" or empty).
func (k KnobConfig) EffectiveDoublePress() string {
	dp := strings.TrimSpace(k.DoublePress)
	if dp == "" || strings.EqualFold(dp, "none") {
		return ""
	}
	return dp
}

// LayerConfig defines a complete 3-key + 1-knob mapping layer.
type LayerConfig struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Keys        []KeySlotConfig `json:"keys"`
	Knob        KnobConfig      `json:"knob"`
}

// MatchRule identifies a macOS desktop or terminal application for target matching & auto-follow.
type MatchRule struct {
	BundleIDs        []string `json:"bundleIds,omitempty"`
	ProcessNames     []string `json:"processNames,omitempty"`
	RequireProcess   string   `json:"requireProcess,omitempty"`
	WindowTitleRegex string   `json:"windowTitleRegex,omitempty"`
}

// ActivationConfig specifies whether to focus the app before dispatching keystrokes.
type ActivationConfig struct {
	ActivateBeforeAction bool `json:"activateBeforeAction"`
	DelayMs              int  `json:"delayMs,omitempty"`
}

// StatusConfig specifies how a profile detects live agent state.
type StatusConfig struct {
	Source         string            `json:"source,omitempty"` // process | http_hook | http_poll | sqlite
	HookEndpoint   string            `json:"hookEndpoint,omitempty"`
	PollURL        string            `json:"pollUrl,omitempty"`
	SQLitePath     string            `json:"sqlitePath,omitempty"`
	IdleTimeoutSec int               `json:"idleTimeoutSec,omitempty"`
	StatusMap      map[string]string `json:"statusMap,omitempty"`
}

// ProfileSpec is the user-editable JSON profile schema stored under ~/.config/vibe-key-studio/profiles/*.json.
type ProfileSpec struct {
	Version     int                   `json:"version"`
	ID          string                `json:"id"`
	Name        string                `json:"name"`
	Description string                `json:"description,omitempty"`
	Icon        string                `json:"icon,omitempty"`
	AccentColor string                `json:"accentColor,omitempty"`
	Match       MatchRule             `json:"match"`
	Activation  ActivationConfig      `json:"activation"`
	Actions     map[string]ActionSpec `json:"actions"`
	Status      StatusConfig          `json:"status,omitempty"`
	Layers      []LayerConfig         `json:"layers,omitempty"`
}

// DevicePrefs stores AU05 hardware/simulator and gesture feel preferences.
type DevicePrefs struct {
	TransportMode string `json:"transportMode"` // auto | hardware | virtual
	LongPressMs   int    `json:"longPressMs"`
	DoublePressMs int    `json:"doublePressMs,omitempty"`
	ScrollStep    int    `json:"scrollStep,omitempty"`
	NaturalScroll bool   `json:"naturalScroll,omitempty"`
	StandbySec    uint32 `json:"standbySec"`
	SleepSec      uint32 `json:"sleepSec"`
	LEDMode       uint8  `json:"ledMode"`       // 0=working, 1=always_on, 2=always_off
	LEDBrightness uint8  `json:"ledBrightness"` // 0..100
	MicNRLevel    uint8  `json:"micNrLevel"`    // 0..2
}

// PTTConfig configures Push-to-Talk (按住说话) voice input (e.g. Doubao Voice Input via Right Option).
type PTTConfig struct {
	Enabled           bool     `json:"enabled"`
	TriggerKeys       []string `json:"triggerKeys"`       // default: ["right_opt"]
	AutoFocusInput    bool     `json:"autoFocusInput"`    // default: true
	AutoSendOnRelease bool     `json:"autoSendOnRelease"` // default: false
	AutoSendDelayMs   int      `json:"autoSendDelayMs"`   // default: 260
	SwitchInputSource bool     `json:"switchInputSource"` // default: false
	InputSourceID     string   `json:"inputSourceId"`     // default: "com.bytedance.inputmethod.doubaoime"
	MaxHoldSec        int      `json:"maxHoldSec"`        // default: 60
}

// DefaultPTTConfig returns safe defaults tuned for Doubao Voice Input on macOS (Right Option).
func DefaultPTTConfig() PTTConfig {
	return PTTConfig{
		Enabled:           true,
		TriggerKeys:       []string{"right_opt"},
		AutoFocusInput:    true,
		AutoSendOnRelease: false,
		AutoSendDelayMs:   DefaultPTTDelayMs,
		SwitchInputSource: false,
		InputSourceID:     DefaultDoubaoSourceID,
		MaxHoldSec:        DefaultPTTMaxHoldSec,
	}
}

// Normalize fills in missing or out-of-range PTT fields without clobbering user boolean flags.
func (p *PTTConfig) Normalize() {
	cleanKeys := make([]string, 0, len(p.TriggerKeys))
	for _, k := range p.TriggerKeys {
		if trimmed := strings.TrimSpace(k); trimmed != "" {
			cleanKeys = append(cleanKeys, trimmed)
		}
	}
	if len(cleanKeys) == 0 {
		cleanKeys = []string{"right_opt"}
	}
	p.TriggerKeys = cleanKeys

	if p.AutoSendDelayMs <= 0 {
		p.AutoSendDelayMs = DefaultPTTDelayMs
	} else if p.AutoSendDelayMs > 5000 {
		p.AutoSendDelayMs = 5000
	}

	p.InputSourceID = strings.TrimSpace(p.InputSourceID)
	if p.InputSourceID == "" {
		p.InputSourceID = DefaultDoubaoSourceID
	}

	if p.MaxHoldSec < 5 {
		p.MaxHoldSec = DefaultPTTMaxHoldSec
	} else if p.MaxHoldSec > 300 {
		p.MaxHoldSec = 300
	}
}

// ValidateTriggerKeys validates that PTT.TriggerKeys is a valid solo modifier or key combo.
func ValidateTriggerKeys(keys []string) error {
	if len(keys) == 0 {
		return nil // Normalize backfills default right_opt
	}
	tokens := expandShortcutTokens(keys)
	if len(tokens) == 0 {
		return errors.New("ptt triggerKeys cannot be empty")
	}
	if len(tokens) > MaxTriggerKeyLen {
		return fmt.Errorf("ptt triggerKeys has too many keys (%d > %d)", len(tokens), MaxTriggerKeyLen)
	}
	norm := make([]string, 0, len(tokens))
	for _, raw := range tokens {
		n := normalizeKeyAlias(raw)
		if n == "" {
			continue
		}
		if _, ok := validHoldKeys[n]; !ok {
			return fmt.Errorf("unsupported ptt trigger key %q", raw)
		}
		norm = append(norm, n)
	}
	if len(norm) == 0 {
		return errors.New("ptt triggerKeys cannot be empty")
	}
	if len(norm) == 1 {
		return nil
	}
	// Multi-key combo: reject double-tap (same key repeated) and ensure exactly one non-modifier key.
	nonModCount := 0
	seen := make(map[string]bool, len(norm))
	for _, tok := range norm {
		if seen[tok] {
			return fmt.Errorf("duplicate key %q in ptt triggerKeys (double-tap is not supported for hold)", tok)
		}
		seen[tok] = true
		if !validModifierKeys[tok] {
			nonModCount++
		}
	}
	if nonModCount != 1 {
		return fmt.Errorf("ptt combo triggerKeys must contain exactly 1 main key with modifiers, got %v", keys)
	}
	return nil
}

func expandShortcutTokens(keys []string) []string {
	out := make([]string, 0, len(keys))
	for _, raw := range keys {
		if raw == " " {
			out = append(out, " ")
			continue
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if trimmed == "+" {
			out = append(out, "+")
			continue
		}
		// Handle trailing literal "+" like "cmd++" or "cmd+shift++" and trailing space like "cmd+ ".
		if strings.Contains(raw, "+") && len(trimmed) > 1 {
			if strings.HasSuffix(trimmed, "++") {
				prefix := strings.TrimSuffix(trimmed, "++")
				for _, part := range strings.Split(prefix, "+") {
					if p := strings.TrimSpace(part); p != "" {
						out = append(out, p)
					}
				}
				out = append(out, "+")
				continue
			}
			parts := strings.Split(raw, "+")
			for i, part := range parts {
				if part == " " && i == len(parts)-1 {
					out = append(out, " ")
					continue
				}
				if p := strings.TrimSpace(part); p != "" {
					out = append(out, p)
				}
			}
			continue
		}
		out = append(out, trimmed)
	}
	return out
}

// normalizeKeyAlias matches internal/macos.NormalizeKeyName 1:1 without importing internal/macos.
func normalizeKeyAlias(raw string) string {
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

var validModifierKeys = map[string]bool{
	"cmd": true, "left_cmd": true, "right_cmd": true,
	"ctrl": true, "left_ctrl": true, "right_ctrl": true,
	"opt": true, "left_opt": true, "right_opt": true,
	"shift": true, "left_shift": true, "right_shift": true,
	"fn": true,
}

var validHoldKeys = func() map[string]bool {
	m := make(map[string]bool, 96)
	for k := range validModifierKeys {
		m[k] = true
	}
	for c := 'a'; c <= 'z'; c++ {
		m[string(c)] = true
	}
	for c := '0'; c <= '9'; c++ {
		m[string(c)] = true
	}
	for i := 1; i <= 20; i++ {
		m[fmt.Sprintf("f%d", i)] = true
	}
	for _, k := range []string{
		"return", "tab", "space", "backspace", "forwarddelete", "escape", "capslock",
		"home", "end", "pageup", "pagedown", "left", "right", "up", "down",
		"=", "-", "]", "[", "'", ";", "\\", ",", "/", ".", "`",
	} {
		m[k] = true
	}
	return m
}()

// ValidateShortcutKeys validates and canonicalizes a user-recorded shortcut key combo.
// Returns an empty slice with nil error when keys is empty (meaning reset to built-in default).
func ValidateShortcutKeys(keys []string) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	tokens := expandShortcutTokens(keys)
	if len(tokens) == 0 {
		return nil, nil
	}
	if len(tokens) > MaxTriggerKeyLen {
		return nil, fmt.Errorf("shortcut has too many keys (%d > %d)", len(tokens), MaxTriggerKeyLen)
	}
	norm := make([]string, 0, len(tokens))
	seen := make(map[string]bool, len(tokens))
	nonModCount := 0
	for _, raw := range tokens {
		n := normalizeKeyAlias(raw)
		if n == "" {
			continue
		}
		if _, ok := validHoldKeys[n]; !ok {
			return nil, fmt.Errorf("unsupported shortcut key %q", raw)
		}
		if seen[n] {
			return nil, fmt.Errorf("duplicate key %q in shortcut", n)
		}
		seen[n] = true
		if !validModifierKeys[n] {
			nonModCount++
		}
		norm = append(norm, n)
	}
	if len(norm) == 0 {
		return nil, nil
	}
	if nonModCount != 1 {
		return nil, fmt.Errorf("shortcut must contain exactly 1 main key (plus optional modifiers), got %v", keys)
	}
	return norm, nil
}

// AppConfig is the top-level persisted configuration in config.json.
type AppConfig struct {
	Version             int                            `json:"version"`
	Theme               string                         `json:"theme"`           // "system" | "light" | "dark"
	WindowStyle         string                         `json:"windowStyle"`     // "solid" | "glass" | "translucent"
	HideDockOnClose     bool                           `json:"hideDockOnClose"` // hide Dock icon when window closes to tray
	ReducedMotion       bool                           `json:"reducedMotion"`
	ShowHUD             bool                           `json:"showHud"`
	OnboardingDismissed bool                           `json:"onboardingDismissed"`
	RoutingMode         RoutingMode                    `json:"routingMode"`
	AutoJumpOnKey       bool                           `json:"autoJumpOnKey"`
	LockedTarget        string                         `json:"lockedTarget,omitempty"`
	DisabledTargets     []string                       `json:"disabledTargets,omitempty"`
	ShortcutOverrides   map[string]map[string][]string `json:"shortcutOverrides,omitempty"`
	ActiveLayer         int                            `json:"activeLayer"`
	HookPort            int                            `json:"hookPort"`
	LaunchAtLogin       bool                           `json:"launchAtLogin"`
	Device              DevicePrefs                    `json:"device"`
	PTT                 PTTConfig                      `json:"ptt"`
	Layers              []LayerConfig                  `json:"layers"`
}

// ConfigBundle is the portable JSON export/import format containing AppConfig and all custom profiles.
type ConfigBundle struct {
	Version    int           `json:"version"`
	ExportedAt string        `json:"exportedAt,omitempty"`
	Config     AppConfig     `json:"config"`
	Profiles   []ProfileSpec `json:"profiles"`
}

// ImportBundleOptions controls security policy when importing a portable ConfigBundle.
type ImportBundleOptions struct {
	AllowUnsafeActions bool // false by default: rejects untrusted cli/applescript actions in imported bundles
	AllowExternalHTTP  bool // false by default: restricts http actions & pollUrl to loopback hosts
}

// ProfileValidationOptions controls profile validation strictness.
type ProfileValidationOptions struct {
	AllowUnsafeActions bool
	AllowExternalHTTP  bool
}

// DefaultLayers returns the 3 canonical Vibe Key layers from the architecture spec.
func DefaultLayers() []LayerConfig {
	return []LayerConfig{
		{
			ID:          "active-agent",
			Name:        "活跃 Agent",
			Description: "自动跟随当前或锁定的 AI 编程助手，一键语音、审批确认、打断与滚动",
			Keys: []KeySlotConfig{
				{Label: "按住说话 (豆包)", Mode: KeyModePushToTalk, Short: "voice_toggle", Long: "dictation"},
				{Label: "确认 / 发送", Short: "smart_confirm", Long: "focus"},
				{Label: "取消 / 新建", Short: "smart_cancel", Long: "new_chat"},
			},
			Knob: KnobConfig{
				CW:          "scroll_down",
				CCW:         "scroll_up",
				Press:       "focus",
				DoublePress: "next_session",
				LongPress:   "next_layer",
			},
		},
		{
			ID:          "app-switcher",
			Name:        "应用与会话切换",
			Description: "快速切换或锁定 Antigravity / Codex 等 AI 目标，旋转切换目标或会话",
			Keys: []KeySlotConfig{
				{Label: "Antigravity", Short: "focus", ShortTarget: "antigravity", Long: "lock_target", LongTarget: "antigravity"},
				{Label: "Codex", Short: "focus", ShortTarget: "codex", Long: "lock_target", LongTarget: "codex"},
				{Label: "快捷切换", Short: "quick_switcher", Long: "toggle_follow_mode"},
			},
			Knob: KnobConfig{
				CW:          "cycle_target",
				CCW:         "prev_target",
				Press:       "smart_confirm",
				DoublePress: "toggle_follow_mode",
				LongPress:   "next_layer",
			},
		},
		{
			ID:          "workspace",
			Name:        "工作区效率",
			Description: "控制侧边栏、终端、命令面板与 Diff 视图",
			Keys: []KeySlotConfig{
				{Label: "侧边栏", Short: "toggle_sidebar", Long: "toggle_diff"},
				{Label: "终端", Short: "toggle_terminal", Long: "toggle_mode"},
				{Label: "命令面板", Short: "command_palette", Long: "new_chat"},
			},
			Knob: KnobConfig{
				CW:          "scroll_down",
				CCW:         "scroll_up",
				Press:       "focus",
				DoublePress: "quick_switcher",
				LongPress:   "next_layer",
			},
		},
	}
}

// DefaultConfig returns a complete AppConfig populated with safe defaults.
func DefaultConfig() *AppConfig {
	return &AppConfig{
		Version:             CurrentConfigVersion,
		Theme:               ThemeSystem,
		WindowStyle:         WindowStyleSolid,
		HideDockOnClose:     false,
		ReducedMotion:       false,
		ShowHUD:             true,
		OnboardingDismissed: false,
		RoutingMode:         RoutingAutoFollow,
		AutoJumpOnKey:       false,
		LockedTarget:        "antigravity",
		ActiveLayer:         0,
		HookPort:            DefaultHookPort,
		LaunchAtLogin:       false,
		Device: DevicePrefs{
			TransportMode: "auto",
			LongPressMs:   DefaultLongPressMs,
			DoublePressMs: DefaultDoublePressMs,
			ScrollStep:    DefaultScrollStep,
			NaturalScroll: false,
			StandbySec:    300,
			SleepSec:      3600,
			LEDMode:       0,
			LEDBrightness: 80,
			MicNRLevel:    1,
		},
		PTT:    DefaultPTTConfig(),
		Layers: DefaultLayers(),
	}
}

// Normalize fills in missing defaults and clamps invalid values in place.
func (c *AppConfig) Normalize() {
	if c.Version <= 0 {
		c.Version = CurrentConfigVersion
	}
	c.Theme = NormalizeTheme(c.Theme)
	c.WindowStyle = NormalizeWindowStyle(c.WindowStyle)
	if c.RoutingMode != RoutingAutoFollow && c.RoutingMode != RoutingLocked {
		c.RoutingMode = RoutingAutoFollow
	}
	if c.HookPort <= 0 || c.HookPort > 65535 {
		c.HookPort = DefaultHookPort
	}
	if c.Device.TransportMode != "auto" && c.Device.TransportMode != "hardware" && c.Device.TransportMode != "virtual" {
		c.Device.TransportMode = "auto"
	}
	if c.Device.LongPressMs < 150 || c.Device.LongPressMs > 1500 {
		c.Device.LongPressMs = DefaultLongPressMs
	}
	if c.Device.DoublePressMs <= 0 {
		c.Device.DoublePressMs = DefaultDoublePressMs
	} else if c.Device.DoublePressMs < 150 {
		c.Device.DoublePressMs = 150
	} else if c.Device.DoublePressMs > 500 {
		c.Device.DoublePressMs = 500
	}
	if c.Device.ScrollStep <= 0 {
		c.Device.ScrollStep = DefaultScrollStep
	} else if c.Device.ScrollStep > 12 {
		c.Device.ScrollStep = 12
	}
	if c.Device.LEDMode > 2 {
		c.Device.LEDMode = 0
	}
	if c.Device.LEDBrightness > 100 {
		c.Device.LEDBrightness = 100
	}
	if c.Device.MicNRLevel > 2 {
		c.Device.MicNRLevel = 2
	}
	c.PTT.Normalize()
	if len(c.Layers) == 0 {
		c.Layers = DefaultLayers()
	}
	defaultDoublePress := map[string]string{
		"active-agent": "next_session",
		"app-switcher": "toggle_follow_mode",
		"workspace":    "quick_switcher",
	}
	for i := range c.Layers {
		for len(c.Layers[i].Keys) < 3 {
			c.Layers[i].Keys = append(c.Layers[i].Keys, KeySlotConfig{
				Label: fmt.Sprintf("Key %d", len(c.Layers[i].Keys)+1),
				Short: "focus",
			})
		}
		for k := range c.Layers[i].Keys {
			mode := strings.TrimSpace(c.Layers[i].Keys[k].Mode)
			if mode != "" && mode != KeyModeTapHold && mode != KeyModePushToTalk {
				c.Layers[i].Keys[k].Mode = KeyModeTapHold
			}
			kd := strings.TrimSpace(c.Layers[i].Keys[k].Double)
			if kd == "" || strings.EqualFold(kd, "none") {
				c.Layers[i].Keys[k].Double = "none"
			} else {
				c.Layers[i].Keys[k].Double = kd
			}
		}
		dp := strings.TrimSpace(c.Layers[i].Knob.DoublePress)
		switch {
		case strings.EqualFold(dp, "none"):
			c.Layers[i].Knob.DoublePress = "none"
		case dp == "":
			if def, ok := defaultDoublePress[strings.TrimSpace(c.Layers[i].ID)]; ok {
				c.Layers[i].Knob.DoublePress = def
			}
		default:
			c.Layers[i].Knob.DoublePress = dp
		}
	}
	if c.ActiveLayer < 0 || c.ActiveLayer >= len(c.Layers) {
		c.ActiveLayer = 0
	}
	c.DisabledTargets = normalizeDisabledTargets(c.DisabledTargets)
	c.ShortcutOverrides = normalizeShortcutOverrides(c.ShortcutOverrides)
}

func normalizeShortcutOverrides(raw map[string]map[string][]string) map[string]map[string][]string {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]map[string][]string)
	for rawTID, actions := range raw {
		tid := strings.ToLower(strings.TrimSpace(rawTID))
		if tid == "" || len(actions) == 0 {
			continue
		}
		cleanActions := make(map[string][]string)
		for rawAct, rawKeys := range actions {
			act := strings.ToLower(strings.TrimSpace(rawAct))
			if act == "" {
				continue
			}
			keys, err := ValidateShortcutKeys(rawKeys)
			if err != nil || len(keys) == 0 {
				continue
			}
			cleanActions[act] = keys
		}
		if len(cleanActions) > 0 {
			out[tid] = cleanActions
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// GetShortcutOverride returns a copy of the overridden shortcut keys for targetID+actionID, or nil if unset.
func (c *AppConfig) GetShortcutOverride(targetID, actionID string) []string {
	if c == nil || len(c.ShortcutOverrides) == 0 {
		return nil
	}
	tid := strings.ToLower(strings.TrimSpace(targetID))
	act := strings.ToLower(strings.TrimSpace(actionID))
	actions, ok := c.ShortcutOverrides[tid]
	if !ok {
		return nil
	}
	keys, ok := actions[act]
	if !ok || len(keys) == 0 {
		return nil
	}
	return append([]string(nil), keys...)
}

// SetShortcutOverride sets (or clears when keys is empty) a per-app shortcut override.
func (c *AppConfig) SetShortcutOverride(targetID, actionID string, keys []string) error {
	if c == nil {
		return errors.New("config is nil")
	}
	tid := strings.ToLower(strings.TrimSpace(targetID))
	act := strings.ToLower(strings.TrimSpace(actionID))
	if tid == "" || act == "" {
		return errors.New("targetId and actionId are required")
	}
	normKeys, err := ValidateShortcutKeys(keys)
	if err != nil {
		return err
	}
	if len(normKeys) == 0 {
		if c.ShortcutOverrides != nil {
			if actions, ok := c.ShortcutOverrides[tid]; ok {
				delete(actions, act)
				if len(actions) == 0 {
					delete(c.ShortcutOverrides, tid)
				}
			}
			if len(c.ShortcutOverrides) == 0 {
				c.ShortcutOverrides = nil
			}
		}
		return nil
	}
	if c.ShortcutOverrides == nil {
		c.ShortcutOverrides = make(map[string]map[string][]string)
	}
	if c.ShortcutOverrides[tid] == nil {
		c.ShortcutOverrides[tid] = make(map[string][]string)
	}
	c.ShortcutOverrides[tid][act] = normKeys
	return nil
}

// ResetShortcutOverrides clears all shortcut overrides for targetID.
func (c *AppConfig) ResetShortcutOverrides(targetID string) {
	if c == nil || c.ShortcutOverrides == nil {
		return
	}
	tid := strings.ToLower(strings.TrimSpace(targetID))
	delete(c.ShortcutOverrides, tid)
	if len(c.ShortcutOverrides) == 0 {
		c.ShortcutOverrides = nil
	}
}

// OverriddenActionIDs returns a sorted list of action IDs currently overridden for targetID.
func (c *AppConfig) OverriddenActionIDs(targetID string) []string {
	if c == nil || len(c.ShortcutOverrides) == 0 {
		return nil
	}
	tid := strings.ToLower(strings.TrimSpace(targetID))
	actions := c.ShortcutOverrides[tid]
	if len(actions) == 0 {
		return nil
	}
	out := make([]string, 0, len(actions))
	for act, keys := range actions {
		if len(keys) > 0 {
			out = append(out, act)
		}
	}
	sort.Strings(out)
	return out
}

func normalizeDisabledTargets(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		norm := strings.ToLower(strings.TrimSpace(raw))
		if norm != "" {
			seen[norm] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// IsTargetEnabled reports whether target id is enabled (empty DisabledTargets means all enabled).
func (c *AppConfig) IsTargetEnabled(id string) bool {
	if c == nil {
		return true
	}
	norm := strings.ToLower(strings.TrimSpace(id))
	if norm == "" {
		return true
	}
	for _, disabled := range c.DisabledTargets {
		if strings.EqualFold(strings.TrimSpace(disabled), norm) {
			return false
		}
	}
	return true
}

// SetTargetEnabled enables or disables a target ID in AppConfig.DisabledTargets (sorted & deduped).
func (c *AppConfig) SetTargetEnabled(id string, enabled bool) {
	if c == nil {
		return
	}
	norm := strings.ToLower(strings.TrimSpace(id))
	if norm == "" {
		return
	}
	seen := make(map[string]struct{}, len(c.DisabledTargets)+1)
	for _, raw := range c.DisabledTargets {
		if n := strings.ToLower(strings.TrimSpace(raw)); n != "" {
			seen[n] = struct{}{}
		}
	}
	if enabled {
		delete(seen, norm)
	} else {
		seen[norm] = struct{}{}
	}
	if len(seen) == 0 {
		c.DisabledTargets = nil
		return
	}
	out := make([]string, 0, len(seen))
	for item := range seen {
		out = append(out, item)
	}
	sort.Strings(out)
	c.DisabledTargets = out
}

// NormalizeTheme clamps unknown or empty theme values to "system".
func NormalizeTheme(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ThemeLight:
		return ThemeLight
	case ThemeDark:
		return ThemeDark
	default:
		return ThemeSystem
	}
}

// NormalizeWindowStyle clamps unknown or empty window style values to "solid".
func NormalizeWindowStyle(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case WindowStyleGlass:
		return WindowStyleGlass
	case WindowStyleTranslucent:
		return WindowStyleTranslucent
	default:
		return WindowStyleSolid
	}
}

// Clone returns a fast, allocation-minimal deep copy of AppConfig (zero JSON reflection).
func (c *AppConfig) Clone() *AppConfig {
	if c == nil {
		return DefaultConfig()
	}
	out := *c
	if len(c.DisabledTargets) > 0 {
		out.DisabledTargets = make([]string, len(c.DisabledTargets))
		copy(out.DisabledTargets, c.DisabledTargets)
	} else {
		out.DisabledTargets = nil
	}
	if len(c.ShortcutOverrides) > 0 {
		out.ShortcutOverrides = make(map[string]map[string][]string, len(c.ShortcutOverrides))
		for tid, acts := range c.ShortcutOverrides {
			if len(acts) == 0 {
				continue
			}
			inner := make(map[string][]string, len(acts))
			for aid, keys := range acts {
				if len(keys) > 0 {
					kc := make([]string, len(keys))
					copy(kc, keys)
					inner[aid] = kc
				}
			}
			if len(inner) > 0 {
				out.ShortcutOverrides[tid] = inner
			}
		}
	} else {
		out.ShortcutOverrides = nil
	}
	if len(c.PTT.TriggerKeys) > 0 {
		out.PTT.TriggerKeys = make([]string, len(c.PTT.TriggerKeys))
		copy(out.PTT.TriggerKeys, c.PTT.TriggerKeys)
	} else {
		out.PTT.TriggerKeys = nil
	}
	if len(c.Layers) > 0 {
		out.Layers = make([]LayerConfig, len(c.Layers))
		for i, l := range c.Layers {
			lc := l
			if len(l.Keys) > 0 {
				lc.Keys = make([]KeySlotConfig, len(l.Keys))
				copy(lc.Keys, l.Keys)
			} else {
				lc.Keys = nil
			}
			out.Layers[i] = lc
		}
	} else {
		out.Layers = nil
	}
	return &out
}

// CloneActionSpec returns a fast direct deep copy of an ActionSpec (zero JSON reflection).
func CloneActionSpec(a ActionSpec) ActionSpec {
	out := a
	if len(a.Keys) > 0 {
		out.Keys = make([]string, len(a.Keys))
		copy(out.Keys, a.Keys)
	}
	if len(a.Args) > 0 {
		out.Args = make([]string, len(a.Args))
		copy(out.Args, a.Args)
	}
	if len(a.Headers) > 0 {
		out.Headers = make(map[string]string, len(a.Headers))
		for k, v := range a.Headers {
			out.Headers[k] = v
		}
	}
	if len(a.Steps) > 0 {
		out.Steps = make([]ActionSpec, len(a.Steps))
		for i, s := range a.Steps {
			out.Steps[i] = CloneActionSpec(s)
		}
	}
	return out
}

// CloneProfileSpec returns a fast direct deep copy of a ProfileSpec (zero JSON reflection).
func CloneProfileSpec(spec ProfileSpec) *ProfileSpec {
	out := spec
	if len(spec.Match.BundleIDs) > 0 {
		out.Match.BundleIDs = make([]string, len(spec.Match.BundleIDs))
		copy(out.Match.BundleIDs, spec.Match.BundleIDs)
	}
	if len(spec.Match.ProcessNames) > 0 {
		out.Match.ProcessNames = make([]string, len(spec.Match.ProcessNames))
		copy(out.Match.ProcessNames, spec.Match.ProcessNames)
	}
	if len(spec.Actions) > 0 {
		out.Actions = make(map[string]ActionSpec, len(spec.Actions))
		for k, v := range spec.Actions {
			out.Actions[k] = CloneActionSpec(v)
		}
	}
	if len(spec.Status.StatusMap) > 0 {
		out.Status.StatusMap = make(map[string]string, len(spec.Status.StatusMap))
		for k, v := range spec.Status.StatusMap {
			out.Status.StatusMap[k] = v
		}
	}
	if len(spec.Layers) > 0 {
		out.Layers = make([]LayerConfig, len(spec.Layers))
		for i, l := range spec.Layers {
			lc := l
			if len(l.Keys) > 0 {
				lc.Keys = make([]KeySlotConfig, len(l.Keys))
				copy(lc.Keys, l.Keys)
			}
			out.Layers[i] = lc
		}
	}
	return &out
}

var (
	validProfileIDRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	validAccentColorRe = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
	validURLSchemeRe   = regexp.MustCompile(`^[a-z][a-z0-9+.-]{1,31}$`)
)

var blockedURLSchemes = map[string]bool{
	"file":        true,
	"smb":         true,
	"cifs":        true,
	"ssh":         true,
	"sftp":        true,
	"ftp":         true,
	"afp":         true,
	"nfs":         true,
	"telnet":      true,
	"javascript":  true,
	"vbscript":    true,
	"data":        true,
	"applescript": true,
	"terminal":    true,
	"vnc":         true,
	"rdp":         true,
	"x-man-page":  true,
}

// NormalizeProfileID turns an arbitrary label or ID into a filesystem-safe slug.
// If ASCII stripping yields "" for a non-empty string (e.g. Chinese app names like "豆包"),
// it falls back to a deterministic "custom-<sha256[:8]>" slug.
func NormalizeProfileID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if ascii := asciiSlug(trimmed); ascii != "" {
		return ascii
	}
	sum := sha256.Sum256([]byte(trimmed))
	return fmt.Sprintf("custom-%x", sum[:4])
}

func asciiSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_':
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == ' ' || r == '.' || r == '/':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

func deriveProfileID(name string, bundleIDs []string) string {
	if slug := asciiSlug(name); slug != "" {
		if IsReservedBuiltinID(slug) {
			return "custom-" + slug
		}
		return slug
	}
	for _, bid := range bundleIDs {
		if slug := asciiSlug(bid); slug != "" {
			if IsReservedBuiltinID(slug) {
				return "custom-" + slug
			}
			return slug
		}
	}
	return NormalizeProfileID(name)
}

// ValidateProfile validates and normalizes a local custom ProfileSpec.
// Local profiles allow cli/applescript actions while still blocking reserved IDs,
// dangerous URL schemes, non-loopback HTTP SSRF, invalid colors, and unbounded sequences.
func ValidateProfile(p *ProfileSpec) error {
	return ValidateProfileWithOptions(p, ProfileValidationOptions{
		AllowUnsafeActions: true,
		AllowExternalHTTP:  false,
	})
}

// ValidateProfileWithOptions validates and normalizes a ProfileSpec under explicit security options.
func ValidateProfileWithOptions(p *ProfileSpec, opts ProfileValidationOptions) error {
	if p == nil {
		return errors.New("profile is nil")
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return errors.New("profile name is required")
	}
	p.ID = strings.TrimSpace(strings.ToLower(p.ID))
	if p.ID == "" {
		p.ID = deriveProfileID(p.Name, p.Match.BundleIDs)
	}
	if !validProfileIDRe.MatchString(p.ID) {
		return fmt.Errorf("invalid profile id %q: must match %s", p.ID, validProfileIDRe.String())
	}
	if IsReservedBuiltinID(p.ID) {
		return fmt.Errorf("profile id %q is reserved for a built-in target", p.ID)
	}
	if p.Version <= 0 {
		p.Version = CurrentProfileVersion
	}
	if p.Icon == "" {
		p.Icon = "sparkles"
	}
	p.AccentColor = strings.TrimSpace(p.AccentColor)
	if p.AccentColor == "" {
		p.AccentColor = "#6366F1"
	} else if !validAccentColorRe.MatchString(p.AccentColor) {
		return fmt.Errorf("invalid accentColor %q: must be #RGB or #RRGGBB hex", p.AccentColor)
	}
	if strings.TrimSpace(p.Match.WindowTitleRegex) != "" {
		if _, err := regexp.Compile(p.Match.WindowTitleRegex); err != nil {
			return fmt.Errorf("invalid windowTitleRegex %q: %w", p.Match.WindowTitleRegex, err)
		}
	}
	if p.Actions == nil {
		p.Actions = map[string]ActionSpec{}
	}
	if _, hasFocus := p.Actions["focus"]; !hasFocus {
		p.Actions["focus"] = ActionSpec{Type: "activate"}
	}
	for name, spec := range p.Actions {
		if err := validateActionSpec(name, spec, 0, opts); err != nil {
			return err
		}
	}
	if p.Activation.DelayMs < 0 {
		p.Activation.DelayMs = 0
	} else if p.Activation.DelayMs > MaxActionDelayMs {
		p.Activation.DelayMs = MaxActionDelayMs
	}
	if p.Status.Source == "" {
		p.Status.Source = "process"
	}
	if p.Status.HookEndpoint == "" {
		p.Status.HookEndpoint = "/v1/hook/" + p.ID
	}
	if strings.TrimSpace(p.Status.PollURL) != "" {
		if err := validateHTTPURL(p.Status.PollURL, opts.AllowExternalHTTP); err != nil {
			return fmt.Errorf("invalid status.pollUrl: %w", err)
		}
	}
	if p.Status.IdleTimeoutSec <= 0 {
		p.Status.IdleTimeoutSec = 300
	}
	return nil
}

func validateActionSpec(name string, spec ActionSpec, depth int, opts ProfileValidationOptions) error {
	if depth > MaxSequenceDepth {
		return fmt.Errorf("action %q exceeds max sequence depth (%d)", name, MaxSequenceDepth)
	}
	if spec.DelayMs < 0 || spec.DelayMs > MaxActionDelayMs {
		return fmt.Errorf("action %q delayMs %d out of range [0, %d]", name, spec.DelayMs, MaxActionDelayMs)
	}

	kind := strings.ToLower(strings.TrimSpace(spec.Type))
	switch kind {
	case "activate", "dictation", "smart_confirm", "smart_cancel", "scroll":
		return nil

	case "shortcut":
		if len(spec.Keys) == 0 {
			return fmt.Errorf("shortcut action %q has empty keys", name)
		}
		return nil

	case "url":
		if err := validateActionURL(spec.URL); err != nil {
			return fmt.Errorf("url action %q: %w", name, err)
		}
		return nil

	case "http":
		if err := validateHTTPURL(spec.URL, opts.AllowExternalHTTP); err != nil {
			return fmt.Errorf("http action %q: %w", name, err)
		}
		return nil

	case "cli":
		if !opts.AllowUnsafeActions {
			return fmt.Errorf("untrusted cli action %q rejected during import (AllowUnsafeActions=false)", name)
		}
		if strings.TrimSpace(spec.Command) == "" {
			return fmt.Errorf("cli action %q has empty command", name)
		}
		return nil

	case "applescript":
		if !opts.AllowUnsafeActions {
			return fmt.Errorf("untrusted applescript action %q rejected during import (AllowUnsafeActions=false)", name)
		}
		if strings.TrimSpace(spec.Script) == "" {
			return fmt.Errorf("applescript action %q has empty script", name)
		}
		return nil

	case "sequence":
		if len(spec.Steps) == 0 {
			return fmt.Errorf("sequence action %q has no steps", name)
		}
		if len(spec.Steps) > MaxSequenceSteps {
			return fmt.Errorf("sequence action %q exceeds max steps (%d > %d)", name, len(spec.Steps), MaxSequenceSteps)
		}
		for i, step := range spec.Steps {
			if err := validateActionSpec(fmt.Sprintf("%s[%d]", name, i), step, depth+1, opts); err != nil {
				return err
			}
		}
		return nil

	default:
		return fmt.Errorf("action %q has unsupported type %q", name, spec.Type)
	}
}

func validateActionURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("url is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("parse url: %w", err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme == "" || !validURLSchemeRe.MatchString(scheme) {
		return fmt.Errorf("invalid url scheme %q", u.Scheme)
	}
	if blockedURLSchemes[scheme] {
		return fmt.Errorf("blocked url scheme %q", scheme)
	}
	return nil
}

func validateHTTPURL(raw string, allowExternal bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("http url is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("parse http url: %w", err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("http url must use http or https scheme, got %q", u.Scheme)
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return errors.New("http url missing host")
	}
	if !allowExternal && !IsLoopbackHost(host) {
		return fmt.Errorf("non-loopback http host %q is not allowed", host)
	}
	return nil
}

// IsLoopbackHost reports whether host resolves syntactically to a loopback address (localhost, 127.0.0.0/8, ::1).
func IsLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// DefaultBaseDir returns ~/.config/vibe-key-studio.
func DefaultBaseDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return filepath.Join(home, ".config", "vibe-key-studio"), nil
}

// Store persists AppConfig and custom ProfileSpec files on disk.
type Store struct {
	mu      sync.Mutex
	baseDir string
}

// NewStore creates a Store rooted at baseDir (or DefaultBaseDir if empty).
func NewStore(baseDir string) (*Store, error) {
	if strings.TrimSpace(baseDir) == "" {
		var err error
		baseDir, err = DefaultBaseDir()
		if err != nil {
			return nil, err
		}
	}
	return &Store{baseDir: baseDir}, nil
}

// BaseDir returns the root directory of the store.
func (s *Store) BaseDir() string {
	return s.baseDir
}

// ConfigPath returns the path to config.json.
func (s *Store) ConfigPath() string {
	return filepath.Join(s.baseDir, "config.json")
}

// ProfilesDir returns the path to the custom profiles directory.
func (s *Store) ProfilesDir() string {
	return filepath.Join(s.baseDir, "profiles")
}

// Load reads config.json, returning DefaultConfig if the file does not exist yet.
func (s *Store) Load() (*AppConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.ConfigPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultConfig(), nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	cfg := DefaultConfig()
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", s.ConfigPath(), err)
	}
	cfg.Normalize()
	return cfg, nil
}

// Save atomically persists cfg to config.json with owner-only permissions (0700 dir / 0600 file).
func (s *Store) Save(cfg *AppConfig) error {
	if cfg == nil {
		return errors.New("config is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	copyCfg := cfg.Clone()
	copyCfg.Normalize()

	if err := os.MkdirAll(s.baseDir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(copyCfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')
	return writeFileAtomic(s.ConfigPath(), data, 0o600)
}

// ListProfiles loads all valid custom profiles from profiles/*.json sorted by ID.
// Corrupt JSON files, invalid profiles, or filename/ID mismatches are isolated and
// skipped with a warning log instead of crashing app startup.
func (s *Store) ListProfiles() ([]ProfileSpec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.ProfilesDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []ProfileSpec{}, nil
		}
		return nil, fmt.Errorf("read profiles dir: %w", err)
	}

	profiles := make([]ProfileSpec, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		fullPath := filepath.Join(s.ProfilesDir(), entry.Name())
		data, err := os.ReadFile(fullPath)
		if err != nil {
			log.Printf("config: skipping unreadable profile %s: %v", entry.Name(), err)
			continue
		}
		var p ProfileSpec
		if err := json.Unmarshal(data, &p); err != nil {
			log.Printf("config: skipping corrupt profile %s: %v", entry.Name(), err)
			continue
		}
		if err := ValidateProfile(&p); err != nil {
			log.Printf("config: skipping invalid profile %s: %v", entry.Name(), err)
			continue
		}
		expectedName := p.ID + ".json"
		if entry.Name() != expectedName {
			log.Printf("config: skipping profile %s: filename does not match profile id %q", entry.Name(), p.ID)
			continue
		}
		profiles = append(profiles, p)
	}
	sort.Slice(profiles, func(i, j int) bool {
		return profiles[i].ID < profiles[j].ID
	})
	return profiles, nil
}

// GetProfile loads a single custom profile by ID.
func (s *Store) GetProfile(id string) (*ProfileSpec, error) {
	id = strings.TrimSpace(strings.ToLower(id))
	if !validProfileIDRe.MatchString(id) {
		return nil, fmt.Errorf("invalid profile id %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	fullPath := filepath.Join(s.ProfilesDir(), id+".json")
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, err
	}
	var p ProfileSpec
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("parse profile %s: %w", id, err)
	}
	if err := ValidateProfile(&p); err != nil {
		return nil, err
	}
	if p.ID != id {
		return nil, fmt.Errorf("profile file %s.json contains mismatched id %q", id, p.ID)
	}
	return &p, nil
}

// SaveProfile validates and atomically persists a custom profile with owner-only permissions.
func (s *Store) SaveProfile(p ProfileSpec) (ProfileSpec, error) {
	if err := ValidateProfile(&p); err != nil {
		return ProfileSpec{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.ProfilesDir(), 0o700); err != nil {
		return ProfileSpec{}, fmt.Errorf("create profiles dir: %w", err)
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return ProfileSpec{}, fmt.Errorf("marshal profile %s: %w", p.ID, err)
	}
	data = append(data, '\n')
	fullPath := filepath.Join(s.ProfilesDir(), p.ID+".json")
	if err := writeFileAtomic(fullPath, data, 0o600); err != nil {
		return ProfileSpec{}, err
	}
	return p, nil
}

// DeleteProfile removes a custom profile JSON file by ID.
func (s *Store) DeleteProfile(id string) error {
	id = strings.TrimSpace(strings.ToLower(id))
	if !validProfileIDRe.MatchString(id) {
		return fmt.Errorf("invalid profile id %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	fullPath := filepath.Join(s.ProfilesDir(), id+".json")
	err := os.Remove(fullPath)
	if errors.Is(err, os.ErrNotExist) {
		return os.ErrNotExist
	}
	return err
}

// ExportBundle serializes the full AppConfig and all custom ProfileSpecs into portable JSON.
func (s *Store) ExportBundle() ([]byte, error) {
	cfg, err := s.Load()
	if err != nil {
		return nil, fmt.Errorf("load config for export: %w", err)
	}
	profiles, err := s.ListProfiles()
	if err != nil {
		return nil, fmt.Errorf("list profiles for export: %w", err)
	}
	if profiles == nil {
		profiles = []ProfileSpec{}
	}
	bundle := ConfigBundle{
		Version:    CurrentConfigVersion,
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
		Config:     *cfg,
		Profiles:   profiles,
	}
	data, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config bundle: %w", err)
	}
	return append(data, '\n'), nil
}

// ImportBundle validates and imports a portable JSON ConfigBundle using secure defaults
// (rejecting untrusted cli/applescript actions and non-loopback HTTP URLs).
func (s *Store) ImportBundle(data []byte) (AppConfig, error) {
	return s.ImportBundleWithOptions(data, ImportBundleOptions{
		AllowUnsafeActions: false,
		AllowExternalHTTP:  false,
	})
}

// ImportBundleWithOptions validates a portable JSON ConfigBundle before atomically persisting
// AppConfig and custom ProfileSpecs. On any validation error, existing on-disk files remain untouched.
func (s *Store) ImportBundleWithOptions(data []byte, opts ImportBundleOptions) (AppConfig, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return AppConfig{}, errors.New("import bundle is empty")
	}

	// Pre-populate defaults so omitted optional fields (like showHud or ptt) backfill cleanly.
	bundle := ConfigBundle{
		Config: *DefaultConfig(),
	}
	if err := json.Unmarshal([]byte(trimmed), &bundle); err != nil {
		return AppConfig{}, fmt.Errorf("parse config bundle: %w", err)
	}
	if bundle.Version < 1 || bundle.Version > CurrentConfigVersion {
		return AppConfig{}, fmt.Errorf("unsupported bundle version %d", bundle.Version)
	}
	if err := ValidateTriggerKeys(bundle.Config.PTT.TriggerKeys); err != nil {
		return AppConfig{}, fmt.Errorf("invalid ptt config: %w", err)
	}
	bundle.Config.Normalize()

	profOpts := ProfileValidationOptions{
		AllowUnsafeActions: opts.AllowUnsafeActions,
		AllowExternalHTTP:  opts.AllowExternalHTTP,
	}

	// Validate every custom profile strictly before writing anything to disk.
	seenIDs := make(map[string]struct{}, len(bundle.Profiles))
	validated := make([]ProfileSpec, 0, len(bundle.Profiles))
	for i := range bundle.Profiles {
		p := bundle.Profiles[i]
		if err := ValidateProfileWithOptions(&p, profOpts); err != nil {
			return AppConfig{}, fmt.Errorf("invalid profile[%d]: %w", i, err)
		}
		if _, dup := seenIDs[p.ID]; dup {
			return AppConfig{}, fmt.Errorf("duplicate profile id %q in bundle", p.ID)
		}
		seenIDs[p.ID] = struct{}{}
		validated = append(validated, p)
	}

	// All validation passed — persist config and profiles atomically under lock.
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.baseDir, 0o700); err != nil {
		return AppConfig{}, fmt.Errorf("create config dir: %w", err)
	}
	cfgBytes, err := json.MarshalIndent(&bundle.Config, "", "  ")
	if err != nil {
		return AppConfig{}, fmt.Errorf("marshal imported config: %w", err)
	}
	cfgBytes = append(cfgBytes, '\n')
	if err := writeFileAtomic(s.ConfigPath(), cfgBytes, 0o600); err != nil {
		return AppConfig{}, err
	}

	if bundle.Profiles != nil {
		if err := os.MkdirAll(s.ProfilesDir(), 0o700); err != nil {
			return AppConfig{}, fmt.Errorf("create profiles dir: %w", err)
		}
		for _, p := range validated {
			pBytes, err := json.MarshalIndent(p, "", "  ")
			if err != nil {
				return AppConfig{}, fmt.Errorf("marshal imported profile %s: %w", p.ID, err)
			}
			pBytes = append(pBytes, '\n')
			if err := writeFileAtomic(filepath.Join(s.ProfilesDir(), p.ID+".json"), pBytes, 0o600); err != nil {
				return AppConfig{}, err
			}
		}
		// Remove stale custom profiles not present in the imported snapshot.
		if entries, err := os.ReadDir(s.ProfilesDir()); err == nil {
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
					continue
				}
				existingID := strings.TrimSuffix(entry.Name(), ".json")
				if _, keep := seenIDs[existingID]; !keep {
					_ = os.Remove(filepath.Join(s.ProfilesDir(), entry.Name()))
				}
			}
		}
	}

	return bundle.Config, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	cleanup = false
	return nil
}
