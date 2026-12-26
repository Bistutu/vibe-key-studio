package config

import "strings"

// DefaultPTTConfig 返回面向 macOS 豆包语音输入（右 Option）的安全默认 PTT 配置。
func DefaultPTTConfig() PTTConfig {
	// Step 1: 组装默认右 Option 按住说话配置与超时保护参数。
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

// DefaultLayers 返回架构规范定义的 3 套默认 Vibe Key 键位层。
func DefaultLayers() []LayerConfig {
	// Step 1: 构建 3 套默认场景层（活跃 Agent、应用与会话切换、工作区效率）。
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

// DefaultConfig 返回填充了全部安全默认值的完整 AppConfig 实例。
func DefaultConfig() *AppConfig {
	// Step 1: 组装顶层应用选项、硬件偏好、PTT 配置及默认键位层。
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

// NormalizeTheme 将未知或空的主题配置回退为 system。
func NormalizeTheme(raw string) string {
	// Step 1: 标准化主题字符串并匹配已知常量。
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ThemeLight:
		return ThemeLight
	case ThemeDark:
		return ThemeDark
	default:
		return ThemeSystem
	}
}

// NormalizeWindowStyle 将未知或空的窗口材质样式回退为 solid。
func NormalizeWindowStyle(raw string) string {
	// Step 1: 标准化窗口材质字符串并匹配已知常量。
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case WindowStyleGlass:
		return WindowStyleGlass
	case WindowStyleTranslucent:
		return WindowStyleTranslucent
	default:
		return WindowStyleSolid
	}
}
