package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"vibe-key-studio/internal/au05"
	"vibe-key-studio/internal/macos"
)

// RunSelfCheck 执行系统一键就绪自检，测量前景/进程探测耗时并检查权限、豆包输入法、目标、Hook 与硬件。
func (s *StudioService) RunSelfCheck() SelfCheckReport {
	// Step 1: 测量 FrontmostApp 与 RunningApps 探测延迟并采集基础权限/设备状态。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tFront := time.Now()
	front, _ := s.exec.FrontmostApp(ctx)
	frontUs := time.Since(tFront).Microseconds()
	tRun := time.Now()
	_, _ = s.exec.RunningApps(ctx)
	runUs := time.Since(tRun).Microseconds()

	perms := s.exec.CheckPermissions()
	dev := s.au05Mgr.State()
	if dev.InputMonitoringGranted {
		perms.InputMonitoring = true
	}

	// Step 2: 汇总权限、豆包输入法、运行中 AI 目标、Hook 服务与 AU05 硬件 6 项诊断结果。
	items := make([]SelfCheckItem, 0, 6)
	items = append(items, buildPermissionSelfCheckItems(perms)...)
	items = append(items, s.buildDoubaoSelfCheckItem())
	items = append(items, s.buildEnvironmentSelfCheckItems(ctx, front.Name, dev)...)

	// Step 3: 返回带时间戳与延迟指标的自检报告。
	return SelfCheckReport{
		CheckedAt:          time.Now().UTC(),
		FrontmostLatencyUs: frontUs,
		RunningLatencyUs:   runUs,
		Items:              items,
	}
}

// buildPermissionSelfCheckItems 生成辅助功能与输入监控两项权限诊断条目。
func buildPermissionSelfCheckItems(perms macos.PermissionStatus) []SelfCheckItem {
	// Step 1: 构造辅助功能与输入监控对应的 pass/warn 状态说明。
	axItem := SelfCheckItem{
		ID:     "accessibility",
		Label:  "辅助功能权限",
		Status: "warn",
		Detail: "尚未授权，请在系统设置中勾选 Vibe Key Studio",
	}
	if perms.Accessibility {
		axItem.Status = "pass"
		axItem.Detail = "已授权，快捷键、豆包右 Option 与输入框定位可用"
	}

	imItem := SelfCheckItem{
		ID:     "input_monitoring",
		Label:  "输入监控权限",
		Status: "warn",
		Detail: "尚未授权（虚拟模拟器模式不受影响）",
	}
	if perms.InputMonitoring {
		imItem.Status = "pass"
		imItem.Detail = "已就绪，可直连 AU05 硬件按键信号"
	}
	return []SelfCheckItem{axItem, imItem}
}

// buildDoubaoSelfCheckItem 检测系统已启用的输入源中是否包含豆包语音输入法。
func (s *StudioService) buildDoubaoSelfCheckItem() SelfCheckItem {
	// Step 1: 读取当前配置的输入源 ID 并扫描系统输入法列表。
	sources := s.exec.ListInputSourceIDs()
	s.mu.RLock()
	wantIME := strings.ToLower(strings.TrimSpace(s.cfg.PTT.InputSourceID))
	s.mu.RUnlock()

	for _, id := range sources {
		low := strings.ToLower(id)
		if (wantIME != "" && strings.Contains(low, wantIME)) || strings.Contains(low, "doubao") {
			return SelfCheckItem{
				ID:     "doubao_ime",
				Label:  "豆包语音输入法",
				Status: "pass",
				Detail: fmt.Sprintf("已检测到输入源：%s", id),
			}
		}
	}

	// Step 2: 未命中豆包输入源时给出友好降级提示。
	return SelfCheckItem{
		ID:     "doubao_ime",
		Label:  "豆包语音输入法",
		Status: "warn",
		Detail: "未检测到豆包输入法，仍可通过右 Option 或自定义热键触发语音",
	}
}

// buildEnvironmentSelfCheckItems 生成运行中 AI 工具、本地 Hook 服务与 AU05 连接状态诊断项。
func (s *StudioService) buildEnvironmentSelfCheckItems(ctx context.Context, frontName string, dev au05.DeviceState) []SelfCheckItem {
	// Step 1: 收集当前运行中的受支持 AI 应用列表。
	runningNames := make([]string, 0, 4)
	for _, info := range s.targetMgr.ListTargets(ctx) {
		if info.Running {
			runningNames = append(runningNames, info.Name)
		}
	}
	targetItem := SelfCheckItem{ID: "ai_targets", Label: "AI 工具探测", Status: "warn", Detail: "当前未检测到运行中的受支持 AI 应用"}
	if len(runningNames) > 0 {
		detail := fmt.Sprintf("检测到 %d 个运行中的 AI 工具：%s", len(runningNames), strings.Join(runningNames, "、"))
		if frontName != "" {
			detail += fmt.Sprintf("（当前前景：%s）", frontName)
		}
		targetItem.Status = "pass"
		targetItem.Detail = detail
	}

	// Step 2: 检查本地回环 Hook 服务监听状态与 AU05 硬件连接状态。
	s.mu.RLock()
	hookRunning := s.hookRunning
	s.mu.RUnlock()
	hookItem := SelfCheckItem{ID: "hook_server", Label: "状态同步服务", Status: "warn", Detail: "本地监听未启动"}
	if hookRunning {
		hookItem.Status = "pass"
		hookItem.Detail = fmt.Sprintf("本地监听中 (%s)", s.hookSrv.BaseURL())
	}

	return []SelfCheckItem{targetItem, hookItem, buildDeviceSelfCheckItem(dev)}
}

// buildDeviceSelfCheckItem 根据 AU05 连接模式与在线状态生成硬件自检条目。
func buildDeviceSelfCheckItem(dev au05.DeviceState) SelfCheckItem {
	// Step 1: 已连接时区分实机在线、虚拟模拟器与休眠态；未连接时返回引导提示。
	if dev.Connected {
		devDetail := "AU05 实机在线"
		if dev.Mode == au05.ModeVirtual {
			devDetail = "虚拟模拟器运行中"
		} else if !dev.DeviceOnline {
			devDetail = "接收器在线，设备本体休眠中"
		}
		return SelfCheckItem{ID: "au05_device", Label: "AU05 硬件连接", Status: "pass", Detail: devDetail}
	}
	hint := defaultIfEmpty(dev.ConnectionHint, "未检测到 AU05，可插上接收器或切换虚拟模拟器")
	return SelfCheckItem{ID: "au05_device", Label: "AU05 硬件连接", Status: "warn", Detail: hint}
}
