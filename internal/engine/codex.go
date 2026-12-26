package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
	"vibe-key-studio/internal/targets"
)

const (
	codexBundleID          = "com.openai.codex"
	codexFallbackBundleID  = "com.openai.chat"
	codexAppName           = "ChatGPT"
	codexDefaultBridgeURL  = "http://127.0.0.1:17373"
	codexBundledCLIPath    = "/Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex"
	codexStandaloneCLIPath = "/Applications/Codex.app/Contents/Resources/codex-cli/bin/codex"
	codexBridgeHTTPTimeout = 350 * time.Millisecond
)

// CodexOptions 自定义 Codex 适配器的会话目录、Bridge 地址与 HTTP 客户端（主要用于测试）。
type CodexOptions struct {
	SessionsDir     string
	BridgeURL       string // 设为 "-" 可关闭 Bridge 探测
	CLIPaths        []string
	HTTPClient      *http.Client
	NowFn           func() time.Time
	ActivationDelay time.Duration
}

// CodexAdapter 是 OpenAI Codex Desktop 与 CLI 的内置富功能 TargetAdapter 实现。
type CodexAdapter struct {
	exec            macos.Executor
	sessionsDir     string
	bridgeURL       string
	cliPaths        []string
	httpClient      *http.Client
	nowFn           func() time.Time
	activationDelay time.Duration
	spec            config.ProfileSpec
	tailer          jsonlTailCache

	bridgeMu        sync.Mutex
	bridgeDownUntil time.Time
}

// NewCodexAdapter 构造 OpenAI Codex 适配器并初始化会话目录、CLI 候选与 Bridge 客户端。
func NewCodexAdapter(executor macos.Executor, opts *CodexOptions) *CodexAdapter {
	// Step 1: 推导默认会话目录、CLI 路径与 Bridge HTTP 客户端。
	home, _ := os.UserHomeDir()
	sessionsDir := ""
	if home != "" {
		sessionsDir = filepath.Join(home, ".codex", "sessions")
	}
	cliPaths := []string{codexBundledCLIPath, codexStandaloneCLIPath}
	if home != "" {
		cliPaths = append(cliPaths, filepath.Join(home, ".local", "bin", "codex"))
	}
	bridgeURL := codexDefaultBridgeURL
	client := &http.Client{Timeout: codexBridgeHTTPTimeout}
	nowFn := time.Now
	actDelay := time.Duration(0)

	// Step 2: 应用调用方覆写选项并构造适配器实例。
	if opts != nil {
		if opts.SessionsDir != "" {
			sessionsDir = opts.SessionsDir
		}
		if opts.BridgeURL != "" {
			if opts.BridgeURL == "-" {
				bridgeURL = ""
			} else {
				bridgeURL = strings.TrimRight(opts.BridgeURL, "/")
			}
		}
		if len(opts.CLIPaths) > 0 {
			cliPaths = opts.CLIPaths
		}
		if opts.HTTPClient != nil {
			client = opts.HTTPClient
		}
		if opts.NowFn != nil {
			nowFn = opts.NowFn
		}
		if opts.ActivationDelay >= 0 {
			actDelay = opts.ActivationDelay
		}
	}

	return &CodexAdapter{
		exec:            executor,
		sessionsDir:     sessionsDir,
		bridgeURL:       bridgeURL,
		cliPaths:        cliPaths,
		httpClient:      client,
		nowFn:           nowFn,
		activationDelay: actDelay,
		spec:            defaultCodexProfileSpec(),
		tailer:          jsonlTailCache{dirScanTTL: 1500 * time.Millisecond},
	}
}

// defaultCodexProfileSpec 构造 Codex 的内置 ProfileSpec 与经过审计的 macOS 快捷键映射。
func defaultCodexProfileSpec() config.ProfileSpec {
	// Step 1: 返回包含双 BundleID 匹配规则、Hook 端点与全部动作的 ProfileSpec。
	return config.ProfileSpec{
		Version:     config.CurrentProfileVersion,
		ID:          "codex",
		Name:        "Codex",
		Description: "OpenAI Codex Desktop (ChatGPT.app / com.openai.codex) 与 codex-cli，支持 JSONL 会话、Hooks 与可选 OpenCodexMicro Bridge",
		Icon:        "terminal",
		AccentColor: "#10B981",
		Match: config.MatchRule{
			BundleIDs:    []string{codexBundleID, codexFallbackBundleID},
			ProcessNames: []string{codexAppName, "Codex", "codex"},
		},
		Activation: config.ActivationConfig{
			ActivateBeforeAction: true,
			DelayMs:              50,
		},
		Status: config.StatusConfig{
			Source:       "http_hook",
			HookEndpoint: "/v1/hook/codex",
		},
		Actions: map[string]config.ActionSpec{
			string(targets.ActionFocus):          {Type: "activate"},
			string(targets.ActionVoiceToggle):    {Type: "shortcut", Keys: []string{"cmd", "shift", "d"}},
			string(targets.ActionDictation):      {Type: "dictation"},
			string(targets.ActionSend):           {Type: "shortcut", Keys: []string{"return"}},
			string(targets.ActionApprove):        {Type: "shortcut", Keys: []string{"return"}},
			string(targets.ActionReject):         {Type: "shortcut", Keys: []string{"escape"}},
			string(targets.ActionStop):           {Type: "shortcut", Keys: []string{"escape"}},
			string(targets.ActionNewChat):        {Type: "shortcut", Keys: []string{"cmd", "shift", "o"}},
			string(targets.ActionQuickSwitcher):  {Type: "shortcut", Keys: []string{"cmd", "k"}},
			string(targets.ActionPrevSession):    {Type: "shortcut", Keys: []string{"cmd", "opt", "["}},
			string(targets.ActionNextSession):    {Type: "shortcut", Keys: []string{"cmd", "opt", "]"}},
			string(targets.ActionScrollUp):       {Type: "scroll", DeltaY: 3},
			string(targets.ActionScrollDown):     {Type: "scroll", DeltaY: -3},
			string(targets.ActionToggleSidebar):  {Type: "shortcut", Keys: []string{"cmd", "shift", "s"}},
			string(targets.ActionToggleTerminal): {Type: "shortcut", Keys: []string{"cmd", "j"}},
			string(targets.ActionCommandPalette): {Type: "shortcut", Keys: []string{"cmd", "shift", "p"}},
			string(targets.ActionToggleMode):     {Type: "shortcut", Keys: []string{"shift", "tab"}},
			string(targets.ActionToggleDiff):     {Type: "shortcut", Keys: []string{"cmd", "opt", "b"}},
		},
	}
}

// ID 返回 Codex 适配器唯一标识。
func (c *CodexAdapter) ID() string { return c.spec.ID }

// Name 返回 Codex 显示名称。
func (c *CodexAdapter) Name() string { return c.spec.Name }

// Description 返回 Codex 功能描述。
func (c *CodexAdapter) Description() string { return c.spec.Description }

// Kind 返回适配器来源类型（builtin）。
func (c *CodexAdapter) Kind() string { return "builtin" }

// Icon 返回 Codex 图标标识。
func (c *CodexAdapter) Icon() string { return c.spec.Icon }

// AccentColor 返回 Codex 主题色。
func (c *CodexAdapter) AccentColor() string { return c.spec.AccentColor }

// MatchRule 返回 Codex 的 BundleID 与进程匹配规则。
func (c *CodexAdapter) MatchRule() targets.MatchRule { return c.spec.Match }

// DefaultKeymap 返回 Codex 默认三层键位配置。
func (c *CodexAdapter) DefaultKeymap() []config.LayerConfig { return config.DefaultLayers() }

// Capabilities 返回 Codex 支持的能力声明。
func (c *CodexAdapter) Capabilities() targets.AdapterCaps {
	return targets.AdapterCaps{
		Hooks:            true,
		LocalAPI:         true,
		BuiltinDictation: true,
		NativeApprove:    true,
		CustomEditable:   false,
	}
}

// ProfileSpec 返回 Codex 配置规范的深拷贝。
func (c *CodexAdapter) ProfileSpec() *config.ProfileSpec {
	return deepCopyProfileSpec(c.spec)
}

// ReadOnlyActions 返回零拷贝只读动作映射，供高频快照序列化复用。
func (c *CodexAdapter) ReadOnlyActions() map[string]config.ActionSpec {
	return c.spec.Actions
}

// FocusInputShortcut 返回 nil，因 macOS ChatGPT.app 未绑定 focusMainChat，由 Tier 2 AXUIElement 聚焦。
func (c *CodexAdapter) FocusInputShortcut() []string {
	return nil
}

// DetectCLI 查找 PATH 或桌面应用内置的 codex CLI 可执行路径。
func (c *CodexAdapter) DetectCLI() string {
	// Step 1: 先查 PATH，再检查 ChatGPT.app/Codex.app 内置与本地 bin 路径。
	if p, err := exec.LookPath("codex"); err == nil && p != "" {
		return p
	}
	for _, candidate := range c.cliPaths {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// DetectRunning 检测 Codex 桌面应用、CLI 进程或本地 Bridge 是否运行中。
func (c *CodexAdapter) DetectRunning(ctx context.Context) (bool, error) {
	// Step 1: 优先检查进程存活，未命中时探测本地 Bridge 健康接口。
	if c.exec != nil {
		if run, err := c.exec.IsAppRunning(ctx, c.spec.Match.BundleIDs, c.spec.Match.ProcessNames); err == nil && run {
			return true, nil
		}
	}
	if c.probeBridgeHealthy(ctx) {
		return true, nil
	}
	return false, nil
}

// DetectRunningFromSnapshot 基于进程快照与可选 Bridge 探测实现批量运行检测。
func (c *CodexAdapter) DetectRunningFromSnapshot(ctx context.Context, snap macos.RunningSnapshot) bool {
	if snap.HasMatch(c.spec.Match.BundleIDs, c.spec.Match.ProcessNames) {
		return true
	}
	return c.probeBridgeHealthy(ctx)
}

// GetStatusFromSnapshot 基于进程快照、本地 Bridge 与 JSONL 会话日志获取实时状态。
func (c *CodexAdapter) GetStatusFromSnapshot(ctx context.Context, snap macos.RunningSnapshot) (targets.StatusSnapshot, error) {
	running := snap.HasMatch(c.spec.Match.BundleIDs, c.spec.Match.ProcessNames)
	return c.statusWithRunning(ctx, running), nil
}

// GetStatus 探测 Codex 运行状态（优先级：本地 Bridge > 增量 JSONL > 进程存活）。
func (c *CodexAdapter) GetStatus(ctx context.Context) (targets.StatusSnapshot, error) {
	// Step 1: 检测运行状态并在出错时返回离线快照。
	now := c.nowFn()
	running, err := c.DetectRunning(ctx)
	if err != nil {
		return targets.StatusSnapshot{
			TargetID:  c.ID(),
			Status:    targets.StatusOffline,
			Source:    "process",
			UpdatedAt: now,
		}, err
	}
	return c.statusWithRunning(ctx, running), nil
}

// statusWithRunning 按 Bridge -> 进程离线判断 -> JSONL 会话追踪 -> 空闲的优先级合成状态快照。
func (c *CodexAdapter) statusWithRunning(ctx context.Context, running bool) targets.StatusSnapshot {
	// Step 1: 优先探测可选 OpenCodexMicro 本地 Bridge（带 5s 失败冷却）。
	now := c.nowFn()
	if snap, ok := c.probeBridgeState(ctx, now); ok {
		return snap
	}
	// Step 2: 进程未运行时立即返回离线，否则探测最新 rollout JSONL 会话文件。
	if !running {
		return targets.StatusSnapshot{
			TargetID:  c.ID(),
			Status:    targets.StatusOffline,
			Source:    "process",
			UpdatedAt: now,
		}
	}
	if snap, ok := c.probeLatestSession(now); ok {
		return snap
	}
	return targets.StatusSnapshot{
		TargetID:  c.ID(),
		Status:    targets.StatusIdle,
		Source:    "process",
		UpdatedAt: now,
	}
}

// bridgeCoolingDown 检查本地 Bridge 探测是否仍处于失败冷却期内。
func (c *CodexAdapter) bridgeCoolingDown(now time.Time) bool {
	c.bridgeMu.Lock()
	defer c.bridgeMu.Unlock()
	return !c.bridgeDownUntil.IsZero() && now.Before(c.bridgeDownUntil)
}

// markBridgeDown 记录本地 Bridge 不可用并进入 5 秒冷却期。
func (c *CodexAdapter) markBridgeDown(now time.Time) {
	c.bridgeMu.Lock()
	c.bridgeDownUntil = now.Add(5 * time.Second)
	c.bridgeMu.Unlock()
}

// probeBridgeHealthy 请求 OpenCodexMicro Bridge 的 /health 端点检测存活状态。
func (c *CodexAdapter) probeBridgeHealthy(ctx context.Context) bool {
	// Step 1: 检查地址配置与冷却窗口。
	if c.bridgeURL == "" || c.httpClient == nil {
		return false
	}
	now := c.nowFn()
	if c.bridgeCoolingDown(now) {
		return false
	}
	// Step 2: 发起短超时健康检查并在失败时记录冷却。
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.bridgeURL+"/health", nil)
	if err != nil {
		return false
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.markBridgeDown(now)
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		c.markBridgeDown(now)
		return false
	}
	return true
}

// probeBridgeState 请求 OpenCodexMicro Bridge 的 /state 端点并解析实时状态。
func (c *CodexAdapter) probeBridgeState(ctx context.Context, now time.Time) (targets.StatusSnapshot, bool) {
	// Step 1: 跳过未启用或处于冷却期的 Bridge 请求。
	if c.bridgeURL == "" || c.httpClient == nil || c.bridgeCoolingDown(now) {
		return targets.StatusSnapshot{}, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.bridgeURL+"/state", nil)
	if err != nil {
		return targets.StatusSnapshot{}, false
	}
	// Step 2: 读取受限响应体并解析为 StatusSnapshot。
	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.markBridgeDown(now)
		return targets.StatusSnapshot{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		c.markBridgeDown(now)
		return targets.StatusSnapshot{}, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	if err != nil || len(body) == 0 {
		return targets.StatusSnapshot{}, false
	}
	return ParseOpenCodexMicroState(body, now)
}

// ParseOpenCodexMicroState 解析 OpenCodexMicro Bridge GET /state 返回的 JSON 状态。
func ParseOpenCodexMicroState(raw []byte, now time.Time) (targets.StatusSnapshot, bool) {
	// Step 1: 反序列化顶层载荷并提取 activeTask 覆盖字段。
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil || len(payload) == 0 {
		return targets.StatusSnapshot{}, false
	}
	rawState := strings.ToLower(firstString(payload, "status", "state"))
	detail := firstString(payload, "detail", "title", "activeTitle")
	if active, ok := payload["activeTask"].(map[string]any); ok {
		if s := strings.ToLower(firstString(active, "status", "state")); s != "" {
			rawState = s
		}
		if t := firstString(active, "title", "name", "detail"); t != "" {
			detail = t
		}
	}

	// Step 2: 扫描 tasks 数组让待审批或运行中的任务向上冒泡，并映射标准状态。
	rawState, detail = bubbleCodexBridgeTasks(payload["tasks"], rawState, detail)
	status, ok := mapCodexStatusString(rawState)
	if !ok {
		return targets.StatusSnapshot{}, false
	}
	return targets.StatusSnapshot{
		TargetID:  "codex",
		Status:    status,
		Detail:    detail,
		Source:    "api",
		UpdatedAt: now,
	}, true
}

// bubbleCodexBridgeTasks 扫描 Bridge 的 tasks 数组，优先提升等待审批任务，其次提升运行中任务。
func bubbleCodexBridgeTasks(tasksField any, rawState, detail string) (string, string) {
	// Step 1: 校验数组类型并按审批 > 运行中优先级更新状态与详情。
	tasksRaw, ok := tasksField.([]any)
	if !ok {
		return rawState, detail
	}
	for _, item := range tasksRaw {
		tm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		ts := strings.ToLower(firstString(tm, "status", "state"))
		if ts == "pending_approval" || ts == "waiting_approval" || ts == "pending_reply" {
			rawState = ts
			if t := firstString(tm, "title", "name"); t != "" {
				detail = t
			}
			break
		}
		if (ts == "running" || ts == "working") && rawState != "running" {
			rawState = ts
			if detail == "" {
				detail = firstString(tm, "title", "name")
			}
		}
	}
	return rawState, detail
}

// mapCodexStatusString 将 Bridge 状态字符串规范化为标准 AgentStatus。
func mapCodexStatusString(s string) (targets.AgentStatus, bool) {
	// Step 1: 忽略大小写匹配标准状态词典。
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "pending_approval", "waiting_approval", "approval_requested", "pending_reply", "needs_input":
		return targets.StatusWaitingApproval, true
	case "running", "working", "in_progress", "streaming", "busy":
		return targets.StatusRunning, true
	case "completed", "complete", "done", "finished":
		return targets.StatusDone, true
	case "error", "failed":
		return targets.StatusError, true
	case "idle", "ready":
		return targets.StatusIdle, true
	case "offline", "disconnected":
		return targets.StatusOffline, true
	default:
		return "", false
	}
}

// probeLatestSession 通过增量 JSONL 追踪器读取最新的 Codex 会话 rollout 文件。
func (c *CodexAdapter) probeLatestSession(now time.Time) (targets.StatusSnapshot, bool) {
	if c.sessionsDir == "" {
		return targets.StatusSnapshot{}, false
	}
	return c.tailer.probe(now, func() (string, os.FileInfo, bool) {
		return findLatestCodexSessionFile(c.sessionsDir)
	}, ParseCodexRolloutJSONL)
}

// findLatestCodexSessionFile 按 YYYY/MM/DD 逆序早退查找最新的 rollout-*.jsonl 文件，避免全量 O(N) 遍历。
func findLatestCodexSessionFile(root string) (string, os.FileInfo, bool) {
	// Step 1: 收集根目录下的年份子目录与顶层扁平 JSONL 文件。
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", nil, false
	}
	var years []string
	var flatPath string
	var flatInfo os.FileInfo
	for _, e := range entries {
		if e.IsDir() {
			years = append(years, e.Name())
			continue
		}
		if strings.HasSuffix(e.Name(), ".jsonl") {
			if info, iErr := e.Info(); iErr == nil && (flatInfo == nil || info.ModTime().After(flatInfo.ModTime())) {
				flatInfo, flatPath = info, filepath.Join(root, e.Name())
			}
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(years)))

	// Step 2: 从最新年份/月份/日期目录逐级早退查找。
	for _, y := range years {
		if p, info, ok := findLatestJSONLInYearDir(filepath.Join(root, y)); ok {
			return p, info, true
		}
	}
	return flatPath, flatInfo, flatPath != ""
}

// findLatestJSONLInYearDir 在单个年份目录下按月/日逆序早退定位最新 JSONL 文件。
func findLatestJSONLInYearDir(yDir string) (string, os.FileInfo, bool) {
	// Step 1: 逆序遍历月份与日期子目录，命中即返回。
	for _, m := range sortedSubdirsDesc(yDir) {
		mDir := filepath.Join(yDir, m)
		for _, d := range sortedSubdirsDesc(mDir) {
			if p, info, ok := newestJSONLInDir(filepath.Join(mDir, d)); ok {
				return p, info, true
			}
		}
		if p, info, ok := newestJSONLInDir(mDir); ok {
			return p, info, true
		}
	}
	return newestJSONLInDir(yDir)
}

// sortedSubdirsDesc 返回目录下所有子目录名称的降序列表。
func sortedSubdirsDesc(dir string) []string {
	// Step 1: 读取目录项并筛选子目录后降序排序。
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	return dirs
}

// newestJSONLInDir 返回单个目录内修改时间最新的 .jsonl 文件路径与元数据。
func newestJSONLInDir(dir string) (string, os.FileInfo, bool) {
	// Step 1: 遍历目录内 .jsonl 文件并保留最新 ModTime 条目。
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, false
	}
	var bestPath string
	var bestInfo os.FileInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if bestInfo == nil || info.ModTime().After(bestInfo.ModTime()) {
			bestInfo = info
			bestPath = filepath.Join(dir, e.Name())
		}
	}
	return bestPath, bestInfo, bestPath != ""
}

// ParseCodexRolloutJSONL 从 Codex rollout-*.jsonl 尾部字节逆序推断实时状态。
func ParseCodexRolloutJSONL(tail []byte, modTime time.Time, now time.Time) (targets.StatusSnapshot, bool) {
	// Step 1: 切分非空行并校验时效性（超过 3 分钟放弃过期日志）。
	lines := splitNonEmptyLines(tail)
	if len(lines) == 0 {
		return targets.StatusSnapshot{}, false
	}
	age := now.Sub(modTime)
	if age < 0 {
		age = 0
	}
	if age > 3*time.Minute {
		return targets.StatusSnapshot{}, false
	}

	// Step 2: 逆序定位最近一条有效生命周期事件并分类映射为 StatusSnapshot。
	last, outerType, innerType, detail := findLatestCodexEvent(lines)
	if last == nil {
		return targets.StatusSnapshot{}, false
	}
	return classifyCodexEvent(last, outerType, innerType, detail, modTime, age), true
}

// findLatestCodexEvent 逆序扫描 Codex JSONL 行，跳过非生命周期元数据并返回核心事件字段。
func findLatestCodexEvent(lines [][]byte) (map[string]any, string, string, string) {
	// Step 1: 逆序反序列化每行并展开嵌套 payload 字段。
	for i := len(lines) - 1; i >= 0; i-- {
		var obj map[string]any
		if err := json.Unmarshal(lines[i], &obj); err != nil || len(obj) == 0 {
			continue
		}
		ot := strings.ToLower(firstString(obj, "type", "event"))
		it := ot
		det := firstString(obj, "message", "error")
		if payload, ok := obj["payload"].(map[string]any); ok {
			if pt := strings.ToLower(firstString(payload, "type", "event", "status")); pt != "" {
				it = pt
			}
			if d := firstString(payload, "name", "command", "message", "error"); d != "" && det == "" {
				det = d
			}
		}
		if (isNonLifecycleJSONLEvent(it) || isNonLifecycleJSONLEvent(ot)) &&
			!boolField(obj, "requires_approval", "pending_approval") &&
			firstString(obj, "error") == "" {
			continue
		}
		return obj, ot, it, det
	}
	return nil, "", "", ""
}

// classifyCodexEvent 将单条 Codex rollout 事件映射为标准 StatusSnapshot。
func classifyCodexEvent(last map[string]any, outerType, innerType, detail string, modTime time.Time, age time.Duration) targets.StatusSnapshot {
	// Step 1: 按审批 > 错误 > 完成/中止 > 运行中 > 空闲顺序归类。
	snap := targets.StatusSnapshot{TargetID: "codex", Source: "jsonl", UpdatedAt: modTime}
	switch {
	case strings.Contains(innerType, "approval") || strings.Contains(innerType, "permission") ||
		boolField(last, "requires_approval", "pending_approval"):
		snap.Status = targets.StatusWaitingApproval
		if detail != "" {
			snap.Detail = "等待审批: " + detail
		} else {
			snap.Detail = "等待审批"
		}
		return snap

	case strings.Contains(innerType, "error") || strings.Contains(innerType, "failed") ||
		firstString(last, "error") != "":
		snap.Status = targets.StatusError
		snap.Detail = detail
		if snap.Detail == "" {
			snap.Detail = "Codex 运行异常"
		}
		return snap

	case innerType == "task_complete" || innerType == "turn_complete" || innerType == "agent-turn-complete" ||
		innerType == "agent_turn_complete" || innerType == "turn_aborted":
		if innerType == "turn_aborted" {
			snap.Status = targets.StatusIdle
			snap.Detail = "已中止"
			return snap
		}
		if age <= 15*time.Second {
			snap.Status = targets.StatusDone
			snap.Detail = "回合已完成"
		} else {
			snap.Status = targets.StatusIdle
		}
		return snap

	case innerType == "task_started" || innerType == "user_message" ||
		innerType == "agent_reasoning" || innerType == "function_call" ||
		innerType == "custom_tool_call" || innerType == "exec_command_begin" ||
		innerType == "tool_call" || outerType == "response_item":
		if age <= 90*time.Second {
			snap.Status = targets.StatusRunning
			if detail != "" {
				snap.Detail = detail
			} else {
				snap.Detail = "Codex 执行中"
			}
			return snap
		}
	}
	snap.Status = targets.StatusIdle
	return snap
}

// ensureFocused 确保 Codex/ChatGPT 位于前台，否则激活窗口并执行可选稳定等待。
func (c *CodexAdapter) ensureFocused(ctx context.Context) error {
	// Step 1: 任一 Codex/ChatGPT BundleID 已在前台时直接返回。
	if c.exec == nil {
		return nil
	}
	if front, err := c.exec.FrontmostApp(ctx); err == nil &&
		(strings.EqualFold(front.BundleID, codexBundleID) || strings.EqualFold(front.BundleID, codexFallbackBundleID)) {
		return nil
	}
	// Step 2: 激活桌面应用并按配置短暂等待。
	if err := c.exec.ActivateApp(ctx, codexBundleID, codexAppName); err != nil {
		return err
	}
	if c.activationDelay > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.activationDelay):
		}
	}
	return nil
}

// ExecuteAction 在 Codex 上执行标准动作，支持 skipActivate 与 headless codex queue 发送。
func (c *CodexAdapter) ExecuteAction(ctx context.Context, action targets.ActionID, params map[string]any) error {
	// Step 1: 校验执行器并优先处理专属内置动作分支。
	if c.exec == nil {
		return fmt.Errorf("codex adapter has no macOS executor")
	}
	if handled, err := c.executeSpecialAction(ctx, action, params); handled {
		return err
	}

	// Step 2: 查表执行 ProfileSpec 动作定义。
	spec, ok := c.spec.Actions[string(action)]
	if !ok {
		return fmt.Errorf("codex: unsupported action %q", action)
	}
	if !targets.SkipActivateFromParams(params) {
		if err := c.ensureFocused(ctx); err != nil {
			return err
		}
	}
	switch spec.Type {
	case "shortcut":
		return c.exec.SendShortcut(ctx, spec.Keys)
	case "scroll":
		return c.exec.SendScroll(ctx, targets.ScrollDeltaFromParams(params, spec.DeltaY))
	case "dictation":
		return c.exec.TriggerDictation(ctx)
	case "activate":
		return c.exec.ActivateApp(ctx, codexBundleID, codexAppName)
	default:
		return fmt.Errorf("codex: unsupported action spec type %q", spec.Type)
	}
}

// executeSpecialAction 处理 Codex 的焦点、输入框聚焦、滚动、headless 队列发送及听写动作。
func (c *CodexAdapter) executeSpecialAction(ctx context.Context, action targets.ActionID, params map[string]any) (bool, error) {
	// Step 1: 优先处理无需前台切窗的 Focus 与 CLI queue 发送。
	switch action {
	case targets.ActionFocus:
		return true, c.exec.ActivateApp(ctx, codexBundleID, codexAppName)
	case targets.ActionSend:
		if queued, err := c.tryHeadlessQueueSend(ctx, params); queued {
			return true, err
		}
		if !targets.SkipActivateFromParams(params) {
			if err := c.ensureFocused(ctx); err != nil {
				return true, err
			}
		}
		return true, c.exec.SendShortcut(ctx, []string{"return"})
	case targets.ActionFocusInput, targets.ActionScrollUp, targets.ActionScrollDown, targets.ActionDictation:
		// Step 2: 按 skipActivate 决定是否前置窗口，再派发 macOS 执行原语。
		if !targets.SkipActivateFromParams(params) {
			if err := c.ensureFocused(ctx); err != nil {
				return true, err
			}
		}
		switch action {
		case targets.ActionFocusInput:
			_, err := c.exec.FocusInputBox(ctx, codexBundleID, c.FocusInputShortcut())
			return true, err
		case targets.ActionScrollUp:
			return true, c.exec.SendScroll(ctx, targets.ScrollDeltaFromParams(params, 3))
		case targets.ActionScrollDown:
			return true, c.exec.SendScroll(ctx, targets.ScrollDeltaFromParams(params, -3))
		default:
			return true, c.exec.TriggerDictation(ctx)
		}
	default:
		return false, nil
	}
}

// tryHeadlessQueueSend 在调用方显式传入 thread 与 message 参数且存在 codex CLI 时走无头队列发送。
func (c *CodexAdapter) tryHeadlessQueueSend(ctx context.Context, params map[string]any) (bool, error) {
	// Step 1: 检查 thread 与 message 参数及本地 CLI 是否存在。
	thread, _ := params["thread"].(string)
	msg, _ := params["message"].(string)
	if strings.TrimSpace(thread) == "" || strings.TrimSpace(msg) == "" {
		return false, nil
	}
	cli := c.DetectCLI()
	if cli == "" {
		return false, nil
	}
	// Step 2: 调用 codex queue 子命令并包装错误输出。
	cmd := exec.CommandContext(ctx, cli, "queue", "--thread", thread, "--message", msg)
	if out, err := cmd.CombinedOutput(); err != nil {
		return true, fmt.Errorf("codex queue: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return true, nil
}
