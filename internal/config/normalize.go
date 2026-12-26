package config

import (
	"fmt"
	"sort"
	"strings"
)

// Normalize 补全缺失的 PTT 字段并将越界数值钳制到安全范围内（不覆盖用户布尔开关）。
func (p *PTTConfig) Normalize() {
	// Step 1: 清理并回填默认触发键列表。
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

	// Step 2: 钳制松开自动发送延迟、输入法 ID 与最长按住保护时间。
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

// Normalize 原地补全 AppConfig 缺失默认值并钳制所有非法或越界配置项。
func (c *AppConfig) Normalize() {
	// Step 1: 规范化顶层版本、外观、路由模式与 Hook 服务端口。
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

	// Step 2: 规范化硬件参数、PTT 配置、全部键位层与预设识别标识。
	normalizeDevicePrefs(&c.Device)
	c.PTT.Normalize()
	c.Layers = normalizeLayers(c.Layers)
	if c.ActiveLayer < 0 || c.ActiveLayer >= len(c.Layers) {
		c.ActiveLayer = 0
	}
	c.KeymapPreset = DetectKeymapPreset(c.Layers)

	// Step 3: 去重排序禁用目标列表并清洗快捷键覆盖映射。
	c.DisabledTargets = normalizeDisabledTargets(c.DisabledTargets)
	c.ShortcutOverrides = normalizeShortcutOverrides(c.ShortcutOverrides)
}

// normalizeDevicePrefs 校验并钳制设备连接模式、手势阈值（含双击窗口 [150, 500]）与硬件外设范围。
func normalizeDevicePrefs(d *DevicePrefs) {
	// Step 1: 规范化传输模式与长按/双击手势阈值。
	if d.TransportMode != "auto" && d.TransportMode != "hardware" && d.TransportMode != "virtual" {
		d.TransportMode = "auto"
	}
	if d.LongPressMs < 150 || d.LongPressMs > 1500 {
		d.LongPressMs = DefaultLongPressMs
	}
	if d.DoublePressMs <= 0 {
		d.DoublePressMs = DefaultDoublePressMs
	} else if d.DoublePressMs < 150 {
		d.DoublePressMs = 150
	} else if d.DoublePressMs > 500 {
		d.DoublePressMs = 500
	}

	// Step 2: 钳制滚动步进、指示灯模式、亮度与麦克风降噪等级。
	if d.ScrollStep <= 0 {
		d.ScrollStep = DefaultScrollStep
	} else if d.ScrollStep > 12 {
		d.ScrollStep = 12
	}
	if d.LEDMode > 2 {
		d.LEDMode = 0
	}
	if d.LEDBrightness > 100 {
		d.LEDBrightness = 100
	}
	if d.MicNRLevel > 2 {
		d.MicNRLevel = 2
	}
}

// normalizeLayers 补齐缺失的键位层、按键槽位与默认旋钮双击绑定（支持 2 层与 3 层等任意 >=1 层配置）。
func normalizeLayers(layers []LayerConfig) []LayerConfig {
	// Step 1: 若未配置任何键位层则回退到默认键位方案。
	if len(layers) == 0 {
		layers = DefaultLayers()
	}
	defaultDoublePress := map[string]string{
		"scroll-mode":      "next_session",
		"session-mode":     "quick_switcher",
		"app-mode":         "toggle_follow_mode",
		"active-agent":     "next_session",
		"app-switcher":     "toggle_follow_mode",
		"workspace":        "quick_switcher",
		"review-approval":  "toggle_diff",
		"review-workspace": "quick_switcher",
		"voice-chat":       "new_chat",
		"voice-switcher":   "toggle_follow_mode",
		"agent-dispatch":   "toggle_follow_mode",
		"agent-scroll":     "next_session",
	}

	// Step 2: 逐层补齐 3 个物理按键槽位与旋钮双击默认项。
	for i := range layers {
		normalizeSingleLayer(&layers[i], defaultDoublePress)
	}
	return layers
}

// normalizeSingleLayer 规范化单层内的按键模式、双击槽位与旋钮双击配置。
func normalizeSingleLayer(layer *LayerConfig, defaultDoublePress map[string]string) {
	// Step 1: 补足至少 3 个物理按键并清洗模式与双击字段。
	for len(layer.Keys) < 3 {
		layer.Keys = append(layer.Keys, KeySlotConfig{
			Label: fmt.Sprintf("Key %d", len(layer.Keys)+1),
			Short: "focus",
		})
	}
	for k := range layer.Keys {
		mode := strings.TrimSpace(layer.Keys[k].Mode)
		if mode != "" && mode != KeyModeTapHold && mode != KeyModePushToTalk {
			layer.Keys[k].Mode = KeyModeTapHold
		}
		kd := strings.TrimSpace(layer.Keys[k].Double)
		if kd == "" || strings.EqualFold(kd, "none") {
			layer.Keys[k].Double = "none"
		} else {
			layer.Keys[k].Double = kd
		}
	}

	// Step 2: 规范化旋钮双击动作，空值按默认层 ID 回填。
	dp := strings.TrimSpace(layer.Knob.DoublePress)
	switch {
	case strings.EqualFold(dp, "none"):
		layer.Knob.DoublePress = "none"
	case dp == "":
		if def, ok := defaultDoublePress[strings.TrimSpace(layer.ID)]; ok {
			layer.Knob.DoublePress = def
		}
	default:
		layer.Knob.DoublePress = dp
	}
}

// normalizeDisabledTargets 对禁用目标 ID 列表执行小写清洗、去重与字典序排序。
func normalizeDisabledTargets(ids []string) []string {
	// Step 1: 过滤空项并收集小写去重集合。
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		if norm := strings.ToLower(strings.TrimSpace(raw)); norm != "" {
			seen[norm] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}

	// Step 2: 输出排序后的稳定切片。
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// IsTargetEnabled 判断指定目标 ID 当前是否处于启用状态（禁用列表为空时默认全启用）。
func (c *AppConfig) IsTargetEnabled(id string) bool {
	// Step 1: 处理空配置或空目标 ID 的默认启用语义。
	if c == nil {
		return true
	}
	norm := strings.ToLower(strings.TrimSpace(id))
	if norm == "" {
		return true
	}

	// Step 2: 在禁用列表中忽略大小写查找匹配项。
	for _, disabled := range c.DisabledTargets {
		if strings.EqualFold(strings.TrimSpace(disabled), norm) {
			return false
		}
	}
	return true
}

// SetTargetEnabled 在 DisabledTargets 中启用或禁用指定目标 ID，并保持去重有序。
func (c *AppConfig) SetTargetEnabled(id string, enabled bool) {
	// Step 1: 校验配置与目标 ID，构造现有禁用集合。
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

	// Step 2: 按开关状态增删集合并写回排序结果。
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
