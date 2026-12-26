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

// DefaultLayers 返回默认键位预设方案（经典三层：活跃 Agent / 应用与会话切换 / 工作区效率）。
func DefaultLayers() []LayerConfig {
	return classicThreeLayerLayers()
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
		KeymapPreset:        DefaultKeymapPresetID,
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
