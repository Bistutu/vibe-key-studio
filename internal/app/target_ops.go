package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/targets"
)

// SetRoutingMode 在自动跟随前景（auto_follow）与锁定目标（locked）两种路由模式间切换。
func (s *StudioService) SetRoutingMode(mode string) (StudioState, error) {
	// Step 1: 校验目标路由模式并更新 TargetManager。
	rm := config.RoutingMode(mode)
	if rm != config.RoutingAutoFollow && rm != config.RoutingLocked {
		return s.GetSnapshot(), fmt.Errorf("invalid routing mode %q", mode)
	}
	s.targetMgr.SetRoutingMode(rm)

	// Step 2: 持久化最新路由模式与锁定目标 ID，随后广播刷新。
	s.mu.Lock()
	s.cfg.RoutingMode = rm
	s.cfg.LockedTarget = s.targetMgr.LockedTargetID()
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// SetAutoJumpOnKey 切换按键时是否自动跳转到目标 AI 应用（false 为默认全局前景模式）。
func (s *StudioService) SetAutoJumpOnKey(enabled bool) (StudioState, error) {
	s.mu.Lock()
	s.cfg.AutoJumpOnKey = enabled
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.actionEngine.SyncAutoJumpOnKey(enabled)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// SetLockedTarget 将控制路由锁定到指定目标应用（绝不意外拉起外部窗口）。
func (s *StudioService) SetLockedTarget(targetID string) (StudioState, error) {
	// Step 1: 更新 TargetManager 锁定目标并持锁写入配置。
	if err := s.targetMgr.SetLockedTarget(targetID); err != nil {
		return s.GetSnapshot(), err
	}
	s.mu.Lock()
	s.cfg.RoutingMode = config.RoutingLocked
	s.cfg.LockedTarget = targetID
	err := s.saveConfigLocked()
	s.mu.Unlock()

	// Step 2: 广播状态更新并在隐藏窗口时推送锁定轻提示。
	s.markDirtyAndBroadcast()
	if adapter, ok := s.targetMgr.Get(targetID); ok {
		s.notifyHUD("Vibe Key Studio", fmt.Sprintf("已锁定控制目标：%s", adapter.Name()))
	}
	return s.GetSnapshot(), err
}

// SetTargetEnabled 开启或停用单个 AI 应用的控制生效范围，并同步持久化禁用列表。
func (s *StudioService) SetTargetEnabled(targetID string, enabled bool) (StudioState, error) {
	// Step 1: 更新 TargetManager 启用集合并在停用当前锁定目标时自动安全回退。
	targetID = strings.TrimSpace(targetID)
	if err := s.targetMgr.SetTargetEnabled(targetID, enabled); err != nil {
		return s.GetSnapshot(), err
	}

	// Step 2: 持久化 DisabledTargets 并同步到 ActionEngine 与前端。
	s.mu.Lock()
	s.cfg.SetTargetEnabled(targetID, enabled)
	s.cfg.LockedTarget = s.targetMgr.LockedTargetID()
	disabledCopy := append([]string(nil), s.cfg.DisabledTargets...)
	saveErr := s.saveConfigLocked()
	s.mu.Unlock()

	s.actionEngine.SyncDisabledTargets(disabledCopy)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), saveErr
}

// SetTargetActionShortcut 录制并保存单个目标应用的自定义动作快捷键（keys 为空则恢复默认）。
func (s *StudioService) SetTargetActionShortcut(targetID string, actionID string, keys []string) (StudioState, error) {
	// Step 1: 规范化并校验目标 ID 与动作 ID。
	targetID = strings.ToLower(strings.TrimSpace(targetID))
	actionID = strings.ToLower(strings.TrimSpace(actionID))
	if !s.targetMgr.HasTarget(targetID) {
		return s.GetSnapshot(), fmt.Errorf("unknown target %q", targetID)
	}
	if actionID == "" {
		return s.GetSnapshot(), fmt.Errorf("actionId is required")
	}

	// Step 2: 持锁写入 ShortcutOverrides、落盘并同步至动作引擎。
	s.mu.Lock()
	if err := s.cfg.SetShortcutOverride(targetID, actionID, keys); err != nil {
		s.mu.Unlock()
		return s.GetSnapshot(), err
	}
	overridesCopy := s.cfg.Clone().ShortcutOverrides
	saveErr := s.saveConfigLocked()
	s.mu.Unlock()

	s.actionEngine.SyncShortcutOverrides(overridesCopy)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), saveErr
}

// ResetTargetShortcuts 清空指定目标应用的全部自定义快捷键覆写，恢复出厂默认。
func (s *StudioService) ResetTargetShortcuts(targetID string) (StudioState, error) {
	// Step 1: 校验目标是否存在并在写锁下清空该应用的覆写表。
	targetID = strings.ToLower(strings.TrimSpace(targetID))
	if !s.targetMgr.HasTarget(targetID) {
		return s.GetSnapshot(), fmt.Errorf("unknown target %q", targetID)
	}
	s.mu.Lock()
	s.cfg.ResetShortcutOverrides(targetID)
	overridesCopy := s.cfg.Clone().ShortcutOverrides
	saveErr := s.saveConfigLocked()
	s.mu.Unlock()

	// Step 2: 同步动作引擎并广播最新状态。
	s.actionEngine.SyncShortcutOverrides(overridesCopy)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), saveErr
}

// CycleTarget 按步长在已启用的 AI 目标应用之间循环切换并锁定。
func (s *StudioService) CycleTarget(delta int) (StudioState, error) {
	// Step 1: 通过 TargetManager 计算下一个可用目标并持久化锁定配置。
	nextID, err := s.targetMgr.CycleTarget(delta)
	if err != nil {
		return s.GetSnapshot(), err
	}
	s.mu.Lock()
	s.cfg.RoutingMode = config.RoutingLocked
	s.cfg.LockedTarget = nextID
	saveErr := s.saveConfigLocked()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), saveErr
}

// FocusTarget 显式聚焦指定目标应用窗口（可选同时锁定控制路由）。
func (s *StudioService) FocusTarget(targetID string, lock bool) (StudioState, error) {
	// Step 1: 若请求锁定则先持久化锁定目标。
	if lock {
		if _, err := s.SetLockedTarget(targetID); err != nil {
			return s.GetSnapshot(), err
		}
	}

	// Step 2: 在 3 秒超时内通过动作引擎显式执行聚焦动作并广播状态。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s.actionEngine.ExecuteAction(ctx, "ui", "目标选择", "聚焦", targets.ActionFocus, targetID, nil)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// SaveCustomProfile 创建或更新用户自定义 AI 应用 Profile（空 ID 自动派生安全标识符）。
func (s *StudioService) SaveCustomProfile(input CustomProfileInput) (StudioState, error) {
	// Step 1: 准备动作映射并补齐默认 focus 激活规格。
	actions := input.Actions
	if actions == nil {
		actions = map[string]config.ActionSpec{}
	}
	if _, ok := actions[string(targets.ActionFocus)]; !ok {
		actions[string(targets.ActionFocus)] = config.ActionSpec{Type: "activate"}
	}

	// Step 2: 构造 ProfileSpec 并委托 TargetManager 校验保存与注册。
	spec := config.ProfileSpec{
		Version:     config.CurrentProfileVersion,
		ID:          strings.TrimSpace(input.ID),
		Name:        strings.TrimSpace(input.Name),
		AccentColor: strings.TrimSpace(input.AccentColor),
		Match:       config.MatchRule{BundleIDs: input.BundleIDs, ProcessNames: input.ProcessNames},
		Activation:  config.ActivationConfig{ActivateBeforeAction: true, DelayMs: 60},
		Actions:     actions,
		Status:      config.StatusConfig{Source: "http_hook", IdleTimeoutSec: 300},
	}
	if _, err := s.targetMgr.SaveCustomProfile(spec); err != nil {
		return s.GetSnapshot(), err
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// DeleteCustomProfile 删除用户自定义应用 Profile，同时清理遗留的快捷键覆写与禁用记录。
func (s *StudioService) DeleteCustomProfile(targetID string) (StudioState, error) {
	// Step 1: 从 TargetManager 与磁盘删除自定义 Profile 文件。
	cleanID := strings.ToLower(strings.TrimSpace(targetID))
	if err := s.targetMgr.DeleteCustomProfile(targetID); err != nil {
		return s.GetSnapshot(), err
	}

	// Step 2: 清理该 Profile 遗留在 AppConfig 中的 ShortcutOverrides 与 DisabledTargets 并落盘。
	s.mu.Lock()
	s.cfg.ResetShortcutOverrides(cleanID)
	s.cfg.SetTargetEnabled(cleanID, true)
	s.cfg.LockedTarget = s.targetMgr.LockedTargetID()
	overridesCopy := s.cfg.Clone().ShortcutOverrides
	disabledCopy := append([]string(nil), s.cfg.DisabledTargets...)
	saveErr := s.saveConfigLocked()
	s.mu.Unlock()

	// Step 3: 将清理结果同步至动作引擎并广播状态刷新。
	s.actionEngine.SyncShortcutOverrides(overridesCopy)
	s.actionEngine.SyncDisabledTargets(disabledCopy)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), saveErr
}
