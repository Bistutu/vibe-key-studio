package app

import (
	"time"

	"github.com/egoist/mygo"
	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/engine"
	"keymote/internal/macos"
	"keymote/internal/targets"
)

const (
	hookStatusCacheTTL      = 30 * time.Second
	inputQueueDepth         = 64
	maxCoalescedRotarySteps = 6
)

// HardwareSettings 映射前端编辑的 AU05 硬件寄存器参数与手势/滚轮手感偏好。
type HardwareSettings struct {
	StandbySec        uint32 `json:"standbySec"`
	SleepSec          uint32 `json:"sleepSec"`
	MicNoiseReduction int    `json:"micNoiseReduction"`
	LEDMode           string `json:"ledMode"`       // working | always_on | always_off
	LEDBrightness     int    `json:"ledBrightness"` // 0..100
	LongPressMs       int    `json:"longPressMs,omitempty"`
	DoublePressMs     int    `json:"doublePressMs,omitempty"`
	ScrollStep        int    `json:"scrollStep,omitempty"`
	NaturalScroll     bool   `json:"naturalScroll,omitempty"`
}

// DeviceSnapshot 描述前端展示的 AU05 实体硬件或虚拟模拟器实时状态。
type DeviceSnapshot struct {
	TransportMode    string           `json:"transportMode"` // auto | hardware | virtual
	Connected        bool             `json:"connected"`
	BodyOnline       bool             `json:"bodyOnline"`
	VID              string           `json:"vid"`
	PID              string           `json:"pid"`
	Product          string           `json:"product"`
	FirmwareVersion  string           `json:"firmwareVersion"`
	HardwareVersion  string           `json:"hardwareVersion"`
	SerialNumber     string           `json:"serialNumber"`
	BatteryLevel     int              `json:"batteryLevel"`
	BatteryVoltageMV int              `json:"batteryVoltageMv,omitempty"`
	Charging         bool             `json:"charging"`
	Interface2Seized bool             `json:"interface2Seized,omitempty"`
	ConnectionHint   string           `json:"connectionHint,omitempty"`
	Settings         HardwareSettings `json:"settings"`
	PressedControls  []int            `json:"pressedControls"`
}

// TraySummary 是窗口隐藏在托盘时更新顶部菜单栏所需的轻量标量投影，避免触发全量快照与 JSON 反射。
type TraySummary struct {
	ActiveTargetID   string
	ActiveTargetName string
	ActiveStatus     targets.AgentStatus
	RoutingMode      config.RoutingMode
	AutoJumpOnKey    bool
	ActiveLayer      int
	LayerNames       []string
}

// KeySlotView 描述单个 AU05 物理按键的层映射视图。
type KeySlotView struct {
	Label          string `json:"label"`
	Mode           string `json:"mode,omitempty"` // tap_hold | push_to_talk
	Short          string `json:"short"`
	Double         string `json:"double,omitempty"`
	Long           string `json:"long"`
	TargetOverride string `json:"targetOverride,omitempty"`
	DoubleTarget   string `json:"doubleTarget,omitempty"`
}

// KnobView 描述 AU05 无极旋钮的旋转、短按、双击与长按绑定视图。
type KnobView struct {
	CW          string `json:"cw"`
	CCW         string `json:"ccw"`
	Press       string `json:"press"`
	DoublePress string `json:"doublePress,omitempty"`
	LongPress   string `json:"longPress"`
}

// LayerView 描述一个功能层在前端展示与保存时的结构。
type LayerView struct {
	Index    int           `json:"index"`
	ID       string        `json:"id,omitempty"`
	Name     string        `json:"name"`
	Subtitle string        `json:"subtitle"`
	Keys     []KeySlotView `json:"keys"`
	Knob     KnobView      `json:"knob"`
}

// SaveKeymapPresetRequest 承载前端创建或更新自定义键位预设的提交参数（layers 为空时默认保存当前实时键位）。
type SaveKeymapPresetRequest struct {
	ID          string      `json:"id,omitempty"`
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Layers      []LayerView `json:"layers,omitempty"`
}

// TargetView 描述内置或自定义 AI 目标应用的运行状态、开关与快捷键快照。
type TargetView struct {
	ID                string                       `json:"id"`
	Name              string                       `json:"name"`
	Kind              string                       `json:"kind"` // builtin | custom
	AccentColor       string                       `json:"accentColor"`
	BundleIDs         []string                     `json:"bundleIds"`
	ProcessNames      []string                     `json:"processNames"`
	Running           bool                         `json:"running"`
	Enabled           bool                         `json:"enabled"`
	Status            targets.AgentStatus          `json:"status"`
	StatusDetail      string                       `json:"statusDetail"`
	StatusSource      string                       `json:"statusSource"`
	UpdatedAt         time.Time                    `json:"updatedAt"`
	Capabilities      targets.AdapterCaps          `json:"capabilities"`
	Actions           map[string]config.ActionSpec `json:"actions"`
	OverriddenActions []string                     `json:"overriddenActions,omitempty"`
}

// CustomProfileInput 承载前端弹窗提交的自定义 AI 应用配置。
type CustomProfileInput struct {
	ID           string                       `json:"id,omitempty"`
	Name         string                       `json:"name"`
	AccentColor  string                       `json:"accentColor"`
	BundleIDs    []string                     `json:"bundleIds"`
	ProcessNames []string                     `json:"processNames"`
	Actions      map[string]config.ActionSpec `json:"actions"`
}

// HookView 描述单个 AI 应用一键 Hook 集成的检测与安装状态。
type HookView struct {
	TargetID    string `json:"targetId"`
	Name        string `json:"name"`
	ConfigPath  string `json:"configPath"`
	Installed   bool   `json:"installed"`
	Supported   bool   `json:"supported"`
	Note        string `json:"note"`
	LastEventAt string `json:"lastEventAt,omitempty"`
}

// SelfCheckItem 描述系统一键自检中的单条诊断项结果。
type SelfCheckItem struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Status string `json:"status"` // "pass" | "warn" | "fail"
	Detail string `json:"detail"`
}

// SelfCheckReport 汇总系统一键自检结果与关键探测耗时。
type SelfCheckReport struct {
	CheckedAt          time.Time       `json:"checkedAt"`
	FrontmostLatencyUs int64           `json:"frontmostLatencyUs"`
	RunningLatencyUs   int64           `json:"runningLatencyUs"`
	Items              []SelfCheckItem `json:"items"`
}

// UsageStats 汇总今日点按、今日语音、累计触发与 24 小时分布统计（由独立持久化存储维护）。
type UsageStats struct {
	TodayTaps      int   `json:"todayTaps"`
	TodayVoice     int   `json:"todayVoice"`
	TotalActions   int   `json:"totalActions"`
	HourlyActivity []int `json:"hourlyActivity"`
}

// StudioState 是同步到 Keymote 前端的顶层完整状态快照。
type StudioState struct {
	Revision            uint64                 `json:"revision"`
	AppName             string                 `json:"appName"`
	AppVersion          string                 `json:"appVersion"`
	GoVersion           string                 `json:"goVersion"`
	Platform            string                 `json:"platform"`
	Arch                string                 `json:"arch"`
	Theme               string                 `json:"theme"`
	WindowStyle         string                 `json:"windowStyle"`
	HideDockOnClose     bool                   `json:"hideDockOnClose"`
	ReducedMotion       bool                   `json:"reducedMotion"`
	ShowHUD             bool                   `json:"showHud"`
	OnboardingDismissed bool                   `json:"onboardingDismissed"`
	RoutingMode         config.RoutingMode     `json:"routingMode"`
	AutoJumpOnKey       bool                   `json:"autoJumpOnKey"`
	ActiveTargetID      string                 `json:"activeTargetId"`
	FrontmostBundleID   string                 `json:"frontmostBundleId"`
	FrontmostAppName    string                 `json:"frontmostAppName"`
	ActiveLayer         int                       `json:"activeLayer"`
	KeymapPreset        string                    `json:"keymapPreset"`
	KeymapPresets       []config.KeymapPresetInfo `json:"keymapPresets"`
	HookServerURL       string                    `json:"hookServerUrl"`
	HookServerRunning   bool                   `json:"hookServerRunning"`
	PTT                 config.PTTConfig       `json:"ptt"`
	PTTActive           bool                   `json:"pttActive"`
	Permissions         macos.PermissionStatus `json:"permissions"`
	Device              DeviceSnapshot         `json:"device"`
	Layers              []LayerView            `json:"layers"`
	KeyPreviews         []engine.KeyPreview    `json:"keyPreviews"`
	Targets             []TargetView           `json:"targets"`
	Hooks               []HookView             `json:"hooks"`
	Activities          []engine.ActivityEntry `json:"activities"`
	UsageStats          UsageStats             `json:"usageStats"`
	UpdatedAt           time.Time              `json:"updatedAt"`
}

// StateUpdated 向前端广播完整的 StudioState 状态变更事件。
var StateUpdated = mygo.NewEvent[StudioState]("stateUpdated")

// DevicePressUpdated 向前端推送低延迟的原始 AU05 按键/旋钮边沿事件用于即时高亮。
var DevicePressUpdated = mygo.NewEvent[au05.InputEvent]("devicePressUpdated")

// ServiceOptions 配置 StudioService 初始化参数（用于桌面运行、无头桥接与测试隔离）。
type ServiceOptions struct {
	Version          string
	ConfigDir        string
	HookHomeDir      string
	HookPort         int
	Executor         macos.Executor
	InitialTransport au05.TransportMode
	DisablePolling   bool
	EmitMyGoEvents   bool
	AntigravityOpts  *engine.AntigravityOptions
	CodexOpts        *engine.CodexOptions
}

// deviceVisibleKey 仅提取前端可见的 AU05 设备状态字段，过滤 1Hz 心跳时间戳带来的无意义广播。
type deviceVisibleKey struct {
	mode             au05.TransportMode
	connected        bool
	deviceOnline     bool
	batteryPercent   int
	batteryVoltageMV int
	charging         bool
	interface2Seized bool
	inputMonitoring  bool
	fw               string
	hw               string
	sn               string
	hint             string
	standbySec       uint32
	sleepSec         uint32
	nrLevel          int
	ledMode          au05.LEDMode
	brightness       int
	pressedMask      uint8
}

// makeDeviceVisibleKey 从 au05.DeviceState 提取 UI 可见字段键值，用于广播去重。
func makeDeviceVisibleKey(dev au05.DeviceState) deviceVisibleKey {
	// Step 1: 将当前按下的控制索引压缩为单字节位掩码。
	var mask uint8
	for _, c := range dev.PressedControls {
		if c >= 0 && c < 8 {
			mask |= 1 << uint(c)
		}
	}

	// Step 2: 组装不包含 LastSeen 的可比较结构体键值。
	return deviceVisibleKey{
		mode:             dev.Mode,
		connected:        dev.Connected,
		deviceOnline:     dev.DeviceOnline,
		batteryPercent:   dev.BatteryPercent,
		batteryVoltageMV: dev.BatteryVoltageMV,
		charging:         dev.Charging,
		interface2Seized: dev.Interface2Seized,
		inputMonitoring:  dev.InputMonitoringGranted,
		fw:               dev.FirmwareVersion,
		hw:               dev.HardwareVersion,
		sn:               dev.DeviceSN,
		hint:             dev.ConnectionHint,
		standbySec:       dev.StandbySeconds,
		sleepSec:         dev.SleepSeconds,
		nrLevel:          dev.NoiseReductionLevel,
		ledMode:          dev.LEDMode,
		brightness:       dev.Brightness,
		pressedMask:      mask,
	}
}
