package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
	"vibe-key-studio/internal/targets"
)

const (
	antigravityBundleID = "com.google.antigravity"
	antigravityAppName  = "Antigravity"
	transcriptTailBytes = 64 * 1024
)

// AntigravityOptions 自定义 Antigravity 适配器的文件路径与时间源（主要用于单元测试）。
type AntigravityOptions struct {
	BrainDir        string
	CLIPaths        []string
	NowFn           func() time.Time
	ActivationDelay time.Duration
}

// AntigravityAdapter 是 Google Antigravity 的内置富功能 TargetAdapter 实现。
type AntigravityAdapter struct {
	exec            macos.Executor
	brainDir        string
	cliPaths        []string
	nowFn           func() time.Time
	activationDelay time.Duration
	spec            config.ProfileSpec
	tailer          jsonlTailCache
}

// NewAntigravityAdapter 构造 Google Antigravity 适配器并初始化默认路径与增量 JSONL 追踪器。
func NewAntigravityAdapter(executor macos.Executor, opts *AntigravityOptions) *AntigravityAdapter {
	// Step 1: 推导默认 brain 目录与 agy CLI 候选路径。
	home, _ := os.UserHomeDir()
	brainDir := ""
	if home != "" {
		brainDir = filepath.Join(home, ".gemini", "antigravity", "brain")
	}
	cliPaths := []string{}
	if home != "" {
		cliPaths = append(cliPaths,
			filepath.Join(home, ".gemini", "antigravity", "bin", "agy"),
			filepath.Join(home, "Library", "Application Support", "Antigravity", "bin", "agy"),
			filepath.Join(home, ".local", "bin", "agy"),
		)
	}
	nowFn := time.Now
	actDelay := time.Duration(0)

	// Step 2: 应用可选覆写参数并组装适配器。
	if opts != nil {
		if opts.BrainDir != "" {
			brainDir = opts.BrainDir
		}
		if len(opts.CLIPaths) > 0 {
			cliPaths = opts.CLIPaths
		}
		if opts.NowFn != nil {
			nowFn = opts.NowFn
		}
		if opts.ActivationDelay >= 0 {
			actDelay = opts.ActivationDelay
		}
	}

	return &AntigravityAdapter{
		exec:            executor,
		brainDir:        brainDir,
		cliPaths:        cliPaths,
		nowFn:           nowFn,
		activationDelay: actDelay,
		spec:            defaultAntigravityProfileSpec(),
		tailer:          jsonlTailCache{dirScanTTL: 1500 * time.Millisecond},
	}
}

// defaultAntigravityProfileSpec 构造 Antigravity 的内置 ProfileSpec 与已验证快捷键表。
func defaultAntigravityProfileSpec() config.ProfileSpec {
	// Step 1: 返回包含匹配规则、Hook 端点与全套动作映射的 ProfileSpec。
	return config.ProfileSpec{
		Version:     config.CurrentProfileVersion,
		ID:          "antigravity",
		Name:        "Antigravity",
		Description: "Google Antigravity 桌面与 CLI Agent，支持原生 Ctrl+M 语音、审批与全局 Hooks",
		Icon:        "sparkles",
		AccentColor: "#38BDF8",
		Match: config.MatchRule{
			BundleIDs:    []string{antigravityBundleID},
			ProcessNames: []string{antigravityAppName, "agy"},
		},
		Activation: config.ActivationConfig{
			ActivateBeforeAction: true,
			DelayMs:              50,
		},
		Status: config.StatusConfig{
			Source:       "http_hook",
			HookEndpoint: "/v1/hook/antigravity",
		},
		Actions: map[string]config.ActionSpec{
			string(targets.ActionFocus):          {Type: "activate"},
			string(targets.ActionVoiceToggle):    {Type: "shortcut", Keys: []string{"ctrl", "m"}},
			string(targets.ActionDictation):      {Type: "dictation"},
			string(targets.ActionSend):           {Type: "shortcut", Keys: []string{"return"}},
			string(targets.ActionApprove):        {Type: "shortcut", Keys: []string{"opt", "return"}},
			string(targets.ActionReject):         {Type: "shortcut", Keys: []string{"escape"}},
			string(targets.ActionStop):           {Type: "shortcut", Keys: []string{"escape"}},
			string(targets.ActionNewChat):        {Type: "shortcut", Keys: []string{"cmd", "n"}},
			string(targets.ActionQuickSwitcher):  {Type: "shortcut", Keys: []string{"cmd", "k"}},
			string(targets.ActionPrevSession):    {Type: "shortcut", Keys: []string{"opt", "up"}},
			string(targets.ActionNextSession):    {Type: "shortcut", Keys: []string{"opt", "down"}},
			string(targets.ActionScrollUp):       {Type: "scroll", DeltaY: 3},
			string(targets.ActionScrollDown):     {Type: "scroll", DeltaY: -3},
			string(targets.ActionToggleSidebar):  {Type: "shortcut", Keys: []string{"cmd", "b"}},
			string(targets.ActionToggleTerminal): {Type: "shortcut", Keys: []string{"cmd", "j"}},
			string(targets.ActionCommandPalette): {Type: "shortcut", Keys: []string{"cmd", "shift", "p"}},
			string(targets.ActionToggleMode):     {Type: "shortcut", Keys: []string{"shift", "tab"}},
			string(targets.ActionToggleDiff):     {Type: "shortcut", Keys: []string{"cmd", "shift", "d"}},
		},
	}
}

// ID 返回 Antigravity 适配器唯一标识。
func (a *AntigravityAdapter) ID() string { return a.spec.ID }

// Name 返回 Antigravity 显示名称。
func (a *AntigravityAdapter) Name() string { return a.spec.Name }

// Description 返回 Antigravity 功能描述。
func (a *AntigravityAdapter) Description() string { return a.spec.Description }

// Kind 返回适配器来源类型（builtin）。
func (a *AntigravityAdapter) Kind() string { return "builtin" }

// Icon 返回 Antigravity 图标标识。
func (a *AntigravityAdapter) Icon() string { return a.spec.Icon }

// AccentColor 返回 Antigravity 主题色。
func (a *AntigravityAdapter) AccentColor() string { return a.spec.AccentColor }

// MatchRule 返回 Antigravity 的 BundleID 与进程匹配规则。
func (a *AntigravityAdapter) MatchRule() targets.MatchRule { return a.spec.Match }

// DefaultKeymap 返回 Antigravity 默认三层键位配置。
func (a *AntigravityAdapter) DefaultKeymap() []config.LayerConfig { return config.DefaultLayers() }

// Capabilities 返回 Antigravity 支持的能力声明。
func (a *AntigravityAdapter) Capabilities() targets.AdapterCaps {
	return targets.AdapterCaps{
		Hooks:            true,
		LocalAPI:         false,
		BuiltinDictation: true,
		NativeApprove:    true,
		CustomEditable:   false,
	}
}

// ProfileSpec 返回 Antigravity 配置规范的深拷贝，防止调用方修改内部动作表。
func (a *AntigravityAdapter) ProfileSpec() *config.ProfileSpec {
	return deepCopyProfileSpec(a.spec)
}

// ReadOnlyActions 返回零拷贝只读动作映射，供高频状态快照序列化复用。
func (a *AntigravityAdapter) ReadOnlyActions() map[string]config.ActionSpec {
	return a.spec.Actions
}

// deepCopyProfileSpec 深拷贝 ProfileSpec 避免外部共享可变切片或映射。
func deepCopyProfileSpec(spec config.ProfileSpec) *config.ProfileSpec {
	return config.CloneProfileSpec(spec)
}

// FocusInputShortcut 返回 nil，由 Tier 0 已聚焦检查与 Tier 2 Electron AXUIElement 可靠定位输入框。
func (a *AntigravityAdapter) FocusInputShortcut() []string {
	return nil
}

// DetectCLI 查找已安装的 agy CLI 可执行文件路径。
func (a *AntigravityAdapter) DetectCLI() string {
	// Step 1: 先查 PATH，再遍历默认安装目录。
	if p, err := exec.LookPath("agy"); err == nil && p != "" {
		return p
	}
	for _, candidate := range a.cliPaths {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// DetectRunning 通过 macOS 执行器检测 Antigravity 桌面端或 agy CLI 是否运行中。
func (a *AntigravityAdapter) DetectRunning(ctx context.Context) (bool, error) {
	if a.exec == nil {
		return false, nil
	}
	return a.exec.IsAppRunning(ctx, a.spec.Match.BundleIDs, a.spec.Match.ProcessNames)
}

// DetectRunningFromSnapshot 基于进程快照实现零子进程存活检测。
func (a *AntigravityAdapter) DetectRunningFromSnapshot(_ context.Context, snap macos.RunningSnapshot) bool {
	return snap.HasMatch(a.spec.Match.BundleIDs, a.spec.Match.ProcessNames)
}

// GetStatusFromSnapshot 基于进程快照与增量 transcript 日志获取实时状态。
func (a *AntigravityAdapter) GetStatusFromSnapshot(_ context.Context, snap macos.RunningSnapshot) (targets.StatusSnapshot, error) {
	return a.statusWithRunning(snap.HasMatch(a.spec.Match.BundleIDs, a.spec.Match.ProcessNames)), nil
}

// GetStatus 探测 Antigravity 运行状态及最新 transcript.jsonl 活动状态。
func (a *AntigravityAdapter) GetStatus(ctx context.Context) (targets.StatusSnapshot, error) {
	// Step 1: 检测进程存活，失败时返回离线快照与错误。
	now := a.nowFn()
	running, err := a.DetectRunning(ctx)
	if err != nil {
		return targets.StatusSnapshot{
			TargetID:  a.ID(),
			Status:    targets.StatusOffline,
			Source:    "process",
			UpdatedAt: now,
		}, err
	}
	return a.statusWithRunning(running), nil
}

// statusWithRunning 结合进程存活与最新 transcript.jsonl 增量解析生成状态快照。
func (a *AntigravityAdapter) statusWithRunning(running bool) targets.StatusSnapshot {
	// Step 1: 进程未运行时立即标记离线，避免残留幽灵状态。
	now := a.nowFn()
	if !running {
		return targets.StatusSnapshot{
			TargetID:  a.ID(),
			Status:    targets.StatusOffline,
			Source:    "process",
			UpdatedAt: now,
		}
	}
	// Step 2: 优先解析最新会话 transcript.jsonl，否则回退空闲状态。
	if snap, ok := a.probeLatestTranscript(now); ok {
		return snap
	}
	return targets.StatusSnapshot{
		TargetID:  a.ID(),
		Status:    targets.StatusIdle,
		Source:    "process",
		UpdatedAt: now,
	}
}

// probeLatestTranscript 查找并增量读取 brain 目录下最新修改的 transcript.jsonl。
func (a *AntigravityAdapter) probeLatestTranscript(now time.Time) (targets.StatusSnapshot, bool) {
	// Step 1: 目录为空时跳过，否则委托增量 JSONL 追踪器扫描与解析。
	if a.brainDir == "" {
		return targets.StatusSnapshot{}, false
	}
	return a.tailer.probe(now, a.findLatestTranscriptFile, ParseAntigravityTranscript)
}

// findLatestTranscriptFile 遍历 brain 目录查找修改时间最新的 transcript.jsonl 文件。
func (a *AntigravityAdapter) findLatestTranscriptFile() (string, os.FileInfo, bool) {
	// Step 1: 读取 brain 目录项并筛选含 transcript.jsonl 的会话目录。
	entries, err := os.ReadDir(a.brainDir)
	if err != nil {
		return "", nil, false
	}
	var latestPath string
	var latestInfo os.FileInfo
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		candidate := filepath.Join(a.brainDir, entry.Name(), ".system_generated", "logs", "transcript.jsonl")
		info, statErr := os.Stat(candidate)
		if statErr != nil || info.IsDir() {
			continue
		}
		if latestInfo == nil || info.ModTime().After(latestInfo.ModTime()) {
			latestInfo = info
			latestPath = candidate
		}
	}
	return latestPath, latestInfo, latestPath != ""
}

// isNonLifecycleJSONLEvent 判断事件类型是否属于可跳过的非生命周期元数据（如 token_count/heartbeat）。
func isNonLifecycleJSONLEvent(eventType string) bool {
	switch strings.ToLower(strings.TrimSpace(eventType)) {
	case "token_count", "turn_context", "session_meta", "rate_limits", "heartbeat", "metrics", "usage", "telemetry", "ping":
		return true
	default:
		return false
	}
}

// ParseAntigravityTranscript 从 transcript.jsonl 尾部字节逆序推断 Antigravity 实时状态。
func ParseAntigravityTranscript(tail []byte, modTime time.Time, now time.Time) (targets.StatusSnapshot, bool) {
	// Step 1: 切分非空行并校验文件时效性（超过 3 分钟退回进程状态）。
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

	// Step 2: 逆序定位最近一条有效生命周期事件并分类映射为 AgentStatus。
	last := findLatestAntigravityEvent(lines)
	if last == nil {
		return targets.StatusSnapshot{}, false
	}
	return classifyAntigravityEvent(last, modTime, age), true
}

// findLatestAntigravityEvent 逆序扫描 JSONL 行，跳过非生命周期元数据并返回最新有效事件对象。
func findLatestAntigravityEvent(lines [][]byte) map[string]any {
	// Step 1: 从最后一行向前反序列化，过滤纯遥测/计数事件。
	for i := len(lines) - 1; i >= 0; i-- {
		var obj map[string]any
		if err := json.Unmarshal(lines[i], &obj); err != nil || len(obj) == 0 {
			continue
		}
		et := strings.ToLower(firstString(obj, "type", "event", "hookEventName", "status", "runState", "role"))
		if isNonLifecycleJSONLEvent(et) &&
			!boolField(obj, "waitingApproval", "waiting_approval", "requiresApproval", "requires_approval", "pendingApproval") &&
			firstString(obj, "error", "errorMessage", "terminationReason", "termination_reason") == "" {
			continue
		}
		return obj
	}
	return nil
}

// classifyAntigravityEvent 将单条 Antigravity transcript 事件映射为标准 StatusSnapshot。
func classifyAntigravityEvent(last map[string]any, modTime time.Time, age time.Duration) targets.StatusSnapshot {
	// Step 1: 提取事件类型、终止原因、错误文本与工具名称。
	eventType := strings.ToLower(firstString(last, "type", "event", "hookEventName", "status", "runState", "role"))
	termReason := strings.ToUpper(firstString(last, "terminationReason", "termination_reason"))
	errText := firstString(last, "error", "errorMessage")
	toolName := firstString(last, "toolName", "tool_name", "name")
	if tc, ok := last["toolCall"].(map[string]any); ok {
		if n := firstString(tc, "name"); n != "" {
			toolName = n
		}
	}

	snap := targets.StatusSnapshot{TargetID: "antigravity", Source: "jsonl", UpdatedAt: modTime}

	// Step 2: 按审批 > 错误 > 完成/取消 > 运行中 > 空闲优先级判定状态。
	if boolField(last, "waitingApproval", "waiting_approval", "requiresApproval", "requires_approval", "pendingApproval") ||
		strings.Contains(eventType, "permission") || strings.Contains(eventType, "approval") || toolName == "ask_custom_permission" {
		snap.Status = targets.StatusWaitingApproval
		if toolName != "" {
			snap.Detail = "等待审批: " + toolName
		} else {
			snap.Detail = "等待用户审批"
		}
		return snap
	}
	if errText != "" || termReason == "ERROR" || strings.Contains(eventType, "error") {
		snap.Status = targets.StatusError
		snap.Detail = errText
		if snap.Detail == "" {
			snap.Detail = "运行异常"
		}
		return snap
	}
	if termReason == "NO_TOOL_CALL" || termReason == "INJECTED_RESPONSE" ||
		eventType == "stop" || eventType == "turn_complete" || eventType == "done" || eventType == "run_state_idle" {
		if age <= 15*time.Second {
			snap.Status = targets.StatusDone
			snap.Detail = "回合已完成"
		} else {
			snap.Status = targets.StatusIdle
		}
		return snap
	}
	if termReason == "USER_CANCELED" || eventType == "run_state_cancelling" {
		snap.Status = targets.StatusIdle
		snap.Detail = "已取消"
		return snap
	}
	if age <= 90*time.Second {
		snap.Status = targets.StatusRunning
		if toolName != "" {
			snap.Detail = "执行中: " + toolName
		} else {
			snap.Detail = "处理中"
		}
		return snap
	}
	snap.Status = targets.StatusIdle
	return snap
}

// ensureFocused 确保 Antigravity 已位于前台，若未在前台则激活并按配置短暂等待。
func (a *AntigravityAdapter) ensureFocused(ctx context.Context) error {
	// Step 1: 已在前台时直接返回，否则激活并执行可选稳定等待。
	if a.exec == nil {
		return nil
	}
	if front, err := a.exec.FrontmostApp(ctx); err == nil && strings.EqualFold(front.BundleID, antigravityBundleID) {
		return nil
	}
	if err := a.exec.ActivateApp(ctx, antigravityBundleID, antigravityAppName); err != nil {
		return err
	}
	if a.activationDelay > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(a.activationDelay):
		}
	}
	return nil
}

// ExecuteAction 在 Antigravity 上执行指定标准动作，支持 skipActivate 与 prompt 深链参数。
func (a *AntigravityAdapter) ExecuteAction(ctx context.Context, action targets.ActionID, params map[string]any) error {
	// Step 1: 校验执行器并优先处理具备专属参数的内置动作。
	if a.exec == nil {
		return fmt.Errorf("antigravity adapter has no macOS executor")
	}
	if handled, err := a.executeSpecialAction(ctx, action, params); handled {
		return err
	}

	// Step 2: 查表执行 ProfileSpec 中定义的标准动作。
	spec, ok := a.spec.Actions[string(action)]
	if !ok {
		return fmt.Errorf("antigravity: unsupported action %q", action)
	}
	if !targets.SkipActivateFromParams(params) {
		if err := a.ensureFocused(ctx); err != nil {
			return err
		}
	}
	switch spec.Type {
	case "shortcut":
		return a.exec.SendShortcut(ctx, spec.Keys)
	case "scroll":
		return a.exec.SendScroll(ctx, targets.ScrollDeltaFromParams(params, spec.DeltaY))
	case "dictation":
		return a.exec.TriggerDictation(ctx)
	case "activate":
		return a.exec.ActivateApp(ctx, antigravityBundleID, antigravityAppName)
	default:
		return fmt.Errorf("antigravity: unsupported action spec type %q", spec.Type)
	}
}

// executeSpecialAction 处理 Antigravity 的焦点、输入框聚焦、滚动、带 prompt 新建会话及听写动作。
func (a *AntigravityAdapter) executeSpecialAction(ctx context.Context, action targets.ActionID, params map[string]any) (bool, error) {
	// Step 1: 对 Focus 与带 prompt 的 NewChat 直接执行无前置切窗路径。
	switch action {
	case targets.ActionFocus:
		return true, a.exec.ActivateApp(ctx, antigravityBundleID, antigravityAppName)
	case targets.ActionNewChat:
		if prompt, ok := params["prompt"].(string); ok && strings.TrimSpace(prompt) != "" {
			return true, a.exec.OpenURL(ctx, "antigravity://open?prompt="+url.QueryEscape(prompt))
		}
		if !targets.SkipActivateFromParams(params) {
			if err := a.ensureFocused(ctx); err != nil {
				return true, err
			}
		}
		return true, a.exec.SendShortcut(ctx, []string{"cmd", "n"})
	case targets.ActionFocusInput, targets.ActionScrollUp, targets.ActionScrollDown, targets.ActionDictation:
		// Step 2: 按 skipActivate 控制是否激活窗口后派发对应 macOS 原语。
		if !targets.SkipActivateFromParams(params) {
			if err := a.ensureFocused(ctx); err != nil {
				return true, err
			}
		}
		switch action {
		case targets.ActionFocusInput:
			_, err := a.exec.FocusInputBox(ctx, antigravityBundleID, a.FocusInputShortcut())
			return true, err
		case targets.ActionScrollUp:
			return true, a.exec.SendScroll(ctx, targets.ScrollDeltaFromParams(params, 3))
		case targets.ActionScrollDown:
			return true, a.exec.SendScroll(ctx, targets.ScrollDeltaFromParams(params, -3))
		default:
			return true, a.exec.TriggerDictation(ctx)
		}
	default:
		return false, nil
	}
}

// jsonlTailCache 为 Antigravity 与 Codex 共用的增量 JSONL 尾部追踪缓存，
// 在文件未变化时仅执行一次 os.Stat 并做纯内存衰减，避免重复打开与反序列化。
type jsonlTailCache struct {
	mu          sync.Mutex
	path        string
	dev         uint64
	ino         uint64
	modTime     time.Time
	size        int64
	offset      int64
	cachedSnap  targets.StatusSnapshot
	hasCached   bool
	lastDirScan time.Time
	dirScanTTL  time.Duration
}

// probe 执行增量零浪费 JSONL 尾部状态探测，正确处理目录缓存、轮转截断与半行撕裂写入。
func (c *jsonlTailCache) probe(
	now time.Time,
	findLatest func() (string, os.FileInfo, bool),
	parse func(tail []byte, modTime time.Time, now time.Time) (targets.StatusSnapshot, bool),
) (targets.StatusSnapshot, bool) {
	// Step 1: 加锁定位当前最新 JSONL 文件（TTL 内复用已追踪路径）。
	c.mu.Lock()
	defer c.mu.Unlock()

	targetPath, info, ok := c.resolveTrackedFileLocked(now, findLatest)
	if !ok {
		return targets.StatusSnapshot{}, false
	}

	// Step 2: 校验截断、轮转或零读取缓存命中。
	modTime, size := info.ModTime(), info.Size()
	dev, ino := fileInode(info)
	sameFile := targetPath == c.path && (ino == 0 || c.ino == 0 || (ino == c.ino && dev == c.dev))
	if size == 0 {
		c.resetToEmptyLocked(targetPath, dev, ino, modTime)
		return targets.StatusSnapshot{}, false
	}
	if !sameFile || size < c.size || size < c.offset {
		c.offset = 0
		c.hasCached = false
	}
	if sameFile && size == c.size && modTime.Equal(c.modTime) && c.offset >= size {
		if !c.hasCached {
			return targets.StatusSnapshot{}, false
		}
		return decayCachedJSONLSnap(c.cachedSnap, modTime, now)
	}

	// Step 3: 增量读取新增字节并按完整行边界解析更新缓存。
	return c.readAndParseDeltaLocked(targetPath, dev, ino, modTime, size, sameFile, now, parse)
}

// resolveTrackedFileLocked 在持锁状态下获取最新 JSONL 文件信息，TTL 内优先直接 stat 已追踪路径。
func (c *jsonlTailCache) resolveTrackedFileLocked(now time.Time, findLatest func() (string, os.FileInfo, bool)) (string, os.FileInfo, bool) {
	// Step 1: 优先走已追踪文件的 TTL 快路径。
	if c.path != "" && c.dirScanTTL > 0 && now.Sub(c.lastDirScan) < c.dirScanTTL {
		if st, err := os.Stat(c.path); err == nil && !st.IsDir() {
			return c.path, st, true
		}
	}
	// Step 2: 扫描目录查找最新文件，未找到时清空缓存元数据。
	p, st, ok := findLatest()
	c.lastDirScan = now
	if !ok || p == "" || st == nil {
		c.path, c.offset, c.size, c.dev, c.ino, c.hasCached = "", 0, 0, 0, 0, false
		return "", nil, false
	}
	return p, st, true
}

// resetToEmptyLocked 在文件被截断为 0 字节时清空偏移量与缓存快照。
func (c *jsonlTailCache) resetToEmptyLocked(targetPath string, dev, ino uint64, modTime time.Time) {
	c.path = targetPath
	c.dev = dev
	c.ino = ino
	c.modTime = modTime
	c.size = 0
	c.offset = 0
	c.hasCached = false
}

// readAndParseDeltaLocked 从上次偏移或尾部读取增量字节，安全过滤不完整撕裂行并更新缓存快照。
func (c *jsonlTailCache) readAndParseDeltaLocked(
	targetPath string,
	dev, ino uint64,
	modTime time.Time,
	size int64,
	sameFile bool,
	now time.Time,
	parse func(tail []byte, modTime time.Time, now time.Time) (targets.StatusSnapshot, bool),
) (targets.StatusSnapshot, bool) {
	// Step 1: 优先从已消费偏移增量读取，跨度过大或新文件则读取尾部上限字节。
	var chunk []byte
	var startOffset int64
	var err error
	if sameFile && c.offset > 0 && size > c.offset && (size-c.offset) <= transcriptTailBytes {
		startOffset = c.offset
		chunk, err = readFileFromOffset(targetPath, c.offset, transcriptTailBytes)
	} else {
		chunk, startOffset, err = readFileTailWithOffset(targetPath, transcriptTailBytes)
	}
	if err != nil {
		return targets.StatusSnapshot{}, false
	}
	c.path, c.dev, c.ino, c.modTime, c.size = targetPath, dev, ino, modTime, size
	if len(chunk) == 0 {
		c.hasCached = false
		return targets.StatusSnapshot{}, false
	}

	// Step 2: 仅消费至最后一个换行符（或单个完整 JSON 对象），防止丢失半行撕裂写入。
	complete, advanceOffset, ready := extractCompleteJSONLChunk(chunk, startOffset)
	if !ready {
		if c.hasCached {
			return decayCachedJSONLSnap(c.cachedSnap, modTime, now)
		}
		return targets.StatusSnapshot{}, false
	}
	c.offset = advanceOffset

	// Step 3: 解析完整行；若新增均为非生命周期元数据，保留有效旧快照继续衰减。
	snap, ok := parse(complete, modTime, now)
	if !ok {
		if sameFile && c.hasCached {
			return decayCachedJSONLSnap(c.cachedSnap, modTime, now)
		}
		c.hasCached = false
		return targets.StatusSnapshot{}, false
	}
	c.cachedSnap = snap
	c.hasCached = true
	return snap, true
}

// extractCompleteJSONLChunk 提取增量缓冲区中的完整 JSONL 数据并计算应推进的文件偏移量。
func extractCompleteJSONLChunk(chunk []byte, startOffset int64) ([]byte, int64, bool) {
	// Step 1: 存在换行符时截取到最后一个换行符并推进偏移。
	if lastNL := bytes.LastIndexByte(chunk, '\n'); lastNL >= 0 {
		return chunk[:lastNL+1], startOffset + int64(lastNL+1), true
	}
	// Step 2: 无换行符时仅当整块为合法 JSON 对象才允许消费，否则视为撕裂写入暂不推进。
	var probeObj map[string]any
	if json.Unmarshal(bytes.TrimSpace(chunk), &probeObj) == nil && len(probeObj) > 0 {
		return chunk, startOffset + int64(len(chunk)), true
	}
	return nil, startOffset, false
}

// decayCachedJSONLSnap 对未变化的 JSONL 缓存快照执行纯内存时间衰减（Done->Idle、Running->Idle、>3m 过期）。
func decayCachedJSONLSnap(snap targets.StatusSnapshot, modTime time.Time, now time.Time) (targets.StatusSnapshot, bool) {
	// Step 1: 计算文件距今时长并按阈值降级状态。
	age := now.Sub(modTime)
	if age < 0 {
		age = 0
	}
	if age > 3*time.Minute {
		return targets.StatusSnapshot{}, false
	}
	out := snap
	if out.Status == targets.StatusDone && age > 15*time.Second {
		out.Status = targets.StatusIdle
		out.Detail = ""
	} else if out.Status == targets.StatusRunning && age > 90*time.Second {
		out.Status = targets.StatusIdle
		out.Detail = ""
	}
	return out, true
}

// readFileFromOffset 从指定偏移位置最多读取 maxBytes 字节。
func readFileFromOffset(path string, offset int64, maxBytes int64) ([]byte, error) {
	// Step 1: 打开文件、定位偏移并受限读取。
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(f, maxBytes))
}

// readFileTailWithOffset 读取文件末尾最多 maxBytes 字节，同时返回读取起始偏移量。
func readFileTailWithOffset(path string, maxBytes int64) ([]byte, int64, error) {
	// Step 1: 获取文件总长度并按需定位至尾部起点。
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	size := info.Size()
	if size <= 0 {
		return nil, 0, nil
	}
	var start int64
	if size > maxBytes {
		start = size - maxBytes
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return nil, 0, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	return data, start, err
}

// readFileTail 读取文件末尾最多 maxBytes 字节。
func readFileTail(path string, maxBytes int64) ([]byte, error) {
	data, _, err := readFileTailWithOffset(path, maxBytes)
	return data, err
}

// splitNonEmptyLines 按换行拆分字节切片并过滤空白行。
func splitNonEmptyLines(data []byte) [][]byte {
	// Step 1: 逐行裁剪空白并收集所有非空行。
	raw := bytes.Split(data, []byte{'\n'})
	out := make([][]byte, 0, len(raw))
	for _, line := range raw {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			out = append(out, trimmed)
		}
	}
	return out
}

// firstString 按候选键顺序返回 map 中首个非空字符串值。
func firstString(m map[string]any, keys ...string) string {
	// Step 1: 依次查找候选键并裁剪首尾空白。
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

// boolField 判断 map 中任意候选键是否为布尔真值。
func boolField(m map[string]any, keys ...string) bool {
	// Step 1: 遍历候选键并在命中 true 时立即返回。
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if b, ok := v.(bool); ok && b {
				return true
			}
		}
	}
	return false
}
