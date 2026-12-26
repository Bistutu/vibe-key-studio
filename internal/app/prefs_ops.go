package app

import (
	"fmt"
	"strings"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
)

// SetTheme 更新并持久化应用外观主题（"system" | "light" | "dark"）且同步原生窗口外观。
func (s *StudioService) SetTheme(theme string) (StudioState, error) {
	// Step 1: 规范化主题值并在写锁下保存配置。
	normalized := config.NormalizeTheme(theme)
	s.mu.Lock()
	s.cfg.Theme = normalized
	err := s.saveConfigLocked()
	themeFn := s.onThemeSync
	s.mu.Unlock()

	// Step 2: 触发原生窗口外观同步并广播最新快照。
	if themeFn != nil {
		themeFn(normalized)
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// SetWindowStyle 更新并持久化 Meso 窗口背景材质（"solid" | "glass" | "translucent"）。
func (s *StudioService) SetWindowStyle(style string) (StudioState, error) {
	// Step 1: 规范化窗口材质并持久化。
	normalized := config.NormalizeWindowStyle(style)
	s.mu.Lock()
	s.cfg.WindowStyle = normalized
	err := s.saveConfigLocked()
	styleFn := s.onWindowStyleSync
	s.mu.Unlock()

	// Step 2: 同步 macOS Vibrancy 材质并广播状态。
	if styleFn != nil {
		styleFn(normalized)
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// SetHideDockOnClose 更新并持久化“关闭窗口时隐藏程序坞图标”开关。
func (s *StudioService) SetHideDockOnClose(hide bool) (StudioState, error) {
	// Step 1: 持锁更新配置并落盘。
	s.mu.Lock()
	s.cfg.HideDockOnClose = hide
	err := s.saveConfigLocked()
	hideFn := s.onHideDockSync
	s.mu.Unlock()

	// Step 2: 同步原生 Dock ActivationPolicy 并广播最新状态。
	if hideFn != nil {
		hideFn(hide)
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// SetReducedMotion 更新并持久化减弱动态效果偏好。
func (s *StudioService) SetReducedMotion(enabled bool) (StudioState, error) {
	s.mu.Lock()
	s.cfg.ReducedMotion = enabled
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// SetShowHUD 更新并持久化切层与目标锁定系统轻提示开关。
func (s *StudioService) SetShowHUD(enabled bool) (StudioState, error) {
	s.mu.Lock()
	s.cfg.ShowHUD = enabled
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// DismissOnboarding 永久关闭首次运行就绪引导卡片。
func (s *StudioService) DismissOnboarding() (StudioState, error) {
	s.mu.Lock()
	s.cfg.OnboardingDismissed = true
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// ExportConfig 将当前完整 AppConfig 与所有自定义 Profile 导出为格式化 JSON 快照。
func (s *StudioService) ExportConfig() (string, error) {
	// Step 1: 先将内存中的最新配置落盘确保导出一致性。
	s.mu.Lock()
	err := s.saveConfigLocked()
	s.mu.Unlock()
	if err != nil {
		return "", err
	}

	// Step 2: 从存储层打包便携 JSON 配置包。
	data, err := s.store.ExportBundle()
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ImportConfig 校验并导入便携 JSON 配置包，立即同步外观、材质、程序坞策略与 AU05 传输模式。
func (s *StudioService) ImportConfig(rawJSON string) (StudioState, error) {
	// Step 1: 原子校验并导入配置与自定义 Profile。
	imported, err := s.store.ImportBundle([]byte(rawJSON))
	if err != nil {
		return s.GetSnapshot(), err
	}
	imported.Normalize()
	if err := s.targetMgr.SyncCustomProfiles(); err != nil {
		return s.GetSnapshot(), fmt.Errorf("reload custom profiles: %w", err)
	}

	// Step 2: 同步内存配置、TargetManager 与 ActionEngine，并提取所有原生同步回调。
	s.targetMgr.ApplyConfig(&imported)
	s.actionEngine.SyncConfig(imported)
	s.mu.Lock()
	prevMode := s.cfg.Device.TransportMode
	s.cfg = imported.Clone()
	themeFn := s.onThemeSync
	styleFn := s.onWindowStyleSync
	hideFn := s.onHideDockSync
	s.mu.Unlock()

	// Step 3: 同步主题、窗口材质、隐藏 Dock、传输模式与手势窗口，无需重启即可全部生效。
	s.applyImportedRuntimeSideEffects(imported, prevMode, themeFn, styleFn, hideFn)
	s.invalidateHookCache()
	s.invalidateCustomPresetsCache()
	s.syncPersistedPrefsToVirtualDevice()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// applyImportedRuntimeSideEffects 将导入配置中的原生窗口、Dock 与 AU05 运行时副作用即时生效。
func (s *StudioService) applyImportedRuntimeSideEffects(
	imported config.AppConfig,
	prevMode string,
	themeFn func(string),
	styleFn func(string),
	hideFn func(bool),
) {
	// Step 1: 同步原生主题、窗口材质与关闭隐藏 Dock 回调。
	if themeFn != nil {
		themeFn(imported.Theme)
	}
	if styleFn != nil {
		styleFn(imported.WindowStyle)
	}
	if hideFn != nil {
		hideFn(imported.HideDockOnClose)
	}

	// Step 2: 同步 AU05 手势判定阈值，并在传输模式变化时立即切换传输驱动。
	s.au05Mgr.SetLongPressThreshold(time.Duration(imported.Device.LongPressMs) * time.Millisecond)
	s.au05Mgr.SetDoublePressWindow(time.Duration(imported.Device.DoublePressMs) * time.Millisecond)
	nextMode := strings.ToLower(strings.TrimSpace(imported.Device.TransportMode))
	if nextMode != "" && !strings.EqualFold(nextMode, strings.TrimSpace(prevMode)) {
		_ = s.au05Mgr.SetMode(au05.TransportMode(nextMode))
	}
}
