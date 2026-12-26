package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/macos"
	"keymote/internal/targets"
)

func TestStudioService_SixBuiltinPresetsK3DoubleTapAndDiscreteRotary(t *testing.T) {
	svc, mockExec := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)
	mockExec.Running["com.apple.finder"] = true

	// 1. Out-of-box default is classic_three_layer with 6 curated built-in presets.
	initSnap := svc.GetSnapshot()
	if initSnap.KeymapPreset != config.PresetClassicThreeLayer {
		t.Fatalf("expected default KeymapPreset=%q, got %q", config.PresetClassicThreeLayer, initSnap.KeymapPreset)
	}
	if len(initSnap.KeymapPresets) != 6 {
		t.Fatalf("expected 6 built-in KeymapPresets in snapshot, got %d", len(initSnap.KeymapPresets))
	}
	if !initSnap.KeymapPresets[0].IsDefault || !initSnap.KeymapPresets[0].Builtin {
		t.Fatalf("expected first preset to be default builtin, got %+v", initSnap.KeymapPresets[0])
	}

	// Verify all 6 built-in presets apply cleanly.
	for _, info := range initSnap.KeymapPresets {
		st, err := svc.ApplyKeymapPreset(info.ID)
		if err != nil {
			t.Fatalf("ApplyKeymapPreset(%q): %v", info.ID, err)
		}
		if st.KeymapPreset != info.ID || len(st.Layers) != info.LayerCount {
			t.Fatalf("ApplyKeymapPreset(%q) mismatch: got preset=%q layers=%d want layers=%d",
				info.ID, st.KeymapPreset, len(st.Layers), info.LayerCount)
		}
	}

	// 2. Switch to k3_mode_switch and speed up DoublePressMs (160ms) for deterministic real-hardware tests.
	k3St, err := svc.ApplyKeymapPreset(config.PresetK3ModeSwitch)
	if err != nil || k3St.KeymapPreset != config.PresetK3ModeSwitch {
		t.Fatalf("ApplyKeymapPreset(k3_mode_switch): err=%v preset=%q", err, k3St.KeymapPreset)
	}
	hs := k3St.Device.Settings
	hs.DoublePressMs = 160
	if _, err := svc.UpdateDeviceSettings(hs); err != nil {
		t.Fatalf("UpdateDeviceSettings: %v", err)
	}

	var hudMu sync.Mutex
	var huds []string
	SetHUDFeedbackCallback(svc, func(_, body string) {
		hudMu.Lock()
		huds = append(huds, body)
		hudMu.Unlock()
	})
	popHUDs := func() []string {
		hudMu.Lock()
		defer hudMu.Unlock()
		out := append([]string(nil), huds...)
		huds = nil
		return out
	}

	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	svc.targetMgr.HandleFrontmostApp(mockExec.Frontmost)

	// 3. Real hardware K2 single tap -> waits DoublePressMs -> fires ONLY send (ZERO cancel).
	svc.ClearActivities()
	mockExec.ResetCalls()
	svc.au05Mgr.SimulateDown(au05.ControlKey2)
	time.Sleep(25 * time.Millisecond)
	svc.au05Mgr.SimulateUp(au05.ControlKey2)

	deadline := time.Now().Add(1200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(svc.GetSnapshot().Activities) > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	acts := svc.GetSnapshot().Activities
	if len(acts) != 1 || acts[0].ActionID != targets.ActionSend || acts[0].Gesture != "short_press" {
		t.Fatalf("expected 1 short_press send on K2 single tap, got %+v", acts)
	}

	// 4. Real hardware K2 rapid double tap in idle -> fires ONLY stop (Esc), ZERO send, NEVER new_chat!
	svc.ClearActivities()
	mockExec.ResetCalls()
	svc.au05Mgr.SimulateDown(au05.ControlKey2)
	time.Sleep(25 * time.Millisecond)
	svc.au05Mgr.SimulateUp(au05.ControlKey2)
	time.Sleep(35 * time.Millisecond)
	svc.au05Mgr.SimulateDown(au05.ControlKey2)
	time.Sleep(25 * time.Millisecond)
	svc.au05Mgr.SimulateUp(au05.ControlKey2)

	deadline = time.Now().Add(1200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(svc.GetSnapshot().Activities) > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(220 * time.Millisecond)
	acts = svc.GetSnapshot().Activities
	if len(acts) != 1 || acts[0].ActionID != targets.ActionStop || acts[0].Gesture != "double_press" {
		t.Fatalf("expected ONLY 1 double_press stop on K2 rapid double tap (zero send/new_chat), got %+v", acts)
	}

	// 5. Real K3 single tap switches to Session mode (Layer 1) with clear HUD,
	//    then 3 queued CW detents fire 3 clean next_session steps (discrete 1:1 stepping!).
	svc.ClearActivities()
	_ = popHUDs()
	svc.au05Mgr.SimulateDown(au05.ControlKey3)
	time.Sleep(25 * time.Millisecond)
	svc.au05Mgr.SimulateUp(au05.ControlKey3)

	deadline = time.Now().Add(1200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if svc.GetSnapshot().ActiveLayer == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if svc.GetSnapshot().ActiveLayer != 1 {
		t.Fatalf("expected K3 single tap to switch to ActiveLayer=1, got %d", svc.GetSnapshot().ActiveLayer)
	}
	if gotHUDs := popHUDs(); len(gotHUDs) == 0 || !strings.Contains(gotHUDs[0], "会话切换") || !strings.Contains(gotHUDs[0], "旋转旋钮切上下会话") {
		t.Fatalf("expected session mode HUD summary, got %v", gotHUDs)
	}

	svc.ClearActivities()
	for i := 0; i < 3; i++ {
		svc.inputCh <- au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW, Simulated: true, Timestamp: time.Now().UTC()}
	}
	svc.inputCh <- au05.InputEvent{Control: au05.ControlKnobCCW, Gesture: au05.GestureRotateCCW, Simulated: true, Timestamp: time.Now().UTC()}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(svc.GetSnapshot().Activities) >= 4 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	nextCount, prevCount := 0, 0
	for _, a := range svc.GetSnapshot().Activities {
		if a.ActionID == targets.ActionNextSession && a.OK {
			nextCount++
		}
		if a.ActionID == targets.ActionPrevSession && a.OK {
			prevCount++
		}
	}
	if nextCount != 3 || prevCount != 1 {
		t.Fatalf("expected discrete rotary detents to fire 3 next_session + 1 prev_session, got next=%d prev=%d", nextCount, prevCount)
	}

	// 6. Knob press focus toggle-back (Finder -> Antigravity -> Finder).
	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"}
	stFocus, err := svc.SimulateInput(int(au05.ControlKnobPress), "short_press")
	if err != nil || len(stFocus.Activities) == 0 || !strings.Contains(stFocus.Activities[0].Message, "已显示") {
		t.Fatalf("expected knob press focus to show Antigravity, err=%v acts=%+v", err, stFocus.Activities)
	}
	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	stBack, err := svc.SimulateInput(int(au05.ControlKnobPress), "short_press")
	if err != nil || len(stBack.Activities) == 0 || !strings.Contains(stBack.Activities[0].Message, "Finder") {
		t.Fatalf("expected second knob press to toggle back to Finder, err=%v acts=%+v", err, stBack.Activities)
	}

	// 7. HTTP POST /api/presets/apply switches 3->2 preset and clamps ActiveLayer 2 -> 1.
	if _, err := svc.SetLayer(2); err != nil {
		t.Fatalf("SetLayer(2): %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/presets/apply", bytes.NewBufferString(`{"presetId":"k3_dual_mode"}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/presets/apply status=%d body=%s", rec.Code, rec.Body.String())
	}
	var dualSt StudioState
	if err := json.NewDecoder(rec.Body).Decode(&dualSt); err != nil {
		t.Fatalf("decode dual preset state: %v", err)
	}
	if dualSt.KeymapPreset != config.PresetK3DualMode || len(dualSt.Layers) != 2 || dualSt.ActiveLayer != 1 {
		t.Fatalf("expected k3_dual_mode 2 layers clamped ActiveLayer=1, got preset=%q layers=%d active=%d",
			dualSt.KeymapPreset, len(dualSt.Layers), dualSt.ActiveLayer)
	}
}

func TestStudioService_CustomPresetsSaveExportImportDeleteViaHTTPAndRPC(t *testing.T) {
	svc, _ := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// 1. Customize live layer 0 so it becomes "custom", then save as a custom preset via POST /api/presets/save.
	snap := svc.GetSnapshot()
	l0 := snap.Layers[0]
	l0.Keys[2].Long = "command_palette"
	mutated, err := svc.UpdateLayerKeymap(l0)
	if err != nil || mutated.KeymapPreset != config.PresetCustom {
		t.Fatalf("expected mutated live config to report custom, err=%v preset=%q", err, mutated.KeymapPreset)
	}

	savePayload := `{"name":"我的专注方案","description":"定制 K3 长按命令面板"}`
	recSave := httptest.NewRecorder()
	reqSave := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/presets/save", bytes.NewBufferString(savePayload))
	reqSave.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recSave, reqSave)
	if recSave.Code != http.StatusOK {
		t.Fatalf("POST /api/presets/save status=%d body=%s", recSave.Code, recSave.Body.String())
	}
	var savedSt StudioState
	if err := json.NewDecoder(recSave.Body).Decode(&savedSt); err != nil {
		t.Fatalf("decode save state: %v", err)
	}
	if len(savedSt.KeymapPresets) != 7 {
		t.Fatalf("expected 7 presets (6 builtin + 1 custom), got %d", len(savedSt.KeymapPresets))
	}
	customInfo := savedSt.KeymapPresets[6]
	if customInfo.Builtin || customInfo.Category != config.PresetCustom || customInfo.Name != "我的专注方案" {
		t.Fatalf("unexpected custom preset info: %+v", customInfo)
	}
	if savedSt.KeymapPreset != customInfo.ID {
		t.Fatalf("expected active KeymapPreset to detect saved custom ID %q, got %q", customInfo.ID, savedSt.KeymapPreset)
	}

	// 2. Switch to another built-in preset (k3_dual_mode), then rename the INACTIVE custom preset without layers
	//    -> MUST preserve the custom preset's original 3 layers (command_palette on K3 long), NOT overwrite with k3_dual_mode!
	if _, err := svc.ApplyKeymapPreset(config.PresetK3DualMode); err != nil {
		t.Fatalf("ApplyKeymapPreset(k3_dual_mode): %v", err)
	}
	updatedSt, err := svc.SaveCustomKeymapPreset(SaveKeymapPresetRequest{
		ID:          customInfo.ID,
		Name:        "我的专注方案 Pro",
		Description: "已重命名",
	})
	if err != nil || len(updatedSt.KeymapPresets) != 7 || updatedSt.KeymapPresets[6].Name != "我的专注方案 Pro" || updatedSt.KeymapPresets[6].LayerCount != 3 {
		t.Fatalf("rename inactive custom preset failed: err=%v preset=%+v", err, updatedSt.KeymapPresets)
	}

	// 3. Apply the renamed custom preset back and verify its original saved layers were preserved verbatim!
	restoredSt, err := svc.ApplyKeymapPreset(customInfo.ID)
	if err != nil || restoredSt.KeymapPreset != customInfo.ID || len(restoredSt.Layers) != 3 || restoredSt.Layers[0].Keys[2].Long != "command_palette" {
		t.Fatalf("apply renamed custom preset back failed: err=%v preset=%q layers=%d k3long=%q",
			err, restoredSt.KeymapPreset, len(restoredSt.Layers), restoredSt.Layers[0].Keys[2].Long)
	}

	// 4. Export via HTTP GET /api/presets/{id}/export and GET /api/presets/current/export.
	for _, targetID := range []string{customInfo.ID, "current", config.PresetK3ModeSwitch} {
		recExp := httptest.NewRecorder()
		handler.ServeHTTP(recExp, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/presets/"+targetID+"/export", nil))
		if recExp.Code != http.StatusOK {
			t.Fatalf("GET /api/presets/%s/export status=%d body=%s", targetID, recExp.Code, recExp.Body.String())
		}
		var expResp struct {
			JSON string `json:"json"`
		}
		if err := json.NewDecoder(recExp.Body).Decode(&expResp); err != nil || !strings.Contains(expResp.JSON, config.KeymapPresetBundleSchema) {
			t.Fatalf("invalid export response for %s: err=%v json=%s", targetID, err, expResp.JSON)
		}
	}

	// 5. Import exported built-in preset via HTTP POST /api/presets/import with applyNow=true
	//    -> auto-assigns non-builtin ID, never overwrites built-in, saves & applies immediately!
	k3JSON, err := svc.ExportKeymapPresetJSON(config.PresetK3ModeSwitch)
	if err != nil {
		t.Fatalf("ExportKeymapPresetJSON: %v", err)
	}
	impBody, _ := json.Marshal(map[string]any{"json": k3JSON, "applyNow": true})
	recImp := httptest.NewRecorder()
	reqImp := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/presets/import", bytes.NewReader(impBody))
	reqImp.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recImp, reqImp)
	if recImp.Code != http.StatusOK {
		t.Fatalf("POST /api/presets/import status=%d body=%s", recImp.Code, recImp.Body.String())
	}
	var impSt StudioState
	if err := json.NewDecoder(recImp.Body).Decode(&impSt); err != nil {
		t.Fatalf("decode import state: %v", err)
	}
	if len(impSt.KeymapPresets) != 8 {
		t.Fatalf("expected 8 presets after importing copy of k3_mode_switch, got %d", len(impSt.KeymapPresets))
	}

	// Re-importing the exact same JSON deduplicates ID with -2 suffix cleanly.
	imp2St, err := svc.ImportKeymapPresetJSON(k3JSON, false)
	if err != nil || len(imp2St.KeymapPresets) != 9 {
		t.Fatalf("second import dedup failed: err=%v count=%d", err, len(imp2St.KeymapPresets))
	}

	// 6. Malformed JSON import returns 400 Bad Request; deleting built-in preset returns 400.
	recBadImp := httptest.NewRecorder()
	reqBadImp := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/presets/import", bytes.NewBufferString(`{"json":"{broken","applyNow":false}`))
	reqBadImp.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recBadImp, reqBadImp)
	if recBadImp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed import JSON, got %d", recBadImp.Code)
	}

	recDelBuiltin := httptest.NewRecorder()
	handler.ServeHTTP(recDelBuiltin, httptest.NewRequest(http.MethodDelete, "http://127.0.0.1/api/presets/classic_three_layer", nil))
	if recDelBuiltin.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when deleting built-in preset, got %d body=%s", recDelBuiltin.Code, recDelBuiltin.Body.String())
	}

	// 7. DELETE /api/presets/{id} removes our custom preset cleanly.
	recDel := httptest.NewRecorder()
	handler.ServeHTTP(recDel, httptest.NewRequest(http.MethodDelete, "http://127.0.0.1/api/presets/"+customInfo.ID, nil))
	if recDel.Code != http.StatusOK {
		t.Fatalf("DELETE /api/presets/%s status=%d body=%s", customInfo.ID, recDel.Code, recDel.Body.String())
	}
	var afterDelSt StudioState
	if err := json.NewDecoder(recDel.Body).Decode(&afterDelSt); err != nil {
		t.Fatalf("decode delete state: %v", err)
	}
	if len(afterDelSt.KeymapPresets) != 8 {
		t.Fatalf("expected 8 presets after deleting custom preset, got %d", len(afterDelSt.KeymapPresets))
	}
}
