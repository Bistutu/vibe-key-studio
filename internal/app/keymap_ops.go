package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/engine"
	"keymote/internal/targets"
)

// SimulateInput 通过动作引擎派发一次模拟的 AU05 按键或旋钮手势并广播状态。
func (s *StudioService) SimulateInput(control int, gesture string) (StudioState, error) {
	// Step 1: 校验控制索引并解析规范化的手势枚举。
	ctrl, g, err := parseSimulatedGesture(control, gesture)
	if err != nil {
		return s.GetSnapshot(), err
	}

	// Step 2: 构造模拟输入事件并在 5 秒超时上下文中交给动作引擎执行。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ev := au05.InputEvent{
		Control:     ctrl,
		ControlName: ctrl.String(),
		Gesture:     g,
		Simulated:   true,
		Timestamp:   time.Now().UTC(),
	}
	s.actionEngine.HandleInputEvent(ctx, ev)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// parseSimulatedGesture 将前端传入的控制编号与手势字符串映射为强类型 AU05 枚举。
func parseSimulatedGesture(control int, gesture string) (au05.ControlID, au05.GestureType, error) {
	// Step 1: 校验物理控制索引范围。
	ctrl := au05.ControlID(control)
	if !ctrl.IsValid() {
		return ctrl, "", fmt.Errorf("invalid AU05 control index %d", control)
	}

	// Step 2: 匹配按下/松开/短按/双击/长按/顺逆转等手势字符串。
	switch strings.ToLower(strings.TrimSpace(gesture)) {
	case "down":
		return ctrl, au05.GestureDown, nil
	case "up":
		return ctrl, au05.GestureUp, nil
	case "short_press", "press", "short":
		return ctrl, au05.GestureShortPress, nil
	case "double_press", "double", "dbl":
		return ctrl, au05.GestureDoublePress, nil
	case "long_press", "long":
		return ctrl, au05.GestureLongPress, nil
	case "rotate_cw", "cw":
		return au05.ControlKnobCW, au05.GestureRotateCW, nil
	case "rotate_ccw", "ccw":
		return au05.ControlKnobCCW, au05.GestureRotateCCW, nil
	default:
		return ctrl, "", fmt.Errorf("unsupported gesture %q", gesture)
	}
}

// SimulateKeyHold 派发原始按键按下或松开事件（供前端实机 PTT 长按测试按钮使用）。
func (s *StudioService) SimulateKeyHold(control int, down bool) (StudioState, error) {
	gesture := "up"
	if down {
		gesture = "down"
	}
	return s.SimulateInput(control, gesture)
}

// UpdatePTTConfig 更新并持久化豆包语音按住说话（Push-to-Talk）配置。
func (s *StudioService) UpdatePTTConfig(ptt config.PTTConfig) (StudioState, error) {
	if err := s.actionEngine.UpdatePTTConfig(ptt); err != nil {
		return s.GetSnapshot(), err
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// TriggerAction 从界面直接向指定目标应用执行一次标准语义动作（快捷测试）。
func (s *StudioService) TriggerAction(targetID string, actionID string) (StudioState, error) {
	// Step 1: 在 5 秒超时上下文内调用动作引擎执行指定动作。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.actionEngine.ExecuteAction(ctx, "ui", "快捷测试", "点击", targets.ActionID(actionID), targetID, nil)

	// Step 2: 标记脏状态并广播最新活动与统计快照。
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// SetLayer 切换当前激活的功能层（0..N-1），窗口隐藏时可选弹出轻提示。
func (s *StudioService) SetLayer(layerIndex int) (StudioState, error) {
	// Step 1: 委托动作引擎切换活动层并持久化配置。
	if err := s.actionEngine.SetActiveLayer(layerIndex); err != nil {
		return s.GetSnapshot(), err
	}
	s.markDirtyAndBroadcast()

	// Step 2: 广播完成后向隐藏在后台的桌面用户推送切层轻提示。
	s.notifyLayerSwitchHUD(layerIndex)
	return s.GetSnapshot(), nil
}

// notifyLayerSwitchHUD 在硬件切层或界面切层后发送含旋钮模式说明的轻提示（如“已切换：会话切换（旋转旋钮切上下会话 · 2/3）”）。
func (s *StudioService) notifyLayerSwitchHUD(layerIndex int) {
	// Step 1: 校验索引并解析简洁模式名称与旋钮模式说明后触发 HUD 回调。
	layers := s.actionEngine.Layers()
	if layerIndex < 0 || layerIndex >= len(layers) {
		return
	}
	layer := layers[layerIndex]
	name := shortLayerDisplayName(layer, layerIndex)
	rotary := engine.RotaryModeSummary(layer)
	s.notifyHUD("Keymote", fmt.Sprintf("已切换：%s（%s · %d/%d）", name, rotary, layerIndex+1, len(layers)))
}

// shortLayerDisplayName 将内置模式层映射为与界面一致的简短中文名，保留用户自定义名称。
func shortLayerDisplayName(layer config.LayerConfig, idx int) string {
	// Step 1: 去除旧版 Layer 前缀并匹配内置模式简名。
	raw := strings.TrimSpace(layer.Name)
	raw = strings.TrimPrefix(raw, fmt.Sprintf("Layer %d: ", idx+1))
	switch strings.ToLower(strings.TrimSpace(layer.ID)) {
	case "scroll-mode":
		if raw == "" || raw == "对话滚动" {
			return "对话滚动"
		}
	case "session-mode":
		if raw == "" || raw == "会话切换" {
			return "会话切换"
		}
	case "app-mode":
		if raw == "" || raw == "应用切换" {
			return "应用切换"
		}
	case "active-agent":
		if raw == "" || raw == "活跃 Agent" || raw == "助手" {
			return "助手"
		}
	case "app-switcher":
		if raw == "" || raw == "应用与会话切换" || raw == "切换" {
			return "切换"
		}
	case "workspace":
		if raw == "" || raw == "工作区效率" || raw == "工作区" {
			return "工作区"
		}
	}
	if raw == "" {
		return fmt.Sprintf("模式 %d", idx+1)
	}
	return raw
}

// ApplyKeymapPreset 一键切换并持久化指定的内置键位预设方案，自动钳位活动层索引并同步双击检测。
func (s *StudioService) ApplyKeymapPreset(presetID string) (StudioState, error) {
	// Step 1: 委托动作引擎应用预设、钳位活动层并原子落盘。
	if err := s.actionEngine.ApplyKeymapPreset(presetID); err != nil {
		return s.GetSnapshot(), err
	}
	// Step 2: 立即标记脏状态并广播最新快照。
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// ResetLayer 将指定功能层恢复为出厂默认按键与旋钮映射并落盘。
func (s *StudioService) ResetLayer(layerIndex int) (StudioState, error) {
	if err := s.actionEngine.ResetLayer(layerIndex); err != nil {
		return s.GetSnapshot(), err
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// UpdateLayerKeymap 保存单个功能层的按键短按/双击/长按及旋钮绑定并实时同步双击窗口。
func (s *StudioService) UpdateLayerKeymap(layer LayerView) (StudioState, error) {
	// Step 1: 校验层索引并更新层名称与副标题描述。
	layers := s.actionEngine.Layers()
	if layer.Index < 0 || layer.Index >= len(layers) {
		return s.GetSnapshot(), fmt.Errorf("layer index %d out of range", layer.Index)
	}
	target := &layers[layer.Index]
	if trimmed := strings.TrimSpace(layer.Name); trimmed != "" {
		target.Name = strings.TrimPrefix(trimmed, fmt.Sprintf("Layer %d: ", layer.Index+1))
	}
	if layer.Subtitle != "" {
		target.Description = layer.Subtitle
	}

	// Step 2: 规范化按键槽位与旋钮绑定（区分显式禁用的 "none"）。
	target.Keys = buildKeySlotsFromView(layer.Keys)
	dp := strings.TrimSpace(layer.Knob.DoublePress)
	if dp == "" || strings.EqualFold(dp, "none") {
		dp = "none"
	}
	target.Knob = config.KnobConfig{
		CW:          layer.Knob.CW,
		CCW:         layer.Knob.CCW,
		Press:       layer.Knob.Press,
		DoublePress: dp,
		LongPress:   layer.Knob.LongPress,
	}

	// Step 3: 写入动作引擎并落盘配置，随后广播最新状态。
	if err := s.actionEngine.UpdateLayers(layers); err != nil {
		return s.GetSnapshot(), err
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// buildKeySlotsFromView 将前端提交的 KeySlotView 列表规范化为 config.KeySlotConfig 切片。
func buildKeySlotsFromView(views []KeySlotView) []config.KeySlotConfig {
	// Step 1: 逐槽位校验模式、双击默认值与目标覆盖字段。
	out := make([]config.KeySlotConfig, 0, len(views))
	for _, k := range views {
		mode := strings.TrimSpace(k.Mode)
		if mode != config.KeyModePushToTalk {
			mode = config.KeyModeTapHold
		}
		kd := strings.TrimSpace(k.Double)
		if kd == "" || strings.EqualFold(kd, "none") {
			kd = "none"
		}
		dblTarget := strings.TrimSpace(k.DoubleTarget)
		if dblTarget == "" {
			dblTarget = k.TargetOverride
		}
		out = append(out, config.KeySlotConfig{
			Label:        k.Label,
			Mode:         mode,
			Short:        k.Short,
			Double:       kd,
			Long:         k.Long,
			ShortTarget:  k.TargetOverride,
			DoubleTarget: dblTarget,
			LongTarget:   k.TargetOverride,
		})
	}
	return out
}

// ClearActivities 清空最近 100 条活动日志显示，但绝不影响持久化使用统计计数器。
func (s *StudioService) ClearActivities() StudioState {
	// Step 1: 清空引擎环形日志缓冲并记录清空时间戳，随后广播界面刷新。
	s.actionEngine.ClearActivities()
	s.mu.Lock()
	s.activitiesCleared = time.Now().UTC()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot()
}

// ResetUsageStats 显式重置持久化的今日点按、今日语音、累计触发与 24 小时分布统计。
func (s *StudioService) ResetUsageStats() (StudioState, error) {
	// Step 1: 调用独立统计存储执行归零与原子落盘，并触发状态广播。
	err := s.usageStats.Reset(time.Now())
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}
