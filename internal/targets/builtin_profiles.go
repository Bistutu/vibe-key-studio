package targets

import (
	"keymote/internal/config"
	"keymote/internal/macos"
)

var commonTerminalBundleIDs = []string{
	"com.googlecode.iterm2",
	"com.apple.Terminal",
	"com.mitchellh.ghostty",
	"dev.warp.Warp-Stable",
	"org.tabby",
	"org.alacritty",
	"io.alacritty",
	"com.github.wez.wezterm",
	"net.kovidgoyal.kitty",
}

// BuiltinProfileSpecs 返回已核验的 8 个声明式内置 AI 应用预设（Antigravity 与 Codex 由引擎层单独注册）。
func BuiltinProfileSpecs() []config.ProfileSpec {
	// Step 1: 按推荐顺序组装所有内置声明式 AI 应用预设（Slot #3 为 AU05 联名版 WorkBuddy）。
	return []config.ProfileSpec{
		workBuddyProfileSpec(),
		claudeDesktopProfileSpec(),
		t3CodeProfileSpec(),
		claudeCodeProfileSpec(),
		cursorProfileSpec(),
		windsurfProfileSpec(),
		zedProfileSpec(),
		openCodeProfileSpec(),
	}
}

// workBuddyProfileSpec 构建腾讯 WorkBuddy 桌面端（AU05 联名版原生支持）的内置声明式配置。
func workBuddyProfileSpec() config.ProfileSpec {
	// Step 1: 填充 WorkBuddy 5.13.2 经实机核验的 BundleID、进程名与默认快捷键（均可在应用页自定义录制）。
	return config.ProfileSpec{
		Version:     config.CurrentProfileVersion,
		ID:          "workbuddy",
		Name:        "WorkBuddy",
		Description: "腾讯 WorkBuddy 桌面端（AU05 联名版原生支持，内置 ⌘D 语音输入；快捷键可在应用页自定义录制）",
		Icon:        "sparkles",
		AccentColor: "#2563EB",
		Match: config.MatchRule{
			BundleIDs:    []string{"com.tencent.workbuddy.mac"},
			ProcessNames: []string{"WorkBuddy"},
		},
		Activation: config.ActivationConfig{ActivateBeforeAction: true, DelayMs: 60},
		Actions: map[string]config.ActionSpec{
			"focus":          {Type: "activate"},
			"voice_toggle":   {Type: "shortcut", Keys: []string{"cmd", "d"}},
			"dictation":      {Type: "dictation"},
			"send":           {Type: "shortcut", Keys: []string{"return"}},
			"approve":        {Type: "shortcut", Keys: []string{"return"}},
			"reject":         {Type: "shortcut", Keys: []string{"escape"}},
			"stop":           {Type: "shortcut", Keys: []string{"escape"}},
			"new_chat":       {Type: "shortcut", Keys: []string{"cmd", "n"}},
			"prev_session":   {Type: "shortcut", Keys: []string{"cmd", "["}},
			"next_session":   {Type: "shortcut", Keys: []string{"cmd", "]"}},
			"quick_switcher": {Type: "shortcut", Keys: []string{"cmd", "k"}},
			"toggle_sidebar": {Type: "shortcut", Keys: []string{"cmd", "b"}},
			"toggle_diff":    {Type: "shortcut", Keys: []string{"cmd", "shift", "b"}},
			"scroll_up":      {Type: "scroll", DeltaY: 4},
			"scroll_down":    {Type: "scroll", DeltaY: -4},
		},
		Status: config.StatusConfig{
			Source:         "process",
			HookEndpoint:   "/v1/hook/workbuddy",
			IdleTimeoutSec: 300,
		},
	}
}

// claudeDesktopProfileSpec 构建 Claude Desktop 的内置声明式配置。
func claudeDesktopProfileSpec() config.ProfileSpec {
	// Step 1: 填充 Claude Desktop 的匹配规则、快捷键与 Hook 端点。
	return config.ProfileSpec{
		Version:     config.CurrentProfileVersion,
		ID:          "claude-desktop",
		Name:        "Claude Desktop",
		Description: "Anthropic Claude macOS 桌面端（Chat / Code Tab / Cowork）",
		Icon:        "sparkles",
		AccentColor: "#D97757",
		Match: config.MatchRule{
			BundleIDs:    []string{"com.anthropic.claudefordesktop"},
			ProcessNames: []string{"Claude"},
		},
		Activation: config.ActivationConfig{ActivateBeforeAction: true, DelayMs: 60},
		Actions: map[string]config.ActionSpec{
			"focus":          {Type: "activate"},
			"voice_toggle":   {Type: "dictation"},
			"dictation":      {Type: "dictation"},
			"send":           {Type: "shortcut", Keys: []string{"return"}},
			"approve":        {Type: "shortcut", Keys: []string{"return"}},
			"reject":         {Type: "shortcut", Keys: []string{"escape"}},
			"stop":           {Type: "shortcut", Keys: []string{"escape"}},
			"new_chat":       {Type: "shortcut", Keys: []string{"cmd", "shift", "o"}},
			"prev_session":   {Type: "shortcut", Keys: []string{"cmd", "shift", "["}},
			"next_session":   {Type: "shortcut", Keys: []string{"cmd", "shift", "]"}},
			"quick_switcher": {Type: "shortcut", Keys: []string{"cmd", "k"}},
			"toggle_sidebar": {Type: "shortcut", Keys: []string{"cmd", "b"}},
			"scroll_up":      {Type: "scroll", DeltaY: 4},
			"scroll_down":    {Type: "scroll", DeltaY: -4},
		},
		Status: config.StatusConfig{
			Source:         "http_hook",
			HookEndpoint:   "/v1/hook/claude-desktop",
			IdleTimeoutSec: 300,
		},
	}
}

// t3CodeProfileSpec 构建 T3 Code 桌面端的内置声明式配置。
func t3CodeProfileSpec() config.ProfileSpec {
	// Step 1: 填充 T3 Code 的匹配规则、经二进制核验的快捷键与 SQLite 状态配置。
	return config.ProfileSpec{
		Version:     config.CurrentProfileVersion,
		ID:          "t3-code",
		Name:        "T3 Code",
		Description: "T3 Code Agent Harness 桌面端（内置 Apple Speech 听写与多线程切换）",
		Icon:        "terminal",
		AccentColor: "#A855F7",
		Match: config.MatchRule{
			BundleIDs:    []string{"com.t3tools.t3code"},
			ProcessNames: []string{"T3 Code (Beta)", "T3 Code"},
		},
		Activation: config.ActivationConfig{ActivateBeforeAction: true, DelayMs: 60},
		Actions: map[string]config.ActionSpec{
			"focus":           {Type: "activate"},
			"voice_toggle":    {Type: "shortcut", Keys: []string{"cmd", "shift", "d"}},
			"dictation":       {Type: "dictation"},
			"send":            {Type: "shortcut", Keys: []string{"return"}},
			"approve":         {Type: "shortcut", Keys: []string{"return"}},
			"reject":          {Type: "shortcut", Keys: []string{"escape"}},
			"stop":            {Type: "shortcut", Keys: []string{"escape"}},
			"new_chat":        {Type: "shortcut", Keys: []string{"cmd", "n"}},
			"next_session":    {Type: "shortcut", Keys: []string{"ctrl", "tab"}},
			"prev_session":    {Type: "shortcut", Keys: []string{"ctrl", "shift", "tab"}},
			"quick_switcher":  {Type: "shortcut", Keys: []string{"cmd", "k"}},
			"toggle_sidebar":  {Type: "shortcut", Keys: []string{"cmd", "b"}},
			"toggle_terminal": {Type: "shortcut", Keys: []string{"cmd", "j"}},
			"command_palette": {Type: "shortcut", Keys: []string{"cmd", "k"}},
			"toggle_mode":     {Type: "shortcut", Keys: []string{"cmd", "shift", "a"}},
			"toggle_diff":     {Type: "shortcut", Keys: []string{"cmd", "d"}},
			"scroll_up":       {Type: "scroll", DeltaY: 4},
			"scroll_down":     {Type: "scroll", DeltaY: -4},
		},
		Status: config.StatusConfig{
			Source:         "sqlite",
			SQLitePath:     "~/.t3/userdata/statev2.sqlite",
			HookEndpoint:   "/v1/hook/t3-code",
			IdleTimeoutSec: 300,
		},
	}
}

// claudeCodeProfileSpec 构建 Claude Code 终端 Agent 的内置声明式配置。
func claudeCodeProfileSpec() config.ProfileSpec {
	// Step 1: 绑定主流终端宿主并要求 claude 进程存活，防止空终端误触发。
	return config.ProfileSpec{
		Version:     config.CurrentProfileVersion,
		ID:          "claude-code",
		Name:        "Claude Code (CLI)",
		Description: "Anthropic Claude Code 终端 Agent（支持原生 HTTP Hooks 实时状态）",
		Icon:        "command",
		AccentColor: "#EA580C",
		Match: config.MatchRule{
			BundleIDs:      append([]string(nil), commonTerminalBundleIDs...),
			ProcessNames:   []string{"claude"},
			RequireProcess: "claude",
		},
		Activation: config.ActivationConfig{ActivateBeforeAction: true, DelayMs: 50},
		Actions: map[string]config.ActionSpec{
			"focus":        {Type: "activate"},
			"voice_toggle": {Type: "dictation"},
			"dictation":    {Type: "dictation"},
			"send":         {Type: "shortcut", Keys: []string{"return"}},
			"approve":      {Type: "shortcut", Keys: []string{"return"}},
			"reject":       {Type: "shortcut", Keys: []string{"escape"}},
			"stop":         {Type: "shortcut", Keys: []string{"escape"}},
			"toggle_mode":  {Type: "shortcut", Keys: []string{"shift", "tab"}},
			"toggle_diff":  {Type: "shortcut", Keys: []string{"ctrl", "o"}},
			"new_chat":     {Type: "shortcut", Keys: []string{"escape"}},
			"prev_session": {Type: "shortcut", Keys: []string{"cmd", "shift", "["}},
			"next_session": {Type: "shortcut", Keys: []string{"cmd", "shift", "]"}},
			"scroll_up":    {Type: "scroll", DeltaY: 4},
			"scroll_down":  {Type: "scroll", DeltaY: -4},
		},
		Status: config.StatusConfig{
			Source:         "http_hook",
			HookEndpoint:   "/v1/hook/claude-code",
			IdleTimeoutSec: 300,
		},
	}
}

// cursorProfileSpec 构建 Cursor IDE 的内置声明式配置。
func cursorProfileSpec() config.ProfileSpec {
	// Step 1: 使用经 Cursor workbench 二进制核验的 Composer 快捷键映射。
	return config.ProfileSpec{
		Version:     config.CurrentProfileVersion,
		ID:          "cursor",
		Name:        "Cursor",
		Description: "Cursor AI IDE（Composer / Agent 面板与 ~/.cursor/hooks.json）",
		Icon:        "code",
		AccentColor: "#38BDF8",
		Match: config.MatchRule{
			BundleIDs:    []string{"com.todesktop.230313mzl4w4u92"},
			ProcessNames: []string{"Cursor"},
		},
		Activation: config.ActivationConfig{ActivateBeforeAction: true, DelayMs: 60},
		Actions: map[string]config.ActionSpec{
			"focus":           {Type: "activate"},
			"focus_input":     {Type: "shortcut", Keys: []string{"cmd", "l"}},
			"voice_toggle":    {Type: "dictation"},
			"dictation":       {Type: "dictation"},
			"send":            {Type: "shortcut", Keys: []string{"return"}},
			"approve":         {Type: "shortcut", Keys: []string{"cmd", "return"}},
			"reject":          {Type: "shortcut", Keys: []string{"cmd", "backspace"}},
			"stop":            {Type: "shortcut", Keys: []string{"cmd", "shift", "backspace"}},
			"new_chat":        {Type: "shortcut", Keys: []string{"cmd", "shift", "l"}},
			"prev_session":    {Type: "shortcut", Keys: []string{"cmd", "["}},
			"next_session":    {Type: "shortcut", Keys: []string{"cmd", "]"}},
			"quick_switcher":  {Type: "shortcut", Keys: []string{"cmd", "opt", "'"}},
			"toggle_sidebar":  {Type: "shortcut", Keys: []string{"cmd", "b"}},
			"toggle_terminal": {Type: "shortcut", Keys: []string{"cmd", "j"}},
			"command_palette": {Type: "shortcut", Keys: []string{"cmd", "shift", "p"}},
			"toggle_mode":     {Type: "shortcut", Keys: []string{"cmd", "."}},
			"scroll_up":       {Type: "scroll", DeltaY: 4},
			"scroll_down":     {Type: "scroll", DeltaY: -4},
		},
		Status: config.StatusConfig{
			Source:         "http_hook",
			HookEndpoint:   "/v1/hook/cursor",
			IdleTimeoutSec: 300,
		},
	}
}

// windsurfProfileSpec 构建 Windsurf Cascade IDE 的内置声明式配置。
func windsurfProfileSpec() config.ProfileSpec {
	// Step 1: 填充 Windsurf 的匹配规则与 Cascade 对话快捷键。
	return config.ProfileSpec{
		Version:     config.CurrentProfileVersion,
		ID:          "windsurf",
		Name:        "Windsurf",
		Description: "Windsurf (Codeium) Cascade Agent IDE",
		Icon:        "wind",
		AccentColor: "#14B8A6",
		Match: config.MatchRule{
			BundleIDs:    []string{"com.codeium.windsurf"},
			ProcessNames: []string{"Windsurf"},
		},
		Activation: config.ActivationConfig{ActivateBeforeAction: true, DelayMs: 60},
		Actions: map[string]config.ActionSpec{
			"focus":           {Type: "activate"},
			"focus_input":     {Type: "shortcut", Keys: []string{"cmd", "l"}},
			"voice_toggle":    {Type: "dictation"},
			"dictation":       {Type: "dictation"},
			"send":            {Type: "shortcut", Keys: []string{"return"}},
			"approve":         {Type: "shortcut", Keys: []string{"cmd", "return"}},
			"reject":          {Type: "shortcut", Keys: []string{"cmd", "backspace"}},
			"stop":            {Type: "shortcut", Keys: []string{"escape"}},
			"new_chat":        {Type: "shortcut", Keys: []string{"cmd", "shift", "l"}},
			"prev_session":    {Type: "shortcut", Keys: []string{"cmd", "shift", "["}},
			"next_session":    {Type: "shortcut", Keys: []string{"cmd", "shift", "]"}},
			"quick_switcher":  {Type: "shortcut", Keys: []string{"cmd", "l"}},
			"toggle_sidebar":  {Type: "shortcut", Keys: []string{"cmd", "b"}},
			"toggle_terminal": {Type: "shortcut", Keys: []string{"cmd", "j"}},
			"command_palette": {Type: "shortcut", Keys: []string{"cmd", "shift", "p"}},
			"scroll_up":       {Type: "scroll", DeltaY: 4},
			"scroll_down":     {Type: "scroll", DeltaY: -4},
		},
		Status: config.StatusConfig{
			Source:         "http_hook",
			HookEndpoint:   "/v1/hook/windsurf",
			IdleTimeoutSec: 300,
		},
	}
}

// zedProfileSpec 构建 Zed 编辑器与内置 Agent Panel 的声明式配置。
func zedProfileSpec() config.ProfileSpec {
	// Step 1: 填充 Zed macOS 默认快捷键与进程匹配规则。
	return config.ProfileSpec{
		Version:     config.CurrentProfileVersion,
		ID:          "zed",
		Name:        "Zed",
		Description: "Zed 高性能编辑器与内置 Agent Panel",
		Icon:        "zap",
		AccentColor: "#F59E0B",
		Match: config.MatchRule{
			BundleIDs:    []string{"dev.zed.Zed"},
			ProcessNames: []string{"Zed"},
		},
		Activation: config.ActivationConfig{ActivateBeforeAction: true, DelayMs: 60},
		Actions: map[string]config.ActionSpec{
			"focus":           {Type: "activate"},
			"focus_input":     {Type: "shortcut", Keys: []string{"cmd", "\\"}},
			"voice_toggle":    {Type: "dictation"},
			"dictation":       {Type: "dictation"},
			"send":            {Type: "shortcut", Keys: []string{"cmd", "return"}},
			"approve":         {Type: "shortcut", Keys: []string{"cmd", "return"}},
			"reject":          {Type: "shortcut", Keys: []string{"escape"}},
			"stop":            {Type: "shortcut", Keys: []string{"escape"}},
			"new_chat":        {Type: "shortcut", Keys: []string{"ctrl", "n"}},
			"prev_session":    {Type: "shortcut", Keys: []string{"cmd", "shift", "["}},
			"next_session":    {Type: "shortcut", Keys: []string{"cmd", "shift", "]"}},
			"quick_switcher":  {Type: "shortcut", Keys: []string{"cmd", "\\"}},
			"toggle_diff":     {Type: "shortcut", Keys: []string{"ctrl", "shift", "r"}},
			"toggle_sidebar":  {Type: "shortcut", Keys: []string{"cmd", "b"}},
			"toggle_terminal": {Type: "shortcut", Keys: []string{"ctrl", "`"}},
			"command_palette": {Type: "shortcut", Keys: []string{"cmd", "shift", "p"}},
			"scroll_up":       {Type: "scroll", DeltaY: 4},
			"scroll_down":     {Type: "scroll", DeltaY: -4},
		},
		Status: config.StatusConfig{
			Source:         "process",
			HookEndpoint:   "/v1/hook/zed",
			IdleTimeoutSec: 300,
		},
	}
}

// openCodeProfileSpec 构建 OpenCode 终端 Agent 与本地 HTTP 服务预设。
func openCodeProfileSpec() config.ProfileSpec {
	// Step 1: 绑定终端宿主、opencode 进程检测与本地 :4096 健康探测。
	return config.ProfileSpec{
		Version:     config.CurrentProfileVersion,
		ID:          "opencode",
		Name:        "OpenCode",
		Description: "OpenCode 终端 Agent 与本地 HTTP/SSE 服务 (:4096)",
		Icon:        "cpu",
		AccentColor: "#10B981",
		Match: config.MatchRule{
			BundleIDs:      append([]string(nil), commonTerminalBundleIDs...),
			ProcessNames:   []string{"opencode"},
			RequireProcess: "opencode",
		},
		Activation: config.ActivationConfig{ActivateBeforeAction: true, DelayMs: 50},
		Actions: map[string]config.ActionSpec{
			"focus":        {Type: "activate"},
			"voice_toggle": {Type: "dictation"},
			"dictation":    {Type: "dictation"},
			"send":         {Type: "shortcut", Keys: []string{"return"}},
			"approve":      {Type: "shortcut", Keys: []string{"return"}},
			"reject":       {Type: "shortcut", Keys: []string{"escape"}},
			"stop":         {Type: "shortcut", Keys: []string{"escape"}},
			"prev_session": {Type: "shortcut", Keys: []string{"cmd", "shift", "["}},
			"next_session": {Type: "shortcut", Keys: []string{"cmd", "shift", "]"}},
			"scroll_up":    {Type: "scroll", DeltaY: 4},
			"scroll_down":  {Type: "scroll", DeltaY: -4},
		},
		Status: config.StatusConfig{
			Source:         "http_poll",
			PollURL:        "http://127.0.0.1:4096/global/health",
			HookEndpoint:   "/v1/hook/opencode",
			IdleTimeoutSec: 300,
		},
	}
}

// NewBuiltinProfileAdapters 为全部内置声明式目标构造 ProfileAdapter 实例。
func NewBuiltinProfileAdapters(executor macos.Executor) []TargetAdapter {
	// Step 1: 遍历内置预设列表并逐一组装能力标志与探针。
	specs := BuiltinProfileSpecs()
	adapters := make([]TargetAdapter, 0, len(specs))
	for _, spec := range specs {
		caps := builtinAdapterCaps(spec)
		adapter := NewProfileAdapter(spec, "builtin", caps, executor)
		// Step 2: 仅在非 Mock 环境下为 T3 Code 挂载本地 SQLite 与 TCP 探针。
		if spec.ID == "t3-code" {
			if _, isMock := executor.(*macos.MockExecutor); !isMock {
				cache := newT3CodeProbeCache(spec.Status.SQLitePath, "127.0.0.1:3773")
				adapter.WithStatusProbe(cache.probe)
				adapter.WithRunningProbe(cache.isServerAlive)
			}
		}
		adapters = append(adapters, adapter)
	}
	return adapters
}

// builtinAdapterCaps 根据内置预设的元数据推导能力矩阵。
func builtinAdapterCaps(spec config.ProfileSpec) AdapterCaps {
	// Step 1: 推导通用的 Hooks 与本地 API 能力。
	caps := AdapterCaps{
		Hooks:          spec.Status.Source == "http_hook",
		LocalAPI:       spec.Status.Source == "http_poll" || spec.ID == "t3-code",
		CustomEditable: false,
	}
	// Step 2: 补充特定应用的原生听写与原生审批能力标记。
	switch spec.ID {
	case "t3-code":
		caps.BuiltinDictation = true
		caps.Hooks = true
	case "cursor", "windsurf":
		caps.NativeApprove = true
	case "claude-desktop", "workbuddy":
		caps.BuiltinDictation = true
	}
	return caps
}
