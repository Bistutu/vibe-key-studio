package app

import (
	"fmt"
	"strings"
	"time"

	"vibe-key-studio/internal/targets"
)

// InstallHook 为支持的 AI 应用一键无损安装状态同步 Hook 并刷新缓存。
func (s *StudioService) InstallHook(targetID string) (StudioState, error) {
	if _, err := s.hookInstaller.InstallHook(targetID); err != nil {
		return s.GetSnapshot(), err
	}
	s.invalidateHookCache()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// UninstallHook 移除指定 AI 应用的 Vibe Key 状态同步 Hook 并刷新缓存。
func (s *StudioService) UninstallHook(targetID string) (StudioState, error) {
	if _, err := s.hookInstaller.UninstallHook(targetID); err != nil {
		return s.GetSnapshot(), err
	}
	s.invalidateHookCache()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// SimulateStatus 手动注入一条目标 Agent 状态事件（用于调试情境键帽与状态流）。
func (s *StudioService) SimulateStatus(targetID string, status string, detail string) (StudioState, error) {
	// Step 1: 校验目标存在性与目标状态枚举合法性。
	targetID = strings.TrimSpace(targetID)
	if _, ok := s.targetMgr.Get(targetID); !ok {
		return s.GetSnapshot(), fmt.Errorf("unknown target %q", targetID)
	}
	st := targets.AgentStatus(strings.ToLower(strings.TrimSpace(status)))
	switch st {
	case targets.StatusOffline, targets.StatusIdle, targets.StatusRunning,
		targets.StatusWaitingApproval, targets.StatusDone, targets.StatusError:
	default:
		return s.GetSnapshot(), fmt.Errorf("invalid agent status %q", status)
	}

	// Step 2: 写入状态快照、记录 Hook 活动日志并触发状态广播。
	snap := targets.StatusSnapshot{
		TargetID:  targetID,
		Status:    st,
		Detail:    detail,
		Source:    "manual",
		UpdatedAt: time.Now().UTC(),
	}
	s.mu.Lock()
	s.lastHookEventAt[targetID] = snap.UpdatedAt
	s.mu.Unlock()
	s.targetMgr.UpdateStatus(snap)
	s.actionEngine.RecordHookActivity(snap)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// RequestAccessibility 触发 macOS 辅助功能系统授权提示并即时刷新权限状态。
func (s *StudioService) RequestAccessibility() (StudioState, error) {
	err := s.exec.RequestAccessibility()
	RefreshPermissions(s)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// OpenSystemSettings 打开 macOS 隐私与安全性中的辅助功能或输入监控设置面板。
func (s *StudioService) OpenSystemSettings(pane string) error {
	return s.exec.OpenSystemSettings(pane)
}
