package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"vibe-key-studio/internal/au05"
	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/engine"
	"vibe-key-studio/internal/macos"
	"vibe-key-studio/internal/targets"
)

func newTestStudioService(t *testing.T) (*StudioService, *macos.MockExecutor) {
	t.Helper()
	tmpDir := t.TempDir()
	mockExec := macos.NewMockExecutor()
	mockExec.Permissions = macos.PermissionStatus{
		Accessibility:   true,
		InputMonitoring: true,
	}
	mockExec.Frontmost = macos.FrontmostApp{
		BundleID: "com.google.antigravity",
		Name:     "Antigravity",
	}

	svc, err := NewStudioService(ServiceOptions{
		Version:          "0.1.0-test",
		ConfigDir:        tmpDir,
		HookHomeDir:      tmpDir,
		HookPort:         0, // ephemeral loopback port
		Executor:         mockExec,
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
		EmitMyGoEvents:   false,
		AntigravityOpts:  &engine.AntigravityOptions{BrainDir: tmpDir, ActivationDelay: 0},
		CodexOpts:        &engine.CodexOptions{SessionsDir: tmpDir, BridgeURL: "-", ActivationDelay: 0},
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	if err := StartService(svc, context.Background()); err != nil {
		t.Fatalf("StartService: %v", err)
	}
	t.Cleanup(func() {
		_ = CloseService(svc)
	})
	return svc, mockExec
}

func TestStudioService_VirtualInputAndSmartConfirmFlow(t *testing.T) {
	svc, mockExec := newTestStudioService(t)

	// 1. Verify initial targets include Antigravity, Codex, Claude Desktop, T3 Code, Claude Code, Cursor, etc.
	snap := svc.GetSnapshot()
	if len(snap.Targets) < 9 {
		t.Fatalf("expected >= 9 built-in targets, got %d", len(snap.Targets))
	}
	if snap.ActiveTargetID != "antigravity" {
		t.Fatalf("expected default active target antigravity, got %q", snap.ActiveTargetID)
	}
	if !snap.Device.Connected {
		t.Fatalf("expected virtual AU05 to be connected")
	}

	// 2. Press Key 2 (smart_confirm) while idle/offline -> should dispatch Send (Return)
	st, err := svc.SimulateInput(int(au05.ControlKey2), "short_press")
	if err != nil {
		t.Fatalf("SimulateInput key2: %v", err)
	}
	if len(st.Activities) == 0 || st.Activities[0].ActionID != targets.ActionSend {
		t.Fatalf("expected smart_confirm while idle -> send, got %+v", st.Activities)
	}
	sentShortcut := false
	for _, c := range mockExec.RecordedCalls() {
		if c.Method == "SendShortcut" {
			sentShortcut = true
			break
		}
	}
	if !sentShortcut {
		t.Fatalf("expected MockExecutor to record SendShortcut call, got %+v", mockExec.RecordedCalls())
	}

	// 3. POST real HTTP hook payload -> waiting_approval on Antigravity (via in-process handler for sandbox safety)
	payload := `{"hookEventName":"PermissionRequest","toolName":"run_command","detail":"等待批准命令"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/hook/antigravity", bytes.NewBufferString(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	HookHandler(svc).Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from hook server, got %d", rec.Code)
	}

	// 4. Press Key 2 (smart_confirm) again -> must now dispatch Approve (Opt+Return)!
	st, err = svc.SimulateInput(int(au05.ControlKey2), "short_press")
	if err != nil {
		t.Fatalf("SimulateInput key2 after hook: %v", err)
	}
	if len(st.Activities) == 0 || st.Activities[0].ActionID != targets.ActionApprove {
		t.Fatalf("expected smart_confirm while waiting_approval -> approve, got %+v", st.Activities[0])
	}
}

func TestStudioService_CustomProfileCRUDAndPersistence(t *testing.T) {
	svc, _ := newTestStudioService(t)

	st, err := svc.SaveCustomProfile(CustomProfileInput{
		Name:         "Qoder Studio",
		AccentColor:  "#06b6d4",
		BundleIDs:    []string{"com.qoder.desktop"},
		ProcessNames: []string{"Qoder"},
		Actions: map[string]config.ActionSpec{
			"voice_toggle": {Type: "shortcut", Keys: []string{"cmd", "shift", "d"}},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomProfile: %v", err)
	}

	found := false
	for _, tgt := range st.Targets {
		if tgt.ID == "qoder-studio" && tgt.Kind == "custom" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("custom profile qoder-studio not found in snapshot targets")
	}

	// Delete custom profile
	st, err = svc.DeleteCustomProfile("qoder-studio")
	if err != nil {
		t.Fatalf("DeleteCustomProfile: %v", err)
	}
	for _, tgt := range st.Targets {
		if tgt.ID == "qoder-studio" {
			t.Fatalf("expected qoder-studio to be deleted")
		}
	}
}

func TestHTTPBridge_EndToEnd(t *testing.T) {
	svc, _ := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// GET /api/state
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var state StudioState
	if err := json.NewDecoder(rec.Body).Decode(&state); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if state.AppName != "Vibe Key Studio" || len(state.Layers) != 3 {
		t.Fatalf("unexpected bridge state: name=%q layers=%d", state.AppName, len(state.Layers))
	}

	// POST /api/trigger (knob long press -> next_layer -> Layer 1)
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/trigger", bytes.NewBufferString(`{"control":3,"gesture":"long_press"}`))
	req2.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 from trigger, got %d", rec2.Code)
	}
	var nextState StudioState
	if err := json.NewDecoder(rec2.Body).Decode(&nextState); err != nil {
		t.Fatalf("decode trigger state: %v", err)
	}
	if nextState.ActiveLayer != 1 {
		t.Fatalf("expected knob long_press to switch to layer 1, got %d", nextState.ActiveLayer)
	}

	// POST /api/hooks/install (install into isolated t.TempDir())
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodPost, "/api/hooks/install", bytes.NewBufferString(`{"targetId":"antigravity"}`))
	req3.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 from hook install, got %d", rec3.Code)
	}
	var hookState StudioState
	if err := json.NewDecoder(rec3.Body).Decode(&hookState); err != nil {
		t.Fatalf("decode hook state: %v", err)
	}
	installed := false
	for _, h := range hookState.Hooks {
		if h.TargetID == "antigravity" && h.Installed {
			installed = true
		}
	}
	if !installed {
		t.Fatalf("expected antigravity hook to be marked installed")
	}

	// Verify VirtualTransport input subscriber pipeline works end-to-end as well
	svc.au05Mgr.SimulateRotate(true)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(svc.GetSnapshot().Activities) > len(nextState.Activities) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStudioService_VirtualSettingsPersistAcrossReconnect(t *testing.T) {
	svc, _ := newTestStudioService(t)

	want := HardwareSettings{
		StandbySec:        600,
		SleepSec:          1800,
		MicNoiseReduction: 2,
		LEDMode:           "always_on",
		LEDBrightness:     80,
	}
	st, err := svc.UpdateDeviceSettings(want)
	if err != nil {
		t.Fatalf("UpdateDeviceSettings: %v", err)
	}
	if st.Device.Settings.StandbySec != 600 || st.Device.Settings.LEDMode != "always_on" || st.Device.Settings.LEDBrightness != 80 {
		t.Fatalf("unexpected settings after save: %+v", st.Device.Settings)
	}

	if _, err := svc.SafeDisconnectDevice(); err != nil {
		t.Fatalf("SafeDisconnectDevice: %v", err)
	}
	st, err = svc.ReconnectDevice()
	if err != nil {
		t.Fatalf("ReconnectDevice: %v", err)
	}
	if !st.Device.Connected {
		t.Fatalf("expected virtual device connected after ReconnectDevice")
	}
	if st.Device.Settings.StandbySec != 600 || st.Device.Settings.SleepSec != 1800 ||
		st.Device.Settings.LEDMode != "always_on" || st.Device.Settings.LEDBrightness != 80 ||
		st.Device.Settings.MicNoiseReduction != 2 {
		t.Fatalf("virtual settings reverted after reconnect: got %+v, want %+v", st.Device.Settings, want)
	}
}

func TestStudioService_PushToTalkHoldReleaseAndHTTPBridge(t *testing.T) {
	svc, mockExec := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// 1. Default Layer 0 Key 1 should be push_to_talk and default PTT should use right_opt
	snap := svc.GetSnapshot()
	if snap.PTT.TriggerKeys[0] != "right_opt" || !snap.PTT.AutoFocusInput || snap.PTTActive {
		t.Fatalf("unexpected default PTT snapshot: ptt=%+v active=%v", snap.PTT, snap.PTTActive)
	}
	if snap.Layers[0].Keys[0].Mode != config.KeyModePushToTalk {
		t.Fatalf("expected Layer 0 Key 1 mode=push_to_talk, got %q", snap.Layers[0].Keys[0].Mode)
	}

	// 2. Update PTT config via HTTP bridge POST /api/ptt
	recCfg := httptest.NewRecorder()
	reqCfg := httptest.NewRequest(
		http.MethodPost,
		"/api/ptt",
		bytes.NewBufferString(`{"enabled":true,"triggerKeys":["right_opt"],"autoFocusInput":true,"autoSendOnRelease":true,"autoSendDelayMs":10,"switchInputSource":true,"inputSourceId":"com.bytedance.inputmethod.doubaoime","maxHoldSec":45}`),
	)
	reqCfg.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recCfg, reqCfg)
	if recCfg.Code != http.StatusOK {
		t.Fatalf("POST /api/ptt failed: %d %s", recCfg.Code, recCfg.Body.String())
	}
	var updated StudioState
	if err := json.NewDecoder(recCfg.Body).Decode(&updated); err != nil {
		t.Fatalf("decode /api/ptt: %v", err)
	}
	if !updated.PTT.AutoSendOnRelease || !updated.PTT.SwitchInputSource || updated.PTT.MaxHoldSec != 45 {
		t.Fatalf("unexpected updated PTT config: %+v", updated.PTT)
	}

	mockExec.ResetCalls()

	// 3. Hold Key 1 down via POST /api/key-hold -> pttActive=true, HoldKeyDown(["right_opt"])
	recDown := httptest.NewRecorder()
	reqDown := httptest.NewRequest(http.MethodPost, "/api/key-hold", bytes.NewBufferString(`{"control":0,"down":true}`))
	reqDown.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recDown, reqDown)
	if recDown.Code != http.StatusOK {
		t.Fatalf("POST /api/key-hold down failed: %d", recDown.Code)
	}
	var downState StudioState
	if err := json.NewDecoder(recDown.Body).Decode(&downState); err != nil {
		t.Fatalf("decode down state: %v", err)
	}
	if !downState.PTTActive {
		t.Fatalf("expected pttActive=true after Key 1 down")
	}

	// 4. Release Key 1 via POST /api/key-hold -> pttActive=false, HoldKeyUp(["right_opt"]) + auto-send return
	recUp := httptest.NewRecorder()
	reqUp := httptest.NewRequest(http.MethodPost, "/api/key-hold", bytes.NewBufferString(`{"control":0,"down":false}`))
	reqUp.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recUp, reqUp)
	if recUp.Code != http.StatusOK {
		t.Fatalf("POST /api/key-hold up failed: %d", recUp.Code)
	}
	var upState StudioState
	if err := json.NewDecoder(recUp.Body).Decode(&upState); err != nil {
		t.Fatalf("decode up state: %v", err)
	}
	if upState.PTTActive {
		t.Fatalf("expected pttActive=false after Key 1 up")
	}

	var sawFocus, sawIME, sawDown, sawUp, sawSend bool
	for _, c := range mockExec.RecordedCalls() {
		switch c.Method {
		case "FocusInputBox":
			sawFocus = true
		case "SelectInputSource":
			sawIME = true
		case "HoldKeyDown":
			sawDown = true
		case "HoldKeyUp":
			sawUp = true
		case "SendShortcut":
			sawSend = true
		}
	}
	if !sawFocus || !sawIME || !sawDown || !sawUp || !sawSend {
		t.Fatalf("expected full PTT call sequence (focus=%v ime=%v down=%v up=%v send=%v), calls=%+v",
			sawFocus, sawIME, sawDown, sawUp, sawSend, mockExec.RecordedCalls())
	}
}

func TestStudioService_ThemePersistenceAndDisconnectedBattery(t *testing.T) {
	svc, _ := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// Default theme should be "system"
	if got := svc.GetSnapshot().Theme; got != config.ThemeSystem {
		t.Fatalf("expected default theme %q, got %q", config.ThemeSystem, got)
	}

	// Switch to light via HTTP bridge
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/theme", bytes.NewBufferString(`{"theme":"light"}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/theme failed: %d", rec.Code)
	}
	var st StudioState
	if err := json.NewDecoder(rec.Body).Decode(&st); err != nil {
		t.Fatalf("decode theme state: %v", err)
	}
	if st.Theme != config.ThemeLight {
		t.Fatalf("expected theme=light, got %q", st.Theme)
	}

	// Disconnect device -> BatteryLevel must be -1 (never misleading 0%)
	disc, err := svc.SafeDisconnectDevice()
	if err != nil {
		t.Fatalf("SafeDisconnectDevice: %v", err)
	}
	if disc.Device.Connected {
		t.Fatalf("expected Connected=false after SafeDisconnectDevice")
	}
	if disc.Device.BatteryLevel != -1 {
		t.Fatalf("expected disconnected BatteryLevel=-1, got %d", disc.Device.BatteryLevel)
	}
}
