package config

import (
	"sort"
	"strings"
)

// 内置键位预设方案标识符与默认方案常量。
const (
	PresetClassicThreeLayer   = "classic_three_layer"
	PresetK3ModeSwitch        = "k3_mode_switch"
	PresetK3DualMode          = "k3_dual_mode"
	PresetVibeCodingReview    = "vibe_coding_review"
	PresetVoiceDictationFirst = "voice_dictation_first"
	PresetMultiAgentCommander = "multi_agent_commander"
	PresetCustom              = "custom"

	DefaultKeymapPresetID = PresetClassicThreeLayer
)

// KeymapPresetInfo 描述前端展示键位预设方案所需的轻量元数据。
type KeymapPresetInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Summary     string `json:"summary"`
	Category    string `json:"category"` // "classic" | "mode-switch" | "review" | "voice" | "multi-agent" | "custom"
	Builtin     bool   `json:"builtin"`
	LayerCount  int    `json:"layerCount"`
	IsDefault   bool   `json:"isDefault,omitempty"`
}

// KeymapPreset 描述一套内置或用户自定义 Keymote 键位预设方案的完整元数据与图层定义。
type KeymapPreset struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Summary     string        `json:"summary"`
	Category    string        `json:"category,omitempty"`
	Builtin     bool          `json:"builtin,omitempty"`
	Layers      []LayerConfig `json:"layers"`
}

// BuiltinKeymapPresets 返回全部 6 套内置键位预设方案的深拷贝列表（经典默认排在首位）。
func BuiltinKeymapPresets() []KeymapPreset {
	// Step 1: 依次组装 6 套差异化场景内置预设（默认经典、K3 三档/双模、审查审批、语音优先、多 AI 指挥台）。
	return []KeymapPreset{
		{
			ID:          PresetClassicThreeLayer,
			Name:        "经典默认",
			Description: "保留原有三层经典布局（活跃 Agent / 应用与会话切换 / 工作区效率），长按旋钮切换层",
			Summary:     "默认三层：活跃 Agent · 应用与会话切换 · 工作区效率",
			Category:    "classic",
			Builtin:     true,
			Layers:      classicThreeLayerLayers(),
		},
		{
			ID:          PresetK3ModeSwitch,
			Name:        "K3 切模式 · 三档",
			Description: "旋钮按压显隐切回应用，K1 按住说话，K2 单击发送/双击取消，K3 循环切换旋钮模式（对话滚动 ⇄ 会话切换 ⇄ 应用切换）",
			Summary:     "旋钮切应用 · K1 语音 · K2 发送/双击取消 · K3 切旋钮模式（3档）",
			Category:    "mode-switch",
			Builtin:     true,
			Layers:      k3ModeSwitchLayers(),
		},
		{
			ID:          PresetK3DualMode,
			Name:        "K3 双模极简",
			Description: "仅保留「对话滚动 ⇄ 会话切换」两档模式，按一下 K3 切上下会话，再按一下切回滚屏",
			Summary:     "旋钮切应用 · K1 语音 · K2 发送/双击取消 · K3 一键滚屏 ⇄ 会话",
			Category:    "mode-switch",
			Builtin:     true,
			Layers:      k3DualModeLayers(),
		},
		{
			ID:          PresetVibeCodingReview,
			Name:        "代码审查 · 审批流",
			Description: "面向高频代码审查与工具审批：K2 一键批准/双击拒绝，K3 快捷开关 Diff 与终端，旋钮可切会话",
			Summary:     "K1 语音 · K2 批准/双击拒绝 · K3 Diff/双击终端 · 2档审查与面板",
			Category:    "review",
			Builtin:     true,
			Layers:      vibeCodingReviewLayers(),
		},
		{
			ID:          PresetVoiceDictationFirst,
			Name:        "语音优先 · 轻对话",
			Description: "以语音口述与连续对话为主：K1 豆包语音，K2 发送/双击取消/长按听写，K3 直接切换上下会话",
			Summary:     "K1 豆包语音 · K2 发送/双击取消/长按听写 · K3 切上下会话（2档）",
			Category:    "voice",
			Builtin:     true,
			Layers:      voiceDictationFirstLayers(),
		},
		{
			ID:          PresetMultiAgentCommander,
			Name:        "多 AI 指挥台",
			Description: "并行操控多个 AI 编程助手：默认旋转直接切换 AI 应用，一键切入滚屏阅读模式",
			Summary:     "旋钮直接切 AI 应用 · K1 语音 · K2 发送/双击取消 · K3 切滚屏/双击快切",
			Category:    "multi-agent",
			Builtin:     true,
			Layers:      multiAgentCommanderLayers(),
		},
	}
}

// IsBuiltinKeymapPresetID 判断预设 ID 是否属于内置方案或系统保留标识（禁止被自定义预设覆盖或删除）。
func IsBuiltinKeymapPresetID(id string) bool {
	// Step 1: 规范化 ID 并检查保留词与全部内置预设列表。
	norm := strings.ToLower(strings.TrimSpace(id))
	if norm == PresetCustom || norm == "current" {
		return true
	}
	for _, p := range BuiltinKeymapPresets() {
		if p.ID == norm {
			return true
		}
	}
	return false
}

// KeymapPresetCatalog 返回全部内置键位预设的轻量目录。
func KeymapPresetCatalog() []KeymapPresetInfo {
	return KeymapPresetCatalogWithCustom(nil)
}

// KeymapPresetCatalogWithCustom 将 6 套内置预设与用户保存的自定义预设合并为前端展示目录。
func KeymapPresetCatalogWithCustom(customPresets []KeymapPreset) []KeymapPresetInfo {
	// Step 1: 先按固定策划顺序输出全部内置预设。
	builtins := BuiltinKeymapPresets()
	out := make([]KeymapPresetInfo, 0, len(builtins)+len(customPresets))
	for _, p := range builtins {
		out = append(out, KeymapPresetInfo{
			ID:          p.ID,
			Name:        p.Name,
			Description: p.Description,
			Summary:     p.Summary,
			Category:    p.Category,
			Builtin:     true,
			LayerCount:  len(p.Layers),
			IsDefault:   p.ID == DefaultKeymapPresetID,
		})
	}

	// Step 2: 按 ID 稳定排序后追加全部用户自定义预设。
	if len(customPresets) == 0 {
		return out
	}
	sorted := make([]KeymapPreset, len(customPresets))
	copy(sorted, customPresets)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].ID < sorted[j].ID
	})
	for _, p := range sorted {
		summary := strings.TrimSpace(p.Summary)
		if summary == "" {
			summary = buildCustomPresetSummary(p.Layers)
		}
		out = append(out, KeymapPresetInfo{
			ID:          p.ID,
			Name:        p.Name,
			Description: p.Description,
			Summary:     summary,
			Category:    PresetCustom,
			Builtin:     false,
			LayerCount:  len(p.Layers),
			IsDefault:   false,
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

// PresetLayers 按预设 ID 返回对应内置键位层的深拷贝切片。
func PresetLayers(presetID string) ([]LayerConfig, bool) {
	p, ok := LookupKeymapPreset(presetID)
	if !ok {
		return nil, false
	}
	return cloneLayers(p.Layers), true
}

// DetectKeymapPreset 通过比对功能键位绑定识别当前图层所属内置或自定义预设，未命中时返回 custom。
func DetectKeymapPreset(layers []LayerConfig, customSets ...[]KeymapPreset) string {
	// Step 1: 优先按策划顺序匹配 6 套内置预设。
	for _, p := range BuiltinKeymapPresets() {
		if layersMatchPreset(layers, p.Layers) {
			return p.ID
		}
	}

	// Step 2: 若调用方提供了已保存的自定义预设列表，则按 ID 稳定序继续匹配。
	for _, list := range customSets {
		if len(list) == 0 {
			continue
		}
		sorted := make([]KeymapPreset, len(list))
		copy(sorted, list)
		sort.Slice(sorted, func(i, j int) bool {
			return sorted[i].ID < sorted[j].ID
		})
		for _, p := range sorted {
			if layersMatchPreset(layers, p.Layers) {
				return p.ID
			}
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

// k3ModeSwitchLayers 构建「K3 切模式 · 三档」键位层（对话滚动 ⇄ 会话切换 ⇄ 应用切换）。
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

// k3DualModeLayers 构建「K3 双模极简」两档键位层（对话滚动 ⇄ 会话切换）。
func k3DualModeLayers() []LayerConfig {
	// Step 1: 复用 K3 切模式前两层，并更新会话切换层的两档循环说明。
	base := k3ModeSwitchLayers()[:2]
	base[1].Description = "旋转旋钮切换上/下会话；再按一下 K3 回到对话滚动，K1 语音，K2 单击发送 / 双击取消"
	return base
}

// classicThreeLayerLayers 构建「经典默认」三层键位方案（活跃 Agent / 应用与会话切换 / 工作区效率）。
func classicThreeLayerLayers() []LayerConfig {
	// Step 1: 组装经典三层出厂默认布局。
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

// vibeCodingReviewLayers 构建「代码审查 · 审批流」两档键位层（审查审批 ⇄ 面板与会话）。
func vibeCodingReviewLayers() []LayerConfig {
	// Step 1: 组装面向 Diff 审查、审批确认与终端/会话切换的两档图层。
	return []LayerConfig{
		{
			ID:          "review-approval",
			Name:        "审查审批",
			Description: "旋转滚屏浏览改动，旋钮按压切应用、双击 Diff；K2 单击批准发送/双击拒绝取消/长按切模式；K3 开关 Diff/双击终端/长按新建",
			Keys: []KeySlotConfig{
				{Label: "按住说话 (豆包)", Mode: KeyModePushToTalk, Short: "voice_toggle", Double: "none", Long: "dictation"},
				{Label: "批准 / 发送", Mode: KeyModeTapHold, Short: "smart_confirm", Double: "smart_cancel", Long: "toggle_mode"},
				{Label: "Diff / 终端", Mode: KeyModeTapHold, Short: "toggle_diff", Double: "toggle_terminal", Long: "new_chat"},
			},
			Knob: KnobConfig{
				CW:          "scroll_down",
				CCW:         "scroll_up",
				Press:       "focus",
				DoublePress: "toggle_diff",
				LongPress:   "next_layer",
			},
		},
		{
			ID:          "review-workspace",
			Name:        "面板与会话",
			Description: "旋转切换上/下会话，旋钮按压切应用；K2 开关侧边栏；K3 切回审查审批、双击命令面板",
			Keys: []KeySlotConfig{
				{Label: "按住说话 (豆包)", Mode: KeyModePushToTalk, Short: "voice_toggle", Double: "none", Long: "dictation"},
				{Label: "侧边栏", Mode: KeyModeTapHold, Short: "toggle_sidebar", Double: "toggle_terminal", Long: "toggle_diff"},
				{Label: "切回审查", Mode: KeyModeTapHold, Short: "next_layer", Double: "command_palette", Long: "new_chat"},
			},
			Knob: KnobConfig{
				CW:          "next_session",
				CCW:         "prev_session",
				Press:       "focus",
				DoublePress: "quick_switcher",
				LongPress:   "next_layer",
			},
		},
	}
}

// voiceDictationFirstLayers 构建「语音优先 · 轻对话」两档键位层（语音对话 ⇄ 切换助手）。
func voiceDictationFirstLayers() []LayerConfig {
	// Step 1: 组装突出豆包按住说话、系统听写兜底与快速切会话的两档图层。
	return []LayerConfig{
		{
			ID:          "voice-chat",
			Name:        "语音对话",
			Description: "旋转滚屏浏览回答，旋钮按压切应用、双击新建；K1 豆包语音，K2 发送/双击取消/长按系统听写，K3 切下/上会话",
			Keys: []KeySlotConfig{
				{Label: "按住说话 (豆包)", Mode: KeyModePushToTalk, Short: "voice_toggle", Double: "none", Long: "dictation"},
				{Label: "发送 / 听写", Mode: KeyModeTapHold, Short: "smart_confirm", Double: "smart_cancel", Long: "dictation"},
				{Label: "上下会话", Mode: KeyModeTapHold, Short: "next_session", Double: "prev_session", Long: "next_layer"},
			},
			Knob: KnobConfig{
				CW:          "scroll_down",
				CCW:         "scroll_up",
				Press:       "focus",
				DoublePress: "new_chat",
				LongPress:   "next_layer",
			},
		},
		{
			ID:          "voice-switcher",
			Name:        "切换助手",
			Description: "旋转切换 AI 助手，旋钮按压切应用、双击跟随锁定；K1 语音，K2 发送/双击取消，K3 切回语音对话",
			Keys: []KeySlotConfig{
				{Label: "按住说话 (豆包)", Mode: KeyModePushToTalk, Short: "voice_toggle", Double: "none", Long: "dictation"},
				{Label: "发送 / 确认", Mode: KeyModeTapHold, Short: "smart_confirm", Double: "smart_cancel", Long: "dictation"},
				{Label: "切回语音", Mode: KeyModeTapHold, Short: "next_layer", Double: "prev_layer", Long: "toggle_follow_mode"},
			},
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

// multiAgentCommanderLayers 构建「多 AI 指挥台」两档键位层（多助手调度 ⇄ 对话滚屏）。
func multiAgentCommanderLayers() []LayerConfig {
	// Step 1: 组装默认旋钮直切 AI 应用、按 K3 一键切入滚屏阅读的两档图层。
	return []LayerConfig{
		{
			ID:          "agent-dispatch",
			Name:        "多助手调度",
			Description: "旋转直接切换 AI 应用，旋钮按压切应用、双击跟随锁定；K2 单击发送批准/双击取消拒绝/长按新建；K3 切模式/双击快切/长按命令面板",
			Keys: []KeySlotConfig{
				{Label: "按住说话 (豆包)", Mode: KeyModePushToTalk, Short: "voice_toggle", Double: "none", Long: "dictation"},
				{Label: "发送 / 批准", Mode: KeyModeTapHold, Short: "smart_confirm", Double: "smart_cancel", Long: "new_chat"},
				{Label: "切模式 / 快切", Mode: KeyModeTapHold, Short: "next_layer", Double: "quick_switcher", Long: "command_palette"},
			},
			Knob: KnobConfig{
				CW:          "cycle_target",
				CCW:         "prev_target",
				Press:       "focus",
				DoublePress: "toggle_follow_mode",
				LongPress:   "next_layer",
			},
		},
		{
			ID:          "agent-scroll",
			Name:        "对话滚屏",
			Description: "旋转滚屏浏览当前助手对话，旋钮按压切应用、双击下个会话；K3 切回多助手调度",
			Keys: []KeySlotConfig{
				{Label: "按住说话 (豆包)", Mode: KeyModePushToTalk, Short: "voice_toggle", Double: "none", Long: "dictation"},
				{Label: "发送 / 确认", Mode: KeyModeTapHold, Short: "smart_confirm", Double: "smart_cancel", Long: "new_chat"},
				{Label: "切回调度", Mode: KeyModeTapHold, Short: "next_layer", Double: "prev_layer", Long: "new_chat"},
			},
			Knob: KnobConfig{
				CW:          "scroll_down",
				CCW:         "scroll_up",
				Press:       "focus",
				DoublePress: "next_session",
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
