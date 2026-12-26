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

// AntigravityOptions customizes filesystem paths and timing (primarily for tests).
type AntigravityOptions struct {
	BrainDir        string
	CLIPaths        []string
	NowFn           func() time.Time
	ActivationDelay time.Duration
}

// AntigravityAdapter is the rich built-in TargetAdapter for Google Antigravity.
type AntigravityAdapter struct {
	exec            macos.Executor
	brainDir        string
	cliPaths        []string
	nowFn           func() time.Time
	activationDelay time.Duration
	spec            config.ProfileSpec
	tailer          jsonlTailCache
}

// NewAntigravityAdapter constructs a rich Antigravity TargetAdapter.
func NewAntigravityAdapter(executor macos.Executor, opts *AntigravityOptions) *AntigravityAdapter {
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
	actDelay := time.Duration(0) // DarwinExecutor.ActivateApp already polls frontmost + 60ms settle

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

func defaultAntigravityProfileSpec() config.ProfileSpec {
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

func (a *AntigravityAdapter) ID() string          { return a.spec.ID }
func (a *AntigravityAdapter) Name() string        { return a.spec.Name }
func (a *AntigravityAdapter) Description() string { return a.spec.Description }
func (a *AntigravityAdapter) Kind() string        { return "builtin" }
func (a *AntigravityAdapter) Icon() string        { return a.spec.Icon }
func (a *AntigravityAdapter) AccentColor() string { return a.spec.AccentColor }
func (a *AntigravityAdapter) MatchRule() targets.MatchRule {
	return a.spec.Match
}
func (a *AntigravityAdapter) DefaultKeymap() []config.LayerConfig {
	return config.DefaultLayers()
}
func (a *AntigravityAdapter) Capabilities() targets.AdapterCaps {
	return targets.AdapterCaps{
		Hooks:            true,
		LocalAPI:         false,
		BuiltinDictation: true,
		NativeApprove:    true,
		CustomEditable:   false,
	}
}

// ProfileSpec implements targets.ProfileProvider returning a deep copy so callers cannot mutate internal actions.
func (a *AntigravityAdapter) ProfileSpec() *config.ProfileSpec {
	return deepCopyProfileSpec(a.spec)
}

// ReadOnlyActions implements targets.ReadOnlyActionsProvider for zero-clone snapshot serialization.
func (a *AntigravityAdapter) ReadOnlyActions() map[string]config.ActionSpec {
	return a.spec.Actions
}

func deepCopyProfileSpec(spec config.ProfileSpec) *config.ProfileSpec {
	return config.CloneProfileSpec(spec)
}

// FocusInputShortcut implements targets.FocusInputHintProvider.
// Returns nil so Tier 0 (already focused) + Tier 2 (Electron AXUIElement bottom AXTextArea)
// handle Antigravity cleanly without accidentally toggling sidebars.
func (a *AntigravityAdapter) FocusInputShortcut() []string {
	return nil
}

// DetectCLI returns the path to the installed `agy` CLI if present.
func (a *AntigravityAdapter) DetectCLI() string {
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

func (a *AntigravityAdapter) DetectRunning(ctx context.Context) (bool, error) {
	if a.exec == nil {
		return false, nil
	}
	return a.exec.IsAppRunning(ctx, a.spec.Match.BundleIDs, a.spec.Match.ProcessNames)
}

// DetectRunningFromSnapshot implements targets.SnapshotAwareAdapter for zero-fork bulk PollOnce.
func (a *AntigravityAdapter) DetectRunningFromSnapshot(_ context.Context, snap macos.RunningSnapshot) bool {
	return snap.HasMatch(a.spec.Match.BundleIDs, a.spec.Match.ProcessNames)
}

// GetStatusFromSnapshot implements targets.SnapshotAwareAdapter for zero-fork bulk PollOnce.
func (a *AntigravityAdapter) GetStatusFromSnapshot(_ context.Context, snap macos.RunningSnapshot) (targets.StatusSnapshot, error) {
	return a.statusWithRunning(snap.HasMatch(a.spec.Match.BundleIDs, a.spec.Match.ProcessNames)), nil
}

func (a *AntigravityAdapter) GetStatus(ctx context.Context) (targets.StatusSnapshot, error) {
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

func (a *AntigravityAdapter) statusWithRunning(running bool) targets.StatusSnapshot {
	now := a.nowFn()
	// When the desktop app / CLI is not running, transition to offline promptly (no ghost running/approval).
	if !running {
		return targets.StatusSnapshot{
			TargetID:  a.ID(),
			Status:    targets.StatusOffline,
			Source:    "process",
			UpdatedAt: now,
		}
	}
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

func (a *AntigravityAdapter) probeLatestTranscript(now time.Time) (targets.StatusSnapshot, bool) {
	if a.brainDir == "" {
		return targets.StatusSnapshot{}, false
	}
	return a.tailer.probe(now, func() (string, os.FileInfo, bool) {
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
	}, ParseAntigravityTranscript)
}

func isNonLifecycleJSONLEvent(eventType string) bool {
	switch strings.ToLower(strings.TrimSpace(eventType)) {
	case "token_count", "turn_context", "session_meta", "rate_limits", "heartbeat", "metrics", "usage", "telemetry", "ping":
		return true
	default:
		return false
	}
}

// ParseAntigravityTranscript infers live Antigravity status from transcript.jsonl tail bytes.
// Scans backward over lines, skipping non-lifecycle metadata events (e.g. token_count/heartbeat).
func ParseAntigravityTranscript(tail []byte, modTime time.Time, now time.Time) (targets.StatusSnapshot, bool) {
	lines := splitNonEmptyLines(tail)
	if len(lines) == 0 {
		return targets.StatusSnapshot{}, false
	}

	age := now.Sub(modTime)
	if age < 0 {
		age = 0
	}
	// Ignore stale transcripts older than 3 minutes so we fall back cleanly to process liveness.
	if age > 3*time.Minute {
		return targets.StatusSnapshot{}, false
	}

	var last map[string]any
	for i := len(lines) - 1; i >= 0; i-- {
		var obj map[string]any
		if err := json.Unmarshal(lines[i], &obj); err != nil || len(obj) == 0 {
			continue
		}
		et := strings.ToLower(firstString(obj, "type", "event", "hookEventName", "status", "runState", "role"))
		if isNonLifecycleJSONLEvent(et) && !boolField(obj, "waitingApproval", "waiting_approval", "requiresApproval", "requires_approval", "pendingApproval") && firstString(obj, "error", "errorMessage", "terminationReason", "termination_reason") == "" {
			continue
		}
		last = obj
		break
	}
	if last == nil {
		return targets.StatusSnapshot{}, false
	}

	eventType := strings.ToLower(firstString(last, "type", "event", "hookEventName", "status", "runState", "role"))
	termReason := strings.ToUpper(firstString(last, "terminationReason", "termination_reason"))
	errText := firstString(last, "error", "errorMessage")
	toolName := firstString(last, "toolName", "tool_name", "name")
	if tc, ok := last["toolCall"].(map[string]any); ok {
		if n := firstString(tc, "name"); n != "" {
			toolName = n
		}
	}

	snap := targets.StatusSnapshot{
		TargetID:  "antigravity",
		Source:    "jsonl",
		UpdatedAt: modTime,
	}

	// Explicit waiting for user approval / permission prompt.
	if boolField(last, "waitingApproval", "waiting_approval", "requiresApproval", "requires_approval", "pendingApproval") ||
		strings.Contains(eventType, "permission") ||
		strings.Contains(eventType, "approval") ||
		toolName == "ask_custom_permission" {
		snap.Status = targets.StatusWaitingApproval
		if toolName != "" {
			snap.Detail = "等待审批: " + toolName
		} else {
			snap.Detail = "等待用户审批"
		}
		return snap, true
	}

	// Explicit error.
	if errText != "" || termReason == "ERROR" || strings.Contains(eventType, "error") {
		snap.Status = targets.StatusError
		snap.Detail = errText
		if snap.Detail == "" {
			snap.Detail = "运行异常"
		}
		return snap, true
	}

	// Explicit turn completion / idle.
	if termReason == "NO_TOOL_CALL" || termReason == "INJECTED_RESPONSE" ||
		eventType == "stop" || eventType == "turn_complete" || eventType == "done" ||
		eventType == "run_state_idle" {
		if age <= 15*time.Second {
			snap.Status = targets.StatusDone
			snap.Detail = "回合已完成"
		} else {
			snap.Status = targets.StatusIdle
		}
		return snap, true
	}

	if termReason == "USER_CANCELED" || eventType == "run_state_cancelling" {
		snap.Status = targets.StatusIdle
		snap.Detail = "已取消"
		return snap, true
	}

	// Active recent transcript activity implies running.
	if age <= 90*time.Second {
		snap.Status = targets.StatusRunning
		if toolName != "" {
			snap.Detail = "执行中: " + toolName
		} else {
			snap.Detail = "处理中"
		}
		return snap, true
	}

	snap.Status = targets.StatusIdle
	return snap, true
}

func (a *AntigravityAdapter) ensureFocused(ctx context.Context) error {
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

func (a *AntigravityAdapter) ExecuteAction(ctx context.Context, action targets.ActionID, params map[string]any) error {
	if a.exec == nil {
		return fmt.Errorf("antigravity adapter has no macOS executor")
	}

	switch action {
	case targets.ActionFocus:
		return a.exec.ActivateApp(ctx, antigravityBundleID, antigravityAppName)

	case targets.ActionFocusInput:
		if !targets.SkipActivateFromParams(params) {
			if err := a.ensureFocused(ctx); err != nil {
				return err
			}
		}
		_, err := a.exec.FocusInputBox(ctx, antigravityBundleID, a.FocusInputShortcut())
		return err

	case targets.ActionScrollUp:
		if !targets.SkipActivateFromParams(params) {
			if err := a.ensureFocused(ctx); err != nil {
				return err
			}
		}
		return a.exec.SendScroll(ctx, targets.ScrollDeltaFromParams(params, 3))

	case targets.ActionScrollDown:
		if !targets.SkipActivateFromParams(params) {
			if err := a.ensureFocused(ctx); err != nil {
				return err
			}
		}
		return a.exec.SendScroll(ctx, targets.ScrollDeltaFromParams(params, -3))

	case targets.ActionNewChat:
		if prompt, ok := params["prompt"].(string); ok && strings.TrimSpace(prompt) != "" {
			return a.exec.OpenURL(ctx, "antigravity://open?prompt="+url.QueryEscape(prompt))
		}
		if !targets.SkipActivateFromParams(params) {
			if err := a.ensureFocused(ctx); err != nil {
				return err
			}
		}
		return a.exec.SendShortcut(ctx, []string{"cmd", "n"})

	case targets.ActionDictation:
		if !targets.SkipActivateFromParams(params) {
			if err := a.ensureFocused(ctx); err != nil {
				return err
			}
		}
		return a.exec.TriggerDictation(ctx)
	}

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

// Shared lightweight incremental JSONL tailer and JSON parsing utilities for Antigravity & Codex.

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

// probe performs an incremental, zero-waste JSONL tail check:
//   - If the tracked file is unchanged (same path, inode, modTime & size), skips open/read/JSON-unmarshal (<10us os.Stat only)
//     and applies pure in-memory age decay to the cached snapshot.
//   - If the file grew, seeks directly to the last complete-line offset, reads at most transcriptTailBytes via LimitReader,
//     and advances offset ONLY to the byte after the last '\n' so torn/partial lines are never lost.
//   - On truncation (size < c.size || size == 0) or inode change (log rotation), clears cache & resets offset.
func (c *jsonlTailCache) probe(
	now time.Time,
	findLatest func() (string, os.FileInfo, bool),
	parse func(tail []byte, modTime time.Time, now time.Time) (targets.StatusSnapshot, bool),
) (targets.StatusSnapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var targetPath string
	var info os.FileInfo

	// Fast path: stat already-tracked file without rescanning directory if within TTL.
	if c.path != "" && (c.dirScanTTL > 0 && now.Sub(c.lastDirScan) < c.dirScanTTL) {
		if st, err := os.Stat(c.path); err == nil && !st.IsDir() {
			targetPath = c.path
			info = st
		}
	}

	if targetPath == "" {
		p, st, ok := findLatest()
		c.lastDirScan = now
		if !ok || p == "" || st == nil {
			c.path = ""
			c.offset = 0
			c.size = 0
			c.dev = 0
			c.ino = 0
			c.hasCached = false
			return targets.StatusSnapshot{}, false
		}
		targetPath = p
		info = st
	}

	modTime := info.ModTime()
	size := info.Size()
	dev, ino := fileInode(info)

	sameFile := targetPath == c.path && (ino == 0 || c.ino == 0 || (ino == c.ino && dev == c.dev))

	// File truncated to 0 bytes or rotated/shrunk -> clear stale cache cleanly.
	if size == 0 {
		c.path = targetPath
		c.dev = dev
		c.ino = ino
		c.modTime = modTime
		c.size = 0
		c.offset = 0
		c.hasCached = false
		return targets.StatusSnapshot{}, false
	}
	if !sameFile || size < c.size || size < c.offset {
		c.offset = 0
		c.hasCached = false
	}

	// Zero-read cache hit: same file/inode has not changed since last parse.
	if sameFile && size == c.size && modTime.Equal(c.modTime) && c.offset >= size {
		if !c.hasCached {
			return targets.StatusSnapshot{}, false
		}
		return decayCachedJSONLSnap(c.cachedSnap, modTime, now)
	}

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

	c.path = targetPath
	c.dev = dev
	c.ino = ino
	c.modTime = modTime
	c.size = size

	if len(chunk) == 0 {
		c.hasCached = false
		return targets.StatusSnapshot{}, false
	}

	// Only consume up through the last '\n' so an incomplete torn write at EOF stays pending for the next poll.
	lastNL := bytes.LastIndexByte(chunk, '\n')
	var complete []byte
	if lastNL >= 0 {
		complete = chunk[:lastNL+1]
		c.offset = startOffset + int64(lastNL+1)
	} else {
		// No newline in chunk yet: could be a single line without trailing newline or a torn write.
		// Try parsing if it's valid complete JSON, but do NOT advance offset past an un-terminated line
		// if JSON unmarshal fails!
		trimmed := bytes.TrimSpace(chunk)
		var probeObj map[string]any
		if json.Unmarshal(trimmed, &probeObj) == nil && len(probeObj) > 0 {
			complete = chunk
			// Keep offset before this line only if it lacks '\n', or advance once valid JSON?
			// Advancing to startOffset+len(chunk) for a valid complete single JSON object prevents re-parsing
			// static single-line files, while torn/incomplete JSON leaves c.offset untouched!
			c.offset = startOffset + int64(len(chunk))
		} else {
			// Torn write in progress: keep previous offset & previous cachedSnap intact!
			if c.hasCached {
				return decayCachedJSONLSnap(c.cachedSnap, modTime, now)
			}
			return targets.StatusSnapshot{}, false
		}
	}

	snap, ok := parse(complete, modTime, now)
	if !ok {
		// Appended lines might be non-lifecycle metadata (e.g. token_count); preserve cachedSnap if valid.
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

func decayCachedJSONLSnap(snap targets.StatusSnapshot, modTime time.Time, now time.Time) (targets.StatusSnapshot, bool) {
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

func readFileFromOffset(path string, offset int64, maxBytes int64) ([]byte, error) {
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

func readFileTailWithOffset(path string, maxBytes int64) ([]byte, int64, error) {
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

func readFileTail(path string, maxBytes int64) ([]byte, error) {
	data, _, err := readFileTailWithOffset(path, maxBytes)
	return data, err
}

func splitNonEmptyLines(data []byte) [][]byte {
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

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func boolField(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if b, ok := v.(bool); ok && b {
				return true
			}
		}
	}
	return false
}
