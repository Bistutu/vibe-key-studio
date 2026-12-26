package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"vibe-key-studio/internal/au05"
	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
	"vibe-key-studio/internal/targets"
)

// resolveLayerBinding 根据控件与手势在指定图层中解析绑定的动作 ID 与覆写目标 ID。
func resolveLayerBinding(layer config.LayerConfig, control au05.ControlID, gesture au05.GestureType) (string, string) {
	// Step 1: 按按键、旋钮按压与旋钮旋转分支查找绑定。
	switch control {
	case au05.ControlKey1, au05.ControlKey2, au05.ControlKey3:
		idx := int(control)
		if idx >= len(layer.Keys) {
			return "", ""
		}
		slot := layer.Keys[idx]
		switch gesture {
		case au05.GestureShortPress:
			return strings.TrimSpace(slot.Short), strings.TrimSpace(slot.ShortTarget)
		case au05.GestureDoublePress:
			return slot.EffectiveDouble(), strings.TrimSpace(slot.DoubleTarget)
		case au05.GestureLongPress:
			if strings.TrimSpace(slot.Long) != "" {
				return strings.TrimSpace(slot.Long), strings.TrimSpace(slot.LongTarget)
			}
			return strings.TrimSpace(slot.Short), strings.TrimSpace(slot.ShortTarget)
		}
	case au05.ControlKnobPress:
		switch gesture {
		case au05.GestureShortPress:
			return strings.TrimSpace(layer.Knob.Press), ""
		case au05.GestureDoublePress:
			return layer.Knob.EffectiveDoublePress(), ""
		case au05.GestureLongPress:
			return strings.TrimSpace(layer.Knob.LongPress), ""
		}
	case au05.ControlKnobCW:
		if gesture == au05.GestureRotateCW {
			return strings.TrimSpace(layer.Knob.CW), ""
		}
	case au05.ControlKnobCCW:
		if gesture == au05.GestureRotateCCW {
			return strings.TrimSpace(layer.Knob.CCW), ""
		}
	}
	return "", ""
}

// ExecuteAction 解析系统动作与智能动作、向目标应用派发执行、写入活动流并触发统计与订阅。
func (e *ActionEngine) ExecuteAction(
	ctx context.Context,
	source string,
	control string,
	gesture string,
	action targets.ActionID,
	targetOverride string,
	params map[string]any,
) ActivityEntry {
	// Step 1: 规范化来源并优先处理直接按住说话动作及自动发送取消。
	if source == "" {
		source = "ui"
	}
	if action == targets.ActionPushToTalk {
		return e.executeDirectPTTAction(ctx, source, control, gesture, targetOverride)
	}
	e.cancelAutoSendIfNeeded(action)

	e.mu.RLock()
	layerIdx := e.activeLayer
	layerCount := len(e.cfg.Layers)
	autoJump := e.cfg.AutoJumpOnKey
	e.mu.RUnlock()

	entry := ActivityEntry{
		ID:          e.nextID(),
		Timestamp:   e.nowFn(),
		Source:      source,
		Control:     control,
		Gesture:     gesture,
		LayerIndex:  layerIdx,
		ActionID:    action,
		ActionLabel: actionLabel(action),
		OK:          true,
	}

	// Step 2: 优先处理图层切换与目标路由等设备级引擎动作。
	if handled, out := e.executeEngineAction(entry, action, targetOverride, layerIdx, layerCount); handled {
		return out
	}

	// Step 3: 解析目标适配器或全局前景模式直通路径，再执行具体动作。
	adapter, forceSkipActivate, early, done := e.resolveDispatchTarget(ctx, entry, action, targetOverride, source, autoJump, params)
	if done {
		return early
	}
	return e.executeResolvedAction(ctx, entry, adapter, action, forceSkipActivate, params)
}

// executeDirectPTTAction 处理从 UI 测试按钮或显式动作调用发起的 push_to_talk 请求。
func (e *ActionEngine) executeDirectPTTAction(ctx context.Context, source, control, gesture, targetOverride string) ActivityEntry {
	// Step 1: 解析控件标识并按 down/up/pulse 三种语义调度 PTT 会话。
	ctrl := au05.ControlKey1
	if parsed, ok := au05.ParseControlID(control); ok {
		ctrl = parsed
	}
	switch strings.ToLower(strings.TrimSpace(gesture)) {
	case "down", "ptt_start":
		return e.startPTT(ctx, source, ctrl, targetOverride)
	case "up", "ptt_stop":
		if rel := e.releasePTTSession(ctx, 0, "key_up", true); rel != nil {
			return *rel
		}
		return ActivityEntry{
			ID:          e.nextID(),
			Timestamp:   e.nowFn(),
			Source:      source,
			Control:     ctrl.String(),
			Gesture:     "ptt_stop",
			LayerIndex:  e.ActiveLayer(),
			ActionID:    targets.ActionPushToTalk,
			ActionLabel: actionLabel(targets.ActionPushToTalk),
			OK:          true,
			Message:     "当前无活跃的按住说话会话",
		}
	default:
		startEntry := e.startPTT(ctx, source, ctrl, targetOverride)
		if !startEntry.OK {
			return startEntry
		}
		if rel := e.releasePTTSession(ctx, 0, "key_up", false); rel != nil {
			return *rel
		}
		return startEntry
	}
}

// cancelAutoSendIfNeeded 在用户手动触发确认、取消或切换类动作时取消待执行的 PTT 自动发送定时器。
func (e *ActionEngine) cancelAutoSendIfNeeded(action targets.ActionID) {
	// Step 1: 匹配会与延迟回车冲突的动作集合并取消定时器。
	switch action {
	case targets.ActionSend, targets.ActionSmartConfirm, targets.ActionApprove, targets.ActionNewChat,
		targets.ActionReject, targets.ActionStop, targets.ActionSmartCancel,
		targets.ActionNextLayer, targets.ActionPrevLayer, targets.ActionCycleTarget, targets.ActionPrevTarget:
		e.mu.Lock()
		e.cancelAutoSendLocked()
		e.mu.Unlock()
	}
}

// executeEngineAction 处理图层切换、目标轮换、路由切换与目标锁定等引擎级动作。
func (e *ActionEngine) executeEngineAction(entry ActivityEntry, action targets.ActionID, targetOverride string, layerIdx, layerCount int) (bool, ActivityEntry) {
	// Step 1: 处理图层切换动作。
	switch action {
	case targets.ActionNextLayer, targets.ActionPrevLayer:
		next := 0
		if layerCount > 0 {
			if action == targets.ActionNextLayer {
				next = (layerIdx + 1) % layerCount
			} else {
				next = (layerIdx - 1 + layerCount) % layerCount
			}
		}
		_ = e.SetActiveLayer(next)
		entry.LayerIndex = next
		entry.TargetID = "system"
		entry.TargetName = "Vibe Key"
		entry.Message = fmt.Sprintf("切换到 Layer %d (%s)", next+1, e.layerName(next))
		return true, e.finishUserActivity(entry)

	// Step 2: 处理目标轮换、路由模式切换与目标锁定动作。
	case targets.ActionCycleTarget, targets.ActionPrevTarget, targets.ActionToggleFollowMode, targets.ActionLockTarget:
		return true, e.executeTargetRoutingAction(entry, action, targetOverride)
	default:
		return false, ActivityEntry{}
	}
}

// executeTargetRoutingAction 执行依赖 TargetManager 的轮换、跟随切换与锁定目标动作。
func (e *ActionEngine) executeTargetRoutingAction(entry ActivityEntry, action targets.ActionID, targetOverride string) ActivityEntry {
	// Step 1: 校验 TargetManager 已初始化。
	if e.targetMgr == nil {
		entry.OK = false
		entry.Message = "TargetManager 未初始化"
		return e.finishUserActivity(entry)
	}

	// Step 2: 按具体路由动作更新状态并持久化到配置。
	switch action {
	case targets.ActionCycleTarget, targets.ActionPrevTarget:
		delta := 1
		if action == targets.ActionPrevTarget {
			delta = -1
		}
		nextID, err := e.targetMgr.CycleTarget(delta)
		if err != nil {
			entry.OK = false
			entry.Message = err.Error()
		} else {
			entry.TargetID = nextID
			entry.TargetName = e.targetName(nextID)
			entry.Message = fmt.Sprintf("已锁定目标: %s", entry.TargetName)
			_ = e.persistConfig(func(c *config.AppConfig) {
				c.RoutingMode = config.RoutingLocked
				c.LockedTarget = nextID
			})
		}

	case targets.ActionToggleFollowMode:
		mode := e.targetMgr.ToggleRoutingMode()
		lockedID := e.targetMgr.LockedTargetID()
		entry.TargetID = e.targetMgr.ActiveTargetID()
		entry.TargetName = e.targetName(entry.TargetID)
		if mode == config.RoutingAutoFollow {
			entry.Message = "路由模式: 自动跟随前景应用"
		} else {
			entry.Message = fmt.Sprintf("路由模式: 已锁定 %s", entry.TargetName)
		}
		_ = e.persistConfig(func(c *config.AppConfig) {
			c.RoutingMode = mode
			if lockedID != "" {
				c.LockedTarget = lockedID
			}
		})

	case targets.ActionLockTarget:
		id := targetOverride
		if id == "" {
			id = e.targetMgr.ActiveTargetID()
		}
		if err := e.targetMgr.SetLockedTarget(id); err != nil {
			entry.OK = false
			entry.Message = err.Error()
		} else {
			entry.TargetID = id
			entry.TargetName = e.targetName(id)
			entry.Message = fmt.Sprintf("已锁定目标: %s", entry.TargetName)
			_ = e.persistConfig(func(c *config.AppConfig) {
				c.RoutingMode = config.RoutingLocked
				c.LockedTarget = id
			})
		}
	}
	return e.finishUserActivity(entry)
}

// resolveDispatchTarget 解析本次动作的目标适配器；在全局前景模式下可能直接完成执行或拦截返回。
func (e *ActionEngine) resolveDispatchTarget(
	ctx context.Context,
	entry ActivityEntry,
	action targets.ActionID,
	targetOverride string,
	source string,
	autoJump bool,
	params map[string]any,
) (targets.TargetAdapter, bool, ActivityEntry, bool) {
	// Step 1: 校验 TargetManager 并判断是否进入全局前景模式（显式 Target Lock 时强制尊重锁定目标）。
	if e.targetMgr == nil {
		entry.OK = false
		entry.Message = "TargetManager 未初始化"
		return nil, false, e.finishUserActivity(entry), true
	}

	globalForeground := !autoJump &&
		e.targetMgr.RoutingMode() != config.RoutingLocked &&
		targetOverride == "" &&
		source != "ui" &&
		action != targets.ActionFocus

	// Step 2: 在全局前景模式下优先处理滚动、禁用目标拦截、Studio 提示与通用前景兜底。
	if globalForeground {
		return e.resolveGlobalForegroundDispatch(ctx, entry, action, params)
	}

	// Step 3: 非全局前景模式按覆写目标或当前激活/锁定目标解析适配器。
	var adapter targets.TargetAdapter
	if targetOverride != "" {
		a, ok := e.targetMgr.Get(targetOverride)
		if !ok {
			entry.OK = false
			entry.TargetID = targetOverride
			entry.Message = fmt.Sprintf("未找到目标应用 %q", targetOverride)
			return nil, false, e.finishUserActivity(entry), true
		}
		adapter = a
	} else {
		adapter = e.targetMgr.ActiveTarget()
	}
	return e.validateDispatchAdapter(ctx, entry, adapter, false)
}

// resolveGlobalForegroundDispatch 处理全局前景模式下的前景应用匹配、禁用目标拒绝与通用兜底。
func (e *ActionEngine) resolveGlobalForegroundDispatch(
	ctx context.Context,
	entry ActivityEntry,
	action targets.ActionID,
	params map[string]any,
) (targets.TargetAdapter, bool, ActivityEntry, bool) {
	// Step 1: 滚动动作直走零抢焦前景滚动快路径。
	if action == targets.ActionScrollUp || action == targets.ActionScrollDown {
		return nil, false, e.executeGlobalForegroundScroll(ctx, entry, action, params), true
	}

	// Step 2: 采集当前前景应用，优先检查已启用目标匹配与已禁用目标拒绝（Bug #4）。
	var front macos.FrontmostApp
	if e.exec != nil {
		front, _ = e.exec.FrontmostApp(ctx)
	}
	if isValidFrontmostApp(front) {
		if matched := e.targetMgr.MatchFrontmostTarget(front); matched != nil {
			return e.validateDispatchAdapter(ctx, entry, matched, true)
		}
		if disabledName, isDisabled := e.targetMgr.IsFrontmostDisabledTarget(front); isDisabled {
			entry.TargetName = disabledName
			entry.OK = false
			entry.Message = fmt.Sprintf("「%s」未启用，请在应用设置中开启生效", disabledName)
			return nil, false, e.finishUserActivity(entry), true
		}
		if isVibeKeyStudioApp(front) {
			entry.TargetID = "foreground"
			entry.TargetName = "Vibe Key Studio"
			entry.OK = true
			entry.Message = "当前前景为 Vibe Key Studio，按旋钮可快速切往目标 AI 应用"
			e.appendActivity(entry)
			return nil, false, entry, true
		}
		return nil, false, e.executeUniversalForegroundAction(ctx, entry, front, action), true
	}

	// Step 3: 无前景信息（如无头单元测试）时路由至当前激活目标且不抢焦。
	return e.validateDispatchAdapter(ctx, entry, e.targetMgr.ActiveTarget(), true)
}

// validateDispatchAdapter 校验解析后的目标适配器是否存在且已启用。
func (e *ActionEngine) validateDispatchAdapter(
	ctx context.Context,
	entry ActivityEntry,
	adapter targets.TargetAdapter,
	forceSkipActivate bool,
) (targets.TargetAdapter, bool, ActivityEntry, bool) {
	// Step 1: 适配器为空时返回清晰的未启用或无可用目标提示。
	if adapter == nil {
		entry.OK = false
		if len(e.targetMgr.ListTargets(ctx)) > 0 {
			entry.Message = "当前没有已启用的 AI 目标应用，请在应用设置中开启生效"
		} else {
			entry.Message = "当前没有可用的 AI 目标应用"
		}
		return nil, false, e.finishUserActivity(entry), true
	}
	// Step 2: 拒绝处于禁用状态的目标应用。
	if !e.isTargetEnabled(adapter.ID()) {
		entry.TargetID = adapter.ID()
		entry.TargetName = adapter.Name()
		entry.OK = false
		entry.Message = fmt.Sprintf("「%s」未启用，请在应用设置中开启生效", adapter.Name())
		return nil, false, e.finishUserActivity(entry), true
	}
	return adapter, forceSkipActivate, entry, false
}

// executeResolvedAction 对已解析的目标适配器执行智能动作解析、快捷键覆写或适配器原生动作。
func (e *ActionEngine) executeResolvedAction(
	ctx context.Context,
	entry ActivityEntry,
	adapter targets.TargetAdapter,
	action targets.ActionID,
	forceSkipActivate bool,
	params map[string]any,
) ActivityEntry {
	// Step 1: 绑定目标信息并依据实时状态解析 smart_confirm / smart_cancel。
	entry.TargetID = adapter.ID()
	entry.TargetName = adapter.Name()
	liveStatus := e.targetMgr.GetStatus(adapter.ID()).Status
	effectiveAction := ResolveSmartAction(action, liveStatus)
	if effectiveAction != action {
		entry.ActionID = effectiveAction
		entry.ActionLabel = fmt.Sprintf("%s (%s)", actionLabel(effectiveAction), actionLabel(action))
	}

	// Step 2: 优先处理焦点显隐切回与用户快捷键覆写。
	if effectiveAction == targets.ActionFocus {
		msg, err := e.executeFocusToggle(ctx, adapter, params)
		if err != nil {
			entry.OK = false
			entry.Message = formatExecError(err)
		} else {
			entry.Message = msg
		}
		return e.finishUserActivity(entry)
	}
	if overrideKeys := e.shortcutOverride(adapter.ID(), effectiveAction); len(overrideKeys) > 0 {
		if err := e.executeShortcutOverride(ctx, adapter, overrideKeys, forceSkipActivate); err != nil {
			entry.OK = false
			entry.Message = formatExecError(err)
		} else {
			entry.Message = fmt.Sprintf("%s -> %s (%s)", adapter.Name(), actionLabel(effectiveAction), strings.Join(overrideKeys, "+"))
		}
		return e.finishUserActivity(entry)
	}

	// Step 3: 准备执行参数（不抢焦与滚动步长/方向）并调用适配器执行。
	execParams := e.prepareAdapterExecParams(ctx, adapter, effectiveAction, forceSkipActivate, params)
	if err := adapter.ExecuteAction(ctx, effectiveAction, execParams); err != nil {
		if (effectiveAction == targets.ActionScrollUp || effectiveAction == targets.ActionScrollDown) &&
			!targets.SkipActivateFromParams(execParams) && !errors.Is(err, macos.ErrAccessibilityRequired) {
			e.mu.Lock()
			e.scrollActFailAt[adapter.ID()] = e.nowFn()
			e.mu.Unlock()
		}
		entry.OK = false
		entry.Message = formatExecError(err)
	} else {
		entry.Message = fmt.Sprintf("%s -> %s", adapter.Name(), actionLabel(effectiveAction))
	}
	return e.finishUserActivity(entry)
}

// prepareAdapterExecParams 组装适配器执行所需的不抢焦参数与滚动增量参数。
func (e *ActionEngine) prepareAdapterExecParams(
	ctx context.Context,
	adapter targets.TargetAdapter,
	effectiveAction targets.ActionID,
	forceSkipActivate bool,
	params map[string]any,
) map[string]any {
	// Step 1: 滚动动作单独计算步长、自然滚动方向与激活冷却跳过。
	if effectiveAction == targets.ActionScrollUp || effectiveAction == targets.ActionScrollDown {
		return e.prepareScrollParams(ctx, adapter, effectiveAction, forceSkipActivate, params)
	}
	// Step 2: 普通动作在 forceSkipActivate 时优先复用只读 map 实现零分配。
	if !forceSkipActivate {
		return params
	}
	if len(params) == 0 {
		return skipActivateOnlyParams
	}
	cloned := make(map[string]any, len(params)+1)
	for k, v := range params {
		cloned[k] = v
	}
	cloned["skipActivate"] = true
	return cloned
}

// prepareScrollParams 计算滚动动作的步长增量及是否应跳过激活窗口。
func (e *ActionEngine) prepareScrollParams(
	ctx context.Context,
	adapter targets.TargetAdapter,
	effectiveAction targets.ActionID,
	forceSkipActivate bool,
	params map[string]any,
) map[string]any {
	// Step 1: 读锁获取滚动步长、自然滚动方向与上次激活失败冷却时间。
	e.mu.RLock()
	failAt := e.scrollActFailAt[adapter.ID()]
	scrollStep := e.cfg.Device.ScrollStep
	naturalScroll := e.cfg.Device.NaturalScroll
	e.mu.RUnlock()
	if scrollStep <= 0 {
		scrollStep = config.DefaultScrollStep
	}

	// Step 2: 判定离线、已前置或冷却期内跳过激活，避免旋钮滚动卡顿。
	skipAct := forceSkipActivate || targets.SkipActivateFromParams(params)
	if !skipAct {
		if !failAt.IsZero() && e.nowFn().Sub(failAt) < time.Second {
			skipAct = true
		} else if e.exec != nil {
			if front, fErr := e.exec.FrontmostApp(ctx); fErr == nil && adapterMatchesFrontmost(adapter, front) {
				skipAct = true
			} else {
				running, known := e.targetMgr.IsTargetRunning(adapter.ID())
				if !known {
					run, rErr := adapter.DetectRunning(ctx)
					running = rErr == nil && run
				}
				if !running {
					skipAct = true
				}
			}
		}
	}

	// Step 3: 组合最终滚动增量参数表。
	steps := targets.ScrollStepsFromParams(params)
	dir := 1
	if effectiveAction == targets.ActionScrollDown {
		dir = -1
	}
	if naturalScroll {
		dir = -dir
	}
	cloned := make(map[string]any, len(params)+2)
	for k, v := range params {
		cloned[k] = v
	}
	cloned["deltaY"] = dir * scrollStep * steps
	if skipAct {
		cloned["skipActivate"] = true
	}
	return cloned
}

// executeGlobalForegroundScroll 在全局前景模式下直接向当前焦点窗口发送滚动事件，绝不抢占窗口焦点。
func (e *ActionEngine) executeGlobalForegroundScroll(ctx context.Context, entry ActivityEntry, action targets.ActionID, params map[string]any) ActivityEntry {
	// Step 1: 校验执行器并识别前景应用是否属于被用户禁用的目标（Bug #4）。
	if e.exec == nil {
		entry.OK = false
		entry.Message = "macOS 执行器未初始化"
		return e.finishUserActivity(entry)
	}
	front, _ := e.exec.FrontmostApp(ctx)
	if matched := e.targetMgr.MatchFrontmostTarget(front); matched != nil {
		entry.TargetID = matched.ID()
		entry.TargetName = matched.Name()
	} else if disabledName, isDisabled := e.targetMgr.IsFrontmostDisabledTarget(front); isDisabled {
		entry.TargetName = disabledName
		entry.OK = false
		entry.Message = fmt.Sprintf("「%s」未启用，请在应用设置中开启生效", disabledName)
		return e.finishUserActivity(entry)
	} else {
		entry.TargetID = "foreground"
		if strings.TrimSpace(front.Name) != "" {
			entry.TargetName = front.Name
		} else {
			entry.TargetName = "当前窗口"
		}
	}

	// Step 2: 按设备偏好计算滚动增量并发送滚动事件。
	e.mu.RLock()
	scrollStep := e.cfg.Device.ScrollStep
	naturalScroll := e.cfg.Device.NaturalScroll
	e.mu.RUnlock()
	if scrollStep <= 0 {
		scrollStep = config.DefaultScrollStep
	}
	steps := targets.ScrollStepsFromParams(params)
	dir := 1
	if action == targets.ActionScrollDown {
		dir = -1
	}
	if naturalScroll {
		dir = -dir
	}
	if err := e.exec.SendScroll(ctx, dir*scrollStep*steps); err != nil {
		entry.OK = false
		entry.Message = formatExecError(err)
	} else {
		entry.Message = entry.TargetName + " -> " + actionLabel(action)
	}
	return e.finishUserActivity(entry)
}

// executeUniversalForegroundAction 在非 AI 前景应用中直接派发通用 macOS 快捷键（零切窗）。
func (e *ActionEngine) executeUniversalForegroundAction(ctx context.Context, entry ActivityEntry, front macos.FrontmostApp, action targets.ActionID) ActivityEntry {
	// Step 1: 填充前景应用名称并校验执行器可用性。
	entry.TargetID = "foreground"
	if strings.TrimSpace(front.Name) != "" {
		entry.TargetName = front.Name
	} else {
		entry.TargetName = "当前前景应用"
	}
	if e.exec == nil {
		entry.OK = false
		entry.Message = "macOS 执行器未初始化"
		return e.finishUserActivity(entry)
	}

	// Step 2: 按动作 ID 发送通用 macOS 快捷键或听写/聚焦命令。
	var err error
	switch action {
	case targets.ActionSmartConfirm, targets.ActionApprove, targets.ActionSend:
		err = e.exec.SendShortcut(ctx, []string{"return"})
	case targets.ActionSmartCancel, targets.ActionReject, targets.ActionStop:
		err = e.exec.SendShortcut(ctx, []string{"escape"})
	case targets.ActionNewChat:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "n"})
	case targets.ActionQuickSwitcher:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "k"})
	case targets.ActionPrevSession:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "shift", "["})
	case targets.ActionNextSession:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "shift", "]"})
	case targets.ActionVoiceToggle, targets.ActionDictation:
		err = e.exec.TriggerDictation(ctx)
	case targets.ActionToggleSidebar:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "b"})
	case targets.ActionToggleTerminal:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "j"})
	case targets.ActionCommandPalette:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "shift", "p"})
	case targets.ActionToggleMode:
		err = e.exec.SendShortcut(ctx, []string{"shift", "tab"})
	case targets.ActionToggleDiff:
		err = e.exec.SendShortcut(ctx, []string{"cmd", "d"})
	case targets.ActionFocusInput:
		_, err = e.exec.FocusInputBox(ctx, front.BundleID, nil)
	default:
		err = fmt.Errorf("当前应用「%s」不支持动作 %q", entry.TargetName, action)
	}

	if err != nil {
		entry.OK = false
		entry.Message = formatExecError(err)
	} else {
		entry.Message = entry.TargetName + " -> " + actionLabel(action)
	}
	return e.finishUserActivity(entry)
}

// executeShortcutOverride 执行用户为指定应用覆盖录制的快捷键，必要时先确保目标前置。
func (e *ActionEngine) executeShortcutOverride(ctx context.Context, adapter targets.TargetAdapter, keys []string, skipActivate bool) error {
	// Step 1: 校验执行器与 CLI 必需进程存活状态。
	if e.exec == nil {
		return errors.New("macOS 执行器未初始化")
	}
	rule := adapter.MatchRule()
	if reqProc := strings.TrimSpace(rule.RequireProcess); reqProc != "" && !skipActivate {
		if run, err := adapter.DetectRunning(ctx); err != nil || !run {
			return fmt.Errorf("目标「%s」未运行（未检测到 %s 进程）", adapter.Name(), reqProc)
		}
	}
	// Step 2: 非不抢焦模式下若目标未在前景则先激活窗口，随后发送覆写快捷键。
	if !skipActivate {
		alreadyFront := false
		if front, err := e.exec.FrontmostApp(ctx); err == nil && adapterMatchesFrontmost(adapter, front) {
			alreadyFront = true
		}
		if !alreadyFront {
			if err := adapter.ExecuteAction(ctx, targets.ActionFocus, nil); err != nil {
				return err
			}
		}
	}
	return e.exec.SendShortcut(ctx, keys)
}

// formatExecError 将底层 macOS 执行错误映射为用户可读的中文提示文案。
func formatExecError(err error) string {
	if errors.Is(err, macos.ErrAccessibilityRequired) {
		return "需要授予 macOS 辅助功能 (Accessibility) 权限以发送快捷键/滚动，请前往「状态与权限」开启"
	}
	return err.Error()
}
