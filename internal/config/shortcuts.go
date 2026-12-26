package config

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

var keyAliasMap = map[string]string{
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

var validModifierKeys = map[string]bool{
	"cmd": true, "left_cmd": true, "right_cmd": true,
	"ctrl": true, "left_ctrl": true, "right_ctrl": true,
	"opt": true, "left_opt": true, "right_opt": true,
	"shift": true, "left_shift": true, "right_shift": true,
	"fn": true,
}

var validHoldKeys = buildValidHoldKeys()

// buildValidHoldKeys 构建所有受支持的按住与快捷键合法键名集合。
func buildValidHoldKeys() map[string]bool {
	// Step 1: 加入全部修饰键、字母键、数字键与功能键 F1..F20。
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

	// Step 2: 加入导航键、编辑键与常用标点键。
	for _, k := range []string{
		"return", "tab", "space", "backspace", "forwarddelete", "escape", "capslock",
		"home", "end", "pageup", "pagedown", "left", "right", "up", "down",
		"=", "-", "]", "[", "'", ";", "\\", ",", "/", ".", "`",
	} {
		m[k] = true
	}
	return m
}

// ValidateTriggerKeys 校验 PTT.TriggerKeys 是否为合法的单修饰键或组合键。
func ValidateTriggerKeys(keys []string) error {
	// Step 1: 展开并校验触发键数量与合法性（空数组由 Normalize 回填默认值）。
	if len(keys) == 0 {
		return nil
	}
	tokens := expandShortcutTokens(keys)
	if len(tokens) == 0 {
		return errors.New("ptt triggerKeys cannot be empty")
	}
	if len(tokens) > MaxTriggerKeyLen {
		return fmt.Errorf("ptt triggerKeys has too many keys (%d > %d)", len(tokens), MaxTriggerKeyLen)
	}
	norm, err := normalizeAndCheckHoldKeys(tokens, "ptt trigger")
	if err != nil {
		return err
	}
	if len(norm) == 0 {
		return errors.New("ptt triggerKeys cannot be empty")
	}
	if len(norm) == 1 {
		return nil
	}

	// Step 2: 多键组合禁止重复键且必须恰好包含一个非修饰主键。
	return validateComboUniqueness(norm, keys, "ptt")
}

// ValidateShortcutKeys 校验并规范化用户录制的快捷键组合；空输入表示恢复默认快捷键。
func ValidateShortcutKeys(keys []string) ([]string, error) {
	// Step 1: 展开键位令牌并验证上限与单个键名合法性。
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
	norm, err := normalizeAndCheckHoldKeys(tokens, "shortcut")
	if err != nil {
		return nil, err
	}
	if len(norm) == 0 {
		return nil, nil
	}

	// Step 2: 校验组合无重复且恰好包含一个非修饰主键。
	if err := validateComboUniqueness(norm, keys, "shortcut"); err != nil {
		return nil, err
	}
	return norm, nil
}

// normalizeAndCheckHoldKeys 将令牌规范化为标准键名并确认全部受支持。
func normalizeAndCheckHoldKeys(tokens []string, kind string) ([]string, error) {
	// Step 1: 遍历令牌映射别名并检查白名单。
	norm := make([]string, 0, len(tokens))
	for _, raw := range tokens {
		n := normalizeKeyAlias(raw)
		if n == "" {
			continue
		}
		if _, ok := validHoldKeys[n]; !ok {
			return nil, fmt.Errorf("unsupported %s key %q", kind, raw)
		}
		norm = append(norm, n)
	}
	return norm, nil
}

// validateComboUniqueness 检查组合键中无重复键且恰好存在一个非修饰主键。
func validateComboUniqueness(norm []string, rawKeys []string, kind string) error {
	// Step 1: 扫描重复键并统计非修饰主键数量。
	nonModCount := 0
	seen := make(map[string]bool, len(norm))
	for _, tok := range norm {
		if seen[tok] {
			if kind == "ptt" {
				return fmt.Errorf("duplicate key %q in ptt triggerKeys (double-tap is not supported for hold)", tok)
			}
			return fmt.Errorf("duplicate key %q in shortcut", tok)
		}
		seen[tok] = true
		if !validModifierKeys[tok] {
			nonModCount++
		}
	}

	// Step 2: 确认组合内恰好包含一个非修饰主键。
	if nonModCount != 1 {
		if kind == "ptt" {
			return fmt.Errorf("ptt combo triggerKeys must contain exactly 1 main key with modifiers, got %v", rawKeys)
		}
		return fmt.Errorf("shortcut must contain exactly 1 main key (plus optional modifiers), got %v", rawKeys)
	}
	return nil
}

// expandShortcutTokens 将以 "+" 连接或独立传入的快捷键字符串展开为逐键令牌列表。
func expandShortcutTokens(keys []string) []string {
	// Step 1: 逐项处理特殊空格、单独加号及复合 "cmd+k" / "cmd++" 表达。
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
		if strings.Contains(raw, "+") && len(trimmed) > 1 {
			out = appendCompoundShortcut(out, raw, trimmed)
			continue
		}
		out = append(out, trimmed)
	}
	return out
}

// appendCompoundShortcut 拆解包含 "+" 分隔符的快捷键字符串（兼容末尾字面 "+" 与空格）。
func appendCompoundShortcut(out []string, raw, trimmed string) []string {
	// Step 1: 优先处理以 "++" 结尾的字面加号组合（如 "cmd++"）。
	if strings.HasSuffix(trimmed, "++") {
		prefix := strings.TrimSuffix(trimmed, "++")
		for _, part := range strings.Split(prefix, "+") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
		return append(out, "+")
	}

	// Step 2: 常规按 "+" 切分并保留末尾空格键（如 "cmd+ "）。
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
	return out
}

// normalizeKeyAlias 将用户输入的键名别名规范化为与 internal/macos 一致的标准键名。
func normalizeKeyAlias(raw string) string {
	// Step 1: 处理字面空格与 "-"/"+" 标点键，避免被分隔符替换误改。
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

	// Step 2: 统一转为小写下划线格式并通过别名表映射标准键名。
	k := strings.ToLower(trimmed)
	k = strings.ReplaceAll(k, "-", "_")
	k = strings.ReplaceAll(k, " ", "_")
	if mapped, ok := keyAliasMap[k]; ok {
		return mapped
	}
	return k
}

// normalizeShortcutOverrides 清洗并校验所有按目标与动作存储的自定义快捷键映射。
func normalizeShortcutOverrides(raw map[string]map[string][]string) map[string]map[string][]string {
	// Step 1: 空映射直接返回 nil。
	if len(raw) == 0 {
		return nil
	}
	// Step 2: 逐个规范化目标 ID、动作 ID 与快捷键组合，过滤无效项。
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

// GetShortcutOverride 返回指定目标与动作的覆盖快捷键副本，未设置时返回 nil。
func (c *AppConfig) GetShortcutOverride(targetID, actionID string) []string {
	// Step 1: 校验空配置与空覆盖映射。
	if c == nil || len(c.ShortcutOverrides) == 0 {
		return nil
	}
	tid := strings.ToLower(strings.TrimSpace(targetID))
	act := strings.ToLower(strings.TrimSpace(actionID))

	// Step 2: 查找目标动作的快捷键并返回独立切片副本。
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

// SetShortcutOverride 为指定目标与动作设置覆盖快捷键；传入空切片时清除该项覆盖。
func (c *AppConfig) SetShortcutOverride(targetID, actionID string, keys []string) error {
	// Step 1: 校验参数与快捷键合法性。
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

	// Step 2: 空键组合执行删除清理，非空键组合写入覆盖映射。
	if len(normKeys) == 0 {
		c.deleteShortcutOverride(tid, act)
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

// deleteShortcutOverride 删除单个动作覆盖并在父映射为空时及时回收。
func (c *AppConfig) deleteShortcutOverride(tid, act string) {
	// Step 1: 逐级删除动作条目并清理空桶。
	if c.ShortcutOverrides == nil {
		return
	}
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

// ResetShortcutOverrides 清除指定目标应用的全部自定义快捷键覆盖。
func (c *AppConfig) ResetShortcutOverrides(targetID string) {
	// Step 1: 删除指定目标的覆盖条目并在映射为空时置 nil。
	if c == nil || c.ShortcutOverrides == nil {
		return
	}
	tid := strings.ToLower(strings.TrimSpace(targetID))
	delete(c.ShortcutOverrides, tid)
	if len(c.ShortcutOverrides) == 0 {
		c.ShortcutOverrides = nil
	}
}

// OverriddenActionIDs 返回指定目标应用当前已覆盖的动作 ID 排序列表。
func (c *AppConfig) OverriddenActionIDs(targetID string) []string {
	// Step 1: 检索目标应用的覆盖映射。
	if c == nil || len(c.ShortcutOverrides) == 0 {
		return nil
	}
	tid := strings.ToLower(strings.TrimSpace(targetID))
	actions := c.ShortcutOverrides[tid]
	if len(actions) == 0 {
		return nil
	}

	// Step 2: 收集非空覆盖动作并按字典序排序输出。
	out := make([]string, 0, len(actions))
	for act, keys := range actions {
		if len(keys) > 0 {
			out = append(out, act)
		}
	}
	sort.Strings(out)
	return out
}
