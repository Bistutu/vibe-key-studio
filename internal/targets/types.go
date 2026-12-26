package targets

import (
	"context"
	"time"

	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
)

// AgentStatus 表示规范化后的 AI 编程助手实时运行状态。
type AgentStatus string

const (
	StatusOffline         AgentStatus = "offline"
	StatusIdle            AgentStatus = "idle"
	StatusRunning         AgentStatus = "running"
	StatusWaitingApproval AgentStatus = "waiting_approval"
	StatusDone            AgentStatus = "done"
	StatusError           AgentStatus = "error"
)

// ActionID 枚举跨目标与功能层的标准 Vibe Key 动作标识。
type ActionID string

const (
	ActionFocus            ActionID = "focus"
	ActionFocusInput       ActionID = "focus_input"
	ActionPushToTalk       ActionID = "push_to_talk"
	ActionVoiceToggle      ActionID = "voice_toggle"
	ActionDictation        ActionID = "dictation"
	ActionSend             ActionID = "send"
	ActionStop             ActionID = "stop"
	ActionApprove          ActionID = "approve"
	ActionReject           ActionID = "reject"
	ActionNewChat          ActionID = "new_chat"
	ActionPrevSession      ActionID = "prev_session"
	ActionNextSession      ActionID = "next_session"
	ActionScrollUp         ActionID = "scroll_up"
	ActionScrollDown       ActionID = "scroll_down"
	ActionQuickSwitcher    ActionID = "quick_switcher"
	ActionToggleSidebar    ActionID = "toggle_sidebar"
	ActionToggleTerminal   ActionID = "toggle_terminal"
	ActionCommandPalette   ActionID = "command_palette"
	ActionToggleMode       ActionID = "toggle_mode"
	ActionToggleDiff       ActionID = "toggle_diff"
	ActionSmartConfirm     ActionID = "smart_confirm"
	ActionSmartCancel      ActionID = "smart_cancel"
	ActionCycleTarget      ActionID = "cycle_target"
	ActionPrevTarget       ActionID = "prev_target"
	ActionLockTarget       ActionID = "lock_target"
	ActionToggleFollowMode ActionID = "toggle_follow_mode"
	ActionNextLayer        ActionID = "next_layer"
	ActionPrevLayer        ActionID = "prev_layer"
	ActionCustom           ActionID = "custom"
)

// MatchRule 复用 config.MatchRule 以便跨包统一传递应用匹配规则。
type MatchRule = config.MatchRule

// StatusSnapshot 记录目标应用最近一次状态信号及其来源。
type StatusSnapshot struct {
	TargetID  string      `json:"targetId"`
	Status    AgentStatus `json:"status"`
	Detail    string      `json:"detail,omitempty"`
	Source    string      `json:"source"` // hook | api | sqlite | jsonl | process | manual
	UpdatedAt time.Time   `json:"updatedAt"`
}

// AdapterCaps 向前端与引擎声明目标适配器的能力矩阵。
type AdapterCaps struct {
	Hooks            bool `json:"hooks"`
	LocalAPI         bool `json:"localApi"`
	BuiltinDictation bool `json:"builtinDictation"`
	NativeApprove    bool `json:"nativeApprove"`
	CustomEditable   bool `json:"customEditable"`
}

// TargetInfo 是向前端序列化的已注册目标摘要视图。
type TargetInfo struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Description  string              `json:"description,omitempty"`
	Kind         string              `json:"kind"` // builtin | custom
	Icon         string              `json:"icon,omitempty"`
	AccentColor  string              `json:"accentColor,omitempty"`
	BundleIDs    []string            `json:"bundleIds,omitempty"`
	ProcessNames []string            `json:"processNames,omitempty"`
	Running      bool                `json:"running"`
	Enabled      bool                `json:"enabled"`
	Frontmost    bool                `json:"frontmost"`
	Active       bool                `json:"active"`
	Locked       bool                `json:"locked"`
	Status       StatusSnapshot      `json:"status"`
	Capabilities AdapterCaps         `json:"capabilities"`
	Profile      *config.ProfileSpec `json:"profile,omitempty"`
}

// TargetAdapter 定义所有内置适配器与自定义声明式 Profile 适配器的统一契约。
type TargetAdapter interface {
	ID() string
	Name() string
	Description() string
	Kind() string // "builtin" | "custom"
	Icon() string
	AccentColor() string
	MatchRule() MatchRule
	DetectRunning(ctx context.Context) (bool, error)
	GetStatus(ctx context.Context) (StatusSnapshot, error)
	ExecuteAction(ctx context.Context, action ActionID, params map[string]any) error
	DefaultKeymap() []config.LayerConfig
	Capabilities() AdapterCaps
}

// ProfileProvider 由支持导出底层 ProfileSpec 的适配器可选实现。
type ProfileProvider interface {
	ProfileSpec() *config.ProfileSpec
}

// ReadOnlyActionsProvider 由适配器可选实现，用于快照阶段零拷贝读取不可变动作表。
type ReadOnlyActionsProvider interface {
	ReadOnlyActions() map[string]config.ActionSpec
}

// FocusInputHintProvider 由支持原生聚焦输入框快捷键的适配器可选实现。
type FocusInputHintProvider interface {
	FocusInputShortcut() []string
}

// SnapshotAwareAdapter 由支持直接消费批量 RunningSnapshot 的适配器可选实现。
type SnapshotAwareAdapter interface {
	DetectRunningFromSnapshot(ctx context.Context, snap macos.RunningSnapshot) bool
	GetStatusFromSnapshot(ctx context.Context, snap macos.RunningSnapshot) (StatusSnapshot, error)
}

// ActionMeta 描述可视化键位编辑器中的标准动作元数据。
type ActionMeta struct {
	ID       ActionID `json:"id"`
	Label    string   `json:"label"`
	Category string   `json:"category"` // agent | navigation | workspace | system
}

// CanonicalActionCatalog 返回供 UI 键位编辑器展示的标准动作有序清单。
func CanonicalActionCatalog() []ActionMeta {
	// Step 1: 返回按分类排列的标准动作元数据列表。
	return []ActionMeta{
		{ID: ActionPushToTalk, Label: "按住说话 (豆包 PTT)", Category: "agent"},
		{ID: ActionVoiceToggle, Label: "语音输入 (原生)", Category: "agent"},
		{ID: ActionDictation, Label: "macOS 听写", Category: "agent"},
		{ID: ActionSmartConfirm, Label: "智能确认 / 发送", Category: "agent"},
		{ID: ActionSmartCancel, Label: "智能取消 / 新建", Category: "agent"},
		{ID: ActionSend, Label: "发送消息", Category: "agent"},
		{ID: ActionApprove, Label: "批准操作", Category: "agent"},
		{ID: ActionReject, Label: "拒绝操作", Category: "agent"},
		{ID: ActionStop, Label: "停止生成", Category: "agent"},
		{ID: ActionNewChat, Label: "新建对话 / 线程", Category: "agent"},
		{ID: ActionFocus, Label: "显示 / 切回目标应用", Category: "navigation"},
		{ID: ActionFocusInput, Label: "聚焦输入框", Category: "navigation"},
		{ID: ActionQuickSwitcher, Label: "快捷会话切换", Category: "navigation"},
		{ID: ActionNextSession, Label: "下一个会话", Category: "navigation"},
		{ID: ActionPrevSession, Label: "上一个会话", Category: "navigation"},
		{ID: ActionScrollDown, Label: "向下滚动", Category: "navigation"},
		{ID: ActionScrollUp, Label: "向上滚动", Category: "navigation"},
		{ID: ActionToggleSidebar, Label: "切换侧边栏", Category: "workspace"},
		{ID: ActionToggleTerminal, Label: "切换终端", Category: "workspace"},
		{ID: ActionCommandPalette, Label: "命令面板", Category: "workspace"},
		{ID: ActionToggleMode, Label: "切换模式 (Plan/Auto)", Category: "workspace"},
		{ID: ActionToggleDiff, Label: "切换 Diff 视图", Category: "workspace"},
		{ID: ActionCycleTarget, Label: "切换下一个目标", Category: "system"},
		{ID: ActionPrevTarget, Label: "切换上一个目标", Category: "system"},
		{ID: ActionToggleFollowMode, Label: "切换自动跟随 / 锁定", Category: "system"},
		{ID: ActionNextLayer, Label: "下一层 Keymap", Category: "system"},
		{ID: ActionPrevLayer, Label: "上一层 Keymap", Category: "system"},
	}
}

// ScrollStepsFromParams 从动作参数中解析旋钮合并步数，并钳制在 [1, 12] 范围内。
func ScrollStepsFromParams(params map[string]any) int {
	// Step 1: 参数为空时回退默认步数 1。
	if params == nil {
		return 1
	}
	// Step 2: 兼容 int/int64/float64 数值类型并钳制上下界。
	steps := 1
	switch v := params["steps"].(type) {
	case int:
		steps = v
	case int64:
		steps = int(v)
	case float64:
		steps = int(v)
	}
	if steps < 1 {
		return 1
	}
	if steps > 12 {
		return 12
	}
	return steps
}

// ScrollDeltaFromParams 优先读取显式传入的 deltaY，否则按 baseDelta 与步数相乘计算滚动量。
func ScrollDeltaFromParams(params map[string]any, baseDelta int) int {
	// Step 1: 若调用方已计算带方向与灵敏度的显式 deltaY，则直接使用。
	if params != nil {
		switch v := params["deltaY"].(type) {
		case int:
			if v != 0 {
				return v
			}
		case int64:
			if v != 0 {
				return int(v)
			}
		case float64:
			if int(v) != 0 {
				return int(v)
			}
		}
	}
	// Step 2: 回退按默认滚动步长与合并刻度相乘。
	return baseDelta * ScrollStepsFromParams(params)
}

// SkipActivateFromParams 判断调用方是否请求跳过自动激活目标窗口（如全局前景或快速滚动）。
func SkipActivateFromParams(params map[string]any) bool {
	if params == nil {
		return false
	}
	b, _ := params["skipActivate"].(bool)
	return b
}
