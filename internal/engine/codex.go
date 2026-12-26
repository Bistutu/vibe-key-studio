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
	codexBundleID             = "com.openai.codex"
	codexFallbackBundleID     = "com.openai.chat"
	codexAppName              = "ChatGPT"
	codexDefaultBridgeURL     = "http://127.0.0.1:17373"
	codexBundledCLIPath       = "/Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex"
	codexStandaloneCLIPath    = "/Applications/Codex.app/Contents/Resources/codex-cli/bin/codex"
	codexBridgeHTTPTimeout    = 350 * time.Millisecond
)

// CodexOptions customizes paths, bridge URL, and HTTP client (primarily for tests).
type CodexOptions struct {
	SessionsDir     string
	BridgeURL       string // set to "-" to disable bridge probing
	CLIPaths        []string
	HTTPClient      *http.Client
	NowFn           func() time.Time
	ActivationDelay time.Duration
}

// CodexAdapter is the rich built-in TargetAdapter for OpenAI Codex Desktop & CLI.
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

	bridgeMu           sync.Mutex
	bridgeDownUntil    time.Time
}

// NewCodexAdapter constructs a rich Codex TargetAdapter.
func NewCodexAdapter(executor macos.Executor, opts *CodexOptions) *CodexAdapter {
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
	actDelay := time.Duration(0) // DarwinExecutor.ActivateApp already polls frontmost + 60ms settle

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

func defaultCodexProfileSpec() config.ProfileSpec {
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

func (c *CodexAdapter) ID() string          { return c.spec.ID }
func (c *CodexAdapter) Name() string        { return c.spec.Name }
func (c *CodexAdapter) Description() string { return c.spec.Description }
func (c *CodexAdapter) Kind() string        { return "builtin" }
func (c *CodexAdapter) Icon() string        { return c.spec.Icon }
func (c *CodexAdapter) AccentColor() string { return c.spec.AccentColor }
func (c *CodexAdapter) MatchRule() targets.MatchRule {
	return c.spec.Match
}
func (c *CodexAdapter) DefaultKeymap() []config.LayerConfig {
	return config.DefaultLayers()
}
func (c *CodexAdapter) Capabilities() targets.AdapterCaps {
	return targets.AdapterCaps{
		Hooks:            true,
		LocalAPI:         true,
		BuiltinDictation: true,
		NativeApprove:    true,
		CustomEditable:   false,
	}
}

// ProfileSpec implements targets.ProfileProvider returning a deep copy so callers cannot mutate internal actions.
func (c *CodexAdapter) ProfileSpec() *config.ProfileSpec {
	return deepCopyProfileSpec(c.spec)
}

// ReadOnlyActions implements targets.ReadOnlyActionsProvider for zero-clone snapshot serialization.
func (c *CodexAdapter) ReadOnlyActions() map[string]config.ActionSpec {
	return c.spec.Actions
}

// FocusInputShortcut implements targets.FocusInputHintProvider.
// Returns nil because ChatGPT.app's focusMainChat shortcut (Shift+Escape) is browser-only
// (platformDefaultKeybindings.macOS: []), so Tier 2 Electron AXUIElement handles input focus reliably.
func (c *CodexAdapter) FocusInputShortcut() []string {
	return nil
}

// DetectCLI finds `codex` on PATH or bundled inside /Applications/ChatGPT.app.
func (c *CodexAdapter) DetectCLI() string {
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

func (c *CodexAdapter) DetectRunning(ctx context.Context) (bool, error) {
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

// DetectRunningFromSnapshot implements targets.SnapshotAwareAdapter for zero-fork bulk PollOnce.
func (c *CodexAdapter) DetectRunningFromSnapshot(ctx context.Context, snap macos.RunningSnapshot) bool {
	if snap.HasMatch(c.spec.Match.BundleIDs, c.spec.Match.ProcessNames) {
		return true
	}
	return c.probeBridgeHealthy(ctx)
}

// GetStatusFromSnapshot implements targets.SnapshotAwareAdapter for zero-fork bulk PollOnce.
func (c *CodexAdapter) GetStatusFromSnapshot(ctx context.Context, snap macos.RunningSnapshot) (targets.StatusSnapshot, error) {
	running := snap.HasMatch(c.spec.Match.BundleIDs, c.spec.Match.ProcessNames)
	return c.statusWithRunning(ctx, running), nil
}

func (c *CodexAdapter) GetStatus(ctx context.Context) (targets.StatusSnapshot, error) {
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

func (c *CodexAdapter) statusWithRunning(ctx context.Context, running bool) targets.StatusSnapshot {
	now := c.nowFn()
	// Tier 1 (optional): OpenCodexMicro loopback bridge on 127.0.0.1:17373 (with 5s failure cooldown).
	if snap, ok := c.probeBridgeState(ctx, now); ok {
		return snap
	}

	// If Codex desktop/CLI is not running and no bridge is alive, report offline promptly (no ghost status).
	if !running {
		return targets.StatusSnapshot{
			TargetID:  c.ID(),
			Status:    targets.StatusOffline,
			Source:    "process",
			UpdatedAt: now,
		}
	}

	// Tier 2 (zero-config): ~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl incremental tail watcher.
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

func (c *CodexAdapter) bridgeCoolingDown(now time.Time) bool {
	c.bridgeMu.Lock()
	defer c.bridgeMu.Unlock()
	return !c.bridgeDownUntil.IsZero() && now.Before(c.bridgeDownUntil)
}

func (c *CodexAdapter) markBridgeDown(now time.Time) {
	c.bridgeMu.Lock()
	c.bridgeDownUntil = now.Add(5 * time.Second)
	c.bridgeMu.Unlock()
}

func (c *CodexAdapter) probeBridgeHealthy(ctx context.Context) bool {
	if c.bridgeURL == "" || c.httpClient == nil {
		return false
	}
	now := c.nowFn()
	if c.bridgeCoolingDown(now) {
		return false
	}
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

func (c *CodexAdapter) probeBridgeState(ctx context.Context, now time.Time) (targets.StatusSnapshot, bool) {
	if c.bridgeURL == "" || c.httpClient == nil || c.bridgeCoolingDown(now) {
		return targets.StatusSnapshot{}, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.bridgeURL+"/state", nil)
	if err != nil {
		return targets.StatusSnapshot{}, false
	}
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

// ParseOpenCodexMicroState decodes JSON from OpenCodexMicro's `GET /state` endpoint.
func ParseOpenCodexMicroState(raw []byte, now time.Time) (targets.StatusSnapshot, bool) {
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

	// Scan tasks array so a pending_approval / running task bubbles up cleanly.
	if tasksRaw, ok := payload["tasks"].([]any); ok {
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
	}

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

func mapCodexStatusString(s string) (targets.AgentStatus, bool) {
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

func (c *CodexAdapter) probeLatestSession(now time.Time) (targets.StatusSnapshot, bool) {
	if c.sessionsDir == "" {
		return targets.StatusSnapshot{}, false
	}
	return c.tailer.probe(now, func() (string, os.FileInfo, bool) {
		return findLatestCodexSessionFile(c.sessionsDir)
	}, ParseCodexRolloutJSONL)
}

// findLatestCodexSessionFile walks ~/.codex/sessions/YYYY/MM/DD newest-first with early exit,
// avoiding an O(N) scan across months of historical session directories on every poll.
func findLatestCodexSessionFile(root string) (string, os.FileInfo, bool) {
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
				flatInfo = info
				flatPath = filepath.Join(root, e.Name())
			}
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(years)))

	for _, y := range years {
		yDir := filepath.Join(root, y)
		months := sortedSubdirsDesc(yDir)
		for _, m := range months {
			mDir := filepath.Join(yDir, m)
			days := sortedSubdirsDesc(mDir)
			for _, d := range days {
				dDir := filepath.Join(mDir, d)
				if p, info, ok := newestJSONLInDir(dDir); ok {
					return p, info, true
				}
			}
			if p, info, ok := newestJSONLInDir(mDir); ok {
				return p, info, true
			}
		}
		if p, info, ok := newestJSONLInDir(yDir); ok {
			return p, info, true
		}
	}
	return flatPath, flatInfo, flatPath != ""
}

func sortedSubdirsDesc(dir string) []string {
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

func newestJSONLInDir(dir string) (string, os.FileInfo, bool) {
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

// ParseCodexRolloutJSONL infers live Codex status from a rollout-*.jsonl tail.
// Scans backward past non-lifecycle metadata events (token_count, turn_context, session_meta).
func ParseCodexRolloutJSONL(tail []byte, modTime time.Time, now time.Time) (targets.StatusSnapshot, bool) {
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

	var last map[string]any
	var outerType, innerType, detail string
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
		last = obj
		outerType = ot
		innerType = it
		detail = det
		break
	}
	if last == nil {
		return targets.StatusSnapshot{}, false
	}

	snap := targets.StatusSnapshot{
		TargetID:  "codex",
		Source:    "jsonl",
		UpdatedAt: modTime,
	}

	switch {
	case strings.Contains(innerType, "approval") || strings.Contains(innerType, "permission") ||
		boolField(last, "requires_approval", "pending_approval"):
		snap.Status = targets.StatusWaitingApproval
		if detail != "" {
			snap.Detail = "等待审批: " + detail
		} else {
			snap.Detail = "等待审批"
		}
		return snap, true

	case strings.Contains(innerType, "error") || strings.Contains(innerType, "failed") ||
		firstString(last, "error") != "":
		snap.Status = targets.StatusError
		snap.Detail = detail
		if snap.Detail == "" {
			snap.Detail = "Codex 运行异常"
		}
		return snap, true

	case innerType == "task_complete" || innerType == "turn_complete" || innerType == "agent-turn-complete" ||
		innerType == "agent_turn_complete" || innerType == "turn_aborted":
		if innerType == "turn_aborted" {
			snap.Status = targets.StatusIdle
			snap.Detail = "已中止"
			return snap, true
		}
		if age <= 15*time.Second {
			snap.Status = targets.StatusDone
			snap.Detail = "回合已完成"
		} else {
			snap.Status = targets.StatusIdle
		}
		return snap, true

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
			return snap, true
		}
	}

	snap.Status = targets.StatusIdle
	return snap, true
}

func (c *CodexAdapter) ensureFocused(ctx context.Context) error {
	if c.exec == nil {
		return nil
	}
	if front, err := c.exec.FrontmostApp(ctx); err == nil &&
		(strings.EqualFold(front.BundleID, codexBundleID) || strings.EqualFold(front.BundleID, codexFallbackBundleID)) {
		return nil
	}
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

func (c *CodexAdapter) ExecuteAction(ctx context.Context, action targets.ActionID, params map[string]any) error {
	if c.exec == nil {
		return fmt.Errorf("codex adapter has no macOS executor")
	}

	switch action {
	case targets.ActionFocus:
		return c.exec.ActivateApp(ctx, codexBundleID, codexAppName)

	case targets.ActionFocusInput:
		if !targets.SkipActivateFromParams(params) {
			if err := c.ensureFocused(ctx); err != nil {
				return err
			}
		}
		_, err := c.exec.FocusInputBox(ctx, codexBundleID, c.FocusInputShortcut())
		return err

	case targets.ActionScrollUp:
		if !targets.SkipActivateFromParams(params) {
			if err := c.ensureFocused(ctx); err != nil {
				return err
			}
		}
		return c.exec.SendScroll(ctx, targets.ScrollDeltaFromParams(params, 3))

	case targets.ActionScrollDown:
		if !targets.SkipActivateFromParams(params) {
			if err := c.ensureFocused(ctx); err != nil {
				return err
			}
		}
		return c.exec.SendScroll(ctx, targets.ScrollDeltaFromParams(params, -3))

	case targets.ActionSend:
		// Headless queue support when caller explicitly supplies thread + message.
		thread, _ := params["thread"].(string)
		msg, _ := params["message"].(string)
		if strings.TrimSpace(thread) != "" && strings.TrimSpace(msg) != "" {
			if cli := c.DetectCLI(); cli != "" {
				cmd := exec.CommandContext(ctx, cli, "queue", "--thread", thread, "--message", msg)
				if out, err := cmd.CombinedOutput(); err != nil {
					return fmt.Errorf("codex queue: %w (%s)", err, strings.TrimSpace(string(out)))
				}
				return nil
			}
		}
		if !targets.SkipActivateFromParams(params) {
			if err := c.ensureFocused(ctx); err != nil {
				return err
			}
		}
		return c.exec.SendShortcut(ctx, []string{"return"})

	case targets.ActionDictation:
		if !targets.SkipActivateFromParams(params) {
			if err := c.ensureFocused(ctx); err != nil {
				return err
			}
		}
		return c.exec.TriggerDictation(ctx)
	}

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
