package engine

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/macos"
	"keymote/internal/targets"
)

func setupTestEngine(t *testing.T) (*ActionEngine, *targets.TargetManager, *macos.MockExecutor) {
	t.Helper()
	store, err := config.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := config.DefaultConfig()
	mockExec := macos.NewMockExecutor()
	mockExec.Running["com.google.antigravity"] = true
	mockExec.Running["com.openai.codex"] = true

	mgr := targets.NewTargetManager(store, mockExec)
	mgr.Register(NewAntigravityAdapter(mockExec, &AntigravityOptions{
		BrainDir:        t.TempDir(),
		ActivationDelay: 0,
	}))
	mgr.Register(NewCodexAdapter(mockExec, &CodexOptions{
		SessionsDir:     t.TempDir(),
		BridgeURL:       "-", // disable live loopback probe in unit tests
		ActivationDelay: 0,
	}))
	mgr.RegisterBuiltinPresets()
	mgr.ApplyConfig(cfg)

	eng := NewActionEngine(cfg, store, mgr, mockExec)
	eng.pttActivateWait = 0
	return eng, mgr, mockExec
}

func TestResolveSmartActionAllStatuses(t *testing.T) {
	statuses := []struct {
		status      targets.AgentStatus
		wantConfirm targets.ActionID
		wantCancel  targets.ActionID
	}{
		{targets.StatusWaitingApproval, targets.ActionApprove, targets.ActionReject},
		{targets.StatusRunning, targets.ActionSend, targets.ActionStop},
		{targets.StatusIdle, targets.ActionSend, targets.ActionStop},
		{targets.StatusDone, targets.ActionSend, targets.ActionStop},
		{targets.StatusError, targets.ActionSend, targets.ActionStop},
		{targets.StatusOffline, targets.ActionSend, targets.ActionStop},
	}

	for _, tc := range statuses {
		if got := ResolveSmartAction(targets.ActionSmartConfirm, tc.status); got != tc.wantConfirm {
			t.Errorf("smart_confirm(%s) = %s, want %s", tc.status, got, tc.wantConfirm)
		}
		if got := ResolveSmartAction(targets.ActionSmartCancel, tc.status); got != tc.wantCancel {
			t.Errorf("smart_cancel(%s) = %s, want %s", tc.status, got, tc.wantCancel)
		}
	}
}

func TestActionEngineAllLayersAndContextSmartDispatch(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)

	// Start with Antigravity frontmost so shortcuts skip ActivateApp.
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	mgr.HandleFrontmostApp(mock.Frontmost)

	// Raw down/up edges on regular tap_hold keys (Key 2) should be ignored by ActionEngine.
	if got := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDown}); got != nil {
		t.Fatalf("expected nil for raw GestureDown on tap_hold key2, got %+v", got)
	}

	// Switch Layer 0 Key 1 temporarily to tap_hold -> short press dispatches Antigravity native voice Ctrl+M.
	layers := eng.Layers()
	layers[0].Keys[0].Mode = config.KeyModeTapHold
	if err := eng.UpdateLayers(layers); err != nil {
		t.Fatalf("UpdateLayers: %v", err)
	}
	entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress, Simulated: true})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionVoiceToggle {
		t.Fatalf("Layer 0 Key1 tap_hold short failed: %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"ctrl", "m"})

	// Layer 0 Key 2 short press while waiting_approval -> Approve (opt+return).
	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusWaitingApproval, Source: "hook"})
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionApprove {
		t.Fatalf("expected approve while waiting_approval, got %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"opt", "return"})

	// Layer 0 Key 2 double press while waiting_approval -> Reject (escape).
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDoublePress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionReject {
		t.Fatalf("expected reject while waiting_approval, got %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"escape"})

	// Layer 0 Key 2 double press while running -> Stop (escape).
	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusRunning, Source: "hook"})
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDoublePress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionStop {
		t.Fatalf("expected stop while running, got %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"escape"})

	// Layer 0 Key 2 double press while idle -> Stop (escape, NOT new_chat!).
	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusIdle, Source: "hook"})
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDoublePress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionStop {
		t.Fatalf("expected stop while idle on K2 double-tap cancel, got %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"escape"})

	// Layer 0 Key 2 long press -> NewChat (cmd+n).
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureLongPress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionNewChat {
		t.Fatalf("expected new_chat on K2 long press, got %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"cmd", "n"})

	// Layer 0 Knob CW -> ScrollDown (-3).
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionScrollDown {
		t.Fatalf("expected scroll_down, got %+v", entry)
	}

	// Layer 0 Key 3 short press -> Switch to Layer 1 (会话切换) with rotary mode summary!
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureShortPress})
	if entry == nil || !entry.OK || eng.ActiveLayer() != 1 || !strings.Contains(entry.Message, "会话切换") || !strings.Contains(entry.Message, "旋转旋钮切上下会话") {
		t.Fatalf("expected layer 1 session mode switch message, got layer=%d entry=%+v", eng.ActiveLayer(), entry)
	}

	// Layer 1 Knob CW / CCW -> NextSession / PrevSession.
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionNextSession {
		t.Fatalf("expected next_session on Layer 1 Knob CW, got %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"opt", "down"})
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCCW, Gesture: au05.GestureRotateCCW})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionPrevSession {
		t.Fatalf("expected prev_session on Layer 1 Knob CCW, got %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"opt", "up"})

	// Layer 1 Key 3 short press -> Switch to Layer 2 (应用切换).
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureShortPress})
	if entry == nil || !entry.OK || eng.ActiveLayer() != 2 || !strings.Contains(entry.Message, "应用切换") {
		t.Fatalf("expected layer 2 app mode, got layer=%d entry=%+v", eng.ActiveLayer(), entry)
	}

	// Layer 2 Knob CW -> CycleTarget (switches and locks next enabled target).
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionCycleTarget || mgr.RoutingMode() != config.RoutingLocked {
		t.Fatalf("expected cycle_target on Layer 2 Knob CW, got %+v", entry)
	}

	// Layer 2 Key 3 short press wraps back to Layer 0 (对话滚动).
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureShortPress})
	if entry == nil || !entry.OK || eng.ActiveLayer() != 0 || !strings.Contains(entry.Message, "对话滚动") {
		t.Fatalf("expected wrap to layer 0, got layer=%d entry=%+v", eng.ActiveLayer(), entry)
	}
}

func TestActionEnginePushToTalkHoldReleaseAndSuppression(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)

	// Opt into AutoJumpOnKey to verify legacy auto-activate -> FocusInputBox -> HoldKeyDown flow.
	eng.SyncAutoJumpOnKey(true)
	// Default Layer 0 Key 1 is push_to_talk with Right Option.
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"}
	_ = mgr.SetLockedTarget("antigravity")

	var pttStates []bool
	eng.SetPTTStateCallback(func(active bool) {
		pttStates = append(pttStates, active)
	})

	// 1. Key 1 Down -> activates Antigravity, calls FocusInputBox, calls HoldKeyDown(["right_opt"]).
	start := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if start == nil || !start.OK || start.ActionID != targets.ActionPushToTalk || start.Gesture != "ptt_start" {
		t.Fatalf("PTT start failed: %+v", start)
	}
	if !eng.PTTActive() {
		t.Fatalf("expected PTTActive() == true")
	}
	if !strings.Contains(start.Message, "right_opt") || !strings.Contains(start.Message, "ax_focused") {
		t.Fatalf("expected right_opt & focus tier in message, got %q", start.Message)
	}

	// 2. Long hold (>=450ms): GestureLongPress fired by au05.GestureRecognizer MUST be suppressed!
	if suppressed := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureLongPress}); suppressed != nil {
		t.Fatalf("expected long_press to be suppressed during PTT, got %+v", suppressed)
	}

	// 3. Key 1 Up -> releases Right Option via HoldKeyUp.
	stop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if stop == nil || !stop.OK || stop.Gesture != "ptt_stop" {
		t.Fatalf("PTT stop failed: %+v", stop)
	}
	if eng.PTTActive() {
		t.Fatalf("expected PTTActive() == false after release")
	}

	// 4. Short hold (<450ms): Down -> Up -> trailing GestureShortPress MUST be suppressed!
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if suppressed := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress}); suppressed != nil {
		t.Fatalf("expected trailing short_press to be suppressed after short PTT hold, got %+v", suppressed)
	}

	// Verify call sequence: ActivateApp -> FocusInputBox -> HoldKeyDown -> HoldKeyUp.
	assertMethodOrder(t, mock.RecordedCalls(), "ActivateApp", "FocusInputBox", "HoldKeyDown", "HoldKeyUp")
	if len(pttStates) != 4 || !pttStates[0] || pttStates[1] || !pttStates[2] || pttStates[3] {
		t.Fatalf("expected PTT callbacks [true, false, true, false], got %v", pttStates)
	}
}

func TestActionEnginePTTAutoSendDoubaoSwitchAndSafetyRelease(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)

	// Switch to Cursor (has FocusInputShortcut ["cmd", "l"]), enable AutoSendOnRelease + Doubao Switch + custom trigger.
	if err := mgr.SetLockedTarget("cursor"); err != nil {
		t.Fatalf("SetLockedTarget cursor: %v", err)
	}
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"}

	ptt := eng.PTTConfig()
	ptt.TriggerKeys = []string{"ctrl", "opt", "space"}
	ptt.AutoFocusInput = true
	ptt.AutoSendOnRelease = true
	ptt.AutoSendDelayMs = 1 // fast for test
	ptt.SwitchInputSource = true
	ptt.InputSourceID = config.DefaultDoubaoSourceID
	if err := eng.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}

	// Start & release PTT -> should select Doubao IME, focus Cursor via shortcut hint, hold custom combo, release, then Send Return.
	start := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown, Simulated: true})
	if start == nil || !start.OK || !strings.Contains(start.Message, "聚焦:shortcut") || !strings.Contains(start.Message, config.DefaultDoubaoSourceID) {
		t.Fatalf("unexpected PTT start entry: %+v", start)
	}
	stop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp, Simulated: true})
	if stop == nil || !stop.OK || !strings.Contains(stop.Message, "自动发送") {
		t.Fatalf("expected auto-send message on PTT stop, got %+v", stop)
	}
	// Wait briefly for the cancellable 1ms AutoSend timer to fire.
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		found := false
		for _, c := range mock.RecordedCalls() {
			if c.Method == "SendShortcut" {
				found = true
				break
			}
		}
		if found {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	assertMethodOrder(t, mock.RecordedCalls(), "FocusInputBox", "SelectInputSource", "HoldKeyDown", "HoldKeyUp", "SendShortcut")
	assertLastShortcut(t, mock, []string{"return"})

	// Test safety ReleaseActivePTT (e.g. on layer change or device disconnect).
	mock.ResetCalls()
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if !eng.PTTActive() {
		t.Fatalf("expected PTT active before safety release")
	}
	// Switching layer must automatically release held key!
	if err := eng.SetActiveLayer(1); err != nil {
		t.Fatalf("SetActiveLayer: %v", err)
	}
	if eng.PTTActive() {
		t.Fatalf("expected SetActiveLayer to release active PTT")
	}
	assertMethodOrder(t, mock.RecordedCalls(), "HoldKeyDown", "HoldKeyUp")

	// Calling ReleaseActivePTT again is idempotent (no duplicate HoldKeyUp).
	before := len(mock.RecordedCalls())
	eng.ReleaseActivePTT(ctx)
	if len(mock.RecordedCalls()) != before {
		t.Fatalf("expected idempotent ReleaseActivePTT")
	}
}

func TestActionEnginePermissionDegradedAndRingBuffer(t *testing.T) {
	ctx := context.Background()
	eng, _, mock := setupTestEngine(t)

	// Opt into AutoJumpOnKey to verify activation-before-AX-failure path.
	eng.SyncAutoJumpOnKey(true)
	// Revoke Accessibility permission while a non-AI app (Finder) is frontmost.
	mock.Permissions.Accessibility = false
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"}

	// PTT start STILL activates Antigravity first (needs no AX), then fails gracefully with AX hint without sticking.
	pttEntry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if pttEntry == nil || pttEntry.OK || !strings.Contains(pttEntry.Message, "辅助功能") || !strings.Contains(pttEntry.Message, "设置 › 权限") {
		t.Fatalf("expected Accessibility guidance for PTT, got %+v", pttEntry)
	}
	if eng.PTTActive() {
		t.Fatalf("PTT must not remain active when HoldKeyDown fails")
	}
	assertMethodOrder(t, mock.RecordedCalls(), "ActivateApp", "FocusInputBox", "HoldKeyDown")

	// Keystroke on Key 2 also activates Antigravity first, then fails gracefully with actionable Accessibility hint.
	mock.ResetCalls()
	entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if entry == nil || entry.OK {
		t.Fatalf("expected failure without Accessibility, got %+v", entry)
	}
	if !strings.Contains(entry.Message, "辅助功能") || !strings.Contains(entry.Message, "设置 › 权限") {
		t.Fatalf("expected Accessibility guidance message, got %q", entry.Message)
	}
	assertMethodOrder(t, mock.RecordedCalls(), "ActivateApp", "SendShortcut")

	// Focus still succeeds without Accessibility.
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureShortPress})
	if entry == nil || !entry.OK {
		t.Fatalf("expected focus to succeed without Accessibility, got %+v", entry)
	}

	// Verify ring buffer caps at 100 entries.
	for i := 0; i < 120; i++ {
		_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureShortPress})
	}
	acts := eng.Activities()
	if len(acts) != maxActivityEntries {
		t.Fatalf("activity ring buffer len = %d, want %d", len(acts), maxActivityEntries)
	}
}

func TestAntigravityTranscriptStatusParsing(t *testing.T) {
	now := time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		jsonl      string
		age        time.Duration
		wantStatus targets.AgentStatus
		wantOK     bool
	}{
		{
			name:       "waiting approval",
			jsonl:      `{"type":"tool_call","toolCall":{"name":"ask_custom_permission"},"waitingApproval":true}`,
			age:        2 * time.Second,
			wantStatus: targets.StatusWaitingApproval,
			wantOK:     true,
		},
		{
			name:       "running tool",
			jsonl:      `{"type":"PreToolUse","toolCall":{"name":"run_command"}}`,
			age:        5 * time.Second,
			wantStatus: targets.StatusRunning,
			wantOK:     true,
		},
		{
			name:       "done recent",
			jsonl:      `{"hookEventName":"Stop","terminationReason":"NO_TOOL_CALL"}`,
			age:        4 * time.Second,
			wantStatus: targets.StatusDone,
			wantOK:     true,
		},
		{
			name:       "error",
			jsonl:      `{"hookEventName":"Stop","terminationReason":"ERROR","error":"rate limited"}`,
			age:        3 * time.Second,
			wantStatus: targets.StatusError,
			wantOK:     true,
		},
		{
			name:   "stale ignored",
			jsonl:  `{"type":"PreToolUse"}`,
			age:    5 * time.Minute,
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			snap, ok := ParseAntigravityTranscript([]byte(tc.jsonl+"\n"), now.Add(-tc.age), now)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (snap=%+v)", ok, tc.wantOK, snap)
			}
			if ok && snap.Status != tc.wantStatus {
				t.Fatalf("status = %s, want %s", snap.Status, tc.wantStatus)
			}
		})
	}
}

func TestCodexRolloutJSONLAndBridgeParsing(t *testing.T) {
	now := time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC)

	// 1. Rollout JSONL watcher from temp dir.
	sessDir := t.TempDir()
	dayDir := filepath.Join(sessDir, "2026", "12", "25")
	if err := os.MkdirAll(dayDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	rolloutPath := filepath.Join(dayDir, "rollout-001.jsonl")
	content := "{\"type\":\"event_msg\",\"payload\":{\"type\":\"task_started\"}}\n" +
		"{\"type\":\"event_msg\",\"payload\":{\"type\":\"exec_approval_request\",\"command\":\"rm -rf build\"}}\n"
	if err := os.WriteFile(rolloutPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write rollout: %v", err)
	}

	mock := macos.NewMockExecutor()
	mock.Running["com.openai.codex"] = true
	adapter := NewCodexAdapter(mock, &CodexOptions{
		SessionsDir:     sessDir,
		BridgeURL:       "-",
		ActivationDelay: 0,
	})
	snap, err := adapter.GetStatus(context.Background())
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if snap.Status != targets.StatusWaitingApproval || snap.Source != "jsonl" {
		t.Fatalf("expected waiting_approval from jsonl, got %+v", snap)
	}

	// 2. OpenCodexMicro HTTP Bridge probe (in-memory RoundTripper works deterministically in sandbox).
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/health":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
				}, nil
			case "/state":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"status":"idle","tasks":[{"title":"Fix HID","status":"pending_approval"}]}`)),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
		}),
	}

	bridgeAdapter := NewCodexAdapter(mock, &CodexOptions{
		SessionsDir:     t.TempDir(),
		BridgeURL:       "http://127.0.0.1:17373",
		HTTPClient:      client,
		NowFn:           func() time.Time { return now },
		ActivationDelay: 0,
	})
	bsnap, err := bridgeAdapter.GetStatus(context.Background())
	if err != nil {
		t.Fatalf("bridge GetStatus: %v", err)
	}
	if bsnap.Status != targets.StatusWaitingApproval || bsnap.Source != "api" || bsnap.Detail != "Fix HID" {
		t.Fatalf("unexpected bridge snap: %+v", bsnap)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func assertLastShortcut(t *testing.T, mock *macos.MockExecutor, want []string) {
	t.Helper()
	calls := mock.RecordedCalls()
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Method == "SendShortcut" {
			got, _ := calls[i].Args[0].([]string)
			if len(got) != len(want) {
				t.Fatalf("last SendShortcut = %v, want %v", got, want)
			}
			for j := range want {
				if got[j] != want[j] {
					t.Fatalf("last SendShortcut = %v, want %v", got, want)
				}
			}
			return
		}
	}
	t.Fatalf("no SendShortcut call recorded; wanted %v", want)
}

func assertMethodOrder(t *testing.T, calls []macos.RecordedCall, want ...string) {
	t.Helper()
	idx := 0
	for _, c := range calls {
		if idx < len(want) && c.Method == want[idx] {
			idx++
		}
	}
	if idx != len(want) {
		var got []string
		for _, c := range calls {
			got = append(got, c.Method)
		}
		t.Fatalf("expected method subsequence %v, got %v", want, got)
	}
}

func TestRound2AConfigPersisterSingleOwner(t *testing.T) {
	ctx := context.Background()
	eng, mgr, _ := setupTestEngine(t)

	// Authoritative config owned by caller (e.g. StudioService) with custom Theme & Device.
	ownerCfg := config.DefaultConfig()
	ownerCfg.Theme = config.ThemeLight
	ownerCfg.Device.StandbySec = 900
	mutateCount := 0
	eng.SetConfigPersister(func(mutate func(*config.AppConfig)) error {
		mutateCount++
		if mutate != nil {
			mutate(ownerCfg)
		}
		return nil
	})

	if err := eng.SetActiveLayer(1); err != nil {
		t.Fatalf("SetActiveLayer: %v", err)
	}
	_ = eng.ExecuteAction(ctx, "hardware", "knob_cw", "rotate_cw", targets.ActionCycleTarget, "", nil)
	if ownerCfg.Theme != config.ThemeLight || ownerCfg.Device.StandbySec != 900 {
		t.Fatalf("ActionEngine clobbered owner Theme/Device: %+v", ownerCfg)
	}
	if ownerCfg.ActiveLayer != 1 || ownerCfg.RoutingMode != config.RoutingLocked || ownerCfg.LockedTarget != mgr.LockedTargetID() {
		t.Fatalf("expected hardware mutations persisted to ownerCfg, got layer=%d mode=%s locked=%s",
			ownerCfg.ActiveLayer, ownerCfg.RoutingMode, ownerCfg.LockedTarget)
	}
	if mutateCount < 2 {
		t.Fatalf("expected persister called >=2 times, got %d", mutateCount)
	}

	// ClearActivities empties ring buffer atomically.
	eng.ClearActivities()
	if len(eng.Activities()) != 0 {
		t.Fatalf("expected 0 activities after ClearActivities, got %d", len(eng.Activities()))
	}
}

func TestRound2APTTLayerSwitchSuppressStaleAndCancelAutoSend(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	_ = mgr.SetLockedTarget("antigravity")

	// (a) Hold Key 1 (PTT) -> switch to Layer 1 -> release Key 1 + trailing short_press MUST NOT fire Layer 1 Key 1!
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if err := eng.SetActiveLayer(1); err != nil {
		t.Fatalf("SetActiveLayer: %v", err)
	}
	if eng.PTTActive() {
		t.Fatal("expected PTT released on SetActiveLayer")
	}
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if misfire := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress}); misfire != nil {
		t.Fatalf("expected trailing short_press after layer switch to be suppressed, got %+v", misfire)
	}

	// (b) Long PTT hold (>450ms -> LongPress suppressed -> Up), then switch Key 1 to tap_hold ->
	// next UI short_press MUST NOT be swallowed by stale suppressGesture!
	_ = eng.SetActiveLayer(0)
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureLongPress})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	layers := eng.Layers()
	layers[0].Keys[0].Mode = config.KeyModeTapHold
	_ = eng.UpdateLayers(layers)
	if entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress}); entry == nil || !entry.OK || entry.ActionID != targets.ActionVoiceToggle {
		t.Fatalf("expected Key 1 tap_hold short_press to work (no stale suppressGesture), got %+v", entry)
	}

	// (c) AutoSendOnRelease cancelled when user switches frontmost app before delay expires.
	_ = eng.ResetLayer(0)
	ptt := eng.PTTConfig()
	ptt.AutoSendOnRelease = true
	ptt.AutoSendDelayMs = 40
	_ = eng.UpdatePTTConfig(ptt)
	mock.ResetCalls()
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	// Switch frontmost app to Finder before 40ms elapses.
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"})
	time.Sleep(70 * time.Millisecond)
	for _, c := range mock.RecordedCalls() {
		if c.Method == "SendShortcut" {
			t.Fatalf("AutoSend should NOT fire Return after user switched to Finder; calls=%+v", mock.RecordedCalls())
		}
	}

	// (d) Mid-flight release during startPTT activation (with AutoJumpOnKey=true) prevents HoldKeyDown from ever firing.
	eng.SyncAutoJumpOnKey(true)
	eng.pttActivateWait = 80 * time.Millisecond
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"})
	mock.ResetCalls()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	}()
	time.Sleep(15 * time.Millisecond)
	eng.ReleaseActivePTT(ctx)
	<-done
	if eng.PTTActive() {
		t.Fatal("expected PTTActive() == false after mid-flight release")
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "HoldKeyDown" {
			t.Fatalf("HoldKeyDown must NOT fire after mid-flight cancel; calls=%+v", mock.RecordedCalls())
		}
	}
}

func TestRound2AJSONLTornWriteTruncationNonLifecycleAndDeepCopy(t *testing.T) {
	now := time.Now()

	// 1. Torn write preservation + truncation-to-zero cache invalidation.
	brainDir := t.TempDir()
	logDir := filepath.Join(brainDir, "conv-torn", ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	logPath := filepath.Join(logDir, "transcript.jsonl")
	if err := os.WriteFile(logPath, []byte(`{"type":"PreToolUse","toolCall":{"name":"read_file"}}`+"\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	mock := macos.NewMockExecutor()
	mock.Running["com.google.antigravity"] = true
	agy := NewAntigravityAdapter(mock, &AntigravityOptions{BrainDir: brainDir, ActivationDelay: 0})

	// Deep copy check on ProfileSpec.
	ps := agy.ProfileSpec()
	ps.Actions["focus"] = config.ActionSpec{Type: "url", URL: "evil://"}
	if agy.ProfileSpec().Actions["focus"].Type != "activate" {
		t.Fatal("AntigravityAdapter.ProfileSpec() leaked internal Actions map")
	}

	snap1, _ := agy.GetStatus(context.Background())
	if snap1.Status != targets.StatusRunning {
		t.Fatalf("expected running, got %+v", snap1)
	}

	// Write first half of a torn line (no newline yet).
	f, _ := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString(`{"type":"tool_call","toolCall":{"name":"ask_custom_permission"},`)
	_ = f.Close()

	// Poll during torn write must preserve previous cached running state (not lose offset).
	snapTorn, _ := agy.GetStatus(context.Background())
	if snapTorn.Status != targets.StatusRunning {
		t.Fatalf("expected running preserved during torn write, got %+v", snapTorn)
	}

	// Finish writing the torn line + newline -> must parse waiting_approval!
	f, _ = os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString(`"waitingApproval":true}` + "\n")
	_ = f.Close()

	snapComplete, _ := agy.GetStatus(context.Background())
	if snapComplete.Status != targets.StatusWaitingApproval {
		t.Fatalf("expected waiting_approval after torn line completes, got %+v", snapComplete)
	}

	// Truncate file to 0 bytes -> cache clears back to process idle (NOT stale waiting_approval).
	if err := os.Truncate(logPath, 0); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	snapTrunc, _ := agy.GetStatus(context.Background())
	if snapTrunc.Status != targets.StatusIdle {
		t.Fatalf("expected idle after truncate to 0, got %+v", snapTrunc)
	}

	// Quitting Antigravity (!running) reports offline promptly (no ghost status).
	mock.Running["com.google.antigravity"] = false
	snapOff, _ := agy.GetStatus(context.Background())
	if snapOff.Status != targets.StatusOffline {
		t.Fatalf("expected offline when app not running, got %+v", snapOff)
	}

	// 2. Codex rollout trailing non-lifecycle metadata lines (token_count/turn_context) do not flicker status.
	codexTail := "{\"type\":\"event_msg\",\"payload\":{\"type\":\"exec_approval_request\",\"command\":\"ls\"}}\n" +
		"{\"type\":\"event_msg\",\"payload\":{\"type\":\"token_count\",\"total\":4200}}\n" +
		"{\"type\":\"turn_context\",\"payload\":{\"cwd\":\"/tmp\"}}\n"
	csnap, ok := ParseCodexRolloutJSONL([]byte(codexTail), now.Add(-2*time.Second), now)
	if !ok || csnap.Status != targets.StatusWaitingApproval {
		t.Fatalf("expected Codex waiting_approval skipping trailing metadata, got (%+v, %v)", csnap, ok)
	}

	// 3. Codex ProfileSpec deep copy check.
	codex := NewCodexAdapter(mock, &CodexOptions{SessionsDir: t.TempDir(), BridgeURL: "-", ActivationDelay: 0})
	cps := codex.ProfileSpec()
	cps.Actions["focus"] = config.ActionSpec{Type: "url", URL: "evil://"}
	if codex.ProfileSpec().Actions["focus"].Type != "activate" {
		t.Fatal("CodexAdapter.ProfileSpec() leaked internal Actions map")
	}
}

func TestRound2CPTTFailureDisconnectAutoSendCancelAndRequireProcess(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	_ = mgr.SetLockedTarget("antigravity")

	// 1. Failed startPTT (missing Accessibility) must clear heldPTTControls & suppressGesture so switching to tap_hold doesn't swallow next tap.
	mock.Permissions.Accessibility = false
	failEntry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if failEntry == nil || failEntry.OK {
		t.Fatalf("expected failed startPTT without AX, got %+v", failEntry)
	}
	mock.Permissions.Accessibility = true
	layers := eng.Layers()
	layers[0].Keys[0].Mode = config.KeyModeTapHold
	_ = eng.UpdateLayers(layers)
	if okTap := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress}); okTap == nil || !okTap.OK {
		t.Fatalf("expected tap after failed startPTT to succeed, got %+v", okTap)
	}

	// 2. ReleaseActivePTT (disconnect/sleep) clears heldPTTControls & suppressGesture so next tap is never swallowed.
	_ = eng.ResetLayer(0)
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	eng.ReleaseActivePTT(ctx)
	layers = eng.Layers()
	layers[0].Keys[0].Mode = config.KeyModeTapHold
	_ = eng.UpdateLayers(layers)
	if okTap := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress}); okTap == nil || !okTap.OK {
		t.Fatalf("expected tap after ReleaseActivePTT disconnect to succeed, got %+v", okTap)
	}

	// 3. Manual ActionSend cancels pending AutoSendOnRelease timer (no double Return!).
	_ = eng.ResetLayer(0)
	ptt := eng.PTTConfig()
	ptt.AutoSendOnRelease = true
	ptt.AutoSendDelayMs = 40
	_ = eng.UpdatePTTConfig(ptt)
	mock.ResetCalls()
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	// User manually hits Key 2 (smart_confirm -> send) immediately -> must cancel pending AutoSend timer!
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	time.Sleep(70 * time.Millisecond)
	sendCount := 0
	for _, c := range mock.RecordedCalls() {
		if c.Method == "SendShortcut" {
			sendCount++
		}
	}
	if sendCount != 1 {
		t.Fatalf("expected exactly 1 SendShortcut (manual send canceled AutoSend timer), got %d", sendCount)
	}

	// 4. PTT targeting claude-code (RequireProcess="claude") when claude is NOT running must NOT activate iTerm2!
	_ = mgr.SetLockedTarget("claude-code")
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"})
	mock.ResetCalls()
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("startPTT must NOT activate terminal when RequireProcess (claude) is offline; calls=%+v", mock.RecordedCalls())
		}
	}

	// 5. SetActiveLayer propagates persister errors.
	wantErr := context.DeadlineExceeded
	eng.SetConfigPersister(func(func(*config.AppConfig)) error { return wantErr })
	if err := eng.SetActiveLayer(1); err != wantErr {
		t.Fatalf("SetActiveLayer error = %v, want %v", err, wantErr)
	}
}

func TestActionFocusShowToggleBackHideFallbackAndPTTSafety(t *testing.T) {
	ctx := context.Background()
	mock := macos.NewMockExecutor()
	mock.Running["com.google.antigravity"] = true
	mock.Running["com.google.Chrome"] = true
	mock.Running["com.apple.Safari"] = true
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"})

	mgr := targets.NewTargetManager(nil, mock)
	mgr.Register(NewAntigravityAdapter(mock, &AntigravityOptions{}))
	mgr.Register(NewCodexAdapter(mock, &CodexOptions{}))
	_ = mgr.SetLockedTarget("antigravity")

	eng := NewActionEngine(config.DefaultConfig(), nil, mgr, mock)

	// 1. Target NOT frontmost (Chrome is frontmost) -> shows Antigravity and saves Chrome for return.
	mock.ResetCalls()
	e1 := eng.ExecuteAction(ctx, "hardware", "Knob Press", "short_press", targets.ActionFocus, "antigravity", nil)
	if !e1.OK || e1.Message != "已显示「Antigravity」" {
		t.Fatalf("expected 已显示「Antigravity」, got %+v", e1)
	}
	calls := mock.RecordedCalls()
	foundActivateAG := false
	for _, c := range calls {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "com.google.antigravity" {
			foundActivateAG = true
		}
	}
	if !foundActivateAG {
		t.Fatalf("expected ActivateApp(com.google.antigravity), calls=%+v", calls)
	}

	// 2. Target IS already frontmost -> switches back to Chrome!
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mock.ResetCalls()
	e2 := eng.ExecuteAction(ctx, "hardware", "Knob Press", "short_press", targets.ActionFocus, "antigravity", nil)
	if !e2.OK || e2.Message != "已切回「Google Chrome」" {
		t.Fatalf("expected 已切回「Google Chrome」, got %+v", e2)
	}
	foundActivateChrome := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "com.google.Chrome" {
			foundActivateChrome = true
		}
	}
	if !foundActivateChrome {
		t.Fatalf("expected ActivateApp(com.google.Chrome), calls=%+v", mock.RecordedCalls())
	}

	// 3. Previous return app (Chrome) quit -> falls back to TargetManager's passive lastNonTargetApp (Safari).
	delete(mock.Running, "com.google.Chrome")
	mgr.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.apple.Safari", Name: "Safari"})
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mock.ResetCalls()
	e3 := eng.ExecuteAction(ctx, "hardware", "Knob Press", "short_press", targets.ActionFocus, "antigravity", nil)
	if !e3.OK || e3.Message != "已切回「Safari」" {
		t.Fatalf("expected fallback 已切回「Safari」, got %+v", e3)
	}

	// 4. No running previous/non-target app -> falls back to macOS HideApp!
	delete(mock.Running, "com.apple.Safari")
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mock.ResetCalls()
	e4 := eng.ExecuteAction(ctx, "hardware", "Knob Press", "short_press", targets.ActionFocus, "antigravity", nil)
	if !e4.OK || e4.Message != "已隐藏「Antigravity」并切回上一应用" {
		t.Fatalf("expected HideApp fallback message, got %+v", e4)
	}
	foundHideAG := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "HideApp" && len(c.Args) > 0 && c.Args[0] == "com.google.antigravity" {
			foundHideAG = true
		}
	}
	if !foundHideAG {
		t.Fatalf("expected HideApp(com.google.antigravity), calls=%+v", mock.RecordedCalls())
	}

	// 5. CRITICAL PTT & TestTarget safety: holding Key 1 (PTT) or calling TestTarget when Antigravity is
	// ALREADY frontmost must NEVER hide or switch away!
	mock.Running["com.google.Chrome"] = true
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mock.ResetCalls()
	pttStart := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if pttStart == nil || !pttStart.OK {
		t.Fatalf("expected PTT start OK, got %+v", pttStart)
	}
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	for _, c := range mock.RecordedCalls() {
		if c.Method == "HideApp" {
			t.Fatalf("PTT must NEVER call HideApp when target is already frontmost")
		}
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] != "com.google.antigravity" {
			t.Fatalf("PTT must NEVER switch away to another app: %+v", c)
		}
	}

	mock.ResetCalls()
	if _, err := mgr.TestTarget(ctx, "antigravity"); err != nil {
		t.Fatalf("TestTarget(antigravity): %v", err)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "HideApp" {
			t.Fatalf("TestTarget must NEVER call HideApp when target is already frontmost")
		}
	}
}

func TestActionEngineBlocksDisabledTargets(t *testing.T) {
	ctx := context.Background()
	mock := macos.NewMockExecutor()
	mock.Running["com.google.antigravity"] = true
	mock.Running["com.openai.codex"] = true

	mgr := targets.NewTargetManager(nil, mock)
	mgr.Register(NewAntigravityAdapter(mock, &AntigravityOptions{}))
	mgr.Register(NewCodexAdapter(mock, &CodexOptions{}))

	cfg := config.DefaultConfig()
	cfg.SetTargetEnabled("codex", false)
	mgr.ApplyConfig(cfg)
	eng := NewActionEngine(cfg, nil, mgr, mock)

	// 1. Hardware/UI action targeting disabled codex returns friendly message with ZERO OS keystrokes.
	mock.ResetCalls()
	entry := eng.ExecuteAction(ctx, "hardware", "Key 2", "short_press", targets.ActionSend, "codex", nil)
	if entry.OK || entry.Message != "「Codex」未启用，请在应用设置中开启生效" {
		t.Fatalf("expected disabled target refusal, got %+v", entry)
	}
	if calls := mock.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("expected 0 macOS calls for disabled target action, got %+v", calls)
	}

	// 2. PTT targeting disabled codex returns friendly message with ZERO HoldKeyDown/ActivateApp calls.
	mock.ResetCalls()
	pttEntry := eng.ExecuteAction(ctx, "hardware", "Key 1", "ptt_start", targets.ActionPushToTalk, "codex", nil)
	if pttEntry.OK || pttEntry.Message != "「Codex」未启用，请在应用设置中开启生效" {
		t.Fatalf("expected disabled target PTT refusal, got %+v", pttEntry)
	}
	if calls := mock.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("expected 0 macOS calls for disabled target PTT, got %+v", calls)
	}
	if eng.PTTActive() {
		t.Fatalf("PTTActive must remain false after disabled target refusal")
	}

	// 3. Re-enabling codex via SyncDisabledTargets + TargetManager immediately restores control.
	_ = mgr.SetTargetEnabled("codex", true)
	eng.SyncDisabledTargets(nil)
	okEntry := eng.ExecuteAction(ctx, "hardware", "Key 2", "short_press", targets.ActionSend, "codex", nil)
	if !okEntry.OK {
		t.Fatalf("expected re-enabled codex action to succeed, got %+v", okEntry)
	}
}

func TestKnobDoublePressRoutingAndSyncCallback(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	mgr.HandleFrontmostApp(mock.Frontmost)

	syncState := map[au05.ControlID]bool{}
	eng.SetDoublePressSyncCallback(func(ctrl au05.ControlID, enabled bool) {
		syncState[ctrl] = enabled
	})
	if !syncState[au05.ControlKnobPress] || syncState[au05.ControlKey1] || !syncState[au05.ControlKey2] || !syncState[au05.ControlKey3] {
		t.Fatalf("expected knob/key2/key3 double-press enabled and PTT key1 disabled by default, got %+v", syncState)
	}

	// Layer 0 Knob DoublePress -> next_session (opt+down on Antigravity).
	entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureDoublePress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionNextSession {
		t.Fatalf("Layer 0 double_press failed: %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"opt", "down"})

	// Enable Key 2 double-press and try setting Key 1 (PTT) double-press -> Key 2 syncs true & dispatches, Key 1 stays false (0ms PTT)!
	layers := eng.Layers()
	layers[0].Keys[0].Double = "new_chat" // Key 1 is PTT mode -> must stay disabled!
	layers[0].Keys[1].Double = "new_chat" // Key 2 is tap_hold -> enabled!
	if err := eng.UpdateLayers(layers); err != nil {
		t.Fatalf("UpdateLayers key double: %v", err)
	}
	if syncState[au05.ControlKey1] {
		t.Fatalf("PTT Key 1 must NEVER enable double-press (0ms latency guarantee)")
	}
	if !syncState[au05.ControlKey2] {
		t.Fatalf("expected Key 2 double-press enabled=true")
	}
	k2Entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDoublePress})
	if k2Entry == nil || !k2Entry.OK || k2Entry.ActionID != targets.ActionNewChat {
		t.Fatalf("Key 2 double_press failed: %+v", k2Entry)
	}
	assertLastShortcut(t, mock, []string{"cmd", "n"})

	// Layer 1 (session-mode) Knob DoublePress -> quick_switcher (cmd+k).
	if err := eng.SetActiveLayer(1); err != nil {
		t.Fatalf("SetActiveLayer(1): %v", err)
	}
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureDoublePress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionQuickSwitcher {
		t.Fatalf("Layer 1 double_press failed: %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"cmd", "k"})

	// Layer 2 (app-mode) Knob DoublePress -> toggle_follow_mode.
	if err := eng.SetActiveLayer(2); err != nil {
		t.Fatalf("SetActiveLayer(2): %v", err)
	}
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureDoublePress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionToggleFollowMode {
		t.Fatalf("Layer 2 double_press failed: %+v", entry)
	}

	// Disabling DoublePress ("none") on active layer syncs enabled=false and no-ops GestureDoublePress.
	layers = eng.Layers()
	layers[2].Knob.DoublePress = "none"
	if err := eng.UpdateLayers(layers); err != nil {
		t.Fatalf("UpdateLayers: %v", err)
	}
	if syncState[au05.ControlKnobPress] {
		t.Fatalf("expected double-press sync enabled=false after setting \"none\", state=%+v", syncState)
	}
	if got := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureDoublePress}); got != nil {
		t.Fatalf("expected nil for disabled double_press, got %+v", got)
	}
}

func TestVerifiedCodexAndAntigravityShortcuts(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	mock.Running["claude"] = true
	mock.Running["opencode"] = true

	// Verify Antigravity prev/next conversation shortcuts (opt+up / opt+down).
	agAny, ok := mgr.Get("antigravity")
	if !ok {
		t.Fatalf("missing antigravity adapter")
	}
	ag := agAny.(*AntigravityAdapter)
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	if err := ag.ExecuteAction(ctx, targets.ActionPrevSession, nil); err != nil {
		t.Fatalf("antigravity prev_session: %v", err)
	}
	assertLastShortcut(t, mock, []string{"opt", "up"})
	if err := ag.ExecuteAction(ctx, targets.ActionNextSession, nil); err != nil {
		t.Fatalf("antigravity next_session: %v", err)
	}
	assertLastShortcut(t, mock, []string{"opt", "down"})

	// Verify Codex shortcuts against audited ChatGPT.app Electron keybinding registry.
	codexAny, ok := mgr.Get("codex")
	if !ok {
		t.Fatalf("missing codex adapter")
	}
	codex := codexAny.(*CodexAdapter)
	if got := codex.FocusInputShortcut(); got != nil {
		t.Fatalf("Codex FocusInputShortcut() = %v, want nil (Tier 2 AXUIElement on macOS Electron)", got)
	}
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.openai.codex", Name: "ChatGPT"}
	codexChecks := []struct {
		action targets.ActionID
		want   []string
	}{
		{targets.ActionPrevSession, []string{"cmd", "opt", "["}},
		{targets.ActionNextSession, []string{"cmd", "opt", "]"}},
		{targets.ActionVoiceToggle, []string{"cmd", "shift", "d"}},
		{targets.ActionToggleSidebar, []string{"cmd", "shift", "s"}},
		{targets.ActionToggleDiff, []string{"cmd", "opt", "b"}},
	}
	for _, tc := range codexChecks {
		if err := codex.ExecuteAction(ctx, tc.action, nil); err != nil {
			t.Fatalf("codex %s: %v", tc.action, err)
		}
		assertLastShortcut(t, mock, tc.want)
	}

	// Verify ALL 10 built-in apps respond to Knob DoublePress (next_session) with zero errors.
	allTargets := []string{"antigravity", "codex", "workbuddy", "claude-desktop", "t3-code", "claude-code", "cursor", "windsurf", "zed", "opencode"}
	for _, tid := range allTargets {
		entry := eng.ExecuteAction(ctx, "hardware", "Knob", "double_press", targets.ActionNextSession, tid, nil)
		if !entry.OK {
			t.Fatalf("target %q failed next_session: %+v", tid, entry)
		}
	}
}

func TestScrollStepsAndSkipActivateWhenOfflineOrFailed(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)

	// 1. Batched steps multiply SendScroll delta on Antigravity (3 * 5 = -15).
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	mock.ResetCalls()
	entry := eng.HandleInputEventWithParams(
		ctx,
		au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW},
		map[string]any{"steps": 5},
	)
	if entry == nil || !entry.OK {
		t.Fatalf("batched scroll failed: %+v", entry)
	}
	var gotDelta int
	for _, c := range mock.RecordedCalls() {
		if c.Method == "SendScroll" && len(c.Args) > 0 {
			if d, ok := c.Args[0].(int); ok {
				gotDelta = d
			}
		}
	}
	if gotDelta != -15 {
		t.Fatalf("expected batched scroll delta -15, got %d", gotDelta)
	}

	// 2. When target is NOT running and NOT frontmost, scroll skips ActivateApp stall and scrolls immediately.
	delete(mock.Running, "com.google.antigravity")
	mgr.PollOnce(ctx)
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.apple.Safari", Name: "Safari"}
	mock.ResetCalls()
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if entry == nil || !entry.OK {
		t.Fatalf("offline scroll failed: %+v", entry)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("scroll tick must NOT call ActivateApp when target is offline; calls=%+v", mock.RecordedCalls())
		}
	}

	// 3. With AutoJumpOnKey=true, when target IS running but ActivateApp fails, subsequent scroll ticks within <1s skip ActivateApp.
	eng.SyncAutoJumpOnKey(true)
	mock.Running["com.google.antigravity"] = true
	mgr.PollOnce(ctx)
	now := time.Date(2026, 12, 26, 2, 0, 0, 0, time.UTC)
	eng.nowFn = func() time.Time { return now }
	mock.Errors["ActivateApp"] = os.ErrPermission
	mock.ResetCalls()

	first := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if first == nil || first.OK {
		t.Fatalf("expected first scroll with failing ActivateApp to report error, got %+v", first)
	}

	mock.ResetCalls()
	now = now.Add(300 * time.Millisecond)
	second := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if second == nil || !second.OK {
		t.Fatalf("expected second scroll during <1s activation cooldown to succeed via skipActivate, got %+v", second)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("scroll during <1s cooldown must skip ActivateApp; calls=%+v", mock.RecordedCalls())
		}
	}
}

func TestFocusToggleExcludesKeymoteFromLastFocusReturn(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	_ = mgr.SetLockedTarget("antigravity")
	mock.Running["com.apple.Safari"] = true
	mock.Running["dev.keymote.app"] = true

	// Record Safari as real non-target app first, then focus Keymote.
	mgr.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.apple.Safari", Name: "Safari"})
	mock.Frontmost = macos.FrontmostApp{BundleID: "dev.keymote.app", Name: "Keymote"}

	// Press knob while Keymote is frontmost -> activates Antigravity, must NOT save Keymote.
	show := eng.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "", nil)
	if !show.OK {
		t.Fatalf("show antigravity failed: %+v", show)
	}

	// Press knob again while Antigravity is frontmost -> must return to Safari, NEVER Keymote!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	mock.ResetCalls()
	back := eng.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "", nil)
	if !back.OK {
		t.Fatalf("toggle back failed: %+v", back)
	}
	if strings.Contains(back.Message, "Keymote") {
		t.Fatalf("focus toggle must NEVER return to Keymote, got %q", back.Message)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "dev.keymote.app" {
			t.Fatalf("focus toggle activated Keymote: %+v", mock.RecordedCalls())
		}
	}
}

func TestScrollStepNaturalScrollAndShortcutOverrides(t *testing.T) {
	ctx := context.Background()
	eng, _, mock := setupTestEngine(t)
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}

	// 1. Custom ScrollStep=6 + NaturalScroll=true flips scroll_down to +12 when coalesced 2 steps.
	eng.SyncDevicePrefs(config.DevicePrefs{
		TransportMode: "auto",
		LongPressMs:   450,
		DoublePressMs: 260,
		ScrollStep:    6,
		NaturalScroll: true,
	})
	mock.ResetCalls()
	entry := eng.HandleInputEventWithParams(
		ctx,
		au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW},
		map[string]any{"steps": 2},
	)
	if entry == nil || !entry.OK {
		t.Fatalf("natural scroll failed: %+v", entry)
	}
	var gotDelta int
	for _, c := range mock.RecordedCalls() {
		if c.Method == "SendScroll" && len(c.Args) > 0 {
			gotDelta, _ = c.Args[0].(int)
		}
	}
	if gotDelta != 12 {
		t.Fatalf("expected natural scroll delta +12 (6*2 flipped), got %d", gotDelta)
	}

	// 2. Per-app ShortcutOverride dispatches custom shortcut and logs keys in activity message.
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.openai.codex", Name: "ChatGPT"}
	eng.SyncShortcutOverrides(map[string]map[string][]string{
		"codex": {
			"toggle_mode": {"cmd", "opt", "p"},
		},
	})
	over := eng.ExecuteAction(ctx, "hardware", "Key 2", "long_press", targets.ActionToggleMode, "codex", nil)
	if !over.OK || !strings.Contains(over.Message, "cmd+opt+p") {
		t.Fatalf("expected overridden shortcut logged, got %+v", over)
	}
	assertLastShortcut(t, mock, []string{"cmd", "opt", "p"})

	// 3. Clearing override restores built-in shortcut (shift+tab).
	eng.SyncShortcutOverrides(nil)
	restored := eng.ExecuteAction(ctx, "hardware", "Key 2", "long_press", targets.ActionToggleMode, "codex", nil)
	if !restored.OK {
		t.Fatalf("expected restored toggle_mode to succeed, got %+v", restored)
	}
	assertLastShortcut(t, mock, []string{"shift", "tab"})
}

func TestGlobalForegroundModeZeroJumpAndUniversalFallback(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)

	// Default RoutingAutoFollow + AutoJumpOnKey=false keeps Global Foreground Mode with zero window hijacking.

	// 1. Key 1 PTT while Chrome is frontmost -> ZERO ActivateApp, ZERO FocusInputBox, holds Right Option in Chrome!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"}
	mock.ResetCalls()
	pttStart := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	pttStop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if pttStart == nil || !pttStart.OK || pttStart.TargetID != "foreground" || pttStart.TargetName != "Google Chrome" {
		t.Fatalf("expected foreground PTT in Chrome, got %+v", pttStart)
	}
	if pttStop == nil || !pttStop.OK {
		t.Fatalf("expected clean PTT stop in Chrome, got %+v", pttStop)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" || c.Method == "FocusInputBox" {
			t.Fatalf("Global Foreground Mode PTT in Chrome must NOT call %s; calls=%+v", c.Method, mock.RecordedCalls())
		}
	}

	// 2. Knob Scroll while Safari is frontmost -> ZERO ActivateApp, scrolls Safari immediately!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.apple.Safari", Name: "Safari"}
	mock.ResetCalls()
	sc := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if sc == nil || !sc.OK || sc.TargetID != "foreground" {
		t.Fatalf("expected foreground scroll in Safari, got %+v", sc)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("Global Foreground Mode scroll must NEVER call ActivateApp; calls=%+v", mock.RecordedCalls())
		}
	}

	// 3. Key 2 short/double while Chrome is frontmost -> Universal Foreground Fallback (Return / Escape, ZERO jump)!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"}
	mock.ResetCalls()
	k2 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if k2 == nil || !k2.OK || k2.TargetID != "foreground" {
		t.Fatalf("expected universal foreground send in Chrome, got %+v", k2)
	}
	assertLastShortcut(t, mock, []string{"return"})
	k2Dbl := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDoublePress})
	if k2Dbl == nil || !k2Dbl.OK || k2Dbl.TargetID != "foreground" {
		t.Fatalf("expected universal foreground cancel in Chrome, got %+v", k2Dbl)
	}
	assertLastShortcut(t, mock, []string{"escape"})
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("Universal foreground keys must NEVER hijack focus; calls=%+v", mock.RecordedCalls())
		}
	}

	// 4. Keys 1/2/3 while Codex (enabled AI app) is frontmost -> adapts to Codex with ZERO ActivateApp!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.openai.codex", Name: "ChatGPT"}
	mock.ResetCalls()
	codexDbl := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureDoublePress})
	if codexDbl == nil || !codexDbl.OK || codexDbl.TargetID != "codex" {
		t.Fatalf("expected knob double_press to adapt to frontmost Codex, got %+v", codexDbl)
	}
	assertLastShortcut(t, mock, []string{"cmd", "opt", "]"})
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("frontmost Codex action must NOT call ActivateApp; calls=%+v", mock.RecordedCalls())
		}
	}

	// 5. Bug #2: Explicit Target Lock (RoutingLocked) is strictly respected in BOTH ExecuteAction and startPTT
	//    even when AutoJumpOnKey=false!
	if err := mgr.SetLockedTarget("antigravity"); err != nil {
		t.Fatalf("SetLockedTarget: %v", err)
	}
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"}
	mock.ResetCalls()
	lockedAct := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if lockedAct == nil || !lockedAct.OK || lockedAct.TargetID != "antigravity" {
		t.Fatalf("Bug #2: expected RoutingLocked action to route to locked Antigravity, got %+v", lockedAct)
	}
	mock.ResetCalls()
	lockedPTTStart := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	lockedPTTStop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if lockedPTTStart == nil || !lockedPTTStart.OK || lockedPTTStart.TargetID != "antigravity" {
		t.Fatalf("Bug #2: expected RoutingLocked PTT to route to locked Antigravity, got %+v", lockedPTTStart)
	}
	if lockedPTTStop == nil || !lockedPTTStop.OK {
		t.Fatalf("expected locked PTT stop to succeed, got %+v", lockedPTTStop)
	}

	// 6. Knob Short Press (ActionFocus) explicitly jumps to locked Antigravity!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.openai.codex", Name: "ChatGPT"}
	mock.ResetCalls()
	jump := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureShortPress})
	if jump == nil || !jump.OK || jump.TargetID != "antigravity" {
		t.Fatalf("expected Knob Short Press to jump to Antigravity, got %+v", jump)
	}
	foundJump := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "com.google.antigravity" {
			foundJump = true
		}
	}
	if !foundJump {
		t.Fatalf("expected Knob Short Press to call ActivateApp(antigravity), calls=%+v", mock.RecordedCalls())
	}
}

func TestPhase2BugFixesCountedCallbackDisabledFrontmostStudioPTTAndFocusOverride(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)

	// Bug #1: SetActionCountedCallback fires ONCE per completed user action (ptt_stop held&ok, regular ok);
	// NEVER on ptt_start, hook activity, or failed actions!
	var totalCounted, voiceCounted, nonVoiceCounted int
	eng.SetActionCountedCallback(func(isVoice bool) {
		totalCounted++
		if isVoice {
			voiceCounted++
		} else {
			nonVoiceCounted++
		}
	})

	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"}
	start := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if start == nil || !start.OK {
		t.Fatalf("ptt start failed: %+v", start)
	}
	if totalCounted != 0 {
		t.Fatalf("Bug #1: ptt_start must NOT increment action count, got %d", totalCounted)
	}
	stop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if stop == nil || !stop.OK {
		t.Fatalf("ptt stop failed: %+v", stop)
	}
	if totalCounted != 1 || voiceCounted != 1 || nonVoiceCounted != 0 {
		t.Fatalf("Bug #1: expected 1 voice action after ptt_stop, got total=%d voice=%d nonVoice=%d", totalCounted, voiceCounted, nonVoiceCounted)
	}

	// Regular user action increments non-voice count once.
	k2 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if k2 == nil || !k2.OK {
		t.Fatalf("Key 2 failed: %+v", k2)
	}
	if totalCounted != 2 || nonVoiceCounted != 1 {
		t.Fatalf("Bug #1: expected 1 non-voice action after Key 2, got total=%d nonVoice=%d", totalCounted, nonVoiceCounted)
	}

	// Hook activity must NOT increment count.
	eng.RecordHookActivity(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusRunning, Source: "hook"})
	if totalCounted != 2 {
		t.Fatalf("Bug #1: RecordHookActivity must NOT increment count, got %d", totalCounted)
	}

	// Bug #4: Disabled Cursor frontmost in Global Foreground Mode -> refusal with 0 OS calls & 0 count increment.
	if err := mgr.SetTargetEnabled("cursor", false); err != nil {
		t.Fatalf("SetTargetEnabled(cursor, false): %v", err)
	}
	eng.SyncDisabledTargets([]string{"cursor"})
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"}
	mock.ResetCalls()

	disKey := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if disKey == nil || disKey.OK || !strings.Contains(disKey.Message, "未启用") {
		t.Fatalf("Bug #4: expected disabled refusal for Key 2 in disabled Cursor, got %+v", disKey)
	}
	disScroll := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if disScroll == nil || disScroll.OK || !strings.Contains(disScroll.Message, "未启用") {
		t.Fatalf("Bug #4: expected disabled refusal for scroll in disabled Cursor, got %+v", disScroll)
	}
	disPTT := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if disPTT == nil || disPTT.OK || !strings.Contains(disPTT.Message, "未启用") || eng.PTTActive() {
		t.Fatalf("Bug #4: expected disabled refusal for PTT in disabled Cursor, got %+v active=%v", disPTT, eng.PTTActive())
	}
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress})
	for _, c := range mock.RecordedCalls() {
		if c.Method == "SendShortcut" || c.Method == "SendScroll" || c.Method == "HoldKeyDown" || c.Method == "ActivateApp" {
			t.Fatalf("Bug #4: disabled frontmost Cursor must trigger 0 OS calls, got %+v", mock.RecordedCalls())
		}
	}
	if totalCounted != 2 {
		t.Fatalf("Bug #1/#4: failed disabled refusals must NOT increment count, got %d", totalCounted)
	}

	// Bug #5: Keymote frontmost in Global Foreground Mode -> startPTT exits early with 0 HoldKeyDown calls.
	if err := mgr.SetTargetEnabled("cursor", true); err != nil {
		t.Fatalf("SetTargetEnabled(cursor, true): %v", err)
	}
	eng.SyncDisabledTargets(nil)
	mock.Frontmost = macos.FrontmostApp{BundleID: "dev.keymote.app", Name: "Keymote"}
	mock.ResetCalls()
	studioPTT := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if studioPTT == nil || !studioPTT.OK || eng.PTTActive() || !strings.Contains(studioPTT.Message, "Keymote") {
		t.Fatalf("Bug #5: expected friendly early exit for PTT in Keymote, got %+v active=%v", studioPTT, eng.PTTActive())
	}
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress})
	for _, c := range mock.RecordedCalls() {
		if c.Method == "HoldKeyDown" || c.Method == "FocusInputBox" {
			t.Fatalf("Bug #5: PTT in Keymote must NEVER call %s; calls=%+v", c.Method, mock.RecordedCalls())
		}
	}

	// Bug #10: startPTT uses ShortcutOverrides["focus_input"] before adapter default FocusInputShortcut().
	pttCfg := eng.PTTConfig()
	pttCfg.AutoFocusInput = true
	if err := eng.UpdatePTTConfig(pttCfg); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}
	eng.SyncShortcutOverrides(map[string]map[string][]string{
		"cursor": {"focus_input": {"cmd", "opt", "k"}},
	})
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"}
	mock.ResetCalls()
	ovStart := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	ovStop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if ovStart == nil || !ovStart.OK || ovStop == nil || !ovStop.OK {
		t.Fatalf("Bug #10: PTT with focus_input override failed: start=%+v stop=%+v", ovStart, ovStop)
	}
	foundOverrideHint := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "FocusInputBox" && len(c.Args) >= 2 {
			if hint, ok := c.Args[1].([]string); ok && strings.Join(hint, "+") == "cmd+opt+k" {
				foundOverrideHint = true
			}
		}
	}
	if !foundOverrideHint {
		t.Fatalf("Bug #10: expected FocusInputBox to receive overridden hint cmd+opt+k, calls=%+v", mock.RecordedCalls())
	}
}

func TestWorkBuddyFullEngineDispatchCycleAndPTT(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	mock.Running["com.tencent.workbuddy.mac"] = true
	mock.Running["com.google.Chrome"] = true

	// 1. Verify full registration order (Slot #3): antigravity -> codex -> workbuddy -> claude-desktop.
	if err := mgr.SetLockedTarget("antigravity"); err != nil {
		t.Fatalf("SetLockedTarget(antigravity): %v", err)
	}
	for _, want := range []string{"codex", "workbuddy", "claude-desktop"} {
		got, err := mgr.CycleTarget(1)
		if err != nil || got != want {
			t.Fatalf("CycleTarget(+1) = %q (err=%v), want %q", got, err, want)
		}
	}

	// Lock WorkBuddy for full engine dispatch checks.
	if err := mgr.SetLockedTarget("workbuddy"); err != nil {
		t.Fatalf("SetLockedTarget(workbuddy): %v", err)
	}

	// 2. ActionFocus activates com.tencent.workbuddy.mac when Chrome is frontmost, and toggles back when already frontmost.
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"})
	mock.ResetCalls()
	focusShow := eng.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "workbuddy", nil)
	if !focusShow.OK || focusShow.Message != "已显示「WorkBuddy」" {
		t.Fatalf("ActionFocus show workbuddy failed: %+v", focusShow)
	}
	foundWBActivate := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "com.tencent.workbuddy.mac" {
			foundWBActivate = true
		}
	}
	if !foundWBActivate {
		t.Fatalf("expected ActivateApp(com.tencent.workbuddy.mac), calls=%+v", mock.RecordedCalls())
	}

	// 3. Dispatch all verified WorkBuddy shortcuts while WorkBuddy is frontmost.
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.tencent.workbuddy.mac", Name: "WorkBuddy"})
	shortcutCases := []struct {
		action targets.ActionID
		want   []string
	}{
		{targets.ActionVoiceToggle, []string{"cmd", "d"}},
		{targets.ActionSend, []string{"return"}},
		{targets.ActionApprove, []string{"return"}},
		{targets.ActionReject, []string{"escape"}},
		{targets.ActionStop, []string{"escape"}},
		{targets.ActionNewChat, []string{"cmd", "n"}},
		{targets.ActionPrevSession, []string{"cmd", "["}},
		{targets.ActionNextSession, []string{"cmd", "]"}},
		{targets.ActionQuickSwitcher, []string{"cmd", "k"}},
		{targets.ActionToggleSidebar, []string{"cmd", "b"}},
		{targets.ActionToggleDiff, []string{"cmd", "shift", "b"}},
	}
	for _, tc := range shortcutCases {
		mock.ResetCalls()
		entry := eng.ExecuteAction(ctx, "hardware", "Key", "short_press", tc.action, "workbuddy", nil)
		if !entry.OK || entry.TargetID != "workbuddy" {
			t.Fatalf("workbuddy %s failed: %+v", tc.action, entry)
		}
		assertLastShortcut(t, mock, tc.want)
	}

	// 4. PushToTalk on WorkBuddy focuses input via AXUIElement (nil shortcut hint) and holds/releases right_opt.
	mock.ResetCalls()
	pttStart := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if pttStart == nil || !pttStart.OK || pttStart.TargetID != "workbuddy" || !eng.PTTActive() {
		t.Fatalf("workbuddy PTT start failed: %+v active=%v", pttStart, eng.PTTActive())
	}
	pttStop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if pttStop == nil || !pttStop.OK || eng.PTTActive() {
		t.Fatalf("workbuddy PTT stop failed: %+v active=%v", pttStop, eng.PTTActive())
	}
	assertMethodOrder(t, mock.RecordedCalls(), "FocusInputBox", "HoldKeyDown", "HoldKeyUp")
}

type staleFrontmostMockExecutor struct {
	*macos.MockExecutor
	liveFrontmost macos.FrontmostApp
}

func (s *staleFrontmostMockExecutor) FrontmostAppLive(_ context.Context) (macos.FrontmostApp, error) {
	return s.liveFrontmost, nil
}

func TestFocusToggleLiveFrontmostPreviousAppAndFullScreenEscape(t *testing.T) {
	ctx := context.Background()

	// (a) Press #1 from Chrome -> Press #2 returns to Chrome via FrontmostAppLive even when cached FrontmostApp is stale!
	baseMock := macos.NewMockExecutor()
	baseMock.Running["com.google.antigravity"] = true
	baseMock.Running["com.google.Chrome"] = true
	baseMock.SetFrontmost(macos.FrontmostApp{BundleID: "dev.keymote.app", Name: "Keymote"}) // stale cache stuck on Keymote!
	liveMock := &staleFrontmostMockExecutor{
		MockExecutor:  baseMock,
		liveFrontmost: macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"},
	}

	mgrA := targets.NewTargetManager(nil, liveMock)
	mgrA.Register(NewAntigravityAdapter(liveMock, &AntigravityOptions{}))
	mgrA.RegisterBuiltinPresets()
	_ = mgrA.SetLockedTarget("antigravity")
	engA := NewActionEngine(config.DefaultConfig(), nil, mgrA, liveMock)

	e1 := engA.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil)
	if !e1.OK || e1.Message != "已显示「Antigravity」" {
		t.Fatalf("(a) Press #1 failed: %+v", e1)
	}
	// Cached FrontmostApp is STILL stuck on Keymote, while live frontmost is now Antigravity.
	liveMock.liveFrontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	baseMock.ResetCalls()
	e2 := engA.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil)
	if !e2.OK || e2.Message != "已切回「Google Chrome」" {
		t.Fatalf("(a) Press #2 must toggle back to Chrome via FrontmostAppLive despite stale cache, got %+v", e2)
	}
	foundChrome := false
	for _, c := range baseMock.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "com.google.Chrome" {
			foundChrome = true
		}
	}
	if !foundChrome {
		t.Fatalf("(a) expected ActivateApp(com.google.Chrome), calls=%+v", baseMock.RecordedCalls())
	}

	// (b) Press #1 from WorkBuddy -> Press #2 returns to WorkBuddy via TargetManager.LastPreviousApp!
	engB, mgrB, mockB := setupTestEngine(t)
	mockB.Running["com.tencent.workbuddy.mac"] = true
	mockB.Running["com.google.antigravity"] = true
	_ = mgrB.SetLockedTarget("antigravity")
	// User was in WorkBuddy, then switched to Antigravity (TargetManager tracks LastPreviousApp = WorkBuddy).
	mgrB.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.tencent.workbuddy.mac", Name: "WorkBuddy"})
	mgrB.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	if got := mgrB.LastPreviousApp(); got.BundleID != "com.tencent.workbuddy.mac" {
		t.Fatalf("(b) expected LastPreviousApp=WorkBuddy, got %+v", got)
	}
	mockB.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mockB.ResetCalls()
	eB := engB.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil)
	if !eB.OK || eB.Message != "已切回「WorkBuddy」" {
		t.Fatalf("(b) expected toggle back to WorkBuddy via LastPreviousApp, got %+v", eB)
	}

	// (c) Press #1 from Keymote when target is Full-Screen (HideApp returns error) -> escapes cleanly back to Keymote, and Finder if Keymote isn't running!
	engC, mgrC, mockC := setupTestEngine(t)
	mockC.Running["com.google.antigravity"] = true
	mockC.Running["dev.keymote.app"] = true
	_ = mgrC.SetLockedTarget("antigravity")
	mockC.SetFrontmost(macos.FrontmostApp{BundleID: "dev.keymote.app", Name: "Keymote"})
	if show := engC.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil); !show.OK {
		t.Fatalf("(c) Press #1 from Keymote failed: %+v", show)
	}
	mockC.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mockC.Errors["HideApp"] = os.ErrPermission // simulates macOS Full-Screen where HideApp fails to leave foreground
	mockC.ResetCalls()
	escKeymote := engC.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil)
	if !escKeymote.OK || escKeymote.Message != "已切回「Keymote」" {
		t.Fatalf("(c) expected Full-Screen escape back to Keymote origin, got %+v", escKeymote)
	}

	// If Keymote is no longer running (e.g. menu-bar only), Full-Screen escape falls back to Finder!
	delete(mockC.Running, "dev.keymote.app")
	mockC.ResetCalls()
	escFinder := engC.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil)
	if !escFinder.OK || escFinder.Message != "已切回「Finder」" {
		t.Fatalf("(c) expected Full-Screen escape fallback to Finder, got %+v", escFinder)
	}

	// (d) Press #1 from Keymote when HideApp succeeds -> hides target cleanly without activating Keymote.
	engD, mgrD, mockD := setupTestEngine(t)
	mockD.Running["com.google.antigravity"] = true
	mockD.Running["dev.keymote.app"] = true
	_ = mgrD.SetLockedTarget("antigravity")
	mockD.SetFrontmost(macos.FrontmostApp{BundleID: "dev.keymote.app", Name: "Keymote"})
	if show := engD.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil); !show.OK {
		t.Fatalf("(d) Press #1 from Keymote failed: %+v", show)
	}
	mockD.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mockD.ResetCalls()
	hideOK := engD.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil)
	if !hideOK.OK || hideOK.Message != "已隐藏「Antigravity」并切回上一应用" {
		t.Fatalf("(d) expected clean HideApp toggle back, got %+v", hideOK)
	}
	for _, c := range mockD.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "dev.keymote.app" {
			t.Fatalf("(d) must not activate Keymote when HideApp succeeded: %+v", mockD.RecordedCalls())
		}
	}
}
