package app

import (
	"net/http"
	"net/url"
	"strings"

	"keymote/internal/config"
)

// registerAllRoutes 将 HTTP Bridge 的全部路由按领域分组注册到多路复用器。
func (bc *bridgeContext) registerAllRoutes(mux *http.ServeMux) {
	bc.registerCoreRoutes(mux)
	bc.registerPrefsAndConfigRoutes(mux)
	bc.registerTargetAndProfileRoutes(mux)
	bc.registerKeymapAndInputRoutes(mux)
	bc.registerDeviceAndHookRoutes(mux)
}

// registerCoreRoutes 注册健康检查、快照查询、自检、动态清理、统计重置与 SSE 路由。
func (bc *bridgeContext) registerCoreRoutes(mux *http.ServeMux) {
	// Step 1: 注册健康探针、快照读取与 Ping 路由。
	mux.HandleFunc("/health", bc.handleHealth)
	mux.HandleFunc("/api/state", bc.handleState)
	mux.HandleFunc("/api/snapshot", bc.handleState)
	mux.HandleFunc("/api/ping", bc.handlePing)

	// Step 2: 注册环境自检、活动流清空、使用统计重置与 SSE 事件流路由。
	mux.HandleFunc("/api/self-check", bc.handleSelfCheck)
	mux.HandleFunc("/api/activities/clear", bc.handleClearActivities)
	mux.HandleFunc("/api/stats/reset", bc.handleResetUsageStats)
	mux.HandleFunc("/api/events", bc.handleSSEEvents)
}

// registerPrefsAndConfigRoutes 注册外观主题、窗口样式、引导状态与配置导入导出路由。
func (bc *bridgeContext) registerPrefsAndConfigRoutes(mux *http.ServeMux) {
	// Step 1: 注册主题、窗口材质、Dock 隐藏、减弱动态与 HUD 开关路由。
	mux.HandleFunc("/api/theme", bc.handleSetTheme)
	mux.HandleFunc("/api/window-style", bc.handleSetWindowStyle)
	mux.HandleFunc("/api/hide-dock-on-close", bc.handleSetHideDock)
	mux.HandleFunc("/api/reduced-motion", bc.handleSetReducedMotion)
	mux.HandleFunc("/api/show-hud", bc.handleSetShowHUD)

	// Step 2: 注册引导页关闭与 JSON 配置导入导出路由。
	mux.HandleFunc("/api/onboarding/dismiss", bc.handleDismissOnboarding)
	mux.HandleFunc("/api/config/export", bc.handleExportConfig)
	mux.HandleFunc("/api/config/import", bc.handleImportConfig)
}

// registerTargetAndProfileRoutes 注册路由模式、目标启停、快捷键覆盖与自定义档案路由。
func (bc *bridgeContext) registerTargetAndProfileRoutes(mux *http.ServeMux) {
	// Step 1: 注册路由模式、自动跳窗、锁定目标与应用启停路由。
	mux.HandleFunc("/api/routing-mode", bc.handleSetRoutingMode)
	mux.HandleFunc("/api/auto-jump-on-key", bc.handleSetAutoJump)
	mux.HandleFunc("/api/locked-target", bc.handleSetLockedTarget)
	mux.HandleFunc("/api/target/enabled", bc.handleSetTargetEnabled)

	// Step 2: 注册单应用快捷键覆盖、重置、切换焦点与自定义档案管理路由。
	mux.HandleFunc("/api/target/shortcut", bc.handleSetTargetShortcut)
	mux.HandleFunc("/api/target/shortcut/reset", bc.handleResetTargetShortcuts)
	mux.HandleFunc("/api/active-target", bc.handleFocusTarget)
	mux.HandleFunc("/api/profiles", bc.handleSaveProfile)
	mux.HandleFunc("/api/profiles/delete", bc.handleDeleteProfile)
}

// registerKeymapAndInputRoutes 注册键位层管理、预设库增删改查、输入模拟、PTT 与动作执行路由。
func (bc *bridgeContext) registerKeymapAndInputRoutes(mux *http.ServeMux) {
	// Step 1: 注册活动层切换、层更新、层重置与键位预设库管理路由。
	mux.HandleFunc("/api/active-layer", bc.handleSetLayer)
	mux.HandleFunc("/api/layer", bc.handleUpdateLayer)
	mux.HandleFunc("/api/layer/reset", bc.handleResetLayer)
	mux.HandleFunc("/api/presets/apply", bc.handleApplyKeymapPreset)
	mux.HandleFunc("/api/presets/save", bc.handleSaveCustomKeymapPreset)
	mux.HandleFunc("/api/presets/import", bc.handleImportKeymapPreset)
	mux.HandleFunc("/api/presets/", bc.handlePresetSubroute)

	// Step 2: 注册按键模拟、长按模拟、PTT 设置、动作执行与状态模拟路由。
	mux.HandleFunc("/api/trigger", bc.handleSimulateInput)
	mux.HandleFunc("/api/key-hold", bc.handleSimulateKeyHold)
	mux.HandleFunc("/api/ptt", bc.handleUpdatePTT)
	mux.HandleFunc("/api/execute", bc.handleTriggerAction)
	mux.HandleFunc("/api/simulate-status", bc.handleSimulateStatus)
}

// registerDeviceAndHookRoutes 注册 Hook 安装、权限引导与 AU05 硬件设备控制路由。
func (bc *bridgeContext) registerDeviceAndHookRoutes(mux *http.ServeMux) {
	// Step 1: 注册 Hook 启停与系统权限引导路由。
	mux.HandleFunc("/api/hooks/install", bc.handleInstallHook)
	mux.HandleFunc("/api/hooks/uninstall", bc.handleUninstallHook)
	mux.HandleFunc("/api/permissions/accessibility", bc.handleRequestAccessibility)
	mux.HandleFunc("/api/permissions/open-settings", bc.handleOpenSystemSettings)

	// Step 2: 注册设备传输模式、硬件参数设置、重连与安全断开路由。
	mux.HandleFunc("/api/device/transport", bc.handleSetTransportMode)
	mux.HandleFunc("/api/device/settings", bc.handleUpdateDeviceSettings)
	mux.HandleFunc("/api/device/reconnect", bc.handleReconnectDevice)
	mux.HandleFunc("/api/device/disconnect", bc.handleDisconnectDevice)
}

// handleHealth 返回桥接服务运行状态、Hook 地址与当前活动层。
func (bc *bridgeContext) handleHealth(w http.ResponseWriter, r *http.Request) {
	// Step 1: 校验 GET 方法并返回服务健康检查与 Hook 入口地址。
	if !requireBridgeMethod(w, r, http.MethodGet) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"service":     "keymote-bridge",
		"hookServer":  HookServerURL(bc.svc),
		"activeLayer": bc.svc.GetSnapshot().ActiveLayer,
	})
}

// handleState 返回当前完整 StudioState 快照。
func (bc *bridgeContext) handleState(w http.ResponseWriter, r *http.Request) {
	if !requireBridgeMethod(w, r, http.MethodGet) {
		return
	}
	writeJSON(w, http.StatusOK, bc.svc.GetSnapshot())
}

// handlePing 处理前端或测试脚本的连通性探测请求。
func (bc *bridgeContext) handlePing(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码消息体并返回带前缀的连通性回声响应。
	var req struct {
		Message string `json:"message"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"reply": bc.svc.Ping(req.Message)})
}

// handleSelfCheck 执行环境与设备自检并返回报告。
func (bc *bridgeContext) handleSelfCheck(w http.ResponseWriter, r *http.Request) {
	if !requireBridgeMethod(w, r, http.MethodPost) {
		return
	}
	writeJSON(w, http.StatusOK, bc.svc.RunSelfCheck())
}

// handleClearActivities 清空活动流记录并返回最新状态。
func (bc *bridgeContext) handleClearActivities(w http.ResponseWriter, r *http.Request) {
	if !requireBridgeMethod(w, r, http.MethodPost) {
		return
	}
	writeJSON(w, http.StatusOK, bc.svc.ClearActivities())
}

// handleResetUsageStats 重置持久化使用统计并返回最新状态。
func (bc *bridgeContext) handleResetUsageStats(w http.ResponseWriter, r *http.Request) {
	if !requireBridgeMethod(w, r, http.MethodPost) {
		return
	}
	st, err := bc.svc.ResetUsageStats()
	writeStateOrErr(w, st, err)
}

// handleSetTheme 更新界面主题设置。
func (bc *bridgeContext) handleSetTheme(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码主题参数并委托服务更新与广播。
	var req struct {
		Theme string `json:"theme"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SetTheme(req.Theme)
	writeStateOrErr(w, st, err)
}

// handleSetWindowStyle 更新窗口材质样式，兼容 style 与 windowStyle 字段。
func (bc *bridgeContext) handleSetWindowStyle(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码样式字段并兼容 style / windowStyle 别名。
	var req struct {
		Style       string `json:"style"`
		WindowStyle string `json:"windowStyle"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	style := req.Style
	if style == "" {
		style = req.WindowStyle
	}
	// Step 2: 写入窗口样式配置并返回最新状态。
	st, err := bc.svc.SetWindowStyle(style)
	writeStateOrErr(w, st, err)
}

// handleSetHideDock 更新关闭窗口隐藏 Dock 开关，兼容多种布尔字段名。
func (bc *bridgeContext) handleSetHideDock(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码请求体并兼容 hide、hideDockOnClose 与 enabled 字段。
	var req struct {
		Hide            *bool `json:"hide"`
		HideDockOnClose *bool `json:"hideDockOnClose"`
		Enabled         *bool `json:"enabled"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	hide := false
	switch {
	case req.Hide != nil:
		hide = *req.Hide
	case req.HideDockOnClose != nil:
		hide = *req.HideDockOnClose
	case req.Enabled != nil:
		hide = *req.Enabled
	}

	// Step 2: 应用配置并返回最新状态。
	st, err := bc.svc.SetHideDockOnClose(hide)
	writeStateOrErr(w, st, err)
}

// handleSetReducedMotion 更新减弱动态效果偏好。
func (bc *bridgeContext) handleSetReducedMotion(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码布尔开关并写入减弱动态配置。
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SetReducedMotion(req.Enabled)
	writeStateOrErr(w, st, err)
}

// handleSetShowHUD 更新屏幕浮层 HUD 显示开关。
func (bc *bridgeContext) handleSetShowHUD(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码布尔开关并更新 HUD 显示偏好。
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SetShowHUD(req.Enabled)
	writeStateOrErr(w, st, err)
}

// handleDismissOnboarding 标记首次启动引导已完成。
func (bc *bridgeContext) handleDismissOnboarding(w http.ResponseWriter, r *http.Request) {
	if !requireBridgeMethod(w, r, http.MethodPost) {
		return
	}
	st, err := bc.svc.DismissOnboarding()
	writeStateOrErr(w, st, err)
}

// handleExportConfig 导出当前配置 JSON 字符串。
func (bc *bridgeContext) handleExportConfig(w http.ResponseWriter, r *http.Request) {
	// Step 1: 校验 GET 方法并导出持久化配置 JSON。
	if !requireBridgeMethod(w, r, http.MethodGet) {
		return
	}
	raw, err := bc.svc.ExportConfig()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"json": raw})
}

// handleImportConfig 导入配置 JSON 并同步运行时状态。
func (bc *bridgeContext) handleImportConfig(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码配置 JSON 并交由服务校验、导入与同步。
	var req struct {
		JSON string `json:"json"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.ImportConfig(req.JSON)
	writeStateOrErr(w, st, err)
}

// handleSetRoutingMode 更新目标应用路由模式。
func (bc *bridgeContext) handleSetRoutingMode(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码路由模式并更新目标调度器配置。
	var req struct {
		Mode string `json:"mode"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SetRoutingMode(req.Mode)
	writeStateOrErr(w, st, err)
}

// handleSetAutoJump 更新按键前自动拉起窗口开关。
func (bc *bridgeContext) handleSetAutoJump(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码自动跳窗开关并持久化配置。
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SetAutoJumpOnKey(req.Enabled)
	writeStateOrErr(w, st, err)
}

// handleSetLockedTarget 更新锁定目标应用 ID。
func (bc *bridgeContext) handleSetLockedTarget(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码目标 ID 并更新锁定目标配置。
	var req struct {
		TargetID string `json:"targetId"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SetLockedTarget(req.TargetID)
	writeStateOrErr(w, st, err)
}

// handleSetTargetEnabled 启用或停用指定目标应用。
func (bc *bridgeContext) handleSetTargetEnabled(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码目标 ID 与启停开关并委托服务更新。
	var req struct {
		TargetID string `json:"targetId"`
		Enabled  bool   `json:"enabled"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SetTargetEnabled(req.TargetID, req.Enabled)
	writeStateOrErr(w, st, err)
}

// handleSetTargetShortcut 为指定目标动作保存自定义快捷键覆盖。
func (bc *bridgeContext) handleSetTargetShortcut(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码目标、动作与键位数组并写入快捷键覆盖。
	var req struct {
		TargetID string   `json:"targetId"`
		ActionID string   `json:"actionId"`
		Keys     []string `json:"keys"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SetTargetActionShortcut(req.TargetID, req.ActionID, req.Keys)
	writeStateOrErr(w, st, err)
}

// handleResetTargetShortcuts 重置指定目标的全部自定义快捷键。
func (bc *bridgeContext) handleResetTargetShortcuts(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码目标 ID 并清除该目标的所有快捷键覆盖。
	var req struct {
		TargetID string `json:"targetId"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.ResetTargetShortcuts(req.TargetID)
	writeStateOrErr(w, st, err)
}

// handleFocusTarget 聚焦指定目标应用并按需锁定。
func (bc *bridgeContext) handleFocusTarget(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码目标 ID 与锁定标志并触发窗口激活。
	var req struct {
		TargetID string `json:"targetId"`
		Lock     bool   `json:"lock"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.FocusTarget(req.TargetID, req.Lock)
	writeStateOrErr(w, st, err)
}

// handleSaveProfile 保存自定义应用档案，未启用令牌时拦截高危 CLI/AppleScript 动作。
func (bc *bridgeContext) handleSaveProfile(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码档案请求体并检查无令牌场景下的高危动作拦截。
	var req CustomProfileInput
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	if bc.bridgeToken == "" && containsUnsafeProfileActions(req.Actions) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "cli/applescript profile actions via HTTP bridge require VIBE_KEY_BRIDGE_TOKEN"})
		return
	}
	// Step 2: 持久化自定义档案并返回最新状态。
	st, err := bc.svc.SaveCustomProfile(req)
	writeStateOrErr(w, st, err)
}

// handleDeleteProfile 删除指定自定义应用档案。
func (bc *bridgeContext) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码待删除目标 ID 并执行档案清理。
	var req struct {
		TargetID string `json:"targetId"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.DeleteCustomProfile(req.TargetID)
	writeStateOrErr(w, st, err)
}

// handleSetLayer 切换当前活动键位层。
func (bc *bridgeContext) handleSetLayer(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码目标层索引并切换活动层。
	var req struct {
		LayerIndex int `json:"layerIndex"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SetLayer(req.LayerIndex)
	writeStateOrErr(w, st, err)
}

// handleUpdateLayer 更新指定键位层的键槽绑定。
func (bc *bridgeContext) handleUpdateLayer(w http.ResponseWriter, r *http.Request) {
	var req LayerView
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.UpdateLayerKeymap(req)
	writeStateOrErr(w, st, err)
}

// handleResetLayer 将指定键位层恢复默认键位。
func (bc *bridgeContext) handleResetLayer(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码层索引并恢复出厂默认键位。
	var req struct {
		LayerIndex int `json:"layerIndex"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.ResetLayer(req.LayerIndex)
	writeStateOrErr(w, st, err)
}

// handleApplyKeymapPreset 应用指定的内置或自定义键位预设方案并返回最新状态。
func (bc *bridgeContext) handleApplyKeymapPreset(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码预设 ID（兼容 presetId 与 id 字段）并应用对应预设方案。
	var req struct {
		PresetID string `json:"presetId"`
		ID       string `json:"id"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	presetID := req.PresetID
	if presetID == "" {
		presetID = req.ID
	}
	st, err := bc.svc.ApplyKeymapPreset(presetID)
	writeStateOrErr(w, st, err)
}

// handleSaveCustomKeymapPreset 创建或更新用户自定义键位预设并返回最新状态。
func (bc *bridgeContext) handleSaveCustomKeymapPreset(w http.ResponseWriter, r *http.Request) {
	var req SaveKeymapPresetRequest
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SaveCustomKeymapPreset(req)
	writeStateOrErr(w, st, err)
}

// handleImportKeymapPreset 解析并导入外部键位预设 JSON（可选立即应用）并返回最新状态。
func (bc *bridgeContext) handleImportKeymapPreset(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码导入 JSON 字符串与是否立即应用标志。
	var req struct {
		JSON     string `json:"json"`
		ApplyNow bool   `json:"applyNow"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.ImportKeymapPresetJSON(req.JSON, req.ApplyNow)
	writeStateOrErr(w, st, err)
}

// handlePresetSubroute 分发 DELETE /api/presets/{id} 与 GET /api/presets/{id}/export 路径参数请求。
func (bc *bridgeContext) handlePresetSubroute(w http.ResponseWriter, r *http.Request) {
	// Step 1: 剥离 /api/presets/ 前缀并解析预设 ID 及可选子动作。
	rest := strings.TrimPrefix(r.URL.Path, "/api/presets/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "missing preset id"})
		return
	}
	rawID, err := url.PathUnescape(parts[0])
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid preset id encoding"})
		return
	}

	// Step 2: 根据路径段数分派至导出 JSON 或删除自定义预设处理分支。
	if len(parts) == 2 && parts[1] == "export" {
		if !requireBridgeMethod(w, r, http.MethodGet) {
			return
		}
		raw, expErr := bc.svc.ExportKeymapPresetJSON(rawID)
		if expErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": expErr.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"json": raw})
		return
	}
	if len(parts) == 1 {
		if !requireBridgeMethod(w, r, http.MethodDelete) {
			return
		}
		st, delErr := bc.svc.DeleteCustomKeymapPreset(rawID)
		writeStateOrErr(w, st, delErr)
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown preset endpoint"})
}

// handleSimulateInput 模拟硬件按键或旋钮手势输入。
func (bc *bridgeContext) handleSimulateInput(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码控件编号与手势名称并注入动作引擎。
	var req struct {
		Control int    `json:"control"`
		Gesture string `json:"gesture"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SimulateInput(req.Control, req.Gesture)
	writeStateOrErr(w, st, err)
}

// handleSimulateKeyHold 模拟按键按下或松开事件（用于 PTT 测试）。
func (bc *bridgeContext) handleSimulateKeyHold(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码控件编号与按下状态并驱动按住说话引擎。
	var req struct {
		Control int  `json:"control"`
		Down    bool `json:"down"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SimulateKeyHold(req.Control, req.Down)
	writeStateOrErr(w, st, err)
}

// handleUpdatePTT 更新按住说话（PTT）配置。
func (bc *bridgeContext) handleUpdatePTT(w http.ResponseWriter, r *http.Request) {
	var req config.PTTConfig
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.UpdatePTTConfig(req)
	writeStateOrErr(w, st, err)
}

// handleTriggerAction 直接触发指定目标的语义动作。
func (bc *bridgeContext) handleTriggerAction(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码目标 ID 与动作 ID 并立即执行。
	var req struct {
		TargetID string `json:"targetId"`
		ActionID string `json:"actionId"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.TriggerAction(req.TargetID, req.ActionID)
	writeStateOrErr(w, st, err)
}

// handleSimulateStatus 模拟指定目标的 AI 代理状态事件。
func (bc *bridgeContext) handleSimulateStatus(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码模拟状态负载并提交给目标状态管理器。
	var req struct {
		TargetID string `json:"targetId"`
		Status   string `json:"status"`
		Detail   string `json:"detail"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SimulateStatus(req.TargetID, req.Status, req.Detail)
	writeStateOrErr(w, st, err)
}

// handleInstallHook 为指定目标安装状态回传 Hook。
func (bc *bridgeContext) handleInstallHook(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码目标 ID 并执行对应 CLI/IDE 的 Hook 安装。
	var req struct {
		TargetID string `json:"targetId"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.InstallHook(req.TargetID)
	writeStateOrErr(w, st, err)
}

// handleUninstallHook 卸载指定目标的状态回传 Hook。
func (bc *bridgeContext) handleUninstallHook(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码目标 ID 并卸载对应目标的 Hook 配置。
	var req struct {
		TargetID string `json:"targetId"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.UninstallHook(req.TargetID)
	writeStateOrErr(w, st, err)
}

// handleRequestAccessibility 触发辅助功能权限授权请求并返回状态。
func (bc *bridgeContext) handleRequestAccessibility(w http.ResponseWriter, r *http.Request) {
	if !requireBridgeMethod(w, r, http.MethodPost) {
		return
	}
	st, err := bc.svc.RequestAccessibility()
	writeStateOrErr(w, st, err)
}

// handleOpenSystemSettings 打开指定 macOS 系统设置面板。
func (bc *bridgeContext) handleOpenSystemSettings(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码设置面板标识并调用 macOS 系统设置跳转。
	var req struct {
		Pane string `json:"pane"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	if err := bc.svc.OpenSystemSettings(req.Pane); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSetTransportMode 切换 AU05 设备连接传输模式。
func (bc *bridgeContext) handleSetTransportMode(w http.ResponseWriter, r *http.Request) {
	// Step 1: 解码传输模式并委托设备管理器切换驱动。
	var req struct {
		Mode string `json:"mode"`
	}
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.SetTransportMode(req.Mode)
	writeStateOrErr(w, st, err)
}

// handleUpdateDeviceSettings 保存并差量同步 AU05 硬件与手感设置。
func (bc *bridgeContext) handleUpdateDeviceSettings(w http.ResponseWriter, r *http.Request) {
	var req HardwareSettings
	if !decodeBridgeJSON(w, r, &req) {
		return
	}
	st, err := bc.svc.UpdateDeviceSettings(req)
	writeStateOrErr(w, st, err)
}

// handleReconnectDevice 触发硬件设备重新连接。
func (bc *bridgeContext) handleReconnectDevice(w http.ResponseWriter, r *http.Request) {
	if !requireBridgeMethod(w, r, http.MethodPost) {
		return
	}
	st, err := bc.svc.ReconnectDevice()
	writeStateOrErr(w, st, err)
}

// handleDisconnectDevice 安全断开硬件设备连接。
func (bc *bridgeContext) handleDisconnectDevice(w http.ResponseWriter, r *http.Request) {
	if !requireBridgeMethod(w, r, http.MethodPost) {
		return
	}
	st, err := bc.svc.SafeDisconnectDevice()
	writeStateOrErr(w, st, err)
}
