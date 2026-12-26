package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// 自定义键位预设导入导出包协议与安全限额常量。
const (
	KeymapPresetBundleSchema   = "keymote.keymap-preset/v1"
	KeymapPresetBundleVersion  = 1
	MaxKeymapPresetImportBytes = 256 * 1024
	MaxKeymapPresetLayers      = 6
)

// KeymapPresetBundle 定义可分享、可导入的版本化键位预设 JSON 包结构。
type KeymapPresetBundle struct {
	Schema     string       `json:"schema"`
	Version    int          `json:"version"`
	ExportedAt string       `json:"exportedAt,omitempty"`
	Preset     KeymapPreset `json:"preset"`
}

// KeymapPresetsDir 返回用户自定义键位预设持久化目录 keymap-presets 的完整路径。
func (s *Store) KeymapPresetsDir() string {
	return filepath.Join(s.baseDir, "keymap-presets")
}

// ListCustomKeymapPresets 读取并校验全部已保存的用户自定义键位预设（损坏文件自动跳过）。
func (s *Store) ListCustomKeymapPresets() ([]KeymapPreset, error) {
	// Step 1: 锁内扫描 keymap-presets 目录，目录尚未创建时返回空切片。
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.KeymapPresetsDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []KeymapPreset{}, nil
		}
		return nil, fmt.Errorf("read keymap-presets dir: %w", err)
	}

	// Step 2: 逐个加载校验预设 JSON 并按 ID 升序返回。
	out := make([]KeymapPreset, 0, len(entries))
	for _, entry := range entries {
		if p, ok := s.loadCustomKeymapPresetEntry(entry); ok {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// loadCustomKeymapPresetEntry 读取并校验单个自定义键位预设文件，异常时记录日志并跳过。
func (s *Store) loadCustomKeymapPresetEntry(entry os.DirEntry) (KeymapPreset, bool) {
	// Step 1: 过滤目录与非 JSON 文件并读取原始字节。
	if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
		return KeymapPreset{}, false
	}
	fullPath := filepath.Join(s.KeymapPresetsDir(), entry.Name())
	data, err := os.ReadFile(fullPath)
	if err != nil {
		log.Printf("config: skipping unreadable keymap preset %s: %v", entry.Name(), err)
		return KeymapPreset{}, false
	}

	// Step 2: 反序列化、执行安全校验并核对文件名与预设 ID 一致性。
	var p KeymapPreset
	if err := json.Unmarshal(data, &p); err != nil {
		log.Printf("config: skipping corrupt keymap preset %s: %v", entry.Name(), err)
		return KeymapPreset{}, false
	}
	if err := ValidateCustomKeymapPreset(&p); err != nil {
		log.Printf("config: skipping invalid keymap preset %s: %v", entry.Name(), err)
		return KeymapPreset{}, false
	}
	if entry.Name() != p.ID+".json" {
		log.Printf("config: skipping keymap preset %s: filename mismatch with id %q", entry.Name(), p.ID)
		return KeymapPreset{}, false
	}
	return p, true
}

// GetCustomKeymapPreset 按安全 slug ID 读取单个用户自定义键位预设。
func (s *Store) GetCustomKeymapPreset(id string) (*KeymapPreset, error) {
	// Step 1: 严格校验 slug ID 防止路径穿越，并在锁内读取目标 JSON 文件。
	norm := strings.ToLower(strings.TrimSpace(id))
	if !validProfileIDRe.MatchString(norm) {
		return nil, fmt.Errorf("无效的预设标识 %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(filepath.Join(s.KeymapPresetsDir(), norm+".json"))
	if err != nil {
		return nil, err
	}

	// Step 2: 反序列化、规范化并核验内部 ID 与文件名完全一致。
	var p KeymapPreset
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("解析预设 %s 失败: %w", norm, err)
	}
	if err := ValidateCustomKeymapPreset(&p); err != nil {
		return nil, err
	}
	if p.ID != norm {
		return nil, fmt.Errorf("预设文件 %s.json 中的标识 %q 不一致", norm, p.ID)
	}
	return &p, nil
}

// SaveCustomKeymapPreset 校验并以 0700 目录 / 0600 文件权限原子落盘用户自定义键位预设。
func (s *Store) SaveCustomKeymapPreset(preset KeymapPreset) (KeymapPreset, error) {
	// Step 1: 规范化并校验名称、ID 安全性、内置冲突与图层数量。
	if err := ValidateCustomKeymapPreset(&preset); err != nil {
		return KeymapPreset{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	// Step 2: 确保预设目录存在并原子写入格式化 JSON。
	if err := os.MkdirAll(s.KeymapPresetsDir(), 0o700); err != nil {
		return KeymapPreset{}, fmt.Errorf("create keymap-presets dir: %w", err)
	}
	data, err := json.MarshalIndent(preset, "", "  ")
	if err != nil {
		return KeymapPreset{}, fmt.Errorf("marshal keymap preset %s: %w", preset.ID, err)
	}
	fullPath := filepath.Join(s.KeymapPresetsDir(), preset.ID+".json")
	if err := writeFileAtomic(fullPath, append(data, '\n'), 0o600); err != nil {
		return KeymapPreset{}, err
	}
	return preset, nil
}

// DeleteCustomKeymapPreset 删除指定用户自定义键位预设（严格禁止删除内置预设与路径穿越）。
func (s *Store) DeleteCustomKeymapPreset(id string) error {
	// Step 1: 校验 ID 格式并拒绝删除任何内置预设或保留标识。
	norm := strings.ToLower(strings.TrimSpace(id))
	if IsBuiltinKeymapPresetID(norm) {
		return fmt.Errorf("内置预设 %q 不可删除", norm)
	}
	if !validProfileIDRe.MatchString(norm) {
		return fmt.Errorf("无效的预设标识 %q", id)
	}

	// Step 2: 在锁内删除对应的 JSON 持久化文件。
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(filepath.Join(s.KeymapPresetsDir(), norm+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return os.ErrNotExist
	}
	return err
}

// UniqueCustomKeymapPresetID 基于期望 ID 或名称生成不与内置及已存自定义预设冲突的唯一安全 slug。
func (s *Store) UniqueCustomKeymapPresetID(baseID, fallbackName string) string {
	// Step 1: 清洗基础候选 ID，若为空或命中内置保留名则自动派生安全前缀。
	base := deriveSafeCustomPresetSlug(baseID, fallbackName)

	// Step 2: 锁内检查磁盘占用并在冲突时按 -2/-3/... 依次去重。
	s.mu.Lock()
	defer s.mu.Unlock()
	candidate := base
	for suffix := 2; suffix < 1000; suffix++ {
		if !IsBuiltinKeymapPresetID(candidate) {
			if _, err := os.Stat(filepath.Join(s.KeymapPresetsDir(), candidate+".json")); errors.Is(err, os.ErrNotExist) {
				return candidate
			}
		}
		tail := fmt.Sprintf("-%d", suffix)
		stem := base
		if len(stem)+len(tail) > 64 {
			stem = strings.TrimRight(stem[:64-len(tail)], "-")
		}
		candidate = stem + tail
	}
	return fmt.Sprintf("custom-%d", time.Now().UnixNano())
}

// ValidateCustomKeymapPreset 校验并规范化用户自定义键位预设，禁止碰撞内置 ID 或越界层数。
func ValidateCustomKeymapPreset(p *KeymapPreset) error {
	// Step 1: 校验非空指针、预设名称长度与图层数量边界（1..6 层）。
	if p == nil {
		return errors.New("键位预设不能为空")
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return errors.New("预设名称不能为空")
	}
	if utf8.RuneCountInString(p.Name) > 64 {
		return errors.New("预设名称不能超过 64 个字符")
	}
	if len(p.Layers) == 0 || len(p.Layers) > MaxKeymapPresetLayers {
		return fmt.Errorf("键位预设至少需要 1 个功能层，且不能超过 %d 层", MaxKeymapPresetLayers)
	}

	// Step 2: 规范化并校验预设 ID 格式，拒绝与任何内置预设 ID 碰撞。
	rawID := strings.ToLower(strings.TrimSpace(p.ID))
	if rawID == "" {
		rawID = deriveSafeCustomPresetSlug("", p.Name)
	}
	if !validProfileIDRe.MatchString(rawID) {
		return fmt.Errorf("无效的预设标识 %q：仅允许小写字母、数字、下划线和连字符", rawID)
	}
	if IsBuiltinKeymapPresetID(rawID) {
		return fmt.Errorf("预设标识 %q 为内置保留名称，请换一个名称", rawID)
	}
	p.ID = rawID

	// Step 3: 规范化图层与元数据，强制标记为自定义分类。
	p.Description = strings.TrimSpace(p.Description)
	p.Layers = normalizeCustomPresetLayers(p.Layers)
	p.Summary = strings.TrimSpace(p.Summary)
	if p.Summary == "" {
		p.Summary = buildCustomPresetSummary(p.Layers)
	}
	p.Category = PresetCustom
	p.Builtin = false
	return nil
}

// MarshalKeymapPresetBundle 将任意内置或自定义键位预设封装为版本化可分享 JSON 字符串。
func MarshalKeymapPresetBundle(preset KeymapPreset) (string, error) {
	// Step 1: 深拷贝图层并校验基本字段有效。
	if strings.TrimSpace(preset.Name) == "" {
		return "", errors.New("待导出的预设名称不能为空")
	}
	if len(preset.Layers) == 0 || len(preset.Layers) > MaxKeymapPresetLayers {
		return "", fmt.Errorf("待导出的预设层数无效（%d）", len(preset.Layers))
	}
	exported := preset
	exported.Layers = normalizeCustomPresetLayers(preset.Layers)
	if strings.TrimSpace(exported.Summary) == "" {
		exported.Summary = buildCustomPresetSummary(exported.Layers)
	}

	// Step 2: 组装标准 v1 导出包并序列化为带换行的可读 JSON。
	bundle := KeymapPresetBundle{
		Schema:     KeymapPresetBundleSchema,
		Version:    KeymapPresetBundleVersion,
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
		Preset:     exported,
	}
	data, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return "", fmt.Errorf("导出键位预设序列化失败: %w", err)
	}
	return string(append(data, '\n')), nil
}

// ParseKeymapPresetImport 解析并校验外部粘贴的键位预设 JSON（同时兼容封装 Bundle 与裸 Preset）。
func ParseKeymapPresetImport(raw string) (KeymapPreset, error) {
	// Step 1: 校验非空与体积上限（256KB），防止超大恶意输入。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return KeymapPreset{}, errors.New("导入内容为空，请粘贴有效的键位预设 JSON")
	}
	if len(trimmed) > MaxKeymapPresetImportBytes {
		return KeymapPreset{}, errors.New("导入 JSON 体积超过 256KB 上限")
	}

	// Step 2: 探测顶层 JSON 结构以区分版本化 Bundle 与裸 KeymapPreset。
	var probe map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &probe); err != nil {
		return KeymapPreset{}, fmt.Errorf("JSON 格式无效，请检查括号与引号是否完整: %w", err)
	}
	preset, err := decodeImportedPresetPayload([]byte(trimmed), probe)
	if err != nil {
		return KeymapPreset{}, err
	}

	// Step 3: 清洗导入 ID（碰撞内置或非法格式时自动转为安全自定义 slug）并执行完整校验。
	preset.ID = deriveSafeCustomPresetSlug(preset.ID, preset.Name)
	if err := ValidateCustomKeymapPreset(&preset); err != nil {
		return KeymapPreset{}, err
	}
	return preset, nil
}

// decodeImportedPresetPayload 按顶层是否包含 preset 字段解包版本化 Bundle 或裸 KeymapPreset。
func decodeImportedPresetPayload(data []byte, probe map[string]json.RawMessage) (KeymapPreset, error) {
	// Step 1: 包含 preset 字段时按 KeymapPresetBundle 解码并核验 schema/version。
	if _, hasPreset := probe["preset"]; hasPreset {
		var bundle KeymapPresetBundle
		if err := json.Unmarshal(data, &bundle); err != nil {
			return KeymapPreset{}, fmt.Errorf("解析键位预设导出包失败: %w", err)
		}
		if s := strings.TrimSpace(bundle.Schema); s != "" && s != KeymapPresetBundleSchema {
			return KeymapPreset{}, fmt.Errorf("不支持的预设包格式 %q（期望 %s）", s, KeymapPresetBundleSchema)
		}
		if bundle.Version != 0 && bundle.Version != KeymapPresetBundleVersion {
			return KeymapPreset{}, fmt.Errorf("不支持的预设包版本 v%d", bundle.Version)
		}
		return bundle.Preset, nil
	}

	// Step 2: 未包裹 preset 字段时直接按裸 KeymapPreset 解码。
	var preset KeymapPreset
	if err := json.Unmarshal(data, &preset); err != nil {
		return KeymapPreset{}, fmt.Errorf("解析键位预设 JSON 失败: %w", err)
	}
	return preset, nil
}

// deriveSafeCustomPresetSlug 从原始 ID 或名称生成绝不与内置保留名冲突的合法 slug。
func deriveSafeCustomPresetSlug(rawID, fallbackName string) string {
	// Step 1: 优先保留合法自定义 ID，否则基于 ID/名称生成安全 slug。
	slug := strings.ToLower(strings.TrimSpace(rawID))
	if !validProfileIDRe.MatchString(slug) {
		slug = NormalizeProfileID(rawID)
		if slug == "" {
			slug = NormalizeProfileID(fallbackName)
		}
	}
	if slug == "" {
		slug = "custom-preset"
	}

	// Step 2: 若与内置预设或保留词冲突则加上 custom- 前缀并截断至 64 字符内。
	if IsBuiltinKeymapPresetID(slug) {
		slug = "custom-" + slug
		if len(slug) > 64 {
			slug = strings.TrimRight(slug[:64], "-")
		}
	}
	return slug
}

// normalizeCustomPresetLayers 深拷贝并补齐自定义预设中每层的 ID、名称、按键槽位与旋钮默认值。
func normalizeCustomPresetLayers(layers []LayerConfig) []LayerConfig {
	// Step 1: 深拷贝并通过共享 normalizeLayers 补全键槽与双击规范值。
	cloned := normalizeLayers(cloneLayers(layers))

	// Step 2: 为缺少 ID 或名称的图层补充确定性标识与中文展示名。
	for i := range cloned {
		cloned[i].Name = strings.TrimSpace(cloned[i].Name)
		if cloned[i].Name == "" {
			cloned[i].Name = fmt.Sprintf("模式 %d", i+1)
		}
		cloned[i].ID = strings.ToLower(strings.TrimSpace(cloned[i].ID))
		if cloned[i].ID == "" {
			cloned[i].ID = fmt.Sprintf("layer-%d", i+1)
		}
		cloned[i].Description = strings.TrimSpace(cloned[i].Description)
	}
	return cloned
}

// buildCustomPresetSummary 根据图层名称列表自动生成简洁的自定义预设摘要文案。
func buildCustomPresetSummary(layers []LayerConfig) string {
	// Step 1: 拼接各层简称并标注总档位数。
	names := make([]string, 0, len(layers))
	for i, l := range layers {
		n := strings.TrimSpace(strings.TrimPrefix(l.Name, fmt.Sprintf("Layer %d: ", i+1)))
		if n == "" {
			n = fmt.Sprintf("模式 %d", i+1)
		}
		names = append(names, n)
	}
	return fmt.Sprintf("%d 档自定义：%s", len(layers), strings.Join(names, " · "))
}
