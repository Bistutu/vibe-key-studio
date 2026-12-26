package app

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/engine"
	"keymote/internal/targets"
)

// buildSnapshot 聚合权限、硬件、目标、功能层、Hook、活动日志与持久化统计生成完整 StudioState。
func (s *StudioService) buildSnapshot(revision uint64, updatedAt time.Time) StudioState {
	// Step 1: 采集权限、设备状态、当前前景应用与配置读锁副本。
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	perms := s.exec.CheckPermissions()
	dev := s.au05Mgr.State()
	if dev.InputMonitoringGranted {
		perms.InputMonitoring = true
	}
	front, _ := s.exec.FrontmostApp(ctx)
	cfgCopy, hookRunning, clearedAt, lastHooks := s.snapshotMetaLocked()

	// Step 2: 分模块组装目标、功能层、内置与自定义预设目录、Hook、活动记录、设备与统计视图。
	targetViews := s.buildTargetViews(ctx, cfgCopy)
	engineLayers := s.actionEngine.Layers()
	customPresets := s.getCustomKeymapPresets()
	layerViews := buildLayerViews(engineLayers)
	keymapPreset := config.DetectKeymapPreset(engineLayers, customPresets)
	keymapPresets := config.KeymapPresetCatalogWithCustom(customPresets)
	hookViews := s.buildHookViews(lastHooks)
	activities := buildActivityViews(s.actionEngine.Activities(), clearedAt)
	deviceSnap := buildDeviceSnapshot(dev, cfgCopy)

	// Step 3: 组合并返回最终 StudioState 快照。
	return StudioState{
		Revision:            revision,
		AppName:             "Keymote",
		AppVersion:          s.version,
		GoVersion:           runtime.Version(),
		Platform:            runtime.GOOS,
		Arch:                runtime.GOARCH,
		Theme:               config.NormalizeTheme(cfgCopy.Theme),
		WindowStyle:         config.NormalizeWindowStyle(cfgCopy.WindowStyle),
		HideDockOnClose:     cfgCopy.HideDockOnClose,
		ReducedMotion:       cfgCopy.ReducedMotion,
		ShowHUD:             cfgCopy.ShowHUD,
		OnboardingDismissed: cfgCopy.OnboardingDismissed,
		RoutingMode:         s.targetMgr.RoutingMode(),
		AutoJumpOnKey:       cfgCopy.AutoJumpOnKey,
		ActiveTargetID:      s.targetMgr.ActiveTargetID(),
		FrontmostBundleID:   front.BundleID,
		FrontmostAppName:    front.Name,
		ActiveLayer:         s.actionEngine.ActiveLayer(),
		KeymapPreset:        keymapPreset,
		KeymapPresets:       keymapPresets,
		HookServerURL:       s.hookSrv.BaseURL(),
		HookServerRunning:   hookRunning,
		PTT:                 s.actionEngine.PTTConfig(),
		PTTActive:           s.actionEngine.PTTActive(),
		Permissions:         perms,
		Device:              deviceSnap,
		Layers:              layerViews,
		KeyPreviews:         s.actionEngine.ResolveLayerKeyPreviews(-1),
		Targets:             targetViews,
		Hooks:               hookViews,
		Activities:          activities,
		UsageStats:          s.buildUsageStatsView(),
		UpdatedAt:           updatedAt,
	}
}

// snapshotMetaLocked 在读锁下快速提取配置副本、Hook 运行标志与最近事件时间映射。
func (s *StudioService) snapshotMetaLocked() (*config.AppConfig, bool, time.Time, map[string]time.Time) {
	// Step 1: 持读锁浅拷贝元数据并尽快释放锁。
	s.mu.RLock()
	defer s.mu.RUnlock()
	cfgCopy := s.cfg.Clone()
	lastHooks := make(map[string]time.Time, len(s.lastHookEventAt))
	for k, v := range s.lastHookEventAt {
		lastHooks[k] = v
	}
	return cfgCopy, s.hookRunning, s.activitiesCleared, lastHooks
}

// buildTargetViews 将目标浅列表与用户自定义快捷键覆写合并为前端 TargetView 切片。
func (s *StudioService) buildTargetViews(ctx context.Context, cfgCopy *config.AppConfig) []TargetView {
	// Step 1: 使用零 JSON 拷贝的 ListTargetsShallow 获取目标基础信息与只读动作表。
	targetInfos, targetActions := s.targetMgr.ListTargetsShallow(ctx)
	out := make([]TargetView, 0, len(targetInfos))

	// Step 2: 合并用户自定义快捷键覆写并填充默认字段。
	for i, info := range targetInfos {
		overridden := cfgCopy.OverriddenActionIDs(info.ID)
		actions := mergeTargetActions(targetActions[i], cfgCopy, info.ID, overridden)
		bundleIDs := info.BundleIDs
		if bundleIDs == nil {
			bundleIDs = []string{}
		}
		procNames := info.ProcessNames
		if procNames == nil {
			procNames = []string{}
		}
		accent := info.AccentColor
		if accent == "" {
			accent = "#324e78"
		}
		out = append(out, TargetView{
			ID:                info.ID,
			Name:              info.Name,
			Kind:              info.Kind,
			AccentColor:       accent,
			BundleIDs:         bundleIDs,
			ProcessNames:      procNames,
			Running:           info.Running,
			Enabled:           info.Enabled,
			Status:            info.Status.Status,
			StatusDetail:      info.Status.Detail,
			StatusSource:      info.Status.Source,
			UpdatedAt:         info.Status.UpdatedAt,
			Capabilities:      info.Capabilities,
			Actions:           actions,
			OverriddenActions: overridden,
		})
	}
	return out
}

// mergeTargetActions 在存在自定义覆写时仅分配一次映射并叠加覆写快捷键，否则零分配复用基表。
func mergeTargetActions(
	base map[string]config.ActionSpec,
	cfgCopy *config.AppConfig,
	targetID string,
	overridden []string,
) map[string]config.ActionSpec {
	// Step 1: 无覆写时直接复用只读动作映射以保持零分配。
	if len(overridden) == 0 {
		if base != nil {
			return base
		}
		return map[string]config.ActionSpec{}
	}

	// Step 2: 存在覆写时拷贝基表并将各覆写动作替换为 shortcut 规格。
	actions := make(map[string]config.ActionSpec, len(base)+len(overridden))
	for k, v := range base {
		actions[k] = v
	}
	for _, actID := range overridden {
		if keys := cfgCopy.GetShortcutOverride(targetID, actID); len(keys) > 0 {
			actions[actID] = config.ActionSpec{Type: "shortcut", Keys: keys}
		}
	}
	return actions
}

// buildLayerViews 将引擎功能层配置转换为前端 LayerView 列表。
func buildLayerViews(engineLayers []config.LayerConfig) []LayerView {
	// Step 1: 逐层转换 3 枚物理按键与无极旋钮绑定配置。
	layerViews := make([]LayerView, 0, len(engineLayers))
	for idx, l := range engineLayers {
		keys := make([]KeySlotView, 0, 3)
		for k := 0; k < 3; k++ {
			keys = append(keys, buildSingleKeySlotView(l.Keys, k))
		}
		layerViews = append(layerViews, LayerView{
			Index:    idx,
			ID:       l.ID,
			Name:     fmt.Sprintf("Layer %d: %s", idx+1, strings.TrimPrefix(l.Name, fmt.Sprintf("Layer %d: ", idx+1))),
			Subtitle: l.Description,
			Keys:     keys,
			Knob: KnobView{
				CW:          l.Knob.CW,
				CCW:         l.Knob.CCW,
				Press:       l.Knob.Press,
				DoublePress: l.Knob.DoublePress,
				LongPress:   l.Knob.LongPress,
			},
		})
	}
	return layerViews
}

// buildSingleKeySlotView 构造第 k 枚按键的标准化视图，缺失槽位自动回退默认配置。
func buildSingleKeySlotView(slots []config.KeySlotConfig, k int) KeySlotView {
	// Step 1: 槽位越界时返回安全的默认聚焦按键配置。
	if k >= len(slots) {
		return KeySlotView{
			Label:  fmt.Sprintf("Key %d", k+1),
			Mode:   config.KeyModeTapHold,
			Short:  string(targets.ActionFocus),
			Double: "none",
			Long:   string(targets.ActionFocus),
		}
	}

	// Step 2: 规范化槽位模式、双击默认值与目标覆写字段。
	slot := slots[k]
	override := slot.ShortTarget
	if override == "" {
		override = slot.LongTarget
	}
	mode := slot.Mode
	if mode == "" {
		mode = config.KeyModeTapHold
	}
	dbl := strings.TrimSpace(slot.Double)
	if dbl == "" {
		dbl = "none"
	}
	return KeySlotView{
		Label:          slot.Label,
		Mode:           mode,
		Short:          slot.Short,
		Double:         dbl,
		Long:           slot.Long,
		TargetOverride: override,
		DoubleTarget:   slot.DoubleTarget,
	}
}

// buildHookViews 将缓存的 Hook 安装状态与最近事件时间组装为 HookView 列表。
func (s *StudioService) buildHookViews(lastHooks map[string]time.Time) []HookView {
	// Step 1: 读取缓存的 Hook 检测状态并附加最近一次回调时间戳。
	hookStatuses := s.getHookStatuses()
	hookViews := make([]HookView, 0, len(hookStatuses))
	for _, hs := range hookStatuses {
		hv := HookView{
			TargetID:   hs.TargetID,
			Name:       hs.Name,
			ConfigPath: hs.ConfigPath,
			Installed:  hs.Installed,
			Supported:  true,
			Note:       hs.Notes,
		}
		if t, ok := lastHooks[hs.TargetID]; ok && !t.IsZero() {
			hv.LastEventAt = t.Format(time.RFC3339)
		}
		hookViews = append(hookViews, hv)
	}
	return hookViews
}

// buildActivityViews 按用户清空时间戳过滤环形缓冲区中的最近 100 条活动日志。
func buildActivityViews(raw []engine.ActivityEntry, clearedAt time.Time) []engine.ActivityEntry {
	// Step 1: 过滤清空时间点之前的旧记录并保留倒序顺序。
	out := make([]engine.ActivityEntry, 0, len(raw))
	for _, a := range raw {
		if !clearedAt.IsZero() && a.Timestamp.Before(clearedAt) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// buildDeviceSnapshot 合并持久化设备偏好与实时 AU05 遥测构建 DeviceSnapshot。
func buildDeviceSnapshot(dev au05.DeviceState, cfgCopy *config.AppConfig) DeviceSnapshot {
	// Step 1: 提取当前按下的控制索引与合并后的硬件及手势设置。
	pressed := make([]int, 0, len(dev.PressedControls))
	for _, c := range dev.PressedControls {
		pressed = append(pressed, int(c))
	}
	hwSettings := buildHardwareSettings(dev, cfgCopy)

	// Step 2: 规范化未连接时的电量与版本占位文本。
	battery := dev.BatteryPercent
	if !dev.Connected {
		battery = -1
	}
	fw := defaultIfEmpty(dev.FirmwareVersion, "—")
	hw := defaultIfEmpty(dev.HardwareVersion, "—")
	sn := defaultIfEmpty(dev.DeviceSN, "未连接")

	return DeviceSnapshot{
		TransportMode:    string(dev.Mode),
		Connected:        dev.Connected,
		BodyOnline:       dev.DeviceOnline,
		VID:              dev.VendorID,
		PID:              dev.ProductID,
		Product:          "Ulanzi AU05 Vibe Key",
		FirmwareVersion:  fw,
		HardwareVersion:  hw,
		SerialNumber:     sn,
		BatteryLevel:     battery,
		BatteryVoltageMV: dev.BatteryVoltageMV,
		Charging:         dev.Charging,
		Interface2Seized: dev.Interface2Seized,
		ConnectionHint:   dev.ConnectionHint,
		Settings:         hwSettings,
		PressedControls:  pressed,
	}
}

// buildHardwareSettings 将本地偏好与已连接设备的实时寄存器回读合并为 HardwareSettings。
func buildHardwareSettings(dev au05.DeviceState, cfgCopy *config.AppConfig) HardwareSettings {
	// Step 1: 用本地持久化配置初始化硬件与手势/滚轮参数。
	micNR := min(int(cfgCopy.Device.MicNRLevel), 2)
	hwSettings := HardwareSettings{
		StandbySec:        cfgCopy.Device.StandbySec,
		SleepSec:          cfgCopy.Device.SleepSec,
		MicNoiseReduction: micNR,
		LEDMode:           ledModeCodeToString(cfgCopy.Device.LEDMode),
		LEDBrightness:     int(cfgCopy.Device.LEDBrightness),
		LongPressMs:       cfgCopy.Device.LongPressMs,
		DoublePressMs:     cfgCopy.Device.DoublePressMs,
		ScrollStep:        cfgCopy.Device.ScrollStep,
		NaturalScroll:     cfgCopy.Device.NaturalScroll,
	}

	// Step 2: 设备在线时优先覆盖实时回读到的硬件寄存器值。
	if dev.Connected {
		if dev.StandbySeconds > 0 {
			hwSettings.StandbySec = dev.StandbySeconds
		}
		if dev.SleepSeconds > 0 {
			hwSettings.SleepSec = dev.SleepSeconds
		}
		if dev.NoiseReductionLevel >= 0 {
			hwSettings.MicNoiseReduction = min(dev.NoiseReductionLevel, 2)
		}
		if dev.LEDMode != "" && dev.LEDMode != au05.LEDModeUnknown {
			hwSettings.LEDMode = string(dev.LEDMode)
		}
		if dev.Brightness >= 0 {
			hwSettings.LEDBrightness = dev.Brightness
		}
	}
	return hwSettings
}

// buildUsageStatsView 从独立的持久化 stats.Store 读取无上限统计快照（与 100 条活动日志完全解耦）。
func (s *StudioService) buildUsageStatsView() UsageStats {
	// Step 1: 读取当前本地日期下的真实统计并转为 24 小时切片。
	snap := s.usageStats.Snapshot(time.Now())
	hourly := make([]int, 24)
	copy(hourly, snap.HourlyActivity[:])
	return UsageStats{
		TodayTaps:      snap.TodayTaps,
		TodayVoice:     snap.TodayVoice,
		TotalActions:   snap.TotalActions,
		HourlyActivity: hourly,
	}
}

// defaultIfEmpty 在字符串为空时返回指定的中文或符号占位符。
func defaultIfEmpty(val, fallback string) string {
	if val == "" {
		return fallback
	}
	return val
}
