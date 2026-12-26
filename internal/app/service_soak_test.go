package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/targets"
)

func TestStudioService_Phase7FeaturesAndDirtyCheck(t *testing.T) {
	svc, mockExec := newTestStudioService(t)
	mockExec.InputSources = []string{"com.apple.keylayout.ABC", "com.bytedance.inputmethod.doubaoime.pinyin"}

	// Wait for VirtualTransport's initial async startup telemetry (firmware/battery/online) to settle
	// and flush any pending coalesced broadcast before asserting idle dirty-check silence.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		snap := svc.GetSnapshot()
		if snap.Device.Connected && snap.Device.BodyOnline && snap.Device.BatteryLevel >= 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	svc.broadcastState()

	// 1. Structural dirty-check must emit 0 broadcasts on identical state and bump Revision only on change.
	var broadcasts atomic.Int64
	unsub := SubscribeState(svc, func(StudioState) {
		broadcasts.Add(1)
	})
	defer unsub()

	baseRev := svc.GetSnapshot().Revision
	if svc.broadcastState() {
		t.Fatalf("expected unchanged broadcastState to return false")
	}
	if broadcasts.Load() != 0 {
		t.Fatalf("expected 0 subscriber broadcasts on unchanged state, got %d", broadcasts.Load())
	}

	// Toggle reducedMotion & showHud & onboardingDismissed -> must bump revision & persist.
	st, err := svc.SetReducedMotion(true)
	if err != nil || !st.ReducedMotion || st.Revision <= baseRev {
		t.Fatalf("SetReducedMotion failed: st.ReducedMotion=%v rev=%d base=%d err=%v", st.ReducedMotion, st.Revision, baseRev, err)
	}
	st, err = svc.SetShowHUD(false)
	if err != nil || st.ShowHUD {
		t.Fatalf("SetShowHUD failed: st.ShowHUD=%v err=%v", st.ShowHUD, err)
	}
	st, err = svc.DismissOnboarding()
	if err != nil || !st.OnboardingDismissed {
		t.Fatalf("DismissOnboarding failed: st.OnboardingDismissed=%v err=%v", st.OnboardingDismissed, err)
	}

	// 2. KeyPreviews must react dynamically to PermissionRequest hook.
	if len(st.KeyPreviews) != 3 {
		t.Fatalf("expected 3 KeyPreviews, got %d", len(st.KeyPreviews))
	}
	if st.KeyPreviews[1].ActionID != targets.ActionSend {
		t.Fatalf("expected Key2 preview action=send while idle, got %+v", st.KeyPreviews[1])
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/hook/antigravity", bytes.NewBufferString(`{"hookEventName":"PermissionRequest","detail":"需要批准"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	HookHandler(svc).Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("hook POST status = %d", rec.Code)
	}
	afterHook := svc.GetSnapshot()
	if afterHook.KeyPreviews[1].ActionID != targets.ActionApprove || afterHook.KeyPreviews[1].Sublabel != "等待审批 · 双击拒绝" || afterHook.KeyPreviews[2].ActionID != targets.ActionNextLayer {
		t.Fatalf("expected Key2=approve (等待审批 · 双击拒绝) & Key3=next_layer on waiting_approval, got %+v", afterHook.KeyPreviews)
	}

	// 3. ResetLayer restores mutated keymap back to defaults.
	mutated := afterHook.Layers[0]
	mutated.Keys[1].Short = string(targets.ActionCommandPalette)
	if _, err := svc.UpdateLayerKeymap(mutated); err != nil {
		t.Fatalf("UpdateLayerKeymap: %v", err)
	}
	resetSt, err := svc.ResetLayer(0)
	if err != nil {
		t.Fatalf("ResetLayer(0): %v", err)
	}
	if resetSt.Layers[0].Keys[1].Short != string(targets.ActionSmartConfirm) {
		t.Fatalf("expected ResetLayer to restore smart_confirm, got %q", resetSt.Layers[0].Keys[1].Short)
	}

	// 4. RunSelfCheck detects Doubao IME and reports non-negative latencies.
	report := svc.RunSelfCheck()
	if len(report.Items) < 5 {
		t.Fatalf("expected >= 5 self-check items, got %d", len(report.Items))
	}
	foundDoubaoPass := false
	for _, item := range report.Items {
		if item.ID == "doubao_ime" && item.Status == "pass" && strings.Contains(item.Detail, "doubaoime") {
			foundDoubaoPass = true
		}
	}
	if !foundDoubaoPass {
		t.Fatalf("expected doubao_ime pass in self-check report, got %+v", report.Items)
	}

	// 5. ExportConfig / ImportConfig round-trip via HTTP bridge.
	handler := NewHTTPBridgeHandler(svc)
	_, err = svc.SaveCustomProfile(CustomProfileInput{
		Name:         "RoundTrip App",
		AccentColor:  "#10b981",
		BundleIDs:    []string{"com.example.roundtrip"},
		ProcessNames: []string{"RoundTrip"},
	})
	if err != nil {
		t.Fatalf("SaveCustomProfile: %v", err)
	}

	recExp := httptest.NewRecorder()
	handler.ServeHTTP(recExp, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/config/export", nil))
	if recExp.Code != http.StatusOK {
		t.Fatalf("GET /api/config/export status = %d", recExp.Code)
	}
	var expResp struct {
		JSON string `json:"json"`
	}
	if err := json.NewDecoder(recExp.Body).Decode(&expResp); err != nil || !strings.Contains(expResp.JSON, "roundtrip-app") {
		t.Fatalf("unexpected export payload: err=%v json=%s", err, expResp.JSON)
	}

	// Mutate state & delete profile, then re-import exported bundle.
	_, _ = svc.SetReducedMotion(false)
	_, _ = svc.DeleteCustomProfile("roundtrip-app")

	impBody, _ := json.Marshal(map[string]string{"json": expResp.JSON})
	recImp := httptest.NewRecorder()
	reqImp := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/config/import", bytes.NewReader(impBody))
	reqImp.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recImp, reqImp)
	if recImp.Code != http.StatusOK {
		t.Fatalf("POST /api/config/import status = %d body=%s", recImp.Code, recImp.Body.String())
	}
	var impState StudioState
	if err := json.NewDecoder(recImp.Body).Decode(&impState); err != nil {
		t.Fatalf("decode imported state: %v", err)
	}
	if !impState.ReducedMotion {
		t.Fatalf("expected ReducedMotion=true restored after import")
	}
	restoredProfile := false
	for _, tgt := range impState.Targets {
		if tgt.ID == "roundtrip-app" && tgt.Kind == "custom" {
			restoredProfile = true
		}
	}
	if !restoredProfile {
		t.Fatalf("expected roundtrip-app custom profile restored after import")
	}

	// 6. System sleep/wake must release active PTT and safely disconnect/reconnect AU05.
	if _, err := svc.SimulateKeyHold(int(au05.ControlKey1), true); err != nil {
		t.Fatalf("SimulateKeyHold down: %v", err)
	}
	if !svc.GetSnapshot().PTTActive {
		t.Fatalf("expected PTTActive=true before sleep")
	}
	HandleSystemSleep(svc)
	if svc.GetSnapshot().PTTActive {
		t.Fatalf("expected HandleSystemSleep to release active PTT")
	}
	if svc.GetSnapshot().Device.Connected {
		t.Fatalf("expected HandleSystemSleep to close AU05 cleanly")
	}
	HandleSystemWake(svc)
	if !svc.GetSnapshot().Device.Connected {
		t.Fatalf("expected HandleSystemWake to reconnect virtual AU05")
	}
}

func TestStudioService_Soak2000MixedOperations(t *testing.T) {
	svc, _ := newTestStudioService(t)

	// Warm up once before measuring baseline goroutines.
	_, _ = svc.SimulateInput(int(au05.ControlKey2), "short_press")
	runtime.GC()
	time.Sleep(25 * time.Millisecond)
	baselineGoroutines := runtime.NumGoroutine()

	exported, err := svc.ExportConfig()
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}

	statuses := []string{"idle", "running", "waiting_approval", "done"}
	for i := 0; i < 2000; i++ {
		switch i % 8 {
		case 0:
			_, _ = svc.SimulateKeyHold(int(au05.ControlKey1), true)
			_, _ = svc.SimulateKeyHold(int(au05.ControlKey1), false)
		case 1:
			_, _ = svc.SimulateInput(int(au05.ControlKey2), "short_press")
		case 2:
			_, _ = svc.SimulateInput(int(au05.ControlKey3), "short_press")
		case 3:
			_, _ = svc.SimulateStatus("antigravity", statuses[i%len(statuses)], "soak")
		case 4:
			_, _ = svc.SetLayer(i % 3)
		case 5:
			_ = svc.GetSnapshot()
		case 6:
			svc.broadcastState()
		case 7:
			if i%160 == 7 {
				if _, err := svc.ImportConfig(exported); err != nil {
					t.Fatalf("ImportConfig at iter %d: %v", i, err)
				}
			} else {
				_, _ = svc.SetTheme([]string{config.ThemeSystem, config.ThemeLight, config.ThemeDark}[i%3])
			}
		}
	}

	finalSnap := svc.GetSnapshot()
	if finalSnap.PTTActive {
		t.Fatalf("expected PTTActive=false after soak")
	}
	if finalSnap.Revision == 0 {
		t.Fatalf("expected non-zero monotonic revision after soak")
	}

	runtime.GC()
	time.Sleep(40 * time.Millisecond)
	afterGoroutines := runtime.NumGoroutine()
	if afterGoroutines > baselineGoroutines+2 {
		t.Fatalf("goroutine leak detected after 2,000 mixed ops: baseline=%d after=%d", baselineGoroutines, afterGoroutines)
	}
}
