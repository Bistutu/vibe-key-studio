package config

import "strings"

// 内置键位预设方案标识符常量。
const (
	PresetK3ModeSwitch      = "k3_mode_switch"
	PresetK3DualMode        = "k3_dual_mode"
	PresetClassicThreeLayer = "classic_three_layer"
	PresetCustom            = "custom"
)

// KeymapPresetInfo 描述前端展示键位预设方案所需的轻量元数据。
type KeymapPresetInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Summary     string `json:"summary"`
	LayerCount  int    `json:"layerCount"`
	IsDefault   bool   `json:"isDefault,omitempty"`
}

// KeymapPreset 描述一套内置 Keymote 键位预设方案的完整元数据与图层定义。
type KeymapPreset struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Summary     string        `json:"summary"`
	Layers      []LayerConfig `json:"layers"`
}

// BuiltinKeymapPresets 返回全部内置键位预设方案的深拷贝列表（默认方案排在首位）。
func BuiltinKeymapPresets() []KeymapPreset {
	// Step 1: 依次组装默认 K3 切模式三档、双模极简两档与经典三层方案。
	return []KeymapPreset{
		{
			ID:          PresetK3ModeSwitch,
			Name:        "默认 · K3 切模式",
			Description: "旋钮按压显隐切回应用，K1 按住说话，K2 单击发送/双击取消，K3 循环切换旋钮模式（滚屏 ⇄ 上下会话 ⇄ 切应用）",
			Summary:     "旋钮按压切应用 · K1 语音 · K2 发送/双击取消 · K3 切旋钮模式（3档）",
			Layers:      k3ModeSwitchLayers(),
		},
		{
			ID:          PresetK3DualMode,
			Name:        "双模极简",
			Description: "仅保留「对话滚动 ⇄ 会话切换」两档模式，按一下 K3 切上下会话，再按一下切回滚屏",
			Summary:     "旋钮按压切应用 · K1 语音 · K2 发送/双击取消 · K3 一键切换滚屏 ⇄ 上下会话",
			Layers:      k3DualModeLayers(),
		},
		{
			ID:          PresetClassicThreeLayer,
			Name:        "经典三层",
			Description: "保留原有三层布局（活跃 Agent / 应用与会话切换 / 工作区效率），长按旋钮切换层",
			Summary:     "经典三层：活跃 Agent · 应用与会话切换 · 工作区效率",
			Layers:      classicThreeLayerLayers(),
		},
	}
}

// KeymapPresetCatalog 返回面向前端与状态快照的键位预设轻量目录。
func KeymapPresetCatalog() []KeymapPresetInfo {
	// Step 1: 遍历内置预设列表并提取轻量展示元数据。
	presets := BuiltinKeymapPresets()
	out := make([]KeymapPresetInfo, 0, len(presets))
	for _, p := range presets {
		out = append(out, KeymapPresetInfo{
			ID:          p.ID,
			Name:        p.Name,
			Description: p.Description,
			Summary:     p.Summary,
			LayerCount:  len(p.Layers),
			IsDefault:   p.ID == PresetK3ModeSwitch,
		})
	}
	return out
}

// LookupKeymapPreset 按预设 ID 查找内置键位方案并返回图层深拷贝。
func LookupKeymapPreset(presetID string) (KeymapPreset, bool) {
	// Step 1: 规范化预设 ID 并在内置预设清单中匹配。
	norm := strings.ToLower(strings.TrimSpace(presetID))
	for _, p := range BuiltinKeymapPresets() {
		if p.ID == norm {
			return p, true
		}
	}
	return KeymapPreset{}, false
}

// PresetLayers 按预设 ID 返回对应键位层的深拷贝切片。
func PresetLayers(presetID string) ([]LayerConfig, bool) {
	p, ok := LookupKeymapPreset(presetID)
	if !ok {
		return nil, false
	}
	return cloneLayers(p.Layers), true
}

// DetectKeymapPreset 通过比对功能键位绑定识别当前图层所属预设，若已自定义则返回 custom。
func DetectKeymapPreset(layers []LayerConfig) string {
	// Step 1: 逐一比对内置预设的功能映射，命中则返回对应预设 ID。
	for _, p := range BuiltinKeymapPresets() {
		if layersMatchPreset(layers, p.Layers) {
			return p.ID
		}
	}
	return PresetCustom
}

// k3ModeSwitchKeys 构建 K3 切模式系列方案共用的三枚物理按键绑定。
func k3ModeSwitchKeys(k3Long string) []KeySlotConfig {
	return []KeySlotConfig{
		{Label: "按住说话 (豆包)", Mode: KeyModePushToTalk, Short: "voice_toggle", Double: "none", Long: "dictation"},
		{Label: "发送 / 确认", Mode: KeyModeTapHold, Short: "smart_confirm", Double: "smart_cancel", Long: "new_chat"},
		{Label: "切换模式", Mode: KeyModeTapHold, Short: "next_layer", Double: "prev_layer", Long: k3Long},
	}
}

// k3ModeSwitchLayers 构建默认三档「K3 切模式」键位层（对话滚动 ⇄ 会话切换 ⇄ 应用切换）。
func k3ModeSwitchLayers() []LayerConfig {
	// Step 1: 组装 3 个以旋钮旋转功能区分的模式层，K1/K2/K3 保持一致手势体验。
	return []LayerConfig{
		{
			ID:          "scroll-mode",
			Name:        "对话滚动",
			Description: "旋转旋钮上下滚屏浏览对话；按 K3 切换为上下会话，K1 语音，K2 单击发送 / 双击取消",
			Keys:        k3ModeSwitchKeys("new_chat"),
			Knob: KnobConfig{
				CW:          "scroll_down",
				CCW:         "scroll_up",
				Press:       "focus",
				DoublePress: "next_session",
				LongPress:   "next_layer",
			},
		},
		{
			ID:          "session-mode",
			Name:        "会话切换",
			Description: "旋转旋钮切换上/下会话；再按 K3 切换应用模式，旋钮按压显隐切回应用",
			Keys:        k3ModeSwitchKeys("new_chat"),
			Knob: KnobConfig{
				CW:          "next_session",
				CCW:         "prev_session",
				Press:       "focus",
				DoublePress: "quick_switcher",
				LongPress:   "next_layer",
			},
		},
		{
			ID:          "app-mode",
			Name:        "应用切换",
			Description: "旋转旋钮切换目标 AI 应用；再按 K3 回到对话滚动，长按 K3 切换自动跟随 / 锁定",
			Keys:        k3ModeSwitchKeys("toggle_follow_mode"),
			Knob: KnobConfig{
				CW:          "cycle_target",
				CCW:         "prev_target",
				Press:       "focus",
				DoublePress: "toggle_follow_mode",
				LongPress:   "next_layer",
			},
		},
	}
}

// k3DualModeLayers 构建「双模极简」两档键位层（对话滚动 ⇄ 会话切换）。
func k3DualModeLayers() []LayerConfig {
	// Step 1: 复用默认方案前两层，并更新会话切换层的循环说明文案。
	base := k3ModeSwitchLayers()[:2]
	base[1].Description = "旋转旋钮切换上/下会话；再按一下 K3 回到对话滚动，K1 语音，K2 单击发送 / 双击取消"
	return base
}

// classicThreeLayerLayers 构建「经典三层」历史键位方案（活跃 Agent / 应用与会话切换 / 工作区效率）。
func classicThreeLayerLayers() []LayerConfig {
	// Step 1: 保留原有三层经典布局，方便习惯旧方案的用户一键切回。
	return []LayerConfig{
		{
			ID:          "active-agent",
			Name:        "活跃 Agent",
			Description: "自动跟随当前或锁定的 AI 编程助手，一键语音、审批确认、打断与滚动",
			Keys: []KeySlotConfig{
				{Label: "按住说话 (豆包)", Mode: KeyModePushToTalk, Short: "voice_toggle", Double: "none", Long: "dictation"},
				{Label: "确认 / 发送", Mode: KeyModeTapHold, Short: "smart_confirm", Double: "none", Long: "focus"},
				{Label: "取消 / 新建", Mode: KeyModeTapHold, Short: "smart_cancel", Double: "none", Long: "new_chat"},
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
				{Label: "Antigravity", Mode: KeyModeTapHold, Short: "focus", Double: "none", ShortTarget: "antigravity", Long: "lock_target", LongTarget: "antigravity"},
				{Label: "Codex", Mode: KeyModeTapHold, Short: "focus", Double: "none", ShortTarget: "codex", Long: "lock_target", LongTarget: "codex"},
				{Label: "快捷切换", Mode: KeyModeTapHold, Short: "quick_switcher", Double: "none", Long: "toggle_follow_mode"},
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
				{Label: "侧边栏", Mode: KeyModeTapHold, Short: "toggle_sidebar", Double: "none", Long: "toggle_diff"},
				{Label: "终端", Mode: KeyModeTapHold, Short: "toggle_terminal", Double: "none", Long: "toggle_mode"},
				{Label: "命令面板", Mode: KeyModeTapHold, Short: "command_palette", Double: "none", Long: "new_chat"},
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

// layersMatchPreset 比较两组图层的功能按键与旋钮绑定是否完全一致。
func layersMatchPreset(actual, target []LayerConfig) bool {
	// Step 1: 层数不一致时直接返回 false。
	if len(actual) != len(target) {
		return false
	}
	// Step 2: 逐层校验 3 枚物理按键与旋钮的功能绑定。
	for i := range actual {
		if len(actual[i].Keys) != len(target[i].Keys) {
			return false
		}
		if !knobsMatch(actual[i].Knob, target[i].Knob) {
			return false
		}
		for k := range actual[i].Keys {
			if !keySlotsMatch(actual[i].Keys[k], target[i].Keys[k]) {
				return false
			}
		}
	}
	return true
}

// keySlotsMatch 比较两个按键槽位的模式、手势动作与目标覆写是否等价。
func keySlotsMatch(a, b KeySlotConfig) bool {
	// Step 1: 规范化空模式为 tap_hold 并比对全部功能字段。
	normMode := func(raw string) string {
		if strings.EqualFold(strings.TrimSpace(raw), KeyModePushToTalk) {
			return KeyModePushToTalk
		}
		return KeyModeTapHold
	}
	return normMode(a.Mode) == normMode(b.Mode) &&
		strings.TrimSpace(a.Short) == strings.TrimSpace(b.Short) &&
		a.EffectiveDouble() == b.EffectiveDouble() &&
		strings.TrimSpace(a.Long) == strings.TrimSpace(b.Long) &&
		strings.TrimSpace(a.ShortTarget) == strings.TrimSpace(b.ShortTarget) &&
		strings.TrimSpace(a.DoubleTarget) == strings.TrimSpace(b.DoubleTarget) &&
		strings.TrimSpace(a.LongTarget) == strings.TrimSpace(b.LongTarget)
}

// knobsMatch 比较两个旋钮配置的正反转、短按、双击与长按绑定是否等价。
func knobsMatch(a, b KnobConfig) bool {
	return strings.TrimSpace(a.CW) == strings.TrimSpace(b.CW) &&
		strings.TrimSpace(a.CCW) == strings.TrimSpace(b.CCW) &&
		strings.TrimSpace(a.Press) == strings.TrimSpace(b.Press) &&
		a.EffectiveDoublePress() == b.EffectiveDoublePress() &&
		strings.TrimSpace(a.LongPress) == strings.TrimSpace(b.LongPress)
}
