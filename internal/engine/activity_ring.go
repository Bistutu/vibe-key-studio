package engine

import (
	"fmt"
	"strings"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/targets"
)

// staticActionLabels 在包初始化阶段构建标准动作中文标签只读查找表，避免热路径分配。
var staticActionLabels map[targets.ActionID]string

// init 初始化标准动作中文标签查找表。
func init() {
	staticActionLabels = buildStaticActionLabels()
}

// buildStaticActionLabels 从标准动作目录构建动作 ID 到中文标签的映射表。
func buildStaticActionLabels() map[targets.ActionID]string {
	// Step 1: 遍历标准目录并补充引擎内部动作标签。
	catalog := targets.CanonicalActionCatalog()
	m := make(map[targets.ActionID]string, len(catalog)+2)
	for _, meta := range catalog {
		m[meta.ID] = meta.Label
	}
	m[targets.ActionLockTarget] = "锁定目标"
	m[targets.ActionCustom] = "自定义动作"
	return m
}

// actionLabel 返回动作 ID 对应的标准中文名称。
func actionLabel(id targets.ActionID) string {
	if label, ok := staticActionLabels[id]; ok {
		return label
	}
	return string(id)
}

// Activities 返回按最新优先排序的活动流快照（最多 100 条）。
func (e *ActionEngine) Activities() []ActivityEntry {
	// Step 1: 在读锁下按逆序展开环形缓冲区。
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.actCount == 0 {
		return []ActivityEntry{}
	}
	out := make([]ActivityEntry, e.actCount)
	for i := 0; i < e.actCount; i++ {
		idx := (e.actHead - 1 - i + maxActivityEntries) % maxActivityEntries
		out[i] = e.actRing[idx]
	}
	return out
}

// ClearActivities 原子清空活动流环形缓冲区。
func (e *ActionEngine) ClearActivities() {
	e.mu.Lock()
	e.actHead = 0
	e.actCount = 0
	e.mu.Unlock()
}

// RecordHookActivity 记录来自 Hook 或状态监听器的状态同步事件并刷新 LED 提示（不计入用户动作统计）。
func (e *ActionEngine) RecordHookActivity(snap targets.StatusSnapshot) {
	// Step 1: 解析目标名称、详情文案与当前图层/LED 回调。
	targetName := snap.TargetID
	if e.targetMgr != nil {
		if adapter, ok := e.targetMgr.Get(snap.TargetID); ok {
			targetName = adapter.Name()
		}
	}
	msg := string(snap.Status)
	if snap.Detail != "" {
		msg = fmt.Sprintf("%s · %s", snap.Status, snap.Detail)
	}

	e.mu.RLock()
	layerIdx := e.activeLayer
	ledHook := e.ledHook
	e.mu.RUnlock()

	// Step 2: 写入 hook 来源活动记录并在锁外刷新 LED 模式。
	e.appendActivity(ActivityEntry{
		ID:          e.nextID(),
		Timestamp:   e.nowFn(),
		Source:      "hook",
		Control:     snap.Source,
		Gesture:     string(snap.Status),
		LayerIndex:  layerIdx,
		TargetID:    snap.TargetID,
		TargetName:  targetName,
		ActionID:    targets.ActionCustom,
		ActionLabel: "状态同步",
		OK:          snap.Status != targets.StatusError,
		Message:     msg,
	})
	if ledHook != nil {
		ledHook(LEDModeForStatus(snap.Status))
	}
}

// finishUserActivity 将用户动作记录写入环形缓冲区，仅在成功且非 hook 来源时触发单次统计回调。
func (e *ActionEngine) finishUserActivity(entry ActivityEntry) ActivityEntry {
	e.appendActivity(entry)
	if entry.OK && entry.Source != "hook" {
		e.notifyActionCounted(entry.ActionID)
	}
	return entry
}

// notifyActionCounted 在锁外调用已注册的动作统计回调。
func (e *ActionEngine) notifyActionCounted(actionID targets.ActionID) {
	e.mu.RLock()
	fn := e.actionCountedHook
	e.mu.RUnlock()
	if fn != nil {
		fn(isVoiceAction(actionID))
	}
}

// isVoiceAction 判断指定动作是否属于语音输入类动作（用于语音统计分类）。
func isVoiceAction(id targets.ActionID) bool {
	switch id {
	case targets.ActionPushToTalk, targets.ActionVoiceToggle, targets.ActionDictation:
		return true
	default:
		return false
	}
}

// appendActivity 以 0 分配方式写入定长环形缓冲区，并在锁外通知全部活动流订阅者。
func (e *ActionEngine) appendActivity(entry ActivityEntry) {
	// Step 1: 加锁写入环形缓冲区并快照订阅者切片（单订阅者走零分配路径）。
	e.mu.Lock()
	e.actRing[e.actHead] = entry
	e.actHead = (e.actHead + 1) % maxActivityEntries
	if e.actCount < maxActivityEntries {
		e.actCount++
	}
	var singleSub func(ActivityEntry)
	var subs []func(ActivityEntry)
	switch len(e.subs) {
	case 0:
	case 1:
		for _, fn := range e.subs {
			singleSub = fn
		}
	default:
		subs = make([]func(ActivityEntry), 0, len(e.subs))
		for _, fn := range e.subs {
			subs = append(subs, fn)
		}
	}
	e.mu.Unlock()

	// Step 2: 锁外派发通知，避免订阅者反向调用引发死锁。
	if singleSub != nil {
		singleSub(entry)
		return
	}
	for _, fn := range subs {
		fn(entry)
	}
}

// LEDModeForStatus 根据 Agent 实时状态返回推荐的 AU05 LED 指示灯模式。
func LEDModeForStatus(status targets.AgentStatus) au05.LEDMode {
	switch status {
	case targets.StatusWaitingApproval, targets.StatusRunning, targets.StatusError:
		return au05.LEDModeAlwaysOn
	default:
		return au05.LEDModeWorking
	}
}

// ResolveSmartAction 根据目标实时状态将 smart_confirm / smart_cancel 解析为具体动作 ID。
func ResolveSmartAction(action targets.ActionID, status targets.AgentStatus) targets.ActionID {
	// Step 1: 按智能动作类型结合等待审批/运行状态映射为具体动作。
	switch action {
	case targets.ActionSmartConfirm:
		if status == targets.StatusWaitingApproval {
			return targets.ActionApprove
		}
		return targets.ActionSend
	case targets.ActionSmartCancel:
		switch status {
		case targets.StatusWaitingApproval:
			return targets.ActionReject
		case targets.StatusRunning:
			return targets.ActionStop
		default:
			return targets.ActionStop
		}
	default:
		return action
	}
}

// formatTriggerHint 将 PTT 触发键列表格式化为简洁的中文键帽副标题。
func formatTriggerHint(keys []string) string {
	// Step 1: 识别常见单修饰键并转为友好中文名，组合键则用 + 连接。
	if len(keys) == 0 {
		return "右 Option"
	}
	if len(keys) == 1 {
		switch strings.ToLower(strings.TrimSpace(keys[0])) {
		case "right_opt", "right_option":
			return "右 Option"
		case "left_opt", "left_option":
			return "左 Option"
		case "right_cmd", "right_command":
			return "右 Command"
		case "left_cmd", "left_command":
			return "左 Command"
		case "fn", "globe":
			return "Fn / Globe"
		}
	}
	return strings.Join(keys, "+")
}

// shortActionLabel 返回适合键帽紧凑展示的中文短标签。
func shortActionLabel(id targets.ActionID) string {
	// Step 1: 优先匹配键帽专用精简文案，未命中则回退标准动作名称。
	switch id {
	case targets.ActionPushToTalk:
		return "按住说话"
	case targets.ActionVoiceToggle:
		return "语音"
	case targets.ActionDictation:
		return "听写"
	case targets.ActionSmartConfirm:
		return "确认/发送"
	case targets.ActionSmartCancel:
		return "取消 / 停止"
	case targets.ActionSend:
		return "发送"
	case targets.ActionApprove:
		return "批准"
	case targets.ActionReject:
		return "拒绝"
	case targets.ActionStop:
		return "停止"
	case targets.ActionNewChat:
		return "新建会话"
	case targets.ActionFocus:
		return "显示/切回"
	case targets.ActionFocusInput:
		return "输入框"
	case targets.ActionQuickSwitcher:
		return "会话切换"
	case targets.ActionNextSession:
		return "下会话"
	case targets.ActionPrevSession:
		return "上会话"
	case targets.ActionCycleTarget:
		return "切应用"
	case targets.ActionPrevTarget:
		return "上应用"
	case targets.ActionNextLayer:
		return "切换模式"
	case targets.ActionPrevLayer:
		return "上一模式"
	case targets.ActionToggleFollowMode:
		return "跟随/锁定"
	case targets.ActionLockTarget:
		return "锁定目标"
	case targets.ActionToggleSidebar:
		return "侧边栏"
	case targets.ActionToggleTerminal:
		return "终端"
	case targets.ActionToggleDiff:
		return "Diff"
	case targets.ActionToggleMode:
		return "模式"
	case targets.ActionCommandPalette:
		return "命令面板"
	default:
		return actionLabel(id)
	}
}

// nextID 生成全局递增的唯一活动事件 ID。
func (e *ActionEngine) nextID() string {
	n := e.seq.Add(1)
	return fmt.Sprintf("act-%d-%d", e.nowFn().UnixMilli(), n)
}

// RotaryModeSummary 根据图层旋钮正反转绑定生成简洁中文功能说明（供活动流与 HUD 共用）。
func RotaryModeSummary(layer config.LayerConfig) string {
	// Step 1: 优先识别滚屏、会话切换与应用切换三种标准旋钮模式。
	cw := targets.ActionID(strings.TrimSpace(layer.Knob.CW))
	ccw := targets.ActionID(strings.TrimSpace(layer.Knob.CCW))
	switch {
	case (cw == targets.ActionScrollDown && ccw == targets.ActionScrollUp) ||
		(cw == targets.ActionScrollUp && ccw == targets.ActionScrollDown):
		return "旋转旋钮滚屏"
	case (cw == targets.ActionNextSession && ccw == targets.ActionPrevSession) ||
		(cw == targets.ActionPrevSession && ccw == targets.ActionNextSession):
		return "旋转旋钮切上下会话"
	case (cw == targets.ActionCycleTarget && ccw == targets.ActionPrevTarget) ||
		(cw == targets.ActionPrevTarget && ccw == targets.ActionCycleTarget):
		return "旋转旋钮切应用"
	default:
		return fmt.Sprintf("旋转旋钮 %s / %s", shortActionLabel(cw), shortActionLabel(ccw))
	}
}

// layerSwitchMessage 为指定索引图层构造含旋钮模式说明的中文切换提示文案。
func (e *ActionEngine) layerSwitchMessage(idx int) string {
	// Step 1: 读锁读取目标图层名称与旋钮模式摘要。
	e.mu.RLock()
	var (
		name   string
		rotary string
	)
	if idx >= 0 && idx < len(e.cfg.Layers) {
		layer := e.cfg.Layers[idx]
		name = strings.TrimSpace(strings.TrimPrefix(layer.Name, fmt.Sprintf("Layer %d: ", idx+1)))
		rotary = RotaryModeSummary(layer)
	}
	e.mu.RUnlock()

	// Step 2: 拼接人类可读的切换反馈文案。
	if name == "" {
		name = fmt.Sprintf("模式 %d", idx+1)
	}
	if rotary == "" {
		return fmt.Sprintf("已切换：%s", name)
	}
	return fmt.Sprintf("已切换：%s（%s）", name, rotary)
}

// targetName 返回指定目标 ID 对应的可读应用名称。
func (e *ActionEngine) targetName(id string) string {
	if e.targetMgr != nil {
		if a, ok := e.targetMgr.Get(id); ok {
			return a.Name()
		}
	}
	return id
}
