package targets

import (
	"context"
	"time"

	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
)

// AgentStatus represents the normalized live state of an AI coding/assistant target.
type AgentStatus string

const (
	StatusOffline         AgentStatus = "offline"
	StatusIdle            AgentStatus = "idle"
	StatusRunning         AgentStatus = "running"
	StatusWaitingApproval AgentStatus = "waiting_approval"
	StatusDone            AgentStatus = "done"
	StatusError           AgentStatus = "error"
)

// ActionID enumerates all canonical Vibe Key actions across targets and layers.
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

// MatchRule aliases config.MatchRule for clean cross-package usage.
type MatchRule = config.MatchRule

// StatusSnapshot captures a target's most recent status signal and provenance.
type StatusSnapshot struct {
	TargetID  string      `json:"targetId"`
	Status    AgentStatus `json:"status"`
	Detail    string      `json:"detail,omitempty"`
	Source    string      `json:"source"` // hook | api | sqlite | jsonl | process | manual
	UpdatedAt time.Time   `json:"updatedAt"`
}

// AdapterCaps advertises capabilities of a TargetAdapter to the UI and engine.
type AdapterCaps struct {
	Hooks            bool `json:"hooks"`
	LocalAPI         bool `json:"localApi"`
	BuiltinDictation bool `json:"builtinDictation"`
	NativeApprove    bool `json:"nativeApprove"`
	CustomEditable   bool `json:"customEditable"`
}

// TargetInfo is the serializable view of a registered target for the frontend.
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

// TargetAdapter is the unified interface implemented by rich built-in adapters
// (Antigravity, Codex) and declarative JSON ProfileAdapters (Claude Desktop, T3 Code,
// Claude Code, Cursor, Windsurf, Zed, OpenCode, and any user-created custom app).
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

// ProfileProvider is optionally implemented by adapters backed by a config.ProfileSpec.
type ProfileProvider interface {
	ProfileSpec() *config.ProfileSpec
}

// ReadOnlyActionsProvider is optionally implemented by adapters to expose an immutable
// read-only Actions map for zero-clone snapshot serialization (callers must never mutate it).
type ReadOnlyActionsProvider interface {
	ReadOnlyActions() map[string]config.ActionSpec
}

// FocusInputHintProvider is optionally implemented by adapters that expose a native
// keyboard shortcut for focusing the chat composer input box (Tier 1 in 3-tier FocusInputBox).
type FocusInputHintProvider interface {
	FocusInputShortcut() []string
}

// SnapshotAwareAdapter is optionally implemented by adapters that can compute running state
// and live status directly from a bulk macos.RunningSnapshot without re-enumerating processes.
type SnapshotAwareAdapter interface {
	DetectRunningFromSnapshot(ctx context.Context, snap macos.RunningSnapshot) bool
	GetStatusFromSnapshot(ctx context.Context, snap macos.RunningSnapshot) (StatusSnapshot, error)
}

// ActionMeta describes a canonical action for the visual keymap editor.
type ActionMeta struct {
	ID       ActionID `json:"id"`
	Label    string   `json:"label"`
	Category string   `json:"category"` // agent | navigation | workspace | system
}

// CanonicalActionCatalog returns the ordered list of actions available in the UI keymap editor.
func CanonicalActionCatalog() []ActionMeta {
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

// ScrollStepsFromParams extracts the coalesced rotary step multiplier from action params (clamped to [1, 12]).
func ScrollStepsFromParams(params map[string]any) int {
	if params == nil {
		return 1
	}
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

// ScrollDeltaFromParams returns an explicit scroll deltaY from params["deltaY"] when provided,
// otherwise falls back to baseDelta * ScrollStepsFromParams(params).
func ScrollDeltaFromParams(params map[string]any, baseDelta int) int {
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
	return baseDelta * ScrollStepsFromParams(params)
}

// SkipActivateFromParams reports whether the caller requested skipping target activation (e.g. fast scroll ticks).
func SkipActivateFromParams(params map[string]any) bool {
	if params == nil {
		return false
	}
	b, _ := params["skipActivate"].(bool)
	return b
}
