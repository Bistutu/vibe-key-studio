package targets

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"keymote/internal/config"
	"keymote/internal/macos"
)

func TestBuiltinPresetShortcutsValid(t *testing.T) {
	execMock := macos.NewMockExecutor()
	adapters := NewBuiltinProfileAdapters(execMock)
	if len(adapters) != 8 {
		t.Fatalf("expected 8 builtin preset adapters, got %d", len(adapters))
	}

	ctx := context.Background()
	for _, a := range adapters {
		pa, ok := a.(*ProfileAdapter)
		if !ok {
			t.Fatalf("adapter %s is not *ProfileAdapter", a.ID())
		}
		spec := pa.ProfileSpec()
		for actName, actSpec := range spec.Actions {
			if actSpec.Type == "shortcut" {
				if _, err := macos.ParseShortcut(actSpec.Keys); err != nil {
					t.Errorf("builtin %s action %s has invalid shortcut %v: %v", a.ID(), actName, actSpec.Keys, err)
				}
			}
		}
		// Execute focus & stop against mock executor to confirm no runtime error.
		if a.MatchRule().RequireProcess != "" {
			execMock.Running[a.MatchRule().RequireProcess] = true
		}
		if err := a.ExecuteAction(ctx, ActionFocus, nil); err != nil {
			t.Errorf("builtin %s focus failed: %v", a.ID(), err)
		}
		if err := a.ExecuteAction(ctx, ActionStop, nil); err != nil {
			t.Errorf("builtin %s stop failed: %v", a.ID(), err)
		}
		if a.MatchRule().RequireProcess != "" {
			delete(execMock.Running, a.MatchRule().RequireProcess)
		}
	}
}

func TestTargetManagerRoutingAndStickyAutoFollow(t *testing.T) {
	dir := t.TempDir()
	store, err := config.NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	mock := macos.NewMockExecutor()
	mgr := NewTargetManager(store, mock)
	mgr.RegisterBuiltinPresets()

	// Switch to T3 Code via frontmost app.
	active := mgr.HandleFrontmostApp(macos.FrontmostApp{
		BundleID: "com.t3tools.t3code",
		Name:     "T3 Code (Beta)",
	})
	if active != "t3-code" {
		t.Fatalf("expected auto-follow to select t3-code, got %q", active)
	}

	// Switch to Cursor via frontmost app.
	active = mgr.HandleFrontmostApp(macos.FrontmostApp{
		BundleID: "com.todesktop.230313mzl4w4u92",
		Name:     "Cursor",
	})
	if active != "cursor" {
		t.Fatalf("expected auto-follow to select cursor, got %q", active)
	}

	// Focus non-AI app (Finder): active target must stay sticky on cursor!
	active = mgr.HandleFrontmostApp(macos.FrontmostApp{
		BundleID: "com.apple.finder",
		Name:     "Finder",
	})
	if active != "cursor" {
		t.Fatalf("expected sticky active target cursor on Finder, got %q", active)
	}

	// Lock to claude-desktop: frontmost T3 Code must NOT steal active target.
	if err := mgr.SetLockedTarget("claude-desktop"); err != nil {
		t.Fatalf("SetLockedTarget: %v", err)
	}
	if mgr.RoutingMode() != config.RoutingLocked {
		t.Fatalf("expected locked routing mode")
	}
	active = mgr.HandleFrontmostApp(macos.FrontmostApp{
		BundleID: "com.t3tools.t3code",
		Name:     "T3 Code (Beta)",
	})
	if active != "claude-desktop" {
		t.Fatalf("expected locked target claude-desktop, got %q", active)
	}

	// CycleTarget forward and backward.
	nextID, err := mgr.CycleTarget(1)
	if err != nil || nextID != "t3-code" {
		t.Fatalf("CycleTarget(+1) expected t3-code, got %q (err=%v)", nextID, err)
	}
	prevID, err := mgr.CycleTarget(-1)
	if err != nil || prevID != "claude-desktop" {
		t.Fatalf("CycleTarget(-1) expected claude-desktop, got %q (err=%v)", prevID, err)
	}

	// Toggle back to auto_follow immediately resolves current frontmost (t3-code).
	mode := mgr.ToggleRoutingMode()
	if mode != config.RoutingAutoFollow {
		t.Fatalf("expected auto_follow after toggle, got %q", mode)
	}
	if mgr.ActiveTargetID() != "t3-code" {
		t.Fatalf("expected active target t3-code after resuming auto_follow, got %q", mgr.ActiveTargetID())
	}
}

func TestTargetManagerIdleDecay(t *testing.T) {
	mock := macos.NewMockExecutor()
	mock.Running["com.t3tools.t3code"] = true

	mgr := NewTargetManager(nil, mock)
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	mgr.nowFn = func() time.Time { return now }
	mgr.doneDecay = 10 * time.Second
	mgr.idleTimeout = 60 * time.Second
	mgr.RegisterBuiltinPresets()

	mgr.UpdateStatus(StatusSnapshot{
		TargetID:  "t3-code",
		Status:    StatusDone,
		Source:    "hook",
		UpdatedAt: now,
	})
	if got := mgr.GetStatus("t3-code").Status; got != StatusDone {
		t.Fatalf("expected done immediately, got %q", got)
	}

	// Advance past doneDecay and poll -> should decay to idle.
	now = now.Add(15 * time.Second)
	mgr.PollOnce(context.Background())
	if got := mgr.GetStatus("t3-code").Status; got != StatusIdle {
		t.Fatalf("expected idle after doneDecay, got %q", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestCustomProfileCRUDAndExecution(t *testing.T) {
	dir := t.TempDir()
	store, err := config.NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	var hitHTTP bool
	var hitURL string
	mockHTTP := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			hitHTTP = true
			hitURL = req.URL.String()
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	mock := macos.NewMockExecutor()
	mgr := NewTargetManager(store, mock)
	mgr.RegisterBuiltinPresets()

	// Reject overwriting a built-in target.
	if _, err := mgr.SaveCustomProfile(config.ProfileSpec{ID: "cursor", Name: "Fake Cursor"}); err == nil {
		t.Fatalf("expected error overwriting built-in target")
	}

	saved, err := mgr.SaveCustomProfile(config.ProfileSpec{
		Name: "Qoder",
		Match: config.MatchRule{
			BundleIDs:    []string{"com.qoder.desktop"},
			ProcessNames: []string{"Qoder"},
		},
		Activation: config.ActivationConfig{ActivateBeforeAction: true, DelayMs: 1},
		Actions: map[string]config.ActionSpec{
			"send":   {Type: "shortcut", Keys: []string{"cmd", "return"}},
			"custom": {Type: "http", Method: "POST", URL: "http://127.0.0.1:9999/run", Body: `{"action":"ping"}`},
			"stop": {
				Type: "sequence",
				Steps: []config.ActionSpec{
					{Type: "shortcut", Keys: []string{"escape"}, DelayMs: 1},
					{Type: "url", URL: "qoder://stop"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomProfile: %v", err)
	}
	if saved.ID != "qoder" {
		t.Fatalf("expected normalized id qoder, got %q", saved.ID)
	}

	// Execute custom actions.
	adapter, ok := mgr.Get("qoder")
	if !ok {
		t.Fatalf("custom target qoder not registered")
	}
	adapter.(*ProfileAdapter).WithHTTPClient(mockHTTP)
	ctx := context.Background()
	if err := adapter.ExecuteAction(ctx, ActionSend, nil); err != nil {
		t.Fatalf("ExecuteAction send: %v", err)
	}
	if err := adapter.ExecuteAction(ctx, ActionCustom, nil); err != nil {
		t.Fatalf("ExecuteAction custom http: %v", err)
	}
	if !hitHTTP || hitURL != "http://127.0.0.1:9999/run" {
		t.Fatalf("expected custom HTTP action to invoke transport, hit=%v url=%q", hitHTTP, hitURL)
	}
	if err := adapter.ExecuteAction(ctx, ActionStop, nil); err != nil {
		t.Fatalf("ExecuteAction stop sequence: %v", err)
	}

	// Reload into a fresh manager and confirm persistence.
	mgr2 := NewTargetManager(store, mock)
	mgr2.RegisterBuiltinPresets()
	if err := mgr2.LoadCustomProfiles(); err != nil {
		t.Fatalf("LoadCustomProfiles: %v", err)
	}
	if _, ok := mgr2.Get("qoder"); !ok {
		t.Fatalf("expected qoder persisted across reload")
	}

	// Reject deleting built-in target.
	if err := mgr2.DeleteCustomProfile("cursor"); err == nil {
		t.Fatalf("expected error deleting built-in target")
	}

	// Delete custom profile cleanly.
	if err := mgr2.DeleteCustomProfile("qoder"); err != nil {
		t.Fatalf("DeleteCustomProfile: %v", err)
	}
	if _, ok := mgr2.Get("qoder"); ok {
		t.Fatalf("expected qoder removed after delete")
	}
}

func TestHookServerPayloads(t *testing.T) {
	mock := macos.NewMockExecutor()
	mgr := NewTargetManager(nil, mock)
	mgr.RegisterBuiltinPresets()

	srv := NewHookServer(17865, mgr.UpdateStatus)
	handler := srv.Handler()

	// Health check via httptest.ResponseRecorder (sandbox-safe, no socket required).
	hRec := httptest.NewRecorder()
	handler.ServeHTTP(hRec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if hRec.Code != http.StatusOK || !strings.Contains(hRec.Body.String(), `"ok":true`) {
		t.Fatalf("GET /health failed: code=%d body=%q", hRec.Code, hRec.Body.String())
	}

	cases := []struct {
		name     string
		path     string
		body     string
		targetID string
		want     AgentStatus
	}{
		{
			name:     "Claude Code UserPromptSubmit",
			path:     "/v1/hook/claude-code",
			body:     `{"hook_event_name":"UserPromptSubmit","session_id":"s1"}`,
			targetID: "claude-code",
			want:     StatusRunning,
		},
		{
			name:     "Claude Code PermissionRequest",
			path:     "/v1/hook/claude-code",
			body:     `{"hook_event_name":"PermissionRequest","tool_name":"Bash"}`,
			targetID: "claude-code",
			want:     StatusWaitingApproval,
		},
		{
			name:     "Claude Code Stop",
			path:     "/v1/hook/claude-code",
			body:     `{"hook_event_name":"Stop"}`,
			targetID: "claude-code",
			want:     StatusDone,
		},
		{
			name:     "Antigravity Stop Error",
			path:     "/v1/hook/antigravity",
			body:     `{"hookEventName":"Stop","terminationReason":"ERROR","error":"quota exceeded"}`,
			targetID: "antigravity",
			want:     StatusError,
		},
		{
			name:     "Antigravity Stop Canceled",
			path:     "/hooks/antigravity",
			body:     `{"hookEventName":"Stop","terminationReason":"USER_CANCELED"}`,
			targetID: "antigravity",
			want:     StatusIdle,
		},
		{
			name:     "Codex turn complete",
			path:     "/hooks/codex",
			body:     `{"type":"agent-turn-complete"}`,
			targetID: "codex",
			want:     StatusDone,
		},
		{
			name:     "Cursor beforeSubmitPrompt",
			path:     "/v1/hook/cursor",
			body:     `{"event":"beforeSubmitPrompt"}`,
			targetID: "cursor",
			want:     StatusRunning,
		},
		{
			name:     "Custom direct status",
			path:     "/v1/hook/custom-app",
			body:     `{"status":"waiting_approval","detail":"Confirm deployment"}`,
			targetID: "custom-app",
			want:     StatusWaitingApproval,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "{}" {
				t.Fatalf("expected 200 {} fail-open, got code=%d body=%q", rec.Code, rec.Body.String())
			}
			got := mgr.GetStatus(tc.targetID)
			if got.Status != tc.want {
				t.Fatalf("target %s status: want %q, got %q (detail=%q)", tc.targetID, tc.want, got.Status, got.Detail)
			}
		})
	}
}

func TestHookInstallerSafeIdempotentMergeAndBackup(t *testing.T) {
	home := t.TempDir()
	installer, err := NewHookInstaller(home, func() string { return "http://127.0.0.1:17865" })
	if err != nil {
		t.Fatalf("NewHookInstaller: %v", err)
	}

	// Pre-seed Claude Code settings with user's existing preferences & hook.
	claudePath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o755); err != nil {
		t.Fatalf("mkdir .claude: %v", err)
	}
	seed := `{
  "theme": "dark",
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [{"type": "command", "command": "echo existing-user-hook"}]
      }
    ]
  }
}`
	if err := os.WriteFile(claudePath, []byte(seed), 0o644); err != nil {
		t.Fatalf("seed claude settings: %v", err)
	}

	// Initial check: none installed.
	for _, st := range installer.CheckHooks() {
		if st.Installed {
			t.Fatalf("expected %s not installed yet", st.TargetID)
		}
	}

	// Install all 4 supported targets.
	for _, tid := range []string{"antigravity", "codex", "claude-code", "cursor"} {
		st, err := installer.InstallHook(tid)
		if err != nil {
			t.Fatalf("InstallHook(%s): %v", tid, err)
		}
		if !st.Installed {
			t.Fatalf("InstallHook(%s) returned Installed=false", tid)
		}
	}

	// Confirm backup created for pre-existing Claude settings.
	entries, err := os.ReadDir(filepath.Dir(claudePath))
	if err != nil {
		t.Fatalf("ReadDir .claude: %v", err)
	}
	hasBak := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "settings.json.vibe-key.") && strings.HasSuffix(e.Name(), ".bak") {
			hasBak = true
		}
	}
	if !hasBak {
		t.Fatalf("expected timestamped .bak backup for existing settings.json")
	}

	// Re-install Claude Code (idempotency check): no duplicates, user settings & hook preserved!
	if _, err := installer.InstallHook("claude-code"); err != nil {
		t.Fatalf("re-install claude-code: %v", err)
	}
	raw, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("read claude settings: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal claude settings: %v", err)
	}
	if parsed["theme"] != "dark" {
		t.Fatalf("user setting theme was lost: %v", parsed["theme"])
	}
	hooksMap := parsed["hooks"].(map[string]any)
	preList := hooksMap["PreToolUse"].([]any)
	if len(preList) != 2 {
		t.Fatalf("expected exactly 2 PreToolUse hooks (1 user + 1 vibe-key), got %d", len(preList))
	}

	// Uninstall Claude Code hook -> user hook & theme survive, vibe-key hook removed.
	st, err := installer.UninstallHook("claude-code")
	if err != nil {
		t.Fatalf("UninstallHook: %v", err)
	}
	if st.Installed {
		t.Fatalf("expected Installed=false after uninstall")
	}
	rawAfter, _ := os.ReadFile(claudePath)
	if !strings.Contains(string(rawAfter), "existing-user-hook") {
		t.Fatalf("existing user hook was lost during uninstall")
	}
	if strings.Contains(string(rawAfter), "/v1/hook/claude-code") {
		t.Fatalf("vibe-key hook still present after uninstall")
	}
}

func TestT3CodeSQLiteReadOnlyProbe(t *testing.T) {
	sqliteBin := "/usr/bin/sqlite3"
	if _, err := os.Stat(sqliteBin); err != nil {
		t.Skip("sqlite3 binary not available")
	}

	dbPath := filepath.Join(t.TempDir(), "statev2.sqlite")
	setupSQL := `
CREATE TABLE projection_pending_approvals (request_id TEXT PRIMARY KEY, thread_id TEXT);
CREATE TABLE projection_thread_sessions (thread_id TEXT PRIMARY KEY, status TEXT, provider_name TEXT, updated_at TEXT);
INSERT INTO projection_thread_sessions VALUES ('t1', 'running', 'claude', '2026-12-25T10:00:00Z');
`
	if out, err := exec.Command(sqliteBin, dbPath, setupSQL).CombinedOutput(); err != nil {
		t.Fatalf("init temp sqlite db: %v (%s)", err, string(out))
	}

	snap, ok := queryT3CodeSQLite(context.Background(), dbPath)
	if !ok || snap.Status != StatusRunning || snap.Detail != "claude" {
		t.Fatalf("expected running/claude from sqlite, got ok=%v snap=%+v", ok, snap)
	}

	// Add a pending approval -> must prioritize waiting_approval!
	if out, err := exec.Command(sqliteBin, dbPath,
		`INSERT INTO projection_pending_approvals VALUES ('req1', 't1');`).CombinedOutput(); err != nil {
		t.Fatalf("insert approval: %v (%s)", err, string(out))
	}
	snap, ok = queryT3CodeSQLite(context.Background(), dbPath)
	if !ok || snap.Status != StatusWaitingApproval {
		t.Fatalf("expected waiting_approval when pending approvals > 0, got ok=%v snap=%+v", ok, snap)
	}
}

func TestFocusInputHintsAndExecution(t *testing.T) {
	mock := macos.NewMockExecutor()
	mgr := NewTargetManager(nil, mock)
	mgr.RegisterBuiltinPresets()

	expectedHints := map[string][]string{
		"workbuddy":      nil,
		"cursor":         {"cmd", "l"},
		"windsurf":       {"cmd", "l"},
		"zed":            {"cmd", "\\"},
		"claude-desktop": nil,
		"t3-code":        nil,
		"claude-code":    nil,
		"opencode":       nil,
	}

	for id, want := range expectedHints {
		a, ok := mgr.Get(id)
		if !ok {
			t.Fatalf("missing builtin target %q", id)
		}
		hp, ok := a.(FocusInputHintProvider)
		if !ok {
			t.Fatalf("target %q does not implement FocusInputHintProvider", id)
		}
		got := hp.FocusInputShortcut()
		if len(got) != len(want) {
			t.Fatalf("target %q FocusInputShortcut(): want %v, got %v", id, want, got)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("target %q FocusInputShortcut()[%d]: want %q, got %q", id, i, want[i], got[i])
			}
		}
	}

	// Execute ActionFocusInput on Cursor -> calls FocusInputBox with bundleID + ["cmd", "l"].
	cursorAdapter, _ := mgr.Get("cursor")
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"}
	mock.ResetCalls()
	if err := cursorAdapter.ExecuteAction(context.Background(), ActionFocusInput, nil); err != nil {
		t.Fatalf("ExecuteAction(ActionFocusInput): %v", err)
	}
	foundFocusCall := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "FocusInputBox" {
			foundFocusCall = true
		}
	}
	if !foundFocusCall {
		t.Fatalf("expected FocusInputBox call on MockExecutor, got %+v", mock.RecordedCalls())
	}
}

func TestClaudeCodeNoFalseHijackWithBareITerm2(t *testing.T) {
	mock := macos.NewMockExecutor()
	// Bare iTerm2 is running and frontmost, WITHOUT claude process running!
	mock.Running["com.googlecode.iterm2"] = true
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.googlecode.iterm2", Name: "iTerm2"}

	mgr := NewTargetManager(nil, mock)
	// Register a mock Antigravity target (like engine does) plus all built-in presets.
	mgr.Register(NewProfileAdapter(config.ProfileSpec{
		Version: 1,
		ID:      "antigravity",
		Name:    "Antigravity",
		Match:   config.MatchRule{BundleIDs: []string{"com.google.antigravity"}, ProcessNames: []string{"Antigravity"}},
		Actions: map[string]config.ActionSpec{"focus": {Type: "activate"}},
	}, "builtin", AdapterCaps{}, mock))
	mgr.RegisterBuiltinPresets()

	ctx := context.Background()
	mgr.PollOnce(ctx)

	// 1. claude-code must NOT report running when only iTerm2 is open.
	var claudeInfo *TargetInfo
	for _, info := range mgr.ListTargets(ctx) {
		if info.ID == "claude-code" {
			cp := info
			claudeInfo = &cp
		}
	}
	if claudeInfo == nil {
		t.Fatalf("claude-code target missing")
	}
	if claudeInfo.Running {
		t.Fatalf("expected claude-code Running=false when only iTerm2 is open without claude process")
	}

	// 2. Initial target & HandleFrontmostApp(iTerm2) must NOT switch to claude-code; stays antigravity!
	if got := mgr.ActiveTargetID(); got != "antigravity" {
		t.Fatalf("expected initial target antigravity, got %q", got)
	}
	if got := mgr.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.googlecode.iterm2", Name: "iTerm2"}); got != "antigravity" {
		t.Fatalf("expected bare iTerm2 NOT to hijack to claude-code, got %q", got)
	}

	// 3. Running ActionSend on claude-code while claude isn't running must NOT pop open iTerm2!
	claudeAdapter, _ := mgr.Get("claude-code")
	mock.ResetCalls()
	if err := claudeAdapter.ExecuteAction(ctx, ActionSend, nil); err == nil {
		t.Fatalf("expected error executing non-focus action on claude-code when claude is not running")
	}
	for _, call := range mock.RecordedCalls() {
		if call.Method == "ActivateApp" {
			t.Fatalf("bare claude-code action must not pop open iTerm2; got ActivateApp(%v)", call.Args)
		}
	}

	// 4. Smart initial target prefers actually-running GUI AI app (e.g. t3-code when antigravity isn't running).
	mock.Running["com.t3tools.t3code"] = true
	mgr.PollOnce(ctx)
	if got := mgr.ActiveTargetID(); got != "t3-code" {
		t.Fatalf("expected smart initial target to pick running GUI app t3-code, got %q", got)
	}

	// 5. Clicking Keymote itself keeps the sticky target unchanged!
	if got := mgr.HandleFrontmostApp(macos.FrontmostApp{BundleID: "dev.keymote.app", Name: "Keymote"}); got != "t3-code" {
		t.Fatalf("expected Keymote frontmost to keep sticky t3-code, got %q", got)
	}

	// 6. Once claude process IS actually running, frontmost iTerm2 DOES auto-follow to claude-code!
	mock.Running["claude"] = true
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.googlecode.iterm2", Name: "iTerm2"}
	mgr.PollOnce(ctx)
	if got := mgr.ActiveTargetID(); got != "claude-code" {
		t.Fatalf("expected auto-follow to claude-code when claude process IS running in iTerm2, got %q", got)
	}
}

func TestBulkPollOnceCallsRunningAppsOnce(t *testing.T) {
	mock := macos.NewMockExecutor()
	mock.Running["com.t3tools.t3code"] = true
	mock.Running["com.todesktop.230313mzl4w4u92"] = true
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.t3tools.t3code", Name: "T3 Code (Beta)"}

	mgr := NewTargetManager(nil, mock)
	mgr.RegisterBuiltinPresets()
	mock.ResetCalls()

	mgr.PollOnce(context.Background())

	runningAppsCalls := 0
	isAppRunningCalls := 0
	for _, c := range mock.RecordedCalls() {
		switch c.Method {
		case "RunningApps":
			runningAppsCalls++
		case "IsAppRunning":
			isAppRunningCalls++
		}
	}
	if runningAppsCalls != 1 {
		t.Fatalf("expected exactly 1 bulk RunningApps call per PollOnce, got %d", runningAppsCalls)
	}
	if isAppRunningCalls != 0 {
		t.Fatalf("expected 0 per-target IsAppRunning calls during bulk PollOnce, got %d", isAppRunningCalls)
	}

	infos := mgr.ListTargets(context.Background())
	runningByID := map[string]bool{}
	for _, info := range infos {
		runningByID[info.ID] = info.Running
	}
	if !runningByID["t3-code"] || !runningByID["cursor"] || runningByID["claude-code"] {
		t.Fatalf("unexpected bulk running map: %+v", runningByID)
	}
}

func TestT3CodeProbeCacheSkipsSQLiteWhenUnchanged(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "statev2.sqlite")
	if err := os.WriteFile(dbPath, []byte("v1"), 0o644); err != nil {
		t.Fatalf("write fake db: %v", err)
	}

	queryCalls := 0
	tcpCalls := 0
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	cache := newT3CodeProbeCache(dbPath, "127.0.0.1:3773")
	cache.nowFn = func() time.Time { return now }
	cache.queryFn = func(_ context.Context, _ string) (StatusSnapshot, bool, bool) {
		queryCalls++
		st := StatusIdle
		if queryCalls > 1 {
			st = StatusWaitingApproval
		}
		return StatusSnapshot{TargetID: "t3-code", Status: st, Source: "sqlite", UpdatedAt: now}, true, false
	}
	cache.tcpProbeFn = func(_ context.Context, _ string, _ time.Duration) bool {
		tcpCalls++
		return true
	}

	// Run 10 probes within TCP cooldown without changing DB -> 1 sqlite query, 1 TCP probe!
	for i := 0; i < 10; i++ {
		now = now.Add(200 * time.Millisecond)
		snap, ok := cache.probe(context.Background(), true)
		if !ok || snap.Status != StatusIdle {
			t.Fatalf("probe %d: expected idle, got ok=%v snap=%+v", i, ok, snap)
		}
	}
	if queryCalls != 1 {
		t.Fatalf("expected 1 sqlite query across 10 unchanged polls, got %d", queryCalls)
	}
	if tcpCalls != 1 {
		t.Fatalf("expected 1 TCP dial within 5s cooldown, got %d", tcpCalls)
	}

	// Mutate WAL file -> next probe must detect change and re-query SQLite once.
	if err := os.WriteFile(dbPath+"-wal", []byte("wal-update-123"), 0o644); err != nil {
		t.Fatalf("write wal: %v", err)
	}
	now = now.Add(6 * time.Second)
	snap, ok := cache.probe(context.Background(), true)
	if !ok || snap.Status != StatusWaitingApproval {
		t.Fatalf("expected waiting_approval after WAL update, got ok=%v snap=%+v", ok, snap)
	}
	if queryCalls != 2 {
		t.Fatalf("expected 2 sqlite queries after WAL change, got %d", queryCalls)
	}
	if tcpCalls != 2 {
		t.Fatalf("expected 2 TCP dials after 5s cooldown elapsed, got %d", tcpCalls)
	}
}

func TestClaudeCodeExpandedTerminalCompatibility(t *testing.T) {
	mock := macos.NewMockExecutor()
	mgr := NewTargetManager(nil, mock)
	mgr.RegisterBuiltinPresets()

	terminals := []string{"org.alacritty", "com.github.wez.wezterm", "net.kovidgoyal.kitty"}
	for _, bid := range terminals {
		// Without claude process running, none of these terminals should match claude-code.
		mock.Running = map[string]bool{bid: true}
		mock.Frontmost = macos.FrontmostApp{BundleID: bid}
		mgr.PollOnce(context.Background())
		if mgr.ActiveTargetID() == "claude-code" {
			t.Fatalf("bare terminal %s hijacked active target to claude-code", bid)
		}

		// With claude process running, each terminal auto-follows to claude-code!
		mock.Running["claude"] = true
		mgr.PollOnce(context.Background())
		if mgr.ActiveTargetID() != "claude-code" {
			t.Fatalf("expected %s + claude process to auto-follow claude-code, got %q", bid, mgr.ActiveTargetID())
		}
	}
}

func TestSafeTestTargetReporting(t *testing.T) {
	mock := macos.NewMockExecutor()
	mgr := NewTargetManager(nil, mock)
	mgr.RegisterBuiltinPresets()

	// Offline CLI target returns clear error without activating iTerm2.
	if _, err := mgr.TestTarget(context.Background(), "claude-code"); err == nil {
		t.Fatalf("expected error testing offline claude-code target")
	}

	// GUI target focuses cleanly and returns human-readable confirmation.
	msg, err := mgr.TestTarget(context.Background(), "cursor")
	if err != nil {
		t.Fatalf("TestTarget(cursor): %v", err)
	}
	if !strings.Contains(msg, "Cursor") {
		t.Fatalf("expected human-readable message containing Cursor, got %q", msg)
	}
}

func TestHookServerSecurityAndUTF8Hardening(t *testing.T) {
	mock := macos.NewMockExecutor()
	mgr := NewTargetManager(nil, mock)
	mgr.RegisterBuiltinPresets()

	srv := NewHookServer(17865, mgr.UpdateStatus).WithTargetValidator(mgr.HasTarget)
	handler := srv.Handler()

	// 1. Cross-origin browser CSRF requests (Origin / Sec-Fetch-Site: cross-site) MUST be rejected with 403.
	reqOrigin := httptest.NewRequest(http.MethodPost, "/v1/hook/cursor", bytes.NewBufferString(`{"status":"waiting_approval"}`))
	reqOrigin.Header.Set("Origin", "https://evil.example.com")
	recOrigin := httptest.NewRecorder()
	handler.ServeHTTP(recOrigin, reqOrigin)
	if recOrigin.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Origin header, got %d", recOrigin.Code)
	}

	reqFetch := httptest.NewRequest(http.MethodPost, "/v1/hook/cursor", bytes.NewBufferString(`{"status":"waiting_approval"}`))
	reqFetch.Header.Set("Sec-Fetch-Site", "cross-site")
	recFetch := httptest.NewRecorder()
	handler.ServeHTTP(recFetch, reqFetch)
	if recFetch.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Sec-Fetch-Site: cross-site, got %d", recFetch.Code)
	}

	// 2. Unknown targetID rejected with 404 (prevents unbounded map growth).
	reqUnknown := httptest.NewRequest(http.MethodPost, "/v1/hook/random-flood-id", bytes.NewBufferString(`{"status":"running"}`))
	recUnknown := httptest.NewRecorder()
	handler.ServeHTTP(recUnknown, reqUnknown)
	if recUnknown.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown target id, got %d", recUnknown.Code)
	}

	// 3. Oversized body (>256KB) rejected with 413.
	bigBody := bytes.Repeat([]byte("a"), maxHookBodyBytes+64)
	reqBig := httptest.NewRequest(http.MethodPost, "/v1/hook/cursor", bytes.NewReader(bigBody))
	recBig := httptest.NewRecorder()
	handler.ServeHTTP(recBig, reqBig)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized hook body, got %d", recBig.Code)
	}

	// 4. Spoofed source is forced to "hook" and long Chinese detail is truncated by runes (valid UTF-8).
	longCN := strings.Repeat("中文状态测试详情", 30) // 240 runes, 720 bytes
	payload := `{"status":"running","source":"spoofed-api","detail":"` + longCN + `"}`
	reqUTF8 := httptest.NewRequest(http.MethodPost, "/v1/hook/cursor", bytes.NewBufferString(payload))
	recUTF8 := httptest.NewRecorder()
	handler.ServeHTTP(recUTF8, reqUTF8)
	if recUTF8.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recUTF8.Code)
	}
	got := mgr.GetStatus("cursor")
	if got.Source != "hook" {
		t.Fatalf("expected forced source=hook, got %q", got.Source)
	}
	if !utf8.ValidString(got.Detail) || len([]rune(got.Detail)) != 120 {
		t.Fatalf("expected valid UTF-8 truncated to 120 runes, valid=%v runes=%d", utf8.ValidString(got.Detail), len([]rune(got.Detail)))
	}

	// 5. Generic notification does NOT hijack to waiting_approval; permission notification DOES.
	snapInfo := ParseHookPayload("claude-code", []byte(`{"hook_event_name":"Notification","message":"Build succeeded"}`))
	if snapInfo.Status == StatusWaitingApproval {
		t.Fatalf("generic info notification must not map to waiting_approval, got %+v", snapInfo)
	}
	snapPerm := ParseHookPayload("claude-code", []byte(`{"hook_event_name":"Notification","message":"Permission needed to run Bash"}`))
	if snapPerm.Status != StatusWaitingApproval {
		t.Fatalf("permission notification should map to waiting_approval, got %+v", snapPerm)
	}
}

func TestHookInstallerHardeningSymlinkPermMatcherAndBackups(t *testing.T) {
	home := t.TempDir()
	port := "17865"
	installer, err := NewHookInstaller(home, func() string { return "http://127.0.0.1:" + port })
	if err != nil {
		t.Fatalf("NewHookInstaller: %v", err)
	}

	// 1. Symlink preservation, 0600 permission preservation, >53-bit integer preservation,
	//    and shared matcher preservation during UninstallHook.
	realDir := filepath.Join(home, "dotfiles")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatalf("mkdir dotfiles: %v", err)
	}
	realSettings := filepath.Join(realDir, "claude-settings.json")
	seed := `{
  "bigId": 9007199254740993,
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "",
        "hooks": [
          {"type": "command", "command": "echo sibling-user-hook"},
          {"type": "http", "url": "http://127.0.0.1:17865/v1/hook/claude-code", "async": true}
        ]
      }
    ]
  }
}`
	if err := os.WriteFile(realSettings, []byte(seed), 0o600); err != nil {
		t.Fatalf("write realSettings: %v", err)
	}
	claudePath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o700); err != nil {
		t.Fatalf("mkdir .claude: %v", err)
	}
	if err := os.Symlink(realSettings, claudePath); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	// Run 7 rapid installs to test backup cap (<=5 retained) & symlink/perm preservation.
	for i := 0; i < 7; i++ {
		if _, err := installer.InstallHook("claude-code"); err != nil {
			t.Fatalf("InstallHook #%d: %v", i, err)
		}
	}

	// Symlink must still be a symlink!
	linfo, err := os.Lstat(claudePath)
	if err != nil || linfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected symlink preserved at %s, got mode=%v err=%v", claudePath, linfo.Mode(), err)
	}
	// Target file must still be 0600 (never downgraded to 0644)!
	rinfo, err := os.Stat(realSettings)
	if err != nil || rinfo.Mode().Perm() != 0o600 {
		t.Fatalf("expected target file perm 0600 preserved, got %v err=%v", rinfo.Mode().Perm(), err)
	}
	// >53-bit integer must remain exact!
	rawReal, _ := os.ReadFile(realSettings)
	if !strings.Contains(string(rawReal), "9007199254740993") {
		t.Fatalf("64-bit integer precision lost in settings.json: %s", string(rawReal))
	}
	// Backup count must be capped at maxHookBackupsKept (5).
	entries, _ := os.ReadDir(realDir)
	bakCount := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".bak") {
			bakCount++
		}
	}
	if bakCount > maxHookBackupsKept {
		t.Fatalf("expected at most %d backups retained, got %d", maxHookBackupsKept, bakCount)
	}

	// CheckHooks must reflect port changes (17865 installed -> change port to 17866 -> false!).
	port = "17866"
	for _, st := range installer.CheckHooks() {
		if st.TargetID == "claude-code" && st.Installed {
			t.Fatalf("expected CheckHooks=false when hook server port changed to 17866")
		}
	}
	port = "17865"

	// UninstallHook must keep sibling-user-hook inside the shared matcher!
	if _, err := installer.UninstallHook("claude-code"); err != nil {
		t.Fatalf("UninstallHook: %v", err)
	}
	rawAfter, _ := os.ReadFile(realSettings)
	if !strings.Contains(string(rawAfter), "sibling-user-hook") {
		t.Fatalf("UninstallHook deleted sibling user hook in shared matcher: %s", string(rawAfter))
	}
	if strings.Contains(string(rawAfter), "/v1/hook/claude-code") {
		t.Fatalf("vibe-key hook still present after uninstall")
	}

	// Antigravity install includes PermissionRequest!
	if _, err := installer.InstallHook("antigravity"); err != nil {
		t.Fatalf("InstallHook(antigravity): %v", err)
	}
	agRaw, _ := os.ReadFile(filepath.Join(home, ".gemini", "config", "hooks.json"))
	if !strings.Contains(string(agRaw), "PermissionRequest") {
		t.Fatalf("expected Antigravity hooks to include PermissionRequest")
	}

	// Non-map root["hooks"] must be refused (not clobbered).
	cursorPath := filepath.Join(home, ".cursor", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(cursorPath), 0o700); err != nil {
		t.Fatalf("mkdir .cursor: %v", err)
	}
	if err := os.WriteFile(cursorPath, []byte(`{"hooks":["not-a-map"]}`), 0o600); err != nil {
		t.Fatalf("write bad cursor hooks: %v", err)
	}
	if _, err := installer.InstallHook("cursor"); err == nil {
		t.Fatalf("expected error refusing to clobber non-map hooks field")
	}
}

func TestTargetManagerSyncCustomProfilesDecayAndStartStop(t *testing.T) {
	store, err := config.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	mock := macos.NewMockExecutor()
	mgr := NewTargetManager(store, mock)
	now := time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)
	mgr.nowFn = func() time.Time { return now }
	mgr.errorDecay = 30 * time.Second
	mgr.offlineGrace = 5 * time.Second
	mgr.RegisterBuiltinPresets()

	// Save two custom profiles, lock onto custom-a, then remove custom-a from disk and SyncCustomProfiles.
	if _, err := mgr.SaveCustomProfile(config.ProfileSpec{ID: "custom-a", Name: "Custom A"}); err != nil {
		t.Fatalf("SaveCustomProfile A: %v", err)
	}
	if _, err := mgr.SaveCustomProfile(config.ProfileSpec{ID: "custom-b", Name: "Custom B"}); err != nil {
		t.Fatalf("SaveCustomProfile B: %v", err)
	}
	if err := mgr.SetLockedTarget("custom-a"); err != nil {
		t.Fatalf("SetLockedTarget: %v", err)
	}
	if err := store.DeleteProfile("custom-a"); err != nil {
		t.Fatalf("store.DeleteProfile: %v", err)
	}
	if err := mgr.SyncCustomProfiles(); err != nil {
		t.Fatalf("SyncCustomProfiles: %v", err)
	}
	if mgr.HasTarget("custom-a") {
		t.Fatalf("expected disk-deleted custom-a pruned by SyncCustomProfiles")
	}
	if !mgr.HasTarget("custom-b") {
		t.Fatalf("expected custom-b preserved by SyncCustomProfiles")
	}
	if mgr.ActiveTargetID() == "custom-a" || mgr.ActiveTargetID() == "" {
		t.Fatalf("expected active target cleanly reset via pickInitialTargetLocked, got %q", mgr.ActiveTargetID())
	}

	// StatusError decays after errorDecay.
	mock.Running["com.todesktop.230313mzl4w4u92"] = true
	mgr.UpdateStatus(StatusSnapshot{TargetID: "cursor", Status: StatusError, Source: "hook", UpdatedAt: now})
	now = now.Add(35 * time.Second)
	mgr.PollOnce(context.Background())
	if got := mgr.GetStatus("cursor").Status; got != StatusIdle {
		t.Fatalf("expected StatusError to decay to idle while running, got %q", got)
	}

	// !running transitions push StatusRunning to StatusOffline after offlineGrace.
	delete(mock.Running, "com.todesktop.230313mzl4w4u92")
	mgr.UpdateStatus(StatusSnapshot{TargetID: "cursor", Status: StatusRunning, Source: "hook", UpdatedAt: now})
	now = now.Add(6 * time.Second)
	mgr.PollOnce(context.Background())
	if got := mgr.GetStatus("cursor").Status; got != StatusOffline {
		t.Fatalf("expected StatusRunning to transition to offline promptly when app exits, got %q", got)
	}

	// Repeated Start/Stop cycles never panic.
	for i := 0; i < 5; i++ {
		mgr.Start(context.Background(), 50*time.Millisecond)
		mgr.Stop()
	}
}

func TestT3CodeProbeNoNegativeCacheOnSQLiteBusy(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "statev2.sqlite")
	if err := os.WriteFile(dbPath, []byte("v1"), 0o644); err != nil {
		t.Fatalf("write fake db: %v", err)
	}
	calls := 0
	cache := newT3CodeProbeCache(dbPath, "127.0.0.1:3773")
	cache.tcpProbeFn = func(_ context.Context, _ string, _ time.Duration) bool { return true }
	cache.queryFn = func(_ context.Context, _ string) (StatusSnapshot, bool, bool) {
		calls++
		if calls == 1 {
			return StatusSnapshot{}, false, true // transient SQLITE_BUSY
		}
		return StatusSnapshot{TargetID: "t3-code", Status: StatusRunning, Source: "sqlite", UpdatedAt: time.Now()}, true, false
	}

	// Poll 1 hits transient SQLITE_BUSY -> must NOT negative-cache!
	snap1, _ := cache.probe(context.Background(), true)
	if snap1.Status != StatusIdle {
		t.Fatalf("expected fallback idle on transient busy, got %+v", snap1)
	}
	// Poll 2 on UNCHANGED file must retry and succeed!
	snap2, _ := cache.probe(context.Background(), true)
	if snap2.Status != StatusRunning || calls != 2 {
		t.Fatalf("expected retry after transient busy to return running (calls=%d), got %+v", calls, snap2)
	}
}

func TestMergeMatcherHooksDeduplicatesLegacyDuplicates(t *testing.T) {
	home := t.TempDir()
	installer, err := NewHookInstaller(home, func() string { return "http://127.0.0.1:17865" })
	if err != nil {
		t.Fatalf("NewHookInstaller: %v", err)
	}
	claudePath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o700); err != nil {
		t.Fatalf("mkdir .claude: %v", err)
	}
	// Seed 3 duplicate Vibe Key entries across shared & separate matchers alongside a user hook.
	seed := `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "",
        "hooks": [
          {"type": "command", "command": "echo keep-user-hook"},
          {"type": "http", "url": "http://127.0.0.1:17860/v1/hook/claude-code", "async": true},
          {"type": "http", "url": "http://127.0.0.1:17861/v1/hook/claude-code", "async": true}
        ]
      },
      {
        "matcher": "*",
        "hooks": [
          {"type": "http", "url": "http://127.0.0.1:17862/v1/hook/claude-code", "async": true}
        ]
      }
    ]
  }
}`
	if err := os.WriteFile(claudePath, []byte(seed), 0o600); err != nil {
		t.Fatalf("seed settings: %v", err)
	}

	if _, err := installer.InstallHook("claude-code"); err != nil {
		t.Fatalf("InstallHook: %v", err)
	}
	raw, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	preList := parsed["hooks"].(map[string]any)["PreToolUse"].([]any)
	if len(preList) != 1 {
		t.Fatalf("expected second duplicate-only matcher pruned so 1 matcher remains, got %d: %s", len(preList), string(raw))
	}
	inner := preList[0].(map[string]any)["hooks"].([]any)
	if len(inner) != 2 {
		t.Fatalf("expected exactly 2 inner hooks (1 user + 1 updated vibe-key), got %d: %s", len(inner), string(raw))
	}
	if !strings.Contains(string(raw), "keep-user-hook") || !strings.Contains(string(raw), "http://127.0.0.1:17865/v1/hook/claude-code") {
		t.Fatalf("expected user hook preserved and updated port URL written: %s", string(raw))
	}
	if strings.Contains(string(raw), "17860") || strings.Contains(string(raw), "17861") || strings.Contains(string(raw), "17862") {
		t.Fatalf("legacy duplicate URLs still present: %s", string(raw))
	}
}

func TestTargetManagerDisabledTargetsAndLastNonTargetApp(t *testing.T) {
	mock := macos.NewMockExecutor()
	mock.Running["com.todesktop.230313mzl4w4u92"] = true // Cursor running
	mock.Running["dev.zed.Zed"] = true                   // Zed running
	mgr := NewTargetManager(nil, mock)
	mgr.RegisterBuiltinPresets()
	mgr.PollOnce(context.Background())

	// Auto-follow switches to Cursor when Cursor is frontmost.
	mgr.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"})
	if got := mgr.ActiveTargetID(); got != "cursor" {
		t.Fatalf("expected active target cursor, got %q", got)
	}

	// Passive tracking records non-target Chrome and ignores Keymote.
	mgr.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"})
	mgr.HandleFrontmostApp(macos.FrontmostApp{BundleID: "dev.keymote.app", Name: "Keymote"})
	if last := mgr.LastNonTargetApp(); last.BundleID != "com.google.Chrome" {
		t.Fatalf("expected LastNonTargetApp=Chrome (ignoring Keymote), got %+v", last)
	}

	// Disabling active target cursor falls back cleanly to running enabled target (zed).
	if err := mgr.SetTargetEnabled("cursor", false); err != nil {
		t.Fatalf("SetTargetEnabled(cursor, false): %v", err)
	}
	if mgr.IsTargetEnabled("cursor") {
		t.Fatalf("expected cursor disabled")
	}
	if got := mgr.ActiveTargetID(); got != "zed" {
		t.Fatalf("expected fallback to running enabled target zed, got %q", got)
	}

	// Auto-follow MUST skip disabled cursor even when Cursor becomes frontmost.
	mgr.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"})
	if got := mgr.ActiveTargetID(); got != "zed" {
		t.Fatalf("expected auto-follow to skip disabled cursor and keep zed, got %q", got)
	}

	// Locking a disabled target returns a friendly error.
	if err := mgr.SetLockedTarget("cursor"); err == nil {
		t.Fatalf("expected SetLockedTarget(cursor) to fail while cursor is disabled")
	}

	// CycleTarget skips disabled cursor across a full cycle.
	for i := 0; i < 10; i++ {
		next, err := mgr.CycleTarget(1)
		if err != nil {
			t.Fatalf("CycleTarget: %v", err)
		}
		if next == "cursor" {
			t.Fatalf("CycleTarget must skip disabled target cursor")
		}
	}

	// ListTargets reflects Enabled=false for cursor and Enabled=true for zed.
	var sawCursor, sawZed bool
	for _, info := range mgr.ListTargets(context.Background()) {
		if info.ID == "cursor" {
			sawCursor = true
			if info.Enabled {
				t.Fatalf("expected cursor Enabled=false in ListTargets")
			}
		}
		if info.ID == "zed" {
			sawZed = true
			if !info.Enabled {
				t.Fatalf("expected zed Enabled=true in ListTargets")
			}
		}
	}
	if !sawCursor || !sawZed {
		t.Fatalf("expected cursor and zed in ListTargets")
	}
}

func TestBuiltinShortcutsPrevNextSessionAndScrollSteps(t *testing.T) {
	ctx := context.Background()
	mock := macos.NewMockExecutor()
	mock.Running["claude"] = true
	mock.Running["opencode"] = true
	mgr := NewTargetManager(nil, mock)
	mgr.RegisterBuiltinPresets()

	// Verify updated shortcuts on Cursor, Windsurf, and Zed.
	checkActionKeys := func(targetID string, action ActionID, want []string) {
		t.Helper()
		a, ok := mgr.Get(targetID)
		if !ok {
			t.Fatalf("missing target %q", targetID)
		}
		pp, ok := a.(ProfileProvider)
		if !ok {
			t.Fatalf("target %q does not implement ProfileProvider", targetID)
		}
		spec := pp.ProfileSpec()
		act, exists := spec.Actions[string(action)]
		if !exists {
			t.Fatalf("target %q missing action %q", targetID, action)
		}
		if len(act.Keys) != len(want) {
			t.Fatalf("target %q %s keys = %v, want %v", targetID, action, act.Keys, want)
		}
		for i := range want {
			if act.Keys[i] != want[i] {
				t.Fatalf("target %q %s key[%d] = %q, want %q", targetID, action, i, act.Keys[i], want[i])
			}
		}
	}

	checkActionKeys("workbuddy", ActionVoiceToggle, []string{"cmd", "d"})
	checkActionKeys("workbuddy", ActionSend, []string{"return"})
	checkActionKeys("workbuddy", ActionApprove, []string{"return"})
	checkActionKeys("workbuddy", ActionReject, []string{"escape"})
	checkActionKeys("workbuddy", ActionStop, []string{"escape"})
	checkActionKeys("workbuddy", ActionNewChat, []string{"cmd", "n"})
	checkActionKeys("workbuddy", ActionPrevSession, []string{"cmd", "["})
	checkActionKeys("workbuddy", ActionNextSession, []string{"cmd", "]"})
	checkActionKeys("workbuddy", ActionQuickSwitcher, []string{"cmd", "k"})
	checkActionKeys("workbuddy", ActionToggleSidebar, []string{"cmd", "b"})
	checkActionKeys("workbuddy", ActionToggleDiff, []string{"cmd", "shift", "b"})
	checkActionKeys("t3-code", ActionPrevSession, []string{"ctrl", "shift", "tab"})
	checkActionKeys("t3-code", ActionNextSession, []string{"ctrl", "tab"})
	checkActionKeys("t3-code", ActionToggleMode, []string{"cmd", "shift", "a"})
	checkActionKeys("cursor", ActionNewChat, []string{"cmd", "shift", "l"})
	checkActionKeys("cursor", ActionPrevSession, []string{"cmd", "["})
	checkActionKeys("cursor", ActionNextSession, []string{"cmd", "]"})
	checkActionKeys("cursor", ActionToggleMode, []string{"cmd", "."})
	checkActionKeys("cursor", ActionQuickSwitcher, []string{"cmd", "opt", "'"})
	checkActionKeys("windsurf", ActionSend, []string{"return"})
	checkActionKeys("windsurf", ActionNewChat, []string{"cmd", "shift", "l"})
	checkActionKeys("zed", ActionFocusInput, []string{"cmd", "\\"})
	checkActionKeys("zed", ActionQuickSwitcher, []string{"cmd", "\\"})

	// Every built-in declarative preset must execute prev_session and next_session without errors.
	for _, id := range []string{"workbuddy", "claude-desktop", "t3-code", "claude-code", "cursor", "windsurf", "zed", "opencode"} {
		a, ok := mgr.Get(id)
		if !ok {
			t.Fatalf("missing builtin target %q", id)
		}
		for _, act := range []ActionID{ActionPrevSession, ActionNextSession} {
			if err := a.ExecuteAction(ctx, act, nil); err != nil {
				t.Fatalf("target %q failed %s: %v", id, act, err)
			}
		}
	}

	// Custom profile with empty Actions falls back cleanly for prev_session/next_session.
	custom := NewProfileAdapter(config.ProfileSpec{
		Version: 1,
		ID:      "custom-editor",
		Name:    "Custom Editor",
		Match:   config.MatchRule{BundleIDs: []string{"com.example.editor"}},
		Actions: map[string]config.ActionSpec{"focus": {Type: "activate"}},
	}, "custom", AdapterCaps{}, mock)
	for _, act := range []ActionID{ActionPrevSession, ActionNextSession} {
		if err := custom.ExecuteAction(ctx, act, nil); err != nil {
			t.Fatalf("custom fallback failed %s: %v", act, err)
		}
	}

	// Scroll step batching multiplies DeltaY and honors skipActivate=true.
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.apple.Safari", Name: "Safari"}
	mock.ResetCalls()
	cursor, _ := mgr.Get("cursor")
	if err := cursor.ExecuteAction(ctx, ActionScrollDown, map[string]any{"steps": 4, "skipActivate": true}); err != nil {
		t.Fatalf("cursor scroll with steps: %v", err)
	}
	var scrollDelta int
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("expected skipActivate=true to skip ActivateApp on scroll, got %+v", mock.RecordedCalls())
		}
		if c.Method == "SendScroll" && len(c.Args) > 0 {
			if d, ok := c.Args[0].(int); ok {
				scrollDelta = d
			}
		}
	}
	if scrollDelta != -16 {
		t.Fatalf("expected batched scroll delta -16 (-4 * 4), got %d", scrollDelta)
	}
}

func TestPhase2BugFixesHookAliasDisabledFrontmostAndFocusInputSkipActivate(t *testing.T) {
	ctx := context.Background()
	mock := macos.NewMockExecutor()
	mgr := NewTargetManager(nil, mock)
	mgr.RegisterBuiltinPresets()

	// Bug #3: /hook/<targetID> alias works identically to /v1/hook/<targetID>.
	srv := NewHookServer(17865, mgr.UpdateStatus).WithTargetValidator(mgr.HasTarget)
	req := httptest.NewRequest(http.MethodPost, "/hook/cursor", bytes.NewBufferString(`{"status":"waiting_approval","detail":"allow bash"}`))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /hook/cursor alias, got %d body=%s", rec.Code, rec.Body.String())
	}
	if st := mgr.GetStatus("cursor"); st.Status != StatusWaitingApproval || st.Source != "hook" {
		t.Fatalf("expected waiting_approval from /hook/cursor alias, got %+v", st)
	}

	// Bug #4: IsFrontmostDisabledTarget returns (name, true) only for explicitly disabled registered targets.
	cursorFront := macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"}
	chromeFront := macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"}
	if name, disabled := mgr.IsFrontmostDisabledTarget(cursorFront); disabled || name != "" {
		t.Fatalf("enabled Cursor must not be reported disabled, got (%q, %v)", name, disabled)
	}
	if err := mgr.SetTargetEnabled("cursor", false); err != nil {
		t.Fatalf("SetTargetEnabled(cursor, false): %v", err)
	}
	if name, disabled := mgr.IsFrontmostDisabledTarget(cursorFront); !disabled || name != "Cursor" {
		t.Fatalf("disabled Cursor must be detected, got (%q, %v)", name, disabled)
	}
	if name, disabled := mgr.IsFrontmostDisabledTarget(chromeFront); disabled || name != "" {
		t.Fatalf("non-target Chrome must not be reported disabled, got (%q, %v)", name, disabled)
	}

	// Bug #10: ProfileAdapter ActionFocusInput honors skipActivate=true without calling ActivateApp.
	if err := mgr.SetTargetEnabled("cursor", true); err != nil {
		t.Fatalf("SetTargetEnabled(cursor, true): %v", err)
	}
	cursor, _ := mgr.Get("cursor")
	mock.Frontmost = chromeFront
	mock.ResetCalls()
	if err := cursor.ExecuteAction(ctx, ActionFocusInput, map[string]any{"skipActivate": true}); err != nil {
		t.Fatalf("ActionFocusInput with skipActivate: %v", err)
	}
	foundFocus := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("ActionFocusInput with skipActivate=true must NOT call ActivateApp; calls=%+v", mock.RecordedCalls())
		}
		if c.Method == "FocusInputBox" {
			foundFocus = true
		}
	}
	if !foundFocus {
		t.Fatalf("expected FocusInputBox call, got %+v", mock.RecordedCalls())
	}
}

func TestWorkBuddyBuiltinProfileMetadataCycleAndHook(t *testing.T) {
	ctx := context.Background()
	mock := macos.NewMockExecutor()
	mgr := NewTargetManager(nil, mock)
	mgr.RegisterBuiltinPresets()

	// 1. WorkBuddy is registered first in BuiltinProfileSpecs (Slot #3 overall after Antigravity & Codex).
	specs := BuiltinProfileSpecs()
	if len(specs) != 8 || specs[0].ID != "workbuddy" {
		t.Fatalf("expected BuiltinProfileSpecs()[0] == workbuddy (len=8), got len=%d id=%q", len(specs), specs[0].ID)
	}
	wb, ok := mgr.Get("workbuddy")
	if !ok {
		t.Fatalf("missing workbuddy adapter")
	}
	if wb.Name() != "WorkBuddy" || wb.Kind() != "builtin" || wb.AccentColor() != "#2563EB" {
		t.Fatalf("unexpected workbuddy metadata: name=%q kind=%q color=%q", wb.Name(), wb.Kind(), wb.AccentColor())
	}
	if !wb.Capabilities().BuiltinDictation {
		t.Fatalf("expected workbuddy Capabilities().BuiltinDictation=true")
	}
	rule := wb.MatchRule()
	if len(rule.BundleIDs) != 1 || rule.BundleIDs[0] != "com.tencent.workbuddy.mac" {
		t.Fatalf("unexpected workbuddy BundleIDs: %v", rule.BundleIDs)
	}
	if len(rule.ProcessNames) != 1 || rule.ProcessNames[0] != "WorkBuddy" {
		t.Fatalf("unexpected workbuddy ProcessNames (must never include Electron): %v", rule.ProcessNames)
	}
	spec := wb.(ProfileProvider).ProfileSpec()
	if spec.Status.Source != "process" || spec.Status.HookEndpoint != "/v1/hook/workbuddy" || spec.Status.IdleTimeoutSec != 300 {
		t.Fatalf("unexpected workbuddy Status config: %+v", spec.Status)
	}
	if spec.Actions["dictation"].Type != "dictation" {
		t.Fatalf("expected workbuddy dictation action type=dictation, got %+v", spec.Actions["dictation"])
	}

	// 2. Auto-follow matches com.tencent.workbuddy.mac & WorkBuddy, and never hijacks generic Electron apps.
	if active := mgr.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.tencent.workbuddy.mac", Name: "WorkBuddy"}); active != "workbuddy" {
		t.Fatalf("expected auto-follow to match workbuddy, got %q", active)
	}
	if active := mgr.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"}); active != "cursor" {
		t.Fatalf("expected auto-follow to switch to cursor, got %q", active)
	}
	genericElectron := macos.FrontmostApp{BundleID: "com.example.other-electron", Name: "Electron"}
	if matched := mgr.MatchFrontmostTarget(genericElectron); matched != nil {
		t.Fatalf("generic Electron app must NOT match any target, got %q", matched.ID())
	}
	if active := mgr.HandleFrontmostApp(genericElectron); active != "cursor" {
		t.Fatalf("generic Electron app must keep sticky cursor (not match workbuddy), got %q", active)
	}

	// 3. CycleTarget order: workbuddy -> claude-desktop -> t3-code, and reverse claude-desktop -> workbuddy.
	if err := mgr.SetLockedTarget("workbuddy"); err != nil {
		t.Fatalf("SetLockedTarget(workbuddy): %v", err)
	}
	if next, err := mgr.CycleTarget(1); err != nil || next != "claude-desktop" {
		t.Fatalf("CycleTarget(+1) from workbuddy = %q (err=%v), want claude-desktop", next, err)
	}
	if prev, err := mgr.CycleTarget(-1); err != nil || prev != "workbuddy" {
		t.Fatalf("CycleTarget(-1) from claude-desktop = %q (err=%v), want workbuddy", prev, err)
	}

	// 4. Priority selection prefers running WorkBuddy over lower-priority GUI targets.
	mock.Running["com.tencent.workbuddy.mac"] = true
	mock.Running["com.t3tools.t3code"] = true
	mgr2 := NewTargetManager(nil, mock)
	mgr2.RegisterBuiltinPresets()
	mgr2.PollOnce(ctx)
	if got := mgr2.ActiveTargetID(); got != "workbuddy" {
		t.Fatalf("expected guiTargetPriority to prefer running workbuddy over t3-code, got %q", got)
	}

	// 5. Hook server accepts /v1/hook/workbuddy cleanly.
	srv := NewHookServer(17865, mgr.UpdateStatus).WithTargetValidator(mgr.HasTarget)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/hook/workbuddy", bytes.NewBufferString(`{"status":"running","detail":"WorkBuddy active"}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /v1/hook/workbuddy, got %d", rec.Code)
	}
	if st := mgr.GetStatus("workbuddy"); st.Status != StatusRunning || st.Source != "hook" {
		t.Fatalf("unexpected status after /v1/hook/workbuddy: %+v", st)
	}
}
