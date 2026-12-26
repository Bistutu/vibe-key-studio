package targets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
)

const (
	maxCLIOutputBytes  = 64 * 1024
	httpStatusCacheTTL = 3 * time.Second
)

// StatusProbeFunc 允许 ProfileAdapter 注入自定义的实时状态探测逻辑。
type StatusProbeFunc func(ctx context.Context, running bool) (StatusSnapshot, bool)

// ProfileAdapter 由声明式 config.ProfileSpec 驱动，实现统一的 TargetAdapter 接口。
type ProfileAdapter struct {
	spec           config.ProfileSpec
	kind           string // "builtin" | "custom"
	caps           AdapterCaps
	exec           macos.Executor
	httpClient     *http.Client
	probeFn        StatusProbeFunc
	runningProbeFn func(ctx context.Context) bool

	httpAliveMu       sync.Mutex
	lastHTTPCheck     time.Time
	lastHTTPAlive     bool
	httpAliveTTL      time.Duration
	lastHTTPStatusAt  time.Time
	lastHTTPStatus    StatusSnapshot
	hasHTTPStatusSnap bool
}

// NewProfileAdapter 根据已校验的 ProfileSpec 创建 ProfileAdapter 并配置安全重定向策略。
func NewProfileAdapter(spec config.ProfileSpec, kind string, caps AdapterCaps, executor macos.Executor) *ProfileAdapter {
	// Step 1: 缺省类型归类为 custom。
	if kind == "" {
		kind = "custom"
	}
	// Step 2: 初始化禁止跨主机重定向的受限 HTTP 客户端。
	return &ProfileAdapter{
		spec: spec,
		kind: kind,
		caps: caps,
		exec: executor,
		httpClient: &http.Client{
			Timeout: 4 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return errors.New("too many redirects")
				}
				if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
					return http.ErrUseLastResponse
				}
				return nil
			},
		},
		httpAliveTTL: 5 * time.Second,
	}
}

// WithStatusProbe 为适配器挂载自定义状态探测函数。
func (a *ProfileAdapter) WithStatusProbe(fn StatusProbeFunc) *ProfileAdapter {
	a.probeFn = fn
	return a
}

// WithRunningProbe 为适配器挂载额外的存活探测函数（如本地端口检测）。
func (a *ProfileAdapter) WithRunningProbe(fn func(ctx context.Context) bool) *ProfileAdapter {
	a.runningProbeFn = fn
	return a
}

// WithHTTPClient 覆盖适配器使用的 HTTP 客户端（主要用于单元测试注入）。
func (a *ProfileAdapter) WithHTTPClient(c *http.Client) *ProfileAdapter {
	if c != nil {
		a.httpClient = c
	}
	return a
}

// ID 返回目标唯一标识。
func (a *ProfileAdapter) ID() string { return a.spec.ID }

// Name 返回目标展示名称。
func (a *ProfileAdapter) Name() string { return a.spec.Name }

// Description 返回目标简介描述。
func (a *ProfileAdapter) Description() string { return a.spec.Description }

// Kind 返回目标类型（builtin 或 custom）。
func (a *ProfileAdapter) Kind() string { return a.kind }

// Icon 返回目标图标标识。
func (a *ProfileAdapter) Icon() string { return a.spec.Icon }

// AccentColor 返回目标主题强调色。
func (a *ProfileAdapter) AccentColor() string { return a.spec.AccentColor }

// MatchRule 返回目标应用进程与 BundleID 匹配规则。
func (a *ProfileAdapter) MatchRule() MatchRule { return a.spec.Match }

// Capabilities 返回目标能力矩阵。
func (a *ProfileAdapter) Capabilities() AdapterCaps { return a.caps }

// DefaultKeymap 返回目标专属默认层配置，未定义时回退全局默认层。
func (a *ProfileAdapter) DefaultKeymap() []config.LayerConfig {
	if len(a.spec.Layers) > 0 {
		out := make([]config.LayerConfig, len(a.spec.Layers))
		copy(out, a.spec.Layers)
		return out
	}
	return config.DefaultLayers()
}

// ProfileSpec 返回底层声明式 ProfileSpec 的深拷贝（零 JSON 反射开销）。
func (a *ProfileAdapter) ProfileSpec() *config.ProfileSpec {
	return config.CloneProfileSpec(a.spec)
}

// ReadOnlyActions 返回不可变动作映射表供快照序列化零拷贝读取。
func (a *ProfileAdapter) ReadOnlyActions() map[string]config.ActionSpec {
	return a.spec.Actions
}

// FocusInputShortcut 返回目标配置的原生聚焦输入框快捷键副本。
func (a *ProfileAdapter) FocusInputShortcut() []string {
	spec, ok := a.spec.Actions[string(ActionFocusInput)]
	if !ok || strings.ToLower(strings.TrimSpace(spec.Type)) != "shortcut" || len(spec.Keys) == 0 {
		return nil
	}
	out := make([]string, len(spec.Keys))
	copy(out, spec.Keys)
	return out
}

// DetectRunningFromSnapshot 基于批量进程快照在内存中判断目标是否运行。
func (a *ProfileAdapter) DetectRunningFromSnapshot(ctx context.Context, snap macos.RunningSnapshot) bool {
	// Step 1: 优先检查内存进程快照匹配。
	if matchRuleRunningFromSnapshot(a.spec.Match, snap) {
		return true
	}
	// Step 2: 再依次检查自定义存活探针与本地 HTTP 轮询端点。
	if a.runningProbeFn != nil && a.runningProbeFn(ctx) {
		return true
	}
	if a.spec.Status.PollURL != "" {
		return a.probeHTTPAliveCached(ctx, a.spec.Status.PollURL)
	}
	return false
}

// GetStatusFromSnapshot 基于批量进程快照计算目标实时状态（避免额外进程扫描）。
func (a *ProfileAdapter) GetStatusFromSnapshot(ctx context.Context, snap macos.RunningSnapshot) (StatusSnapshot, error) {
	running := a.DetectRunningFromSnapshot(ctx, snap)
	return a.statusForRunning(ctx, running), nil
}

// DetectRunning 检测目标桌面应用、CLI 进程或本地服务当前是否存活。
func (a *ProfileAdapter) DetectRunning(ctx context.Context) (bool, error) {
	// Step 1: 对 RequireProcess 类 CLI 目标仅认实际 CLI 进程或本地 API，避免空终端误判。
	if reqProc := strings.TrimSpace(a.spec.Match.RequireProcess); reqProc != "" {
		if a.exec != nil {
			if running, err := a.exec.IsAppRunning(ctx, nil, []string{reqProc}); err == nil && running {
				return true, nil
			}
		}
		if a.spec.Status.PollURL != "" && a.probeHTTPAliveCached(ctx, a.spec.Status.PollURL) {
			return true, nil
		}
		return false, nil
	}
	// Step 2: 对普通 GUI 目标按 BundleID/进程名、自定义探针与 HTTP 端点依次判定。
	if a.exec != nil && (len(a.spec.Match.BundleIDs) > 0 || len(a.spec.Match.ProcessNames) > 0) {
		if running, err := a.exec.IsAppRunning(ctx, a.spec.Match.BundleIDs, a.spec.Match.ProcessNames); err == nil && running {
			return true, nil
		}
	}
	if a.runningProbeFn != nil && a.runningProbeFn(ctx) {
		return true, nil
	}
	if a.spec.Status.PollURL != "" && a.probeHTTPAliveCached(ctx, a.spec.Status.PollURL) {
		return true, nil
	}
	return false, nil
}

// GetStatus 综合存活状态、自定义探针与 HTTP 状态接口获取目标最新快照。
func (a *ProfileAdapter) GetStatus(ctx context.Context) (StatusSnapshot, error) {
	// Step 1: 先探测运行态，失败时返回离线快照。
	running, err := a.DetectRunning(ctx)
	if err != nil {
		return StatusSnapshot{
			TargetID:  a.spec.ID,
			Status:    StatusOffline,
			Source:    "process",
			UpdatedAt: time.Now(),
		}, err
	}
	// Step 2: 基于运行态进一步解析细粒度状态。
	return a.statusForRunning(ctx, running), nil
}

// statusForRunning 根据运行布尔值组合自定义探针与 HTTP 轮询结果。
func (a *ProfileAdapter) statusForRunning(ctx context.Context, running bool) StatusSnapshot {
	// Step 1: 优先采用自定义状态探针（如 T3 Code SQLite）。
	if a.probeFn != nil {
		if snap, ok := a.probeFn(ctx, running); ok {
			if snap.TargetID == "" {
				snap.TargetID = a.spec.ID
			}
			if snap.UpdatedAt.IsZero() {
				snap.UpdatedAt = time.Now()
			}
			return snap
		}
	}
	// Step 2: 离线时直接返回 offline 快照。
	if !running {
		return StatusSnapshot{
			TargetID:  a.spec.ID,
			Status:    StatusOffline,
			Source:    "process",
			UpdatedAt: time.Now(),
		}
	}
	// Step 3: 若配置了 http_poll 则尝试拉取状态，否则返回 idle。
	if a.spec.Status.Source == "http_poll" && a.spec.Status.PollURL != "" {
		if snap, ok := a.probeHTTPStatusCached(ctx, a.spec.Status.PollURL); ok {
			return snap
		}
	}
	return StatusSnapshot{
		TargetID:  a.spec.ID,
		Status:    StatusIdle,
		Source:    "process",
		UpdatedAt: time.Now(),
	}
}

// matchRuleRunningFromSnapshot 在内存运行快照中检查匹配规则是否命中。
func matchRuleRunningFromSnapshot(rule config.MatchRule, snap macos.RunningSnapshot) bool {
	if reqProc := strings.TrimSpace(rule.RequireProcess); reqProc != "" {
		return snap.HasMatch(nil, []string{reqProc})
	}
	if len(rule.BundleIDs) == 0 && len(rule.ProcessNames) == 0 {
		return false
	}
	return snap.HasMatch(rule.BundleIDs, rule.ProcessNames)
}

// ExecuteAction 执行标准动作，支持智能上下文解析、聚焦输入框与声明式回退。
func (a *ProfileAdapter) ExecuteAction(ctx context.Context, action ActionID, params map[string]any) error {
	// Step 1: 校验执行器并对 CLI 目标实施未运行保护（允许 focus 与原地滚动跳过）。
	if a.exec == nil {
		return errors.New("macos executor is nil")
	}
	skipActivate := SkipActivateFromParams(params)
	isScroll := action == ActionScrollUp || action == ActionScrollDown
	if reqProc := strings.TrimSpace(a.spec.Match.RequireProcess); reqProc != "" && action != ActionFocus && !(isScroll && skipActivate) {
		if running, _ := a.DetectRunning(ctx); !running {
			return fmt.Errorf("目标「%s」未运行（未检测到 %s 进程）", a.spec.Name, reqProc)
		}
	}
	// Step 2: 解析 smart_confirm 与 smart_cancel 为具体原子动作。
	action = a.resolveSmartAction(ctx, action, params)
	// Step 3: 处理 focus_input 专有分支（遵守 skipActivate 标志，Bug #10 修复）。
	if action == ActionFocusInput {
		return a.executeFocusInput(ctx, skipActivate, params)
	}
	// Step 4: 查找声明式动作或通用回退规格并派发执行。
	spec, ok := a.spec.Actions[string(action)]
	if !ok {
		spec, ok = fallbackActionSpec(action)
		if !ok {
			return fmt.Errorf("target %q does not support action %q", a.spec.ID, action)
		}
	}
	return a.executeSpecDepth(ctx, spec, action != ActionFocus && !skipActivate, 0, params)
}

// resolveSmartAction 将上下文智能动作映射为具体执行动作。
func (a *ProfileAdapter) resolveSmartAction(ctx context.Context, action ActionID, params map[string]any) ActionID {
	// Step 1: 非智能动作直接原样返回。
	if action != ActionSmartConfirm && action != ActionSmartCancel {
		return action
	}
	// Step 2: 读取调用方传入状态或实时探测状态。
	curStatus := statusFromParams(params)
	if curStatus == "" {
		if snap, err := a.GetStatus(ctx); err == nil {
			curStatus = snap.Status
		}
	}
	// Step 3: 根据当前状态映射到具体确认/取消动作。
	if action == ActionSmartConfirm {
		if curStatus == StatusWaitingApproval {
			return ActionApprove
		}
		return ActionSend
	}
	switch curStatus {
	case StatusWaitingApproval:
		return ActionReject
	case StatusRunning:
		return ActionStop
	default:
		return ActionNewChat
	}
}

// executeFocusInput 执行 3 层渐进式输入框聚焦，并严格遵守 skipActivate 参数。
func (a *ProfileAdapter) executeFocusInput(ctx context.Context, skipActivate bool, params map[string]any) error {
	// Step 1: 若配置覆盖为非快捷键自定义动作（如 AppleScript/Sequence），按通用规格执行。
	if customSpec, hasCustom := a.spec.Actions[string(ActionFocusInput)]; hasCustom && strings.ToLower(strings.TrimSpace(customSpec.Type)) != "shortcut" {
		return a.executeSpecDepth(ctx, customSpec, !skipActivate, 0, params)
	}
	// Step 2: 未请求跳过激活时按需唤醒目标窗口。
	if !skipActivate && a.spec.Activation.ActivateBeforeAction {
		if err := a.ensureActivated(ctx); err != nil {
			return err
		}
	}
	// Step 3: 调用 macOS 三层聚焦输入框能力。
	bundleID := ""
	if len(a.spec.Match.BundleIDs) > 0 {
		bundleID = a.spec.Match.BundleIDs[0]
	}
	_, err := a.exec.FocusInputBox(ctx, bundleID, a.FocusInputShortcut())
	return err
}

// executeSpecDepth 按声明式动作类型递归执行动作规格，并强制校验嵌套深度。
func (a *ProfileAdapter) executeSpecDepth(ctx context.Context, spec config.ActionSpec, allowAutoActivate bool, depth int, params map[string]any) error {
	// Step 1: 限制 sequence 最大递归深度以防配置循环。
	if depth > config.MaxSequenceDepth {
		return fmt.Errorf("sequence action exceeded max recursion depth (%d)", config.MaxSequenceDepth)
	}
	// Step 2: 按动作类型分发到对应执行器。
	switch strings.ToLower(strings.TrimSpace(spec.Type)) {
	case "activate":
		return a.activate(ctx)
	case "shortcut":
		return a.executeShortcutSpec(ctx, spec, allowAutoActivate)
	case "scroll":
		return a.executeScrollSpec(ctx, spec, allowAutoActivate, params)
	case "dictation":
		return a.executeDictationSpec(ctx, allowAutoActivate)
	case "applescript":
		if strings.TrimSpace(spec.Script) == "" {
			return errors.New("applescript action has empty script")
		}
		_, err := a.exec.RunAppleScript(ctx, spec.Script)
		return err
	case "url":
		if strings.TrimSpace(spec.URL) == "" {
			return errors.New("url action has empty url")
		}
		return a.exec.OpenURL(ctx, spec.URL)
	case "cli":
		return a.executeCLI(ctx, spec)
	case "http":
		return a.executeHTTP(ctx, spec)
	case "sequence":
		return a.executeSequence(ctx, spec, allowAutoActivate, depth, params)
	default:
		return fmt.Errorf("unsupported action spec type %q", spec.Type)
	}
}

// executeShortcutSpec 按需激活窗口并发送快捷键组合。
func (a *ProfileAdapter) executeShortcutSpec(ctx context.Context, spec config.ActionSpec, allowAutoActivate bool) error {
	// Step 1: 校验快捷键列表非空。
	if len(spec.Keys) == 0 {
		return errors.New("shortcut action has empty keys")
	}
	// Step 2: 按需唤醒目标窗口后派发组合键。
	if allowAutoActivate && a.spec.Activation.ActivateBeforeAction {
		if err := a.ensureActivated(ctx); err != nil {
			return err
		}
	}
	return a.exec.SendShortcut(ctx, spec.Keys)
}

// executeScrollSpec 计算有效滚动步长并向目标发送平滑滚轮事件。
func (a *ProfileAdapter) executeScrollSpec(ctx context.Context, spec config.ActionSpec, allowAutoActivate bool, params map[string]any) error {
	// Step 1: 计算基准步长并结合外部步数或方向覆盖参数。
	delta := spec.DeltaY
	if delta == 0 {
		delta = -4
	}
	delta = ScrollDeltaFromParams(params, delta)
	// Step 2: 按需唤醒目标窗口后发送滚动。
	if allowAutoActivate && a.spec.Activation.ActivateBeforeAction {
		if err := a.ensureActivated(ctx); err != nil {
			return err
		}
	}
	return a.exec.SendScroll(ctx, delta)
}

// executeDictationSpec 按需激活窗口并触发 macOS 系统听写。
func (a *ProfileAdapter) executeDictationSpec(ctx context.Context, allowAutoActivate bool) error {
	if allowAutoActivate && a.spec.Activation.ActivateBeforeAction {
		if err := a.ensureActivated(ctx); err != nil {
			return err
		}
	}
	return a.exec.TriggerDictation(ctx)
}

// executeCLI 以有界输出缓冲区运行声明式命令行动作。
func (a *ProfileAdapter) executeCLI(ctx context.Context, spec config.ActionSpec) error {
	// Step 1: 校验命令非空并构造带上下文的子进程。
	if strings.TrimSpace(spec.Command) == "" {
		return errors.New("cli action has empty command")
	}
	cmd := exec.CommandContext(ctx, spec.Command, spec.Args...)
	outBuf := &limitedBuffer{max: maxCLIOutputBytes}
	cmd.Stdout = outBuf
	cmd.Stderr = outBuf
	// Step 2: 执行并在失败时附带截断后的输出诊断信息。
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("cli %q failed: %w (%s)", spec.Command, err, strings.TrimSpace(outBuf.String()))
	}
	return nil
}

// executeSequence 顺序执行组合动作步骤并遵守步数与延时上限。
func (a *ProfileAdapter) executeSequence(ctx context.Context, spec config.ActionSpec, allowAutoActivate bool, depth int, params map[string]any) error {
	// Step 1: 校验步骤数量未超过最大限制。
	if len(spec.Steps) > config.MaxSequenceSteps {
		return fmt.Errorf("sequence action exceeded max steps (%d > %d)", len(spec.Steps), config.MaxSequenceSteps)
	}
	// Step 2: 依次执行每个步骤并按需等待延时。
	for i, step := range spec.Steps {
		if err := a.executeSpecDepth(ctx, step, allowAutoActivate && i == 0, depth+1, params); err != nil {
			return fmt.Errorf("sequence step %d: %w", i, err)
		}
		delayMs := step.DelayMs
		if delayMs > config.MaxActionDelayMs {
			delayMs = config.MaxActionDelayMs
		}
		if delayMs > 0 {
			if err := sleepCtx(ctx, time.Duration(delayMs)*time.Millisecond); err != nil {
				return err
			}
		}
	}
	return nil
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

// Write 将字节写入有界缓冲区，超出容量后静默丢弃尾部数据。
func (lb *limitedBuffer) Write(p []byte) (int, error) {
	// Step 1: 上限非正时直接丢弃。
	if lb.max <= 0 {
		return len(p), nil
	}
	// Step 2: 仅保留尚未写满的剩余空间。
	rem := lb.max - lb.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = lb.buf.Write(p[:rem])
		} else {
			_, _ = lb.buf.Write(p)
		}
	}
	return len(p), nil
}

// String 返回缓冲区当前累积的字符串内容。
func (lb *limitedBuffer) String() string {
	return lb.buf.String()
}

// activate 优先选择已在运行的多宿主终端或主 BundleID 激活目标窗口。
func (a *ProfileAdapter) activate(ctx context.Context) error {
	// Step 1: 选取首个（或正在运行的）目标 BundleID。
	var bundleID, appName string
	if len(a.spec.Match.BundleIDs) > 0 {
		bundleID = a.spec.Match.BundleIDs[0]
		if len(a.spec.Match.BundleIDs) > 1 && a.exec != nil {
			for _, bid := range a.spec.Match.BundleIDs {
				if ok, err := a.exec.IsAppRunning(ctx, []string{bid}, nil); err == nil && ok {
					bundleID = bid
					break
				}
			}
		}
	}
	// Step 2: 选取展示进程名并执行 macOS 窗口激活。
	if len(a.spec.Match.ProcessNames) > 0 {
		appName = a.spec.Match.ProcessNames[0]
	} else {
		appName = a.spec.Name
	}
	return a.exec.ActivateApp(ctx, bundleID, appName)
}

// ensureActivated 确保目标位于前台，若已在前台则立即跳过激活与延时。
func (a *ProfileAdapter) ensureActivated(ctx context.Context) error {
	// Step 1: 已在前台时直接返回零开销。
	if fm, err := a.exec.FrontmostApp(ctx); err == nil {
		if matchesFrontmost(a.spec.Match, fm) {
			return nil
		}
	}
	// Step 2: 激活目标并按配置等待短暂稳定期。
	if err := a.activate(ctx); err != nil {
		return err
	}
	delay := a.spec.Activation.DelayMs
	if delay <= 0 {
		delay = 60
	} else if delay > config.MaxActionDelayMs {
		delay = config.MaxActionDelayMs
	}
	return sleepCtx(ctx, time.Duration(delay)*time.Millisecond)
}

// executeHTTP 执行声明式本地 HTTP 回调动作并拦截跨主机重定向与错误状态码。
func (a *ProfileAdapter) executeHTTP(ctx context.Context, spec config.ActionSpec) error {
	// Step 1: 规范化请求方法、请求体与默认请求头。
	if strings.TrimSpace(spec.URL) == "" {
		return errors.New("http action has empty url")
	}
	method := strings.ToUpper(strings.TrimSpace(spec.Method))
	if method == "" {
		method = http.MethodPost
	}
	var body io.Reader
	if spec.Body != "" {
		body = bytes.NewBufferString(spec.Body)
	}
	req, err := http.NewRequestWithContext(ctx, method, spec.URL, body)
	if err != nil {
		return fmt.Errorf("build http request: %w", err)
	}
	for k, v := range spec.Headers {
		req.Header.Set(k, v)
	}
	if spec.Body != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	// Step 2: 发起请求并校验 HTTP 状态码。
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("http action %s %s: %w", method, spec.URL, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return fmt.Errorf("http action %s %s blocked cross-host redirect (%d)", method, spec.URL, resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("http action %s %s returned status %d", method, spec.URL, resp.StatusCode)
	}
	return nil
}

// probeHTTPAliveCached 带短 TTL 缓存地检测本地 HTTP 端点是否存活。
func (a *ProfileAdapter) probeHTTPAliveCached(ctx context.Context, rawURL string) bool {
	// Step 1: 命中有效缓存时直接返回。
	ttl := a.httpAliveTTL
	if ttl <= 0 {
		ttl = 5 * time.Second
	}
	a.httpAliveMu.Lock()
	if !a.lastHTTPCheck.IsZero() && time.Since(a.lastHTTPCheck) < ttl {
		alive := a.lastHTTPAlive
		a.httpAliveMu.Unlock()
		return alive
	}
	a.httpAliveMu.Unlock()
	// Step 2: 发起轻量探测并回写缓存。
	alive := a.probeHTTPAlive(ctx, rawURL)
	a.httpAliveMu.Lock()
	a.lastHTTPCheck = time.Now()
	a.lastHTTPAlive = alive
	a.httpAliveMu.Unlock()
	return alive
}

// probeHTTPAlive 向本地健康检查接口发起短超时 GET 探测。
func (a *ProfileAdapter) probeHTTPAlive(ctx context.Context, rawURL string) bool {
	// Step 1: 构造 800ms 超时上下文并发送 GET 请求。
	probeCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return false
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return false
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
	}()
	// Step 2: 非 5xx 响应视为本地服务存活。
	return resp.StatusCode < 500
}

// probeHTTPStatusCached 带短缓存地拉取并解析 HTTP 状态轮询接口。
func (a *ProfileAdapter) probeHTTPStatusCached(ctx context.Context, rawURL string) (StatusSnapshot, bool) {
	// Step 1: 命中缓存窗口时直接复用状态快照。
	a.httpAliveMu.Lock()
	if !a.lastHTTPStatusAt.IsZero() && time.Since(a.lastHTTPStatusAt) < httpStatusCacheTTL {
		snap := a.lastHTTPStatus
		ok := a.hasHTTPStatusSnap
		a.httpAliveMu.Unlock()
		return snap, ok
	}
	a.httpAliveMu.Unlock()
	// Step 2: 发起实时拉取并更新缓存。
	snap, ok := a.probeHTTPStatus(ctx, rawURL)
	a.httpAliveMu.Lock()
	a.lastHTTPStatusAt = time.Now()
	a.lastHTTPStatus = snap
	a.hasHTTPStatusSnap = ok
	a.httpAliveMu.Unlock()
	return snap, ok
}

// probeHTTPStatus 拉取目标 HTTP 轮询接口并按 statusMap 映射为标准状态快照。
func (a *ProfileAdapter) probeHTTPStatus(ctx context.Context, rawURL string) (StatusSnapshot, bool) {
	// Step 1: 发起 1.2s 超时 GET 请求并读取受限响应体。
	probeCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return StatusSnapshot{}, false
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return StatusSnapshot{}, false
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 400 {
		return StatusSnapshot{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16384))
	if err != nil {
		return StatusSnapshot{}, false
	}
	// Step 2: 解析 JSON 中的 status/detail 字段，缺省回退为 idle。
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err == nil {
		if stStr, ok := payload["status"].(string); ok {
			mapped := stStr
			if m, found := a.spec.Status.StatusMap[stStr]; found {
				mapped = m
			}
			if st := normalizeAgentStatus(mapped); st != "" {
				detail, _ := payload["detail"].(string)
				return StatusSnapshot{
					TargetID:  a.spec.ID,
					Status:    st,
					Detail:    truncateRunes(detail, 120),
					Source:    "api",
					UpdatedAt: time.Now(),
				}, true
			}
		}
	}
	return StatusSnapshot{
		TargetID:  a.spec.ID,
		Status:    StatusIdle,
		Source:    "api",
		UpdatedAt: time.Now(),
	}, true
}

// fallbackActionSpec 为未显式定义某动作的自定义或内置档案提供通用 macOS 快捷键回退。
func fallbackActionSpec(action ActionID) (config.ActionSpec, bool) {
	// Step 1: 按标准动作 ID 匹配通用 macOS 默认动作规格。
	switch action {
	case ActionFocus:
		return config.ActionSpec{Type: "activate"}, true
	case ActionDictation, ActionVoiceToggle:
		return config.ActionSpec{Type: "dictation"}, true
	case ActionSend, ActionApprove:
		return config.ActionSpec{Type: "shortcut", Keys: []string{"return"}}, true
	case ActionStop, ActionReject:
		return config.ActionSpec{Type: "shortcut", Keys: []string{"escape"}}, true
	case ActionNewChat:
		return config.ActionSpec{Type: "shortcut", Keys: []string{"cmd", "n"}}, true
	case ActionPrevSession:
		return config.ActionSpec{Type: "shortcut", Keys: []string{"cmd", "shift", "["}}, true
	case ActionNextSession:
		return config.ActionSpec{Type: "shortcut", Keys: []string{"cmd", "shift", "]"}}, true
	case ActionScrollUp:
		return config.ActionSpec{Type: "scroll", DeltaY: 4}, true
	case ActionScrollDown:
		return config.ActionSpec{Type: "scroll", DeltaY: -4}, true
	case ActionToggleSidebar:
		return config.ActionSpec{Type: "shortcut", Keys: []string{"cmd", "b"}}, true
	case ActionToggleTerminal:
		return config.ActionSpec{Type: "shortcut", Keys: []string{"cmd", "j"}}, true
	case ActionCommandPalette:
		return config.ActionSpec{Type: "shortcut", Keys: []string{"cmd", "shift", "p"}}, true
	case ActionQuickSwitcher:
		return config.ActionSpec{Type: "shortcut", Keys: []string{"cmd", "k"}}, true
	default:
		return config.ActionSpec{}, false
	}
}

// statusFromParams 从动作参数中读取可选的当前 AgentStatus。
func statusFromParams(params map[string]any) AgentStatus {
	// Step 1: 兼容 AgentStatus 与字符串两种参数形式。
	if params == nil {
		return ""
	}
	switch v := params["status"].(type) {
	case AgentStatus:
		return v
	case string:
		return normalizeAgentStatus(v)
	default:
		return ""
	}
}

// sleepCtx 可取消地等待指定时长。
func sleepCtx(ctx context.Context, d time.Duration) error {
	// Step 1: 非正时长立即返回。
	if d <= 0 {
		return nil
	}
	// Step 2: 等待定时器或上下文取消信号。
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
