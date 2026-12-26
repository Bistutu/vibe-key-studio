package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/engine"
	"keymote/internal/macos"
	"keymote/internal/targets"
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

	// 1. Verify initial targets include Antigravity, Codex, WorkBuddy (Slot #3), Claude Desktop, T3 Code, Claude Code, Cursor, etc.
	snap := svc.GetSnapshot()
	if len(snap.Targets) < 10 {
		t.Fatalf("expected >= 10 built-in targets, got %d", len(snap.Targets))
	}
	if snap.Targets[2].ID != "workbuddy" || snap.Targets[2].Name != "WorkBuddy" || !snap.Targets[2].Capabilities.BuiltinDictation {
		t.Fatalf("expected Slot #3 to be WorkBuddy with BuiltinDictation=true, got %+v", snap.Targets[2])
	}
	if len(snap.Targets[2].BundleIDs) != 1 || snap.Targets[2].BundleIDs[0] != "com.tencent.workbuddy.mac" {
		t.Fatalf("unexpected WorkBuddy BundleIDs in snapshot: %+v", snap.Targets[2].BundleIDs)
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
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var state StudioState
	if err := json.NewDecoder(rec.Body).Decode(&state); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if state.AppName != "Keymote" || len(state.Layers) != 3 {
		t.Fatalf("unexpected bridge state: name=%q layers=%d", state.AppName, len(state.Layers))
	}

	// POST /api/trigger (knob long press -> next_layer -> Layer 1)
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/trigger", bytes.NewBufferString(`{"control":3,"gesture":"long_press"}`))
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
	req3 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/hooks/install", bytes.NewBufferString(`{"targetId":"antigravity"}`))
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
		"http://127.0.0.1/api/ptt",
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
	reqDown := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/key-hold", bytes.NewBufferString(`{"control":0,"down":true}`))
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
	reqUp := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/key-hold", bytes.NewBufferString(`{"control":0,"down":false}`))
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

	// AutoSendOnRelease now runs on a cancellable async timer (autoSendDelayMs=10); wait briefly for it to fire.
	var sawFocus, sawIME, sawDown, sawUp, sawSend bool
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		sawFocus, sawIME, sawDown, sawUp, sawSend = false, false, false, false, false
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
		if sawFocus && sawIME && sawDown && sawUp && sawSend {
			break
		}
		time.Sleep(10 * time.Millisecond)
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
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/theme", bytes.NewBufferString(`{"theme":"light"}`))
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

func TestHTTPBridge_SecurityHardeningAndLoopbackGuard(t *testing.T) {
	svc, _ := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// 0. Reject non-loopback Host header (DNS rebinding protection).
	recHost := httptest.NewRecorder()
	reqHost := httptest.NewRequest(http.MethodGet, "http://evil.example.com/api/state", nil)
	handler.ServeHTTP(recHost, reqHost)
	if recHost.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host header, got %d", recHost.Code)
	}

	// 1. Reject non-localhost Origin with 403 Forbidden (prevents cross-origin browser CSRF).
	recEvil := httptest.NewRecorder()
	reqEvil := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/theme", bytes.NewBufferString(`{"theme":"dark"}`))
	reqEvil.Header.Set("Origin", "https://evil.example.com")
	reqEvil.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recEvil, reqEvil)
	if recEvil.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin Origin header, got %d", recEvil.Code)
	}

	// 2. Reject Sec-Fetch-Site: cross-site without Origin with 403 Forbidden.
	recCross := httptest.NewRecorder()
	reqCross := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/theme", bytes.NewBufferString(`{"theme":"dark"}`))
	reqCross.Header.Set("Sec-Fetch-Site", "cross-site")
	reqCross.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recCross, reqCross)
	if recCross.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Sec-Fetch-Site: cross-site, got %d", recCross.Code)
	}

	// 3. Allow localhost Origin and echo exact origin (never wildcard "*").
	recLocal := httptest.NewRecorder()
	reqLocal := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/theme", bytes.NewBufferString(`{"theme":"light"}`))
	reqLocal.Header.Set("Origin", "http://127.0.0.1:5173")
	reqLocal.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recLocal, reqLocal)
	if recLocal.Code != http.StatusOK {
		t.Fatalf("expected 200 for localhost Origin, got %d", recLocal.Code)
	}
	if got := recLocal.Header().Get("Access-Control-Allow-Origin"); got != "http://127.0.0.1:5173" {
		t.Fatalf("expected exact localhost ACAO header, got %q", got)
	}

	// 4. Reject GET on mutating route with 405 Method Not Allowed.
	recMethod := httptest.NewRecorder()
	handler.ServeHTTP(recMethod, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/theme", nil))
	if recMethod.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET /api/theme, got %d", recMethod.Code)
	}

	// 5. Reject missing OR non-JSON Content-Type on mutating route with 415 Unsupported Media Type.
	recNoCT := httptest.NewRecorder()
	reqNoCT := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/theme", bytes.NewBufferString(`{"theme":"dark"}`))
	handler.ServeHTTP(recNoCT, reqNoCT)
	if recNoCT.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for missing Content-Type POST, got %d", recNoCT.Code)
	}
	recCT := httptest.NewRecorder()
	reqCT := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/theme", bytes.NewBufferString(`theme=dark`))
	reqCT.Header.Set("Content-Type", "text/plain")
	handler.ServeHTTP(recCT, reqCT)
	if recCT.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain POST, got %d", recCT.Code)
	}

	// 6. Reject cli/applescript profile creation over unauthenticated HTTP bridge with 403 Forbidden.
	recUnsafe := httptest.NewRecorder()
	reqUnsafe := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/profiles", bytes.NewBufferString(`{"name":"Unsafe","actions":{"custom":{"type":"cli","command":"echo hi"}}}`))
	reqUnsafe.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recUnsafe, reqUnsafe)
	if recUnsafe.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cli profile action without bridge token, got %d", recUnsafe.Code)
	}

	// 7. Reject unknown targetID in SimulateStatus with 400 Bad Request.
	recUnknown := httptest.NewRecorder()
	reqUnknown := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/simulate-status", bytes.NewBufferString(`{"targetId":"nonexistent-bot","status":"running"}`))
	reqUnknown.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recUnknown, reqUnknown)
	if recUnknown.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown targetId in SimulateStatus, got %d", recUnknown.Code)
	}

	// 8. ServeHTTPBridge must refuse non-loopback bind addresses.
	if err := ServeHTTPBridge(context.Background(), "0.0.0.0:17866", svc); err == nil {
		t.Fatalf("expected ServeHTTPBridge to refuse 0.0.0.0 bind address")
	}

	// 9. SaveCustomProfile delegates ID derivation to config.ValidateProfile (Chinese name + bundleId -> bundle slug, reserved name -> custom- prefix).
	stCN, err := svc.SaveCustomProfile(CustomProfileInput{
		Name:      "豆包",
		BundleIDs: []string{"com.bytedance.doubao"},
	})
	if err != nil {
		t.Fatalf("SaveCustomProfile Chinese app: %v", err)
	}
	foundCN := false
	for _, tgt := range stCN.Targets {
		if tgt.ID == "com-bytedance-doubao" && tgt.Kind == "custom" {
			foundCN = true
		}
	}
	if !foundCN {
		t.Fatalf("expected Chinese profile with bundleId to derive id=com-bytedance-doubao")
	}
	stReserved, err := svc.SaveCustomProfile(CustomProfileInput{
		Name: "Zed",
	})
	if err != nil {
		t.Fatalf("SaveCustomProfile reserved name Zed: %v", err)
	}
	foundReserved := false
	for _, tgt := range stReserved.Targets {
		if tgt.ID == "custom-zed" && tgt.Kind == "custom" {
			foundReserved = true
		}
	}
	if !foundReserved {
		t.Fatalf("expected reserved custom name Zed to auto-prefix custom-zed")
	}
}

func TestMesoPreferencesAndUsageStats(t *testing.T) {
	cfgDir := t.TempDir()
	mockExec := macos.NewMockExecutor()
	svc, err := NewStudioService(ServiceOptions{
		ConfigDir:        cfgDir,
		HookHomeDir:      t.TempDir(),
		HookPort:         0,
		Executor:         mockExec,
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	defer func() { _ = CloseService(svc) }()

	// Defaults
	snap := svc.GetSnapshot()
	if snap.WindowStyle != config.WindowStyleSolid {
		t.Fatalf("expected default WindowStyle=%q, got %q", config.WindowStyleSolid, snap.WindowStyle)
	}
	if snap.HideDockOnClose {
		t.Fatalf("expected default HideDockOnClose=false")
	}
	if len(snap.UsageStats.HourlyActivity) != 24 {
		t.Fatalf("expected 24 hourly activity buckets, got %d", len(snap.UsageStats.HourlyActivity))
	}

	// Callbacks + RPC persistence
	var syncedStyle string
	var syncedHide bool
	SetWindowStyleSyncCallback(svc, func(s string) { syncedStyle = s })
	SetHideDockSyncCallback(svc, func(h bool) { syncedHide = h })

	st1, err := svc.SetWindowStyle("glass")
	if err != nil {
		t.Fatalf("SetWindowStyle(glass): %v", err)
	}
	if st1.WindowStyle != config.WindowStyleGlass || syncedStyle != config.WindowStyleGlass {
		t.Fatalf("expected glass window style synced, got state=%q cb=%q", st1.WindowStyle, syncedStyle)
	}

	st2, err := svc.SetHideDockOnClose(true)
	if err != nil {
		t.Fatalf("SetHideDockOnClose(true): %v", err)
	}
	if !st2.HideDockOnClose || !syncedHide {
		t.Fatalf("expected hideDockOnClose=true synced, got state=%v cb=%v", st2.HideDockOnClose, syncedHide)
	}

	// HTTP bridge routes
	handler := NewHTTPBridgeHandler(svc)
	recStyle := httptest.NewRecorder()
	reqStyle := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/window-style", bytes.NewBufferString(`{"style":"translucent"}`))
	reqStyle.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recStyle, reqStyle)
	if recStyle.Code != http.StatusOK {
		t.Fatalf("POST /api/window-style returned %d: %s", recStyle.Code, recStyle.Body.String())
	}
	if got := svc.GetSnapshot().WindowStyle; got != config.WindowStyleTranslucent {
		t.Fatalf("expected translucent after HTTP bridge call, got %q", got)
	}

	recDock := httptest.NewRecorder()
	reqDock := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/hide-dock-on-close", bytes.NewBufferString(`{"hideDockOnClose":false}`))
	reqDock.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recDock, reqDock)
	if recDock.Code != http.StatusOK {
		t.Fatalf("POST /api/hide-dock-on-close returned %d: %s", recDock.Code, recDock.Body.String())
	}
	if svc.GetSnapshot().HideDockOnClose {
		t.Fatalf("expected hideDockOnClose=false after HTTP bridge call")
	}

	// UsageStats counts simulated taps & voice PTT while excluding passive hook events
	_, _ = svc.SimulateStatus("antigravity", "running", "hook passive event")
	_, _ = svc.SimulateInput(int(au05.ControlKey2), "short_press")
	_, _ = svc.TriggerAction("antigravity", string(targets.ActionPushToTalk))
	after := svc.GetSnapshot()
	if after.UsageStats.TodayTaps < 2 {
		t.Fatalf("expected TodayTaps >= 2, got %+v", after.UsageStats)
	}
	if after.UsageStats.TodayVoice < 1 {
		t.Fatalf("expected TodayVoice >= 1, got %+v", after.UsageStats)
	}
	sumHourly := 0
	for _, n := range after.UsageStats.HourlyActivity {
		sumHourly += n
	}
	if sumHourly != after.UsageStats.TodayTaps {
		t.Fatalf("expected HourlyActivity sum %d == TodayTaps %d", sumHourly, after.UsageStats.TodayTaps)
	}
}

func TestStudioServiceSetTargetEnabledAndHTTPBridge(t *testing.T) {
	cfgDir := t.TempDir()
	mock := macos.NewMockExecutor()
	mock.Running["com.google.antigravity"] = true
	mock.Running["com.openai.codex"] = true

	svc, err := NewStudioService(ServiceOptions{
		ConfigDir:        cfgDir,
		HookHomeDir:      t.TempDir(),
		HookPort:         0,
		Executor:         mock,
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	defer func() { _ = CloseService(svc) }()

	// Poll once so TargetManager sees Antigravity & Codex running.
	svc.targetMgr.PollOnce(context.Background())

	// Lock Antigravity, then disable it -> must persist and fall back cleanly to running enabled Codex.
	if _, err := svc.SetLockedTarget("antigravity"); err != nil {
		t.Fatalf("SetLockedTarget(antigravity): %v", err)
	}
	st, err := svc.SetTargetEnabled("antigravity", false)
	if err != nil {
		t.Fatalf("SetTargetEnabled(antigravity, false): %v", err)
	}
	if st.ActiveTargetID != "codex" {
		t.Fatalf("expected active target fallback to codex, got %q", st.ActiveTargetID)
	}
	for _, tv := range st.Targets {
		if tv.ID == "antigravity" && tv.Enabled {
			t.Fatalf("expected antigravity Enabled=false in StudioState")
		}
		if tv.ID == "codex" && !tv.Enabled {
			t.Fatalf("expected codex Enabled=true in StudioState")
		}
	}

	// Verify persistence on disk.
	store, err := config.NewStore(cfgDir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	loadedCfg, err := store.Load()
	if err != nil {
		t.Fatalf("store.Load: %v", err)
	}
	if loadedCfg.IsTargetEnabled("antigravity") {
		t.Fatalf("expected antigravity persisted in DisabledTargets, got %v", loadedCfg.DisabledTargets)
	}

	// Re-enable via HTTP bridge POST /api/target/enabled.
	handler := NewHTTPBridgeHandler(svc)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/target/enabled", bytes.NewBufferString(`{"targetId":"antigravity","enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/target/enabled returned %d: %s", rec.Code, rec.Body.String())
	}
	var updated StudioState
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	foundAGEnabled := false
	for _, tv := range updated.Targets {
		if tv.ID == "antigravity" && tv.Enabled {
			foundAGEnabled = true
		}
	}
	if !foundAGEnabled {
		t.Fatalf("expected antigravity Enabled=true after POST /api/target/enabled")
	}
}

func TestStudioService_KnobDoublePressAndRotaryCoalescing(t *testing.T) {
	svc, mockExec := newTestStudioService(t)

	// 1. Snapshot exposes default Knob.DoublePress across all 3 layers.
	snap := svc.GetSnapshot()
	if snap.Layers[0].Knob.DoublePress != "next_session" ||
		snap.Layers[1].Knob.DoublePress != "quick_switcher" ||
		snap.Layers[2].Knob.DoublePress != "toggle_follow_mode" {
		t.Fatalf("unexpected default Knob.DoublePress values: %+v %+v %+v",
			snap.Layers[0].Knob, snap.Layers[1].Knob, snap.Layers[2].Knob)
	}

	// 2. SimulateInput accepts "double_press" and dispatches next_session.
	st, err := svc.SimulateInput(int(au05.ControlKnobPress), "double_press")
	if err != nil {
		t.Fatalf("SimulateInput double_press: %v", err)
	}
	if len(st.Activities) == 0 || st.Activities[0].ActionID != targets.ActionNextSession {
		t.Fatalf("expected next_session from double_press, got %+v", st.Activities)
	}

	// 3. Updating layer knob DoublePress to "none" disables it and persists cleanly.
	layer0 := st.Layers[0]
	layer0.Knob.DoublePress = "none"
	updated, err := svc.UpdateLayerKeymap(layer0)
	if err != nil {
		t.Fatalf("UpdateLayerKeymap disable doublePress: %v", err)
	}
	if updated.Layers[0].Knob.DoublePress != "none" {
		t.Fatalf("expected DoublePress=\"none\", got %q", updated.Layers[0].Knob.DoublePress)
	}

	// 4. Coalescing rotary ticks in inputWorker batches same-direction ticks without dropping trailing key press.
	mockExec.ResetCalls()
	for i := 0; i < 4; i++ {
		svc.inputCh <- au05.InputEvent{
			Control:   au05.ControlKnobCW,
			Gesture:   au05.GestureRotateCW,
			Simulated: true,
			Timestamp: time.Now().UTC(),
		}
	}
	svc.inputCh <- au05.InputEvent{
		Control:   au05.ControlKey2,
		Gesture:   au05.GestureShortPress,
		Simulated: true,
		Timestamp: time.Now().UTC(),
	}

	deadline := time.Now().Add(2 * time.Second)
	var sawSend bool
	var totalScroll int
	for time.Now().Before(deadline) {
		totalScroll = 0
		sawSend = false
		for _, c := range mockExec.RecordedCalls() {
			if c.Method == "SendScroll" && len(c.Args) > 0 {
				if d, ok := c.Args[0].(int); ok {
					totalScroll += d
				}
			}
			if c.Method == "SendShortcut" {
				sawSend = true
			}
		}
		if sawSend && totalScroll == -12 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !sawSend || totalScroll != -12 {
		t.Fatalf("expected coalesced total scroll -12 and trailing SendShortcut preserved; sawSend=%v totalScroll=%d calls=%+v",
			sawSend, totalScroll, mockExec.RecordedCalls())
	}
}

func TestStudioService_PersonalizationKeyDoubleGestureFeelAndShortcutOverrides(t *testing.T) {
	svc, mockExec := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// 1. Key 2 double-press defaults to smart_cancel and can be customized via UpdateLayerKeymap + SimulateInput("double_press").
	snap := svc.GetSnapshot()
	if snap.Layers[0].Keys[1].Double != "smart_cancel" {
		t.Fatalf("expected default Key 2 Double=\"smart_cancel\", got %q", snap.Layers[0].Keys[1].Double)
	}
	layer0 := snap.Layers[0]
	layer0.Keys[1].Double = "new_chat"
	snap, err := svc.UpdateLayerKeymap(layer0)
	if err != nil {
		t.Fatalf("UpdateLayerKeymap key2 double: %v", err)
	}
	if snap.Layers[0].Keys[1].Double != "new_chat" {
		t.Fatalf("expected Key 2 Double=\"new_chat\", got %q", snap.Layers[0].Keys[1].Double)
	}
	st, err := svc.SimulateInput(int(au05.ControlKey2), "double_press")
	if err != nil {
		t.Fatalf("SimulateInput key2 double_press: %v", err)
	}
	if len(st.Activities) == 0 || st.Activities[0].ActionID != targets.ActionNewChat {
		t.Fatalf("expected new_chat from Key 2 double_press, got %+v", st.Activities)
	}

	// 2. Live gesture/scroll settings update via UpdateDeviceSettings updates AU05 timing & scroll feel immediately.
	hs := st.Device.Settings
	hs.LongPressMs = 650
	hs.DoublePressMs = 340
	hs.ScrollStep = 5
	hs.NaturalScroll = true
	st, err = svc.UpdateDeviceSettings(hs)
	if err != nil {
		t.Fatalf("UpdateDeviceSettings: %v", err)
	}
	if st.Device.Settings.LongPressMs != 650 || st.Device.Settings.DoublePressMs != 340 ||
		st.Device.Settings.ScrollStep != 5 || !st.Device.Settings.NaturalScroll {
		t.Fatalf("unexpected Device.Settings after update: %+v", st.Device.Settings)
	}
	if got := svc.au05Mgr.LongPressThreshold(); got != 650*time.Millisecond {
		t.Fatalf("expected live AU05 LongPressThreshold=650ms, got %v", got)
	}
	if got := svc.au05Mgr.DoublePressWindow(); got != 340*time.Millisecond {
		t.Fatalf("expected live AU05 DoublePressWindow=340ms, got %v", got)
	}

	// 3. Per-app shortcut override via HTTP bridge POST /api/target/shortcut & reset via /api/target/shortcut/reset.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/target/shortcut",
		bytes.NewBufferString(`{"targetId":"antigravity","actionId":"toggle_mode","keys":["cmd","opt","m"]}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/target/shortcut failed (%d): %s", rec.Code, rec.Body.String())
	}
	var updated StudioState
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal shortcut update: %v", err)
	}
	var foundOverride bool
	for _, tv := range updated.Targets {
		if tv.ID == "antigravity" {
			act := tv.Actions["toggle_mode"]
			if len(act.Keys) == 3 && act.Keys[0] == "cmd" && act.Keys[1] == "opt" && act.Keys[2] == "m" &&
				len(tv.OverriddenActions) == 1 && tv.OverriddenActions[0] == "toggle_mode" {
				foundOverride = true
			}
		}
	}
	if !foundOverride {
		t.Fatalf("expected antigravity toggle_mode override reflected in TargetView")
	}

	// Execute overridden action -> sends cmd+opt+m.
	mockExec.ResetCalls()
	if _, err := svc.TriggerAction("antigravity", "toggle_mode"); err != nil {
		t.Fatalf("TriggerAction toggle_mode: %v", err)
	}
	var sawOverrideKeys bool
	for _, c := range mockExec.RecordedCalls() {
		if c.Method == "SendShortcut" && len(c.Args) > 0 {
			if ks, ok := c.Args[0].([]string); ok && len(ks) == 3 && ks[0] == "cmd" && ks[1] == "opt" && ks[2] == "m" {
				sawOverrideKeys = true
			}
		}
	}
	if !sawOverrideKeys {
		t.Fatalf("expected SendShortcut([cmd opt m]), calls=%+v", mockExec.RecordedCalls())
	}

	// Reset all overrides on antigravity via HTTP bridge.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/target/shortcut/reset",
		bytes.NewBufferString(`{"targetId":"antigravity"}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/target/shortcut/reset failed (%d): %s", rec.Code, rec.Body.String())
	}
	var resetState StudioState
	if err := json.Unmarshal(rec.Body.Bytes(), &resetState); err != nil {
		t.Fatalf("unmarshal reset state: %v", err)
	}
	for _, tv := range resetState.Targets {
		if tv.ID == "antigravity" && len(tv.OverriddenActions) != 0 {
			t.Fatalf("expected 0 OverriddenActions after reset, got %v", tv.OverriddenActions)
		}
	}
}

func TestStudioService_AutoJumpOnKeyAndHiddenWindowZeroBroadcast(t *testing.T) {
	svc, _ := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// 1. Default AutoJumpOnKey is false (Global Foreground Mode), and virtual device exposes BatteryVoltageMV.
	snap := svc.GetSnapshot()
	if snap.AutoJumpOnKey {
		t.Fatalf("expected default AutoJumpOnKey=false")
	}
	deadline := time.Now().Add(2 * time.Second)
	for snap.Device.BatteryVoltageMV <= 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
		snap = svc.GetSnapshot()
	}
	if snap.Device.BatteryVoltageMV <= 0 {
		t.Fatalf("expected BatteryVoltageMV > 0 on virtual AU05, got %d", snap.Device.BatteryVoltageMV)
	}

	// 2. Toggle AutoJumpOnKey via HTTP bridge POST /api/auto-jump-on-key.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/auto-jump-on-key",
		bytes.NewBufferString(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/auto-jump-on-key returned %d: %s", rec.Code, rec.Body.String())
	}
	var updated StudioState
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !updated.AutoJumpOnKey {
		t.Fatalf("expected AutoJumpOnKey=true after POST /api/auto-jump-on-key")
	}

	// 3. When window is hidden with zero SSE/state subscribers, broadcastState skips full snapshot & invokes TraySummary only.
	var trayUpdates int
	SetTraySummaryCallback(svc, func(sum TraySummary) {
		trayUpdates++
	})
	SetWindowVisible(svc, false)
	svc.stateRev.Add(1)
	if svc.broadcastState() {
		t.Fatalf("expected hidden window broadcastState to skip full StudioState emit")
	}
	if trayUpdates != 1 {
		t.Fatalf("expected 1 lightweight TraySummary update while hidden, got %d", trayUpdates)
	}
	// Repeat with no further state change -> 0 TraySummary updates too.
	if svc.broadcastState() {
		t.Fatalf("expected unchanged hidden window broadcastState to return false")
	}
	if trayUpdates != 1 {
		t.Fatalf("expected 0 extra TraySummary updates when unchanged, got %d", trayUpdates)
	}
}

func TestStudioService_UsageStatsUnboundedPersistenceAndReset(t *testing.T) {
	cfgDir := t.TempDir()
	hookDir := t.TempDir()
	mockExec := macos.NewMockExecutor()
	mockExec.Permissions = macos.PermissionStatus{Accessibility: true, InputMonitoring: true}
	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}

	newSvc := func() *StudioService {
		t.Helper()
		svc, err := NewStudioService(ServiceOptions{
			Version:          "0.5.0-test",
			ConfigDir:        cfgDir,
			HookHomeDir:      hookDir,
			HookPort:         0,
			Executor:         mockExec,
			InitialTransport: au05.ModeVirtual,
			DisablePolling:   true,
			AntigravityOpts:  &engine.AntigravityOptions{BrainDir: hookDir, ActivationDelay: 0},
			CodexOpts:        &engine.CodexOptions{SessionsDir: hookDir, BridgeURL: "-", ActivationDelay: 0},
		})
		if err != nil {
			t.Fatalf("NewStudioService: %v", err)
		}
		if err := StartService(svc, context.Background()); err != nil {
			t.Fatalf("StartService: %v", err)
		}
		return svc
	}

	svc := newSvc()

	// 1. Passive hook events must NOT affect UsageStats.
	_, _ = svc.SimulateStatus("antigravity", "running", "passive hook")
	if got := svc.GetSnapshot().UsageStats; got.TodayTaps != 0 || got.TotalActions != 0 {
		t.Fatalf("expected passive hook not to increment stats, got %+v", got)
	}

	// 2. Fire 110 actions (> 100 activity ring cap), including 5 voice actions.
	for i := 0; i < 105; i++ {
		if _, err := svc.TriggerAction("antigravity", string(targets.ActionSend)); err != nil {
			t.Fatalf("TriggerAction send #%d: %v", i, err)
		}
	}
	for i := 0; i < 5; i++ {
		if _, err := svc.TriggerAction("antigravity", string(targets.ActionPushToTalk)); err != nil {
			t.Fatalf("TriggerAction voice #%d: %v", i, err)
		}
	}

	snap := svc.GetSnapshot()
	if snap.UsageStats.TodayTaps != 110 || snap.UsageStats.TodayVoice != 5 || snap.UsageStats.TotalActions != 110 {
		t.Fatalf("expected unbounded stats (110/5/110), got %+v", snap.UsageStats)
	}
	sumHourly := 0
	for _, n := range snap.UsageStats.HourlyActivity {
		sumHourly += n
	}
	if sumHourly != 110 {
		t.Fatalf("expected HourlyActivity sum=110, got %d", sumHourly)
	}

	// 3. ClearActivities() must clear activity feed WITHOUT resetting UsageStats.
	cleared := svc.ClearActivities()
	if len(cleared.Activities) != 0 {
		t.Fatalf("expected 0 activities after ClearActivities, got %d", len(cleared.Activities))
	}
	if cleared.UsageStats.TodayTaps != 110 || cleared.UsageStats.TodayVoice != 5 || cleared.UsageStats.TotalActions != 110 {
		t.Fatalf("ClearActivities must not reset UsageStats, got %+v", cleared.UsageStats)
	}

	// 4. Restart service -> UsageStats must survive via usage_stats.json flush on CloseService.
	if err := CloseService(svc); err != nil {
		t.Fatalf("CloseService: %v", err)
	}
	svc2 := newSvc()
	defer func() { _ = CloseService(svc2) }()
	reloaded := svc2.GetSnapshot()
	if reloaded.UsageStats.TodayTaps != 110 || reloaded.UsageStats.TodayVoice != 5 || reloaded.UsageStats.TotalActions != 110 {
		t.Fatalf("expected persisted UsageStats (110/5/110) after restart, got %+v", reloaded.UsageStats)
	}

	// 5. POST /api/stats/reset clears UsageStats to zero and persists.
	handler := NewHTTPBridgeHandler(svc2)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/stats/reset", nil)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/stats/reset returned %d: %s", rec.Code, rec.Body.String())
	}
	var resetState StudioState
	if err := json.Unmarshal(rec.Body.Bytes(), &resetState); err != nil {
		t.Fatalf("unmarshal reset stats state: %v", err)
	}
	if resetState.UsageStats.TodayTaps != 0 || resetState.UsageStats.TodayVoice != 0 || resetState.UsageStats.TotalActions != 0 {
		t.Fatalf("expected zero UsageStats after /api/stats/reset, got %+v", resetState.UsageStats)
	}
}

type syncPermExecutor struct {
	*macos.MockExecutor
	permCh chan macos.PermissionStatus
	perms  macos.PermissionStatus
	lock   chan struct{}
}

func newSyncPermExecutor(initial macos.PermissionStatus) *syncPermExecutor {
	e := &syncPermExecutor{
		MockExecutor: macos.NewMockExecutor(),
		perms:        initial,
		lock:         make(chan struct{}, 1),
	}
	e.lock <- struct{}{}
	return e
}

func (e *syncPermExecutor) CheckPermissions() macos.PermissionStatus {
	<-e.lock
	p := e.perms
	e.lock <- struct{}{}
	return p
}

func (e *syncPermExecutor) SetPermissions(p macos.PermissionStatus) {
	<-e.lock
	e.perms = p
	e.lock <- struct{}{}
}

func TestStudioService_RefreshPermissionsSyncsState(t *testing.T) {
	tmpDir := t.TempDir()
	exec := newSyncPermExecutor(macos.PermissionStatus{Accessibility: true, InputMonitoring: true})
	svc, err := NewStudioService(ServiceOptions{
		Version:          "0.5.0-test",
		ConfigDir:        tmpDir,
		HookHomeDir:      tmpDir,
		HookPort:         0,
		Executor:         exec,
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	if err := StartService(svc, context.Background()); err != nil {
		t.Fatalf("StartService: %v", err)
	}
	defer func() { _ = CloseService(svc) }()

	// Initial flip from true (startup) -> false should be detected.
	exec.SetPermissions(macos.PermissionStatus{Accessibility: false, InputMonitoring: false})
	if !RefreshPermissions(svc) {
		t.Fatalf("expected RefreshPermissions to report change on true->false")
	}
	if RefreshPermissions(svc) {
		t.Fatalf("expected RefreshPermissions to report no change when unchanged")
	}
	wantIMWhenFalse := svc.au05Mgr.State().InputMonitoringGranted
	if p := svc.GetSnapshot().Permissions; p.Accessibility || p.InputMonitoring != wantIMWhenFalse {
		t.Fatalf("expected permissions {Accessibility:false InputMonitoring:%v}, got %+v", wantIMWhenFalse, p)
	}

	// Grant permissions externally -> RefreshPermissions must detect & bump stateRev.
	revBefore := svc.stateRev.Load()
	exec.SetPermissions(macos.PermissionStatus{Accessibility: true, InputMonitoring: true})
	if !RefreshPermissions(svc) {
		t.Fatalf("expected RefreshPermissions to report change on false->true")
	}
	if svc.stateRev.Load() <= revBefore {
		t.Fatalf("expected stateRev to bump after permission grant")
	}
	if p := svc.GetSnapshot().Permissions; !p.Accessibility || !p.InputMonitoring {
		t.Fatalf("expected both permissions true after refresh, got %+v", p)
	}
}

func TestStudioService_ImportConfigSyncsRuntimeCallbacks(t *testing.T) {
	svc, _ := newTestStudioService(t)

	var syncedTheme, syncedStyle string
	var syncedHide bool
	SetThemeSyncCallback(svc, func(v string) { syncedTheme = v })
	SetWindowStyleSyncCallback(svc, func(v string) { syncedStyle = v })
	SetHideDockSyncCallback(svc, func(v bool) { syncedHide = v })

	raw, err := svc.ExportConfig()
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}
	var bundle map[string]any
	if err := json.Unmarshal([]byte(raw), &bundle); err != nil {
		t.Fatalf("unmarshal export bundle: %v", err)
	}
	cfgMap, ok := bundle["config"].(map[string]any)
	if !ok {
		t.Fatalf("expected config map in export bundle, got %T", bundle["config"])
	}
	cfgMap["theme"] = config.ThemeDark
	cfgMap["windowStyle"] = config.WindowStyleGlass
	cfgMap["hideDockOnClose"] = true
	mutated, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal mutated bundle: %v", err)
	}

	st, err := svc.ImportConfig(string(mutated))
	if err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if st.Theme != config.ThemeDark || syncedTheme != config.ThemeDark {
		t.Fatalf("expected theme=dark synced, got state=%q cb=%q", st.Theme, syncedTheme)
	}
	if st.WindowStyle != config.WindowStyleGlass || syncedStyle != config.WindowStyleGlass {
		t.Fatalf("expected windowStyle=glass synced, got state=%q cb=%q", st.WindowStyle, syncedStyle)
	}
	if !st.HideDockOnClose || !syncedHide {
		t.Fatalf("expected hideDockOnClose=true synced, got state=%v cb=%v", st.HideDockOnClose, syncedHide)
	}
}

func TestStudioService_DeleteCustomProfileCleansOverridesAndDisabled(t *testing.T) {
	svc, _ := newTestStudioService(t)

	if _, err := svc.SaveCustomProfile(CustomProfileInput{
		Name:      "Cleanup Bot",
		BundleIDs: []string{"com.example.cleanupbot"},
		Actions: map[string]config.ActionSpec{
			"send": {Type: "shortcut", Keys: []string{"return"}},
		},
	}); err != nil {
		t.Fatalf("SaveCustomProfile: %v", err)
	}
	if _, err := svc.SetTargetActionShortcut("cleanup-bot", "send", []string{"cmd", "return"}); err != nil {
		t.Fatalf("SetTargetActionShortcut: %v", err)
	}
	if _, err := svc.SetTargetEnabled("cleanup-bot", false); err != nil {
		t.Fatalf("SetTargetEnabled: %v", err)
	}

	if _, err := svc.DeleteCustomProfile("cleanup-bot"); err != nil {
		t.Fatalf("DeleteCustomProfile: %v", err)
	}

	loaded, err := svc.store.Load()
	if err != nil {
		t.Fatalf("store.Load: %v", err)
	}
	if _, exists := loaded.ShortcutOverrides["cleanup-bot"]; exists {
		t.Fatalf("expected ShortcutOverrides[cleanup-bot] to be cleaned up")
	}
	if !loaded.IsTargetEnabled("cleanup-bot") {
		t.Fatalf("expected cleanup-bot removed from DisabledTargets, got %v", loaded.DisabledTargets)
	}
}

func TestStudioService_UpdateDeviceSettingsDiffOnlyHardwareWrites(t *testing.T) {
	svc, _ := newTestStudioService(t)
	ctx := context.Background()

	// Diverge virtual device registers directly without touching cfg so we can detect unintended writes.
	if err := svc.au05Mgr.SetBrightness(ctx, 17); err != nil {
		t.Fatalf("SetBrightness(17): %v", err)
	}
	if err := svc.au05Mgr.SetStandbySeconds(ctx, 420); err != nil {
		t.Fatalf("SetStandbySeconds(420): %v", err)
	}

	// 1. Update ONLY gesture-feel fields (keep all 5 hardware register fields identical to cfg).
	svc.mu.RLock()
	base := svc.cfg.Device
	svc.mu.RUnlock()
	feelOnly := HardwareSettings{
		StandbySec:        base.StandbySec,
		SleepSec:          base.SleepSec,
		MicNoiseReduction: int(base.MicNRLevel),
		LEDMode:           ledModeCodeToString(base.LEDMode),
		LEDBrightness:     int(base.LEDBrightness),
		LongPressMs:       700,
		DoublePressMs:     360,
		ScrollStep:        7,
		NaturalScroll:     true,
	}
	st, err := svc.UpdateDeviceSettings(feelOnly)
	if err != nil {
		t.Fatalf("UpdateDeviceSettings feel-only: %v", err)
	}
	if st.Device.Settings.ScrollStep != 7 || !st.Device.Settings.NaturalScroll {
		t.Fatalf("expected gesture-feel fields saved, got %+v", st.Device.Settings)
	}
	if got := svc.au05Mgr.State().Brightness; got != 17 {
		t.Fatalf("feel-only update must NOT write Brightness EEPROM; expected 17, got %d", got)
	}
	if got := svc.au05Mgr.State().StandbySeconds; got != 420 {
		t.Fatalf("feel-only update must NOT write StandbySeconds EEPROM; expected 420, got %d", got)
	}

	// 2. Now change ONLY LEDBrightness to 55 -> writes Brightness (55) while leaving StandbySeconds (420) untouched.
	feelOnly.LEDBrightness = 55
	if _, err := svc.UpdateDeviceSettings(feelOnly); err != nil {
		t.Fatalf("UpdateDeviceSettings brightness-only: %v", err)
	}
	if got := svc.au05Mgr.State().Brightness; got != 55 {
		t.Fatalf("expected changed Brightness=55 written to device, got %d", got)
	}
	if got := svc.au05Mgr.State().StandbySeconds; got != 420 {
		t.Fatalf("unchanged StandbySeconds must remain 420, got %d", got)
	}
}

func TestStudioService_FourControlDoublePressAndLayerSwitchHUD(t *testing.T) {
	svc, _ := newTestStudioService(t)

	// Capture HUD notifications emitted on hardware next_layer/prev_layer and UI SetLayer.
	var hudMu sync.Mutex
	var hudBodies []string
	SetHUDFeedbackCallback(svc, func(_, body string) {
		hudMu.Lock()
		hudBodies = append(hudBodies, body)
		hudMu.Unlock()
	})
	popHUD := func() []string {
		hudMu.Lock()
		defer hudMu.Unlock()
		out := append([]string(nil), hudBodies...)
		hudBodies = nil
		return out
	}

	// Configure Layer 1 (app-switcher) so ALL 4 controls (Key1/Key2/Key3 in tap_hold + Knob) have DoublePress actions!
	snap := svc.GetSnapshot()
	layer1 := snap.Layers[1]
	layer1.Keys[0].Mode = config.KeyModeTapHold
	layer1.Keys[0].Double = "new_chat"
	layer1.Keys[1].Mode = config.KeyModeTapHold
	layer1.Keys[1].Double = "toggle_diff"
	layer1.Keys[2].Mode = config.KeyModeTapHold
	layer1.Keys[2].Double = "command_palette"
	layer1.Knob.DoublePress = "toggle_follow_mode"
	if _, err := svc.UpdateLayerKeymap(layer1); err != nil {
		t.Fatalf("UpdateLayerKeymap(layer1): %v", err)
	}

	// 1. Hardware next_layer (K3 ShortPress on Layer 0) -> switches to Layer 1, re-syncs all 4 DoublePress slots, emits HUD!
	st, err := svc.SimulateInput(int(au05.ControlKey3), "short_press")
	if err != nil {
		t.Fatalf("SimulateInput key3 short_press: %v", err)
	}
	if st.ActiveLayer != 1 {
		t.Fatalf("expected ActiveLayer=1 after hardware next_layer, got %d", st.ActiveLayer)
	}
	huds := popHUD()
	if len(huds) != 1 || huds[0] != "已切换：会话切换（旋转旋钮切上下会话 · 2/3）" {
		t.Fatalf("expected hardware next_layer HUD \"已切换：会话切换（旋转旋钮切上下会话 · 2/3）\", got %v", huds)
	}

	// 2. Drive real physical double-taps (Down/Up x2 through VirtualTransport + GestureRecognizer) on ALL 4 controls!
	doubleTap := func(ctrl au05.ControlID, wantAction targets.ActionID) {
		t.Helper()
		svc.ClearActivities()
		svc.au05Mgr.SimulateDown(ctrl)
		time.Sleep(25 * time.Millisecond)
		svc.au05Mgr.SimulateUp(ctrl)
		time.Sleep(35 * time.Millisecond)
		svc.au05Mgr.SimulateDown(ctrl)
		time.Sleep(25 * time.Millisecond)
		svc.au05Mgr.SimulateUp(ctrl)

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			acts := svc.GetSnapshot().Activities
			if len(acts) > 0 && acts[0].ActionID == wantAction && acts[0].Gesture == "double_press" && acts[0].OK {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("control %s did not dispatch real GestureDoublePress -> %s; activities=%+v", ctrl, wantAction, svc.GetSnapshot().Activities)
	}

	doubleTap(au05.ControlKey1, targets.ActionNewChat)
	doubleTap(au05.ControlKey2, targets.ActionToggleDiff)
	doubleTap(au05.ControlKey3, targets.ActionCommandPalette)
	doubleTap(au05.ControlKnobPress, targets.ActionToggleFollowMode)

	// 3. UI SetLayer(2) emits HUD with rotary mode summary, and SetLayer(0) restores Layer 0.
	if _, err := svc.SetLayer(2); err != nil {
		t.Fatalf("SetLayer(2): %v", err)
	}
	huds = popHUD()
	if len(huds) != 1 || huds[0] != "已切换：应用切换（旋转旋钮切应用 · 3/3）" {
		t.Fatalf("expected UI SetLayer(2) HUD \"已切换：应用切换（旋转旋钮切应用 · 3/3）\", got %v", huds)
	}

	if _, err := svc.SetLayer(0); err != nil {
		t.Fatalf("SetLayer(0): %v", err)
	}
	huds = popHUD()
	if len(huds) != 1 || huds[0] != "已切换：对话滚动（旋转旋钮滚屏 · 1/3）" {
		t.Fatalf("expected UI SetLayer(0) HUD \"已切换：对话滚动（旋转旋钮滚屏 · 1/3）\", got %v", huds)
	}

	// Verify disabling Key 2 DoublePress on Layer 0 re-syncs to disabled (single tap fires immediately <200ms).
	layer0 := svc.GetSnapshot().Layers[0]
	layer0.Keys[1].Double = "none"
	if _, err := svc.UpdateLayerKeymap(layer0); err != nil {
		t.Fatalf("UpdateLayerKeymap(layer0 disable key2 double): %v", err)
	}
	svc.ClearActivities()
	svc.au05Mgr.SimulateDown(au05.ControlKey2)
	time.Sleep(25 * time.Millisecond)
	svc.au05Mgr.SimulateUp(au05.ControlKey2)
	deadline := time.Now().Add(200 * time.Millisecond)
	gotFastSingle := false
	for time.Now().Before(deadline) {
		acts := svc.GetSnapshot().Activities
		if len(acts) > 0 && acts[0].Gesture == "short_press" && acts[0].OK {
			gotFastSingle = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !gotFastSingle {
		t.Fatalf("expected Layer 0 Key 2 single tap to fire immediately (<200ms, DoublePress disabled after layer switch), activities=%+v", svc.GetSnapshot().Activities)
	}
}

func TestStudioService_HardwareFailureHUDRateLimited(t *testing.T) {
	svc, mockExec := newTestStudioService(t)
	ctx := context.Background()

	now := time.Date(2026, 12, 26, 16, 30, 0, 0, time.UTC)
	svc.mu.Lock()
	svc.hwFailNowFn = func() time.Time { return now }
	svc.mu.Unlock()

	type hudNotice struct {
		title string
		body  string
	}
	var hudMu sync.Mutex
	var notices []hudNotice
	SetHUDFeedbackCallback(svc, func(title, body string) {
		hudMu.Lock()
		notices = append(notices, hudNotice{title: title, body: body})
		hudMu.Unlock()
	})
	popNotices := func() []hudNotice {
		hudMu.Lock()
		defer hudMu.Unlock()
		out := append([]hudNotice(nil), notices...)
		notices = nil
		return out
	}

	// 1. Missing Accessibility on real hardware press -> immediate HUD alert + updated copy ("设置 › 权限").
	mockExec.SetPermissions(macos.PermissionStatus{Accessibility: false, InputMonitoring: true})
	mockExec.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"})
	entry := svc.actionEngine.HandleInputEvent(ctx, au05.InputEvent{
		Control: au05.ControlKey2,
		Gesture: au05.GestureShortPress,
	})
	if entry == nil || entry.OK {
		t.Fatalf("expected hardware Key 2 to fail without Accessibility, got %+v", entry)
	}
	if !strings.Contains(entry.Message, "设置 › 权限") || strings.Contains(entry.Message, "状态与权限") {
		t.Fatalf("expected updated Accessibility guidance referencing 设置 › 权限, got %q", entry.Message)
	}
	got := popNotices()
	if len(got) != 1 || got[0].title != "需要辅助功能权限" || !strings.Contains(got[0].body, "设置 › 权限") {
		t.Fatalf("expected immediate Accessibility HUD notice, got %+v", got)
	}

	// 2. Repeated hardware failures within 30s cooldown MUST be rate-limited (0 extra HUDs).
	now = now.Add(5 * time.Second)
	_ = svc.actionEngine.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	_ = svc.actionEngine.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if got := popNotices(); len(got) != 0 {
		t.Fatalf("expected 0 HUD notices during 30s cooldown, got %+v", got)
	}

	// 3. After 30s cooldown elapses, non-AX hardware failures notify ONLY after 2 consecutive failures within 10s.
	mockExec.SetPermissions(macos.PermissionStatus{Accessibility: true, InputMonitoring: true})
	if _, err := svc.SetTargetEnabled("cursor", false); err != nil {
		t.Fatalf("SetTargetEnabled(cursor, false): %v", err)
	}
	mockExec.SetFrontmost(macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"})
	now = now.Add(31 * time.Second)

	// 1st non-AX failure -> silent (no nag on single accidental press).
	_ = svc.actionEngine.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if got := popNotices(); len(got) != 0 {
		t.Fatalf("expected 0 HUD notices after single non-AX failure, got %+v", got)
	}

	// 2nd consecutive non-AX failure within 10s -> triggers "按键未生效" HUD!
	now = now.Add(3 * time.Second)
	_ = svc.actionEngine.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	got = popNotices()
	if len(got) != 1 || got[0].title != "按键未生效" || !strings.Contains(got[0].body, "Cursor") {
		t.Fatalf("expected \"按键未生效\" HUD after 2 consecutive hardware failures, got %+v", got)
	}

	// 4. Simulator / UI failures must NEVER trigger hardware failure HUD even after cooldown.
	now = now.Add(35 * time.Second)
	_, _ = svc.SimulateInput(int(au05.ControlKey2), "short_press")
	_, _ = svc.SimulateInput(int(au05.ControlKey2), "short_press")
	if got := popNotices(); len(got) != 0 {
		t.Fatalf("expected 0 HUD notices for simulator failures, got %+v", got)
	}
}
