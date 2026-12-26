package targets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
)

const (
	maxCLIOutputBytes     = 64 * 1024
	httpStatusCacheTTL    = 3 * time.Second
	t3SQLiteRowSeparator  = "\x1f"
)

// StatusProbeFunc allows a ProfileAdapter to customize live status probing.
type StatusProbeFunc func(ctx context.Context, running bool) (StatusSnapshot, bool)

// ProfileAdapter implements TargetAdapter driven by a declarative config.ProfileSpec.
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

// NewProfileAdapter creates a ProfileAdapter from a validated ProfileSpec.
func NewProfileAdapter(spec config.ProfileSpec, kind string, caps AdapterCaps, executor macos.Executor) *ProfileAdapter {
	if kind == "" {
		kind = "custom"
	}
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
				// Disallow cross-host redirects to prevent SSRF pivots from loopback URLs.
				if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
					return http.ErrUseLastResponse
				}
				return nil
			},
		},
		httpAliveTTL: 5 * time.Second,
	}
}

// WithStatusProbe attaches an optional custom live-status probe.
func (a *ProfileAdapter) WithStatusProbe(fn StatusProbeFunc) *ProfileAdapter {
	a.probeFn = fn
	return a
}

// WithRunningProbe attaches an optional extra liveness check (e.g. T3 Code :3773 TCP check).
func (a *ProfileAdapter) WithRunningProbe(fn func(ctx context.Context) bool) *ProfileAdapter {
	a.runningProbeFn = fn
	return a
}

// WithHTTPClient overrides the HTTP client used for http actions and polling (useful for tests).
func (a *ProfileAdapter) WithHTTPClient(c *http.Client) *ProfileAdapter {
	if c != nil {
		a.httpClient = c
	}
	return a
}

func (a *ProfileAdapter) ID() string          { return a.spec.ID }
func (a *ProfileAdapter) Name() string        { return a.spec.Name }
func (a *ProfileAdapter) Description() string { return a.spec.Description }
func (a *ProfileAdapter) Kind() string        { return a.kind }
func (a *ProfileAdapter) Icon() string        { return a.spec.Icon }
func (a *ProfileAdapter) AccentColor() string { return a.spec.AccentColor }
func (a *ProfileAdapter) MatchRule() MatchRule {
	return a.spec.Match
}
func (a *ProfileAdapter) Capabilities() AdapterCaps { return a.caps }

func (a *ProfileAdapter) DefaultKeymap() []config.LayerConfig {
	if len(a.spec.Layers) > 0 {
		out := make([]config.LayerConfig, len(a.spec.Layers))
		copy(out, a.spec.Layers)
		return out
	}
	return config.DefaultLayers()
}

// ProfileSpec returns a fast direct deep copy of the backing declarative ProfileSpec (zero JSON reflection).
func (a *ProfileAdapter) ProfileSpec() *config.ProfileSpec {
	return config.CloneProfileSpec(a.spec)
}

// ReadOnlyActions implements ReadOnlyActionsProvider for zero-clone snapshot serialization.
func (a *ProfileAdapter) ReadOnlyActions() map[string]config.ActionSpec {
	return a.spec.Actions
}

// FocusInputShortcut returns the profile's native focus-input shortcut keys if configured.
func (a *ProfileAdapter) FocusInputShortcut() []string {
	spec, ok := a.spec.Actions[string(ActionFocusInput)]
	if !ok || strings.ToLower(strings.TrimSpace(spec.Type)) != "shortcut" || len(spec.Keys) == 0 {
		return nil
	}
	out := make([]string, len(spec.Keys))
	copy(out, spec.Keys)
	return out
}

// DetectRunningFromSnapshot checks running state in memory against a bulk RunningSnapshot.
func (a *ProfileAdapter) DetectRunningFromSnapshot(ctx context.Context, snap macos.RunningSnapshot) bool {
	if matchRuleRunningFromSnapshot(a.spec.Match, snap) {
		return true
	}
	if a.runningProbeFn != nil && a.runningProbeFn(ctx) {
		return true
	}
	if a.spec.Status.PollURL != "" {
		return a.probeHTTPAliveCached(ctx, a.spec.Status.PollURL)
	}
	return false
}

// GetStatusFromSnapshot resolves status using a pre-fetched bulk RunningSnapshot (zero extra process scans).
func (a *ProfileAdapter) GetStatusFromSnapshot(ctx context.Context, snap macos.RunningSnapshot) (StatusSnapshot, error) {
	running := a.DetectRunningFromSnapshot(ctx, snap)
	return a.statusForRunning(ctx, running), nil
}

// DetectRunning checks whether the target app/process (or its local server) is running.
func (a *ProfileAdapter) DetectRunning(ctx context.Context) (bool, error) {
	// If RequireProcess is set (e.g. CLI tools hosted inside iTerm2/Terminal like claude-code),
	// ONLY report running when that actual CLI process (or its local API) is alive — NEVER
	// just because a generic terminal emulator bundle is open.
	if reqProc := strings.TrimSpace(a.spec.Match.RequireProcess); reqProc != "" {
		if a.exec != nil {
			running, err := a.exec.IsAppRunning(ctx, nil, []string{reqProc})
			if err == nil && running {
				return true, nil
			}
		}
		if a.spec.Status.PollURL != "" {
			if ok := a.probeHTTPAliveCached(ctx, a.spec.Status.PollURL); ok {
				return true, nil
			}
		}
		return false, nil
	}

	if a.exec != nil && (len(a.spec.Match.BundleIDs) > 0 || len(a.spec.Match.ProcessNames) > 0) {
		running, err := a.exec.IsAppRunning(ctx, a.spec.Match.BundleIDs, a.spec.Match.ProcessNames)
		if err == nil && running {
			return true, nil
		}
	}
	if a.runningProbeFn != nil && a.runningProbeFn(ctx) {
		return true, nil
	}
	// If the profile defines an HTTP poll endpoint (e.g. OpenCode serve on :4096), probe it as liveness.
	if a.spec.Status.PollURL != "" {
		if ok := a.probeHTTPAliveCached(ctx, a.spec.Status.PollURL); ok {
			return true, nil
		}
	}
	return false, nil
}

// GetStatus resolves the target's live status via custom probe, SQLite/HTTP probe, or process liveness.
func (a *ProfileAdapter) GetStatus(ctx context.Context) (StatusSnapshot, error) {
	running, err := a.DetectRunning(ctx)
	if err != nil {
		return StatusSnapshot{
			TargetID:  a.spec.ID,
			Status:    StatusOffline,
			Source:    "process",
			UpdatedAt: time.Now(),
		}, err
	}
	return a.statusForRunning(ctx, running), nil
}

func (a *ProfileAdapter) statusForRunning(ctx context.Context, running bool) StatusSnapshot {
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
	if !running {
		return StatusSnapshot{
			TargetID:  a.spec.ID,
			Status:    StatusOffline,
			Source:    "process",
			UpdatedAt: time.Now(),
		}
	}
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

func matchRuleRunningFromSnapshot(rule config.MatchRule, snap macos.RunningSnapshot) bool {
	if reqProc := strings.TrimSpace(rule.RequireProcess); reqProc != "" {
		return snap.HasMatch(nil, []string{reqProc})
	}
	if len(rule.BundleIDs) == 0 && len(rule.ProcessNames) == 0 {
		return false
	}
	return snap.HasMatch(rule.BundleIDs, rule.ProcessNames)
}

// ExecuteAction runs the requested canonical action using the profile's declarative binding or sensible fallback.
func (a *ProfileAdapter) ExecuteAction(ctx context.Context, action ActionID, params map[string]any) error {
	if a.exec == nil {
		return errors.New("macos executor is nil")
	}

	skipActivate := SkipActivateFromParams(params)
	isScroll := action == ActionScrollUp || action == ActionScrollDown

	// For CLI-hosted targets (RequireProcess != ""), do not blindly pop open a blank terminal
	// window when the CLI process isn't running (unless explicitly asked to focus or scrolling in place).
	if reqProc := strings.TrimSpace(a.spec.Match.RequireProcess); reqProc != "" && action != ActionFocus && !(isScroll && skipActivate) {
		running, _ := a.DetectRunning(ctx)
		if !running {
			return fmt.Errorf("目标「%s」未运行（未检测到 %s 进程）", a.spec.Name, reqProc)
		}
	}

	// Resolve smart actions against current status passed via params (or live probe fallback).
	if action == ActionSmartConfirm || action == ActionSmartCancel {
		curStatus := statusFromParams(params)
		if curStatus == "" {
			if snap, err := a.GetStatus(ctx); err == nil {
				curStatus = snap.Status
			}
		}
		if action == ActionSmartConfirm {
			if curStatus == StatusWaitingApproval {
				action = ActionApprove
			} else {
				action = ActionSend
			}
		} else {
			switch curStatus {
			case StatusWaitingApproval:
				action = ActionReject
			case StatusRunning:
				action = ActionStop
			default:
				action = ActionNewChat
			}
		}
	}

	// Handle ActionFocusInput via 3-tier FocusInputBox unless profile overrides with a custom non-shortcut action.
	if action == ActionFocusInput {
		if customSpec, hasCustom := a.spec.Actions[string(ActionFocusInput)]; hasCustom && strings.ToLower(strings.TrimSpace(customSpec.Type)) != "shortcut" {
			return a.executeSpecDepth(ctx, customSpec, true, 0, params)
		}
		if a.spec.Activation.ActivateBeforeAction {
			if err := a.ensureActivated(ctx); err != nil {
				return err
			}
		}
		bundleID := ""
		if len(a.spec.Match.BundleIDs) > 0 {
			bundleID = a.spec.Match.BundleIDs[0]
		}
		_, err := a.exec.FocusInputBox(ctx, bundleID, a.FocusInputShortcut())
		return err
	}

	spec, ok := a.spec.Actions[string(action)]
	if !ok {
		spec, ok = fallbackActionSpec(action)
		if !ok {
			return fmt.Errorf("target %q does not support action %q", a.spec.ID, action)
		}
	}

	return a.executeSpecDepth(ctx, spec, action != ActionFocus && !skipActivate, 0, params)
}

func (a *ProfileAdapter) executeSpecDepth(ctx context.Context, spec config.ActionSpec, allowAutoActivate bool, depth int, params map[string]any) error {
	if depth > config.MaxSequenceDepth {
		return fmt.Errorf("sequence action exceeded max recursion depth (%d)", config.MaxSequenceDepth)
	}

	switch strings.ToLower(strings.TrimSpace(spec.Type)) {
	case "activate":
		return a.activate(ctx)

	case "shortcut":
		if len(spec.Keys) == 0 {
			return errors.New("shortcut action has empty keys")
		}
		if allowAutoActivate && a.spec.Activation.ActivateBeforeAction {
			if err := a.ensureActivated(ctx); err != nil {
				return err
			}
		}
		return a.exec.SendShortcut(ctx, spec.Keys)

	case "scroll":
		delta := spec.DeltaY
		if delta == 0 {
			delta = -4
		}
		delta = ScrollDeltaFromParams(params, delta)
		if allowAutoActivate && a.spec.Activation.ActivateBeforeAction {
			if err := a.ensureActivated(ctx); err != nil {
				return err
			}
		}
		return a.exec.SendScroll(ctx, delta)

	case "dictation":
		if allowAutoActivate && a.spec.Activation.ActivateBeforeAction {
			if err := a.ensureActivated(ctx); err != nil {
				return err
			}
		}
		return a.exec.TriggerDictation(ctx)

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
		if strings.TrimSpace(spec.Command) == "" {
			return errors.New("cli action has empty command")
		}
		cmd := exec.CommandContext(ctx, spec.Command, spec.Args...)
		outBuf := &limitedBuffer{max: maxCLIOutputBytes}
		cmd.Stdout = outBuf
		cmd.Stderr = outBuf
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("cli %q failed: %w (%s)", spec.Command, err, strings.TrimSpace(outBuf.String()))
		}
		return nil

	case "http":
		return a.executeHTTP(ctx, spec)

	case "sequence":
		if len(spec.Steps) > config.MaxSequenceSteps {
			return fmt.Errorf("sequence action exceeded max steps (%d > %d)", len(spec.Steps), config.MaxSequenceSteps)
		}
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

	default:
		return fmt.Errorf("unsupported action spec type %q", spec.Type)
	}
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (lb *limitedBuffer) Write(p []byte) (int, error) {
	if lb.max <= 0 {
		return len(p), nil
	}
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

func (lb *limitedBuffer) String() string {
	return lb.buf.String()
}

func (a *ProfileAdapter) activate(ctx context.Context) error {
	var bundleID, appName string
	if len(a.spec.Match.BundleIDs) > 0 {
		bundleID = a.spec.Match.BundleIDs[0]
		// For multi-host targets (e.g. terminal emulators), prefer a host that is already running.
		if len(a.spec.Match.BundleIDs) > 1 && a.exec != nil {
			for _, bid := range a.spec.Match.BundleIDs {
				if ok, err := a.exec.IsAppRunning(ctx, []string{bid}, nil); err == nil && ok {
					bundleID = bid
					break
				}
			}
		}
	}
	if len(a.spec.Match.ProcessNames) > 0 {
		appName = a.spec.Match.ProcessNames[0]
	} else {
		appName = a.spec.Name
	}
	return a.exec.ActivateApp(ctx, bundleID, appName)
}

func (a *ProfileAdapter) ensureActivated(ctx context.Context) error {
	// Skip activation if the target is already frontmost.
	if fm, err := a.exec.FrontmostApp(ctx); err == nil {
		if matchesFrontmost(a.spec.Match, fm) {
			return nil
		}
	}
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

func (a *ProfileAdapter) executeHTTP(ctx context.Context, spec config.ActionSpec) error {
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

func (a *ProfileAdapter) probeHTTPAliveCached(ctx context.Context, rawURL string) bool {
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

	alive := a.probeHTTPAlive(ctx, rawURL)

	a.httpAliveMu.Lock()
	a.lastHTTPCheck = time.Now()
	a.lastHTTPAlive = alive
	a.httpAliveMu.Unlock()
	return alive
}

func (a *ProfileAdapter) probeHTTPAlive(ctx context.Context, rawURL string) bool {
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
	return resp.StatusCode < 500
}

func (a *ProfileAdapter) probeHTTPStatusCached(ctx context.Context, rawURL string) (StatusSnapshot, bool) {
	a.httpAliveMu.Lock()
	if !a.lastHTTPStatusAt.IsZero() && time.Since(a.lastHTTPStatusAt) < httpStatusCacheTTL {
		snap := a.lastHTTPStatus
		ok := a.hasHTTPStatusSnap
		a.httpAliveMu.Unlock()
		return snap, ok
	}
	a.httpAliveMu.Unlock()

	snap, ok := a.probeHTTPStatus(ctx, rawURL)

	a.httpAliveMu.Lock()
	a.lastHTTPStatusAt = time.Now()
	a.lastHTTPStatus = snap
	a.hasHTTPStatusSnap = ok
	a.httpAliveMu.Unlock()
	return snap, ok
}

func (a *ProfileAdapter) probeHTTPStatus(ctx context.Context, rawURL string) (StatusSnapshot, bool) {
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

func fallbackActionSpec(action ActionID) (config.ActionSpec, bool) {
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

func statusFromParams(params map[string]any) AgentStatus {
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

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func expandHomePath(p string) string {
	if p == "" || !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(home, p[2:])
}

// t3CodeProbeCache eliminates repeated sqlite3 subprocess forks and TCP dials
// when T3 Code's SQLite database + WAL + SHM files have not changed.
// Transient query errors (e.g. SQLITE_BUSY) are never negative-cached.
type t3CodeProbeCache struct {
	mu             sync.Mutex
	dbPath         string
	resolvedDBPath string
	addr           string
	tcpCooldown    time.Duration
	nowFn          func() time.Time
	queryFn        func(ctx context.Context, dbPath string) (StatusSnapshot, bool, bool) // (snap, ok, transientErr)
	tcpProbeFn     func(ctx context.Context, addr string, timeout time.Duration) bool

	lastTCPCheck time.Time
	lastTCPAlive bool

	hasDBStat    bool
	lastDBMod    time.Time
	lastDBSize   int64
	lastWALMod   time.Time
	lastWALSize  int64
	lastSHMMod   time.Time
	lastSHMSize  int64
	hasDBSnap    bool
	cachedDBSnap StatusSnapshot
}

func newT3CodeProbeCache(dbPath, addr string) *t3CodeProbeCache {
	return &t3CodeProbeCache{
		dbPath:         dbPath,
		resolvedDBPath: expandHomePath(dbPath),
		addr:           addr,
		tcpCooldown:    5 * time.Second,
		nowFn:          time.Now,
		queryFn:        queryT3CodeSQLiteWithRetrySignal,
		tcpProbeFn:     probeTCPAlive,
	}
}

func (c *t3CodeProbeCache) isServerAlive(ctx context.Context) bool {
	return c.checkTCPCached(ctx, c.nowFn())
}

func (c *t3CodeProbeCache) probe(ctx context.Context, running bool) (StatusSnapshot, bool) {
	now := c.nowFn()
	serverAlive := c.checkTCPCached(ctx, now)
	if !running && !serverAlive {
		return StatusSnapshot{
			TargetID:  "t3-code",
			Status:    StatusOffline,
			Source:    "process",
			UpdatedAt: now,
		}, true
	}

	resolved := c.resolvedDBPath
	if resolved == "" && c.dbPath != "" {
		resolved = expandHomePath(c.dbPath)
	}
	if resolved != "" {
		if snap, ok := c.queryDBIfChanged(ctx, resolved, now); ok {
			return snap, true
		}
	}

	detail := ""
	if serverAlive {
		detail = "Local server " + c.addr
	}
	return StatusSnapshot{
		TargetID:  "t3-code",
		Status:    StatusIdle,
		Detail:    detail,
		Source:    "process",
		UpdatedAt: now,
	}, true
}

func (c *t3CodeProbeCache) checkTCPCached(ctx context.Context, now time.Time) bool {
	c.mu.Lock()
	if !c.lastTCPCheck.IsZero() && now.Sub(c.lastTCPCheck) < c.tcpCooldown {
		alive := c.lastTCPAlive
		c.mu.Unlock()
		return alive
	}
	c.mu.Unlock()

	alive := c.tcpProbeFn(ctx, c.addr, 250*time.Millisecond)

	c.mu.Lock()
	c.lastTCPCheck = now
	c.lastTCPAlive = alive
	c.mu.Unlock()
	return alive
}

func (c *t3CodeProbeCache) queryDBIfChanged(ctx context.Context, resolvedPath string, now time.Time) (StatusSnapshot, bool) {
	dbInfo, err := os.Stat(resolvedPath)
	if err != nil {
		return StatusSnapshot{}, false
	}
	var walMod, shmMod time.Time
	var walSize, shmSize int64
	if walInfo, err := os.Stat(resolvedPath + "-wal"); err == nil {
		walMod = walInfo.ModTime()
		walSize = walInfo.Size()
	}
	if shmInfo, err := os.Stat(resolvedPath + "-shm"); err == nil {
		shmMod = shmInfo.ModTime()
		shmSize = shmInfo.Size()
	}

	c.mu.Lock()
	if c.hasDBStat &&
		dbInfo.ModTime().Equal(c.lastDBMod) &&
		dbInfo.Size() == c.lastDBSize &&
		walMod.Equal(c.lastWALMod) &&
		walSize == c.lastWALSize &&
		shmMod.Equal(c.lastSHMMod) &&
		shmSize == c.lastSHMSize {
		snap := c.cachedDBSnap
		ok := c.hasDBSnap
		c.mu.Unlock()
		if ok {
			snap.UpdatedAt = now
			return snap, true
		}
		return StatusSnapshot{}, false
	}
	c.mu.Unlock()

	snap, ok, transientErr := c.queryFn(ctx, resolvedPath)

	// Never negative-cache transient SQLITE_BUSY / timeout errors; retry cleanly next tick.
	if transientErr {
		return StatusSnapshot{}, false
	}

	c.mu.Lock()
	c.hasDBStat = true
	c.lastDBMod = dbInfo.ModTime()
	c.lastDBSize = dbInfo.Size()
	c.lastWALMod = walMod
	c.lastWALSize = walSize
	c.lastSHMMod = shmMod
	c.lastSHMSize = shmSize
	c.hasDBSnap = ok
	if ok {
		snap.UpdatedAt = now
		c.cachedDBSnap = snap
	}
	c.mu.Unlock()
	return snap, ok
}

// probeT3CodeStatus inspects T3 Code's local SQLite state (read-only via /usr/bin/sqlite3,
// zero CGO) and local 127.0.0.1:3773 server liveness.
func probeT3CodeStatus(ctx context.Context, running bool, dbPath string, addr string) (StatusSnapshot, bool) {
	return newT3CodeProbeCache(dbPath, addr).probe(ctx, running)
}

func probeTCPAlive(ctx context.Context, addr string, timeout time.Duration) bool {
	if addr == "" {
		return false
	}
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func queryT3CodeSQLite(ctx context.Context, dbPath string) (StatusSnapshot, bool) {
	snap, ok, _ := queryT3CodeSQLiteWithRetrySignal(ctx, dbPath)
	return snap, ok
}

// queryT3CodeSQLiteWithRetrySignal runs a single read-only sqlite3 invocation with `--`
// combining pending-approval count and latest thread session status.
// Returns (snapshot, ok, transientErr).
func queryT3CodeSQLiteWithRetrySignal(ctx context.Context, dbPath string) (StatusSnapshot, bool, bool) {
	sqliteBin := "/usr/bin/sqlite3"
	if _, err := os.Stat(sqliteBin); err != nil {
		var lookErr error
		sqliteBin, lookErr = exec.LookPath("sqlite3")
		if lookErr != nil {
			return StatusSnapshot{}, false, false
		}
	}

	qCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()

	// Single combined read-only SQL query (1 fork instead of 2) with `--` separator.
	combinedSQL := `SELECT COALESCE((SELECT COUNT(*) FROM projection_pending_approvals), 0), COALESCE((SELECT status FROM projection_thread_sessions ORDER BY updated_at DESC LIMIT 1), ''), COALESCE((SELECT provider_name FROM projection_thread_sessions ORDER BY updated_at DESC LIMIT 1), '');`
	cmd := exec.CommandContext(qCtx, sqliteBin, "-readonly", "-separator", t3SQLiteRowSeparator, "--", dbPath, combinedSQL)
	var stdout, stderr limitedBuffer
	stdout.max = 4096
	stderr.max = 4096
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		errMsg := strings.ToLower(stderr.String() + " " + err.Error())
		if qCtx.Err() != nil || strings.Contains(errMsg, "locked") || strings.Contains(errMsg, "busy") {
			return StatusSnapshot{}, false, true
		}
		return StatusSnapshot{}, false, false
	}

	line := strings.TrimSpace(stdout.String())
	if line == "" {
		return StatusSnapshot{}, false, false
	}
	parts := strings.SplitN(line, t3SQLiteRowSeparator, 3)
	if len(parts) < 3 {
		return StatusSnapshot{}, false, false
	}

	pendingCnt := strings.TrimSpace(parts[0])
	rawState := strings.ToLower(strings.TrimSpace(parts[1]))
	provider := strings.TrimSpace(parts[2])

	if pendingCnt != "" && pendingCnt != "0" {
		return StatusSnapshot{
			TargetID:  "t3-code",
			Status:    StatusWaitingApproval,
			Detail:    fmt.Sprintf("%s pending approval(s)", pendingCnt),
			Source:    "sqlite",
			UpdatedAt: time.Now(),
		}, true, false
	}
	if rawState == "" {
		return StatusSnapshot{}, false, false
	}

	switch rawState {
	case "running", "working", "streaming", "busy", "in_progress":
		return StatusSnapshot{
			TargetID:  "t3-code",
			Status:    StatusRunning,
			Detail:    provider,
			Source:    "sqlite",
			UpdatedAt: time.Now(),
		}, true, false
	case "waiting_approval", "approval", "pending_approval":
		return StatusSnapshot{
			TargetID:  "t3-code",
			Status:    StatusWaitingApproval,
			Detail:    provider,
			Source:    "sqlite",
			UpdatedAt: time.Now(),
		}, true, false
	case "error", "failed":
		return StatusSnapshot{
			TargetID:  "t3-code",
			Status:    StatusError,
			Detail:    provider,
			Source:    "sqlite",
			UpdatedAt: time.Now(),
		}, true, false
	default:
		return StatusSnapshot{
			TargetID:  "t3-code",
			Status:    StatusIdle,
			Detail:    provider,
			Source:    "sqlite",
			UpdatedAt: time.Now(),
		}, true, false
	}
}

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

// BuiltinProfileSpecs returns the verified built-in AI app presets
// (Antigravity & Codex are registered separately as rich adapters in internal/engine,
// while these 7 cover Claude Desktop, T3 Code, Claude Code CLI, Cursor, Windsurf, Zed, OpenCode).
func BuiltinProfileSpecs() []config.ProfileSpec {
	return []config.ProfileSpec{
		{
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
		},
		{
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
		},
		{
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
		},
		{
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
		},
		{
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
		},
		{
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
		},
		{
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
		},
	}
}

// NewBuiltinProfileAdapters constructs ProfileAdapters for all built-in declarative targets.
func NewBuiltinProfileAdapters(executor macos.Executor) []TargetAdapter {
	specs := BuiltinProfileSpecs()
	adapters := make([]TargetAdapter, 0, len(specs))
	for _, spec := range specs {
		caps := AdapterCaps{
			Hooks:          spec.Status.Source == "http_hook",
			LocalAPI:       spec.Status.Source == "http_poll" || spec.ID == "t3-code",
			CustomEditable: false,
		}
		switch spec.ID {
		case "t3-code":
			caps.BuiltinDictation = true
			caps.Hooks = true
		case "cursor", "windsurf":
			caps.NativeApprove = true
		case "claude-desktop":
			caps.BuiltinDictation = true
		}

		adapter := NewProfileAdapter(spec, "builtin", caps, executor)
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
