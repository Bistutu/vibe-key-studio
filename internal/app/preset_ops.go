package app

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"keymote/internal/config"
)

// getCustomKeymapPresets 返回内存缓存的用户自定义键位预设列表（首次懒加载，修改时自动失效）。
func (s *StudioService) getCustomKeymapPresets() []config.KeymapPreset {
	// Step 1: 命中内存缓存时返回切片浅拷贝，避免高频快照扫描磁盘。
	s.mu.RLock()
	if s.customPresetsLoaded {
		out := make([]config.KeymapPreset, len(s.cachedCustomPresets))
		copy(out, s.cachedCustomPresets)
		s.mu.RUnlock()
		return out
	}
	s.mu.RUnlock()

	// Step 2: 从 Store 加载并写入缓存。
	loaded, err := s.store.ListCustomKeymapPresets()
	if err != nil {
		return nil
	}
	s.mu.Lock()
	s.cachedCustomPresets = make([]config.KeymapPreset, len(loaded))
	copy(s.cachedCustomPresets, loaded)
	s.customPresetsLoaded = true
	s.mu.Unlock()
	return loaded
}

// invalidateCustomPresetsCache 失效内存中的自定义键位预设缓存，促使下次快照重新读取磁盘。
func (s *StudioService) invalidateCustomPresetsCache() {
	s.mu.Lock()
	s.cachedCustomPresets = nil
	s.customPresetsLoaded = false
	s.mu.Unlock()
}

// resolveKeymapPresetByID 在内置 6 套预设与用户自定义预设中按 ID 查找目标预设方案。
func (s *StudioService) resolveKeymapPresetByID(presetID string) (config.KeymapPreset, error) {
	// Step 1: 优先匹配内置键位预设。
	norm := strings.ToLower(strings.TrimSpace(presetID))
	if norm == "" {
		return config.KeymapPreset{}, errors.New("预设标识不能为空")
	}
	if builtin, ok := config.LookupKeymapPreset(norm); ok {
		return builtin, nil
	}

	// Step 2: 回退查找持久化在磁盘上的用户自定义键位预设。
	custom, err := s.store.GetCustomKeymapPreset(norm)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return config.KeymapPreset{}, fmt.Errorf("未找到键位预设 %q", presetID)
		}
		return config.KeymapPreset{}, err
	}
	return *custom, nil
}

// ApplyKeymapPreset 一键切换并持久化指定的内置或自定义键位预设方案，自动钳位活动层并同步双击检测。
func (s *StudioService) ApplyKeymapPreset(presetID string) (StudioState, error) {
	// Step 1: 查找内置或自定义预设方案。
	preset, err := s.resolveKeymapPresetByID(presetID)
	if err != nil {
		return s.GetSnapshot(), err
	}

	// Step 2: 委托动作引擎原子替换图层、钳位越界活动层、同步双击并落盘。
	if err := s.actionEngine.ApplyLayerSet(preset.Layers, preset.ID); err != nil {
		return s.GetSnapshot(), err
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// SaveCustomKeymapPreset 创建或更新用户自定义键位预设（新建且未传 layers 时默认保存当前实时键位；编辑已有预设且未传 layers 时保留其原有图层）。
func (s *StudioService) SaveCustomKeymapPreset(req SaveKeymapPresetRequest) (StudioState, error) {
	// Step 1: 解析目标预设 ID 并阻断覆写内置预设。
	presetID := strings.ToLower(strings.TrimSpace(req.ID))
	isUpdate := presetID != ""
	if !isUpdate {
		presetID = s.store.UniqueCustomKeymapPresetID("", req.Name)
	} else if config.IsBuiltinKeymapPresetID(presetID) {
		return s.GetSnapshot(), fmt.Errorf("内置预设 %q 不可覆写，请另存为自定义方案", presetID)
	}

	// Step 2: 解析待保存图层：显式提交 > 已有自定义预设原图层（防重命名误覆写）> 当前实时图层。
	layers := s.resolveSaveCustomPresetLayers(presetID, isUpdate, req.Layers)

	// Step 3: 校验并原子落盘自定义预设，随后失效缓存并广播最新状态。
	preset := config.KeymapPreset{
		ID:          presetID,
		Name:        req.Name,
		Description: req.Description,
		Layers:      layers,
	}
	if _, err := s.store.SaveCustomKeymapPreset(preset); err != nil {
		return s.GetSnapshot(), err
	}
	s.invalidateCustomPresetsCache()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// resolveSaveCustomPresetLayers 确定保存自定义预设时使用的图层集合，避免重命名非活跃预设时覆盖原键位。
func (s *StudioService) resolveSaveCustomPresetLayers(presetID string, isUpdate bool, submitted []LayerView) []config.LayerConfig {
	// Step 1: 调用方显式提交图层时直接转换使用。
	if len(submitted) > 0 {
		return buildConfigLayersFromViews(submitted)
	}
	// Step 2: 编辑已有自定义预设且未提交图层时，优先保留磁盘上该预设原有的图层配置。
	if isUpdate {
		if existing, err := s.store.GetCustomKeymapPreset(presetID); err == nil && len(existing.Layers) > 0 {
			return existing.Layers
		}
	}
	return s.actionEngine.Layers()
}

// DeleteCustomKeymapPreset 删除指定的用户自定义键位预设（严格拒绝删除内置预设）。
func (s *StudioService) DeleteCustomKeymapPreset(presetID string) (StudioState, error) {
	// Step 1: 委托 Store 校验内置保护与 slug 安全性并删除文件。
	if err := s.store.DeleteCustomKeymapPreset(presetID); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s.GetSnapshot(), fmt.Errorf("未找到自定义预设 %q", presetID)
		}
		return s.GetSnapshot(), err
	}
	// Step 2: 失效缓存并广播最新预设列表与激活识别状态。
	s.invalidateCustomPresetsCache()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// ExportKeymapPresetJSON 导出内置预设、自定义预设或当前实时键位（presetID="current"）为版本化 JSON。
func (s *StudioService) ExportKeymapPresetJSON(presetID string) (string, error) {
	// Step 1: 支持导出当前实时键位（"current" 或空字符串），并保留当前匹配预设的名称与说明。
	trimmed := strings.ToLower(strings.TrimSpace(presetID))
	if trimmed == "" || trimmed == "current" {
		return s.exportCurrentLiveKeymapPreset()
	}

	// Step 2: 查找指定内置或自定义预设并封装为版本化 JSON 导出包。
	preset, err := s.resolveKeymapPresetByID(trimmed)
	if err != nil {
		return "", err
	}
	return config.MarshalKeymapPresetBundle(preset)
}

// exportCurrentLiveKeymapPreset 将当前活动引擎的实时图层封装为可导出键位预设 JSON。
func (s *StudioService) exportCurrentLiveKeymapPreset() (string, error) {
	// Step 1: 获取当前实时图层与自定义预设列表并尝试匹配已有元数据。
	liveLayers := s.actionEngine.Layers()
	customPresets := s.getCustomKeymapPresets()
	detectedID := config.DetectKeymapPreset(liveLayers, customPresets)

	preset := config.KeymapPreset{
		ID:          "current-keymap",
		Name:        "当前键位方案",
		Description: "从 Keymote 当前生效键位导出的自定义方案",
		Layers:      liveLayers,
	}
	if detectedID != config.PresetCustom {
		if matched, err := s.resolveKeymapPresetByID(detectedID); err == nil {
			preset = matched
			preset.Layers = liveLayers
		}
	}
	return config.MarshalKeymapPresetBundle(preset)
}

// ImportKeymapPresetJSON 解析、校验并保存外部键位预设 JSON（自动去重冲突 ID，可选立即应用）。
func (s *StudioService) ImportKeymapPresetJSON(rawJSON string, applyNow bool) (StudioState, error) {
	// Step 1: 解析并严格校验外部 JSON 包（支持 Bundle 与裸 Preset 格式）。
	parsed, err := config.ParseKeymapPresetImport(rawJSON)
	if err != nil {
		return s.GetSnapshot(), err
	}

	// Step 2: 避免与内置 ID 或已有自定义预设碰撞（自动追加 -2/-3 后缀）并原子落盘。
	parsed.ID = s.store.UniqueCustomKeymapPresetID(parsed.ID, parsed.Name)
	saved, err := s.store.SaveCustomKeymapPreset(parsed)
	if err != nil {
		return s.GetSnapshot(), err
	}
	s.invalidateCustomPresetsCache()

	// Step 3: 若请求立即应用则原子切换到新导入的预设，随后广播最新快照。
	if applyNow {
		if err := s.actionEngine.ApplyLayerSet(saved.Layers, saved.ID); err != nil {
			return s.GetSnapshot(), err
		}
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// buildConfigLayersFromViews 将前端提交的 LayerView 切片规范化为 config.LayerConfig 切片。
func buildConfigLayersFromViews(views []LayerView) []config.LayerConfig {
	// Step 1: 逐层转换名称、ID、按键槽位与旋钮绑定。
	out := make([]config.LayerConfig, 0, len(views))
	for idx, lv := range views {
		name := strings.TrimSpace(strings.TrimPrefix(lv.Name, fmt.Sprintf("Layer %d: ", idx+1)))
		if name == "" {
			name = fmt.Sprintf("模式 %d", idx+1)
		}
		dp := strings.TrimSpace(lv.Knob.DoublePress)
		if dp == "" || strings.EqualFold(dp, "none") {
			dp = "none"
		}
		out = append(out, config.LayerConfig{
			ID:          strings.TrimSpace(lv.ID),
			Name:        name,
			Description: strings.TrimSpace(lv.Subtitle),
			Keys:        buildKeySlotsFromView(lv.Keys),
			Knob: config.KnobConfig{
				CW:          lv.Knob.CW,
				CCW:         lv.Knob.CCW,
				Press:       lv.Knob.Press,
				DoublePress: dp,
				LongPress:   lv.Knob.LongPress,
			},
		})
	}
	return out
}
