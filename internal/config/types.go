package config

import "strings"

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

	MaxSequenceDepth = 4
	MaxSequenceSteps = 16
	MaxActionDelayMs = 5000
	MaxTriggerKeyLen = 4
)

// 物理按键槽位触发模式常量。
const (
	KeyModeTapHold    = "tap_hold"
	KeyModePushToTalk = "push_to_talk"
)

// 界面主题模式常量。
const (
	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"
)

// macOS 窗口材质背景样式常量。
const (
	WindowStyleSolid       = "solid"
	WindowStyleGlass       = "glass"
	WindowStyleTranslucent = "translucent"
)

// RoutingMode 控制硬件事件路由至目标 AI 应用的策略。
type RoutingMode string

const (
	RoutingAutoFollow RoutingMode = "auto_follow"
	RoutingLocked     RoutingMode = "locked"
)

// reservedBuiltinIDs 记录内置目标适配器保留 ID，禁止被自定义或导入配置覆盖。
var reservedBuiltinIDs = map[string]struct{}{
	"antigravity":    {},
	"codex":          {},
	"workbuddy":      {},
	"claude-desktop": {},
	"t3-code":        {},
	"claude-code":    {},
	"cursor":         {},
	"windsurf":       {},
	"zed":            {},
	"opencode":       {},
}

// IsReservedBuiltinID 判断目标 ID 是否属于内置适配器保留名称。
func IsReservedBuiltinID(id string) bool {
	_, ok := reservedBuiltinIDs[strings.ToLower(strings.TrimSpace(id))]
	return ok
}

// ActionSpec 描述内置或自定义应用配置中的声明式动作执行方式。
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

// KeySlotConfig 绑定单个 AU05 物理按键在某一层上的短按、双击、长按或按住说话动作。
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

// EffectiveDouble 返回按键生效的双击动作 ID，若为 none 或空字符串则返回空。
func (k KeySlotConfig) EffectiveDouble() string {
	d := strings.TrimSpace(k.Double)
	if d == "" || strings.EqualFold(d, "none") {
		return ""
	}
	return d
}

// KnobConfig 绑定 AU05 旋钮在某一层上的正转、反转、短按、双击与长按动作。
type KnobConfig struct {
	CW          string `json:"cw"`
	CCW         string `json:"ccw"`
	Press       string `json:"press"`
	DoublePress string `json:"doublePress,omitempty"`
	LongPress   string `json:"longPress"`
}

// EffectiveDoublePress 返回旋钮生效的双击动作 ID，若为 none 或空字符串则返回空。
func (k KnobConfig) EffectiveDoublePress() string {
	dp := strings.TrimSpace(k.DoublePress)
	if dp == "" || strings.EqualFold(dp, "none") {
		return ""
	}
	return dp
}

// LayerConfig 定义完整的一层 3 按键 + 1 旋钮键位映射。
type LayerConfig struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Keys        []KeySlotConfig `json:"keys"`
	Knob        KnobConfig      `json:"knob"`
}

// MatchRule 用于识别与自动跟随目标 macOS 桌面或终端应用。
type MatchRule struct {
	BundleIDs        []string `json:"bundleIds,omitempty"`
	ProcessNames     []string `json:"processNames,omitempty"`
	RequireProcess   string   `json:"requireProcess,omitempty"`
	WindowTitleRegex string   `json:"windowTitleRegex,omitempty"`
}

// ActivationConfig 定义执行动作前是否激活目标应用及激活等待延迟。
type ActivationConfig struct {
	ActivateBeforeAction bool `json:"activateBeforeAction"`
	DelayMs              int  `json:"delayMs,omitempty"`
}

// StatusConfig 定义目标应用的实时状态采集来源与超时参数。
type StatusConfig struct {
	Source         string            `json:"source,omitempty"` // process | http_hook | http_poll | sqlite
	HookEndpoint   string            `json:"hookEndpoint,omitempty"`
	PollURL        string            `json:"pollUrl,omitempty"`
	SQLitePath     string            `json:"sqlitePath,omitempty"`
	IdleTimeoutSec int               `json:"idleTimeoutSec,omitempty"`
	StatusMap      map[string]string `json:"statusMap,omitempty"`
}

// ProfileSpec 表示持久化在 profiles/*.json 中的声明式目标应用配置。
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

// DevicePrefs 存储 AU05 硬件参数与手势触感偏好。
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

// PTTConfig 配置按住说话语音输入（如豆包输入法右 Option 触发）。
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

// AppConfig 是持久化于 config.json 的顶层应用配置结构。
type AppConfig struct {
	Version             int                            `json:"version"`
	Theme               string                         `json:"theme"`           // "system" | "light" | "dark"
	WindowStyle         string                         `json:"windowStyle"`     // "solid" | "glass" | "translucent"
	HideDockOnClose     bool                           `json:"hideDockOnClose"` // 关闭窗口隐藏到托盘时是否隐藏 Dock 图标
	ReducedMotion       bool                           `json:"reducedMotion"`
	ShowHUD             bool                           `json:"showHud"`
	OnboardingDismissed bool                           `json:"onboardingDismissed"`
	RoutingMode         RoutingMode                    `json:"routingMode"`
	AutoJumpOnKey       bool                           `json:"autoJumpOnKey"`
	LockedTarget        string                         `json:"lockedTarget,omitempty"`
	DisabledTargets     []string                       `json:"disabledTargets,omitempty"`
	ShortcutOverrides   map[string]map[string][]string `json:"shortcutOverrides,omitempty"`
	ActiveLayer         int                            `json:"activeLayer"`
	KeymapPreset        string                         `json:"keymapPreset,omitempty"`
	HookPort            int                            `json:"hookPort"`
	LaunchAtLogin       bool                           `json:"launchAtLogin"`
	Device              DevicePrefs                    `json:"device"`
	PTT                 PTTConfig                      `json:"ptt"`
	Layers              []LayerConfig                  `json:"layers"`
}

// ConfigBundle 是可移植的 JSON 导入导出包结构，包含主配置与自定义应用列表。
type ConfigBundle struct {
	Version    int           `json:"version"`
	ExportedAt string        `json:"exportedAt,omitempty"`
	Config     AppConfig     `json:"config"`
	Profiles   []ProfileSpec `json:"profiles"`
}

// ImportBundleOptions 控制导入外部配置包时的安全校验策略。
type ImportBundleOptions struct {
	AllowUnsafeActions bool // 默认 false：拒绝未受信任的 cli/applescript 动作
	AllowExternalHTTP  bool // 默认 false：仅允许回环地址的 HTTP 请求与状态轮询
}

// ProfileValidationOptions 控制 ProfileSpec 校验时的安全边界选项。
type ProfileValidationOptions struct {
	AllowUnsafeActions bool
	AllowExternalHTTP  bool
}

// Clone 返回 AppConfig 的零 JSON 反射深拷贝，避免高频快照构建时的序列化开销。
func (c *AppConfig) Clone() *AppConfig {
	// Step 1: 空指针回退到默认配置，并复制顶层值字段。
	if c == nil {
		return DefaultConfig()
	}
	out := *c

	// Step 2: 逐一深拷贝所有切片与嵌套映射字段。
	out.DisabledTargets = cloneStringSlice(c.DisabledTargets)
	out.ShortcutOverrides = cloneShortcutOverrides(c.ShortcutOverrides)
	out.PTT.TriggerKeys = cloneStringSlice(c.PTT.TriggerKeys)
	out.Layers = cloneLayers(c.Layers)
	return &out
}

// CloneActionSpec 返回 ActionSpec 的直接深拷贝（零 JSON 反射）。
func CloneActionSpec(a ActionSpec) ActionSpec {
	// Step 1: 复制基础值字段并深拷贝切片与请求头映射。
	out := a
	out.Keys = cloneStringSlice(a.Keys)
	out.Args = cloneStringSlice(a.Args)
	out.Headers = cloneStringMap(a.Headers)

	// Step 2: 递归深拷贝复合序列步骤切片。
	if len(a.Steps) > 0 {
		out.Steps = make([]ActionSpec, len(a.Steps))
		for i, s := range a.Steps {
			out.Steps[i] = CloneActionSpec(s)
		}
	} else {
		out.Steps = nil
	}
	return out
}

// CloneProfileSpec 返回 ProfileSpec 的直接深拷贝（零 JSON 反射）。
func CloneProfileSpec(spec ProfileSpec) *ProfileSpec {
	// Step 1: 复制标量字段并深拷贝应用匹配规则切片。
	out := spec
	out.Match.BundleIDs = cloneStringSlice(spec.Match.BundleIDs)
	out.Match.ProcessNames = cloneStringSlice(spec.Match.ProcessNames)

	// Step 2: 深拷贝动作映射、状态映射及自定义键位层。
	if len(spec.Actions) > 0 {
		out.Actions = make(map[string]ActionSpec, len(spec.Actions))
		for k, v := range spec.Actions {
			out.Actions[k] = CloneActionSpec(v)
		}
	} else {
		out.Actions = nil
	}
	out.Status.StatusMap = cloneStringMap(spec.Status.StatusMap)
	out.Layers = cloneLayers(spec.Layers)
	return &out
}

// cloneStringSlice 返回字符串切片副本，空切片统一返回 nil。
func cloneStringSlice(src []string) []string {
	if len(src) == 0 {
		return nil
	}
	dst := make([]string, len(src))
	copy(dst, src)
	return dst
}

// cloneStringMap 返回字符串键值映射副本，空映射统一返回 nil。
func cloneStringMap(src map[string]string) map[string]string {
	// Step 1: 空映射直接返回 nil，非空时逐键值复制。
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// cloneShortcutOverrides 深拷贝按应用与动作组织的快捷键覆盖嵌套映射。
func cloneShortcutOverrides(src map[string]map[string][]string) map[string]map[string][]string {
	// Step 1: 空映射直接返回 nil 减少内存分配。
	if len(src) == 0 {
		return nil
	}
	// Step 2: 逐层复制每个目标应用及其有效动作的快捷键切片。
	out := make(map[string]map[string][]string, len(src))
	for tid, acts := range src {
		if len(acts) == 0 {
			continue
		}
		inner := make(map[string][]string, len(acts))
		for aid, keys := range acts {
			if len(keys) > 0 {
				inner[aid] = cloneStringSlice(keys)
			}
		}
		if len(inner) > 0 {
			out[tid] = inner
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// cloneLayers 深拷贝键位层切片及其内部按键槽位切片。
func cloneLayers(src []LayerConfig) []LayerConfig {
	// Step 1: 空层列表直接返回 nil。
	if len(src) == 0 {
		return nil
	}
	// Step 2: 逐层复制并克隆每层的按键槽位数组。
	out := make([]LayerConfig, len(src))
	for i, l := range src {
		lc := l
		if len(l.Keys) > 0 {
			lc.Keys = make([]KeySlotConfig, len(l.Keys))
			copy(lc.Keys, l.Keys)
		} else {
			lc.Keys = nil
		}
		out[i] = lc
	}
	return out
}
