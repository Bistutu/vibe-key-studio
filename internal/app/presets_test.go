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

func TestStudioService_K3ModePresetsDoubleTapFidelityAndDiscreteRotary(t *testing.T) {
	svc, mockExec := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)
	mockExec.Running["com.apple.finder"] = true

	// Speed up double-press window slightly (160ms, within valid [150..500] range) for fast deterministic tests.
	initSnap := svc.GetSnapshot()
	if initSnap.KeymapPreset != config.PresetK3ModeSwitch {
		t.Fatalf("expected default KeymapPreset=%q, got %q", config.PresetK3ModeSwitch, initSnap.KeymapPreset)
	}
	if len(initSnap.KeymapPresets) != 3 {
		t.Fatalf("expected 3 KeymapPresets in snapshot, got %d", len(initSnap.KeymapPresets))
	}
	hs := initSnap.Device.Settings
	hs.DoublePressMs = 160
	if _, err := svc.UpdateDeviceSettings(hs); err != nil {
		t.Fatalf("UpdateDeviceSettings: %v", err)
	}

	// Capture HUD notices.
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

	// Set Antigravity frontmost so shortcuts execute cleanly against Antigravity.
	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	svc.targetMgr.HandleFrontmostApp(mockExec.Frontmost)

	// 1. Real hardware K2 single tap -> waits DoublePressMs -> fires ONLY send (ZERO stop/cancel).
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
		t.Fatalf("expected exactly 1 short_press send on K2 single tap, got %+v", acts)
	}

	// 2. Real hardware K2 rapid double tap in idle -> fires ONLY stop (Esc), ZERO send, NEVER new_chat!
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
	time.Sleep(220 * time.Millisecond) // wait past DoublePressMs to guarantee zero delayed short_press!
	acts = svc.GetSnapshot().Activities
	if len(acts) != 1 || acts[0].ActionID != targets.ActionStop || acts[0].Gesture != "double_press" {
		t.Fatalf("expected ONLY 1 double_press stop on K2 rapid double tap (zero send/new_chat), got %+v", acts)
	}

	// 3. Real hardware K3 single tap switches to Session mode (Layer 1) with clear HUD,
	//    then 3 queued CW detents fire 3 clean next_session steps (discrete, NOT collapsed to 1!).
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

	// Queue 3 CW detents + 1 CCW detent in Session mode -> must execute 3 next_session + 1 prev_session cleanly.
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
	rotActs := svc.GetSnapshot().Activities
	nextCount, prevCount := 0, 0
	for _, a := range rotActs {
		if a.ActionID == targets.ActionNextSession && a.OK {
			nextCount++
		}
		if a.ActionID == targets.ActionPrevSession && a.OK {
			prevCount++
		}
	}
	if nextCount != 3 || prevCount != 1 {
		t.Fatalf("expected discrete rotary detents to fire 3 next_session + 1 prev_session, got next=%d prev=%d acts=%+v", nextCount, prevCount, rotActs)
	}

	// 4. Knob press focus toggle-back (Finder -> Antigravity -> Finder).
	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"}
	stFocus, err := svc.SimulateInput(int(au05.ControlKnobPress), "short_press")
	if err != nil || len(stFocus.Activities) == 0 || stFocus.Activities[0].ActionID != targets.ActionFocus || !strings.Contains(stFocus.Activities[0].Message, "已显示") {
		t.Fatalf("expected knob press focus to show Antigravity, err=%v acts=%+v", err, stFocus.Activities)
	}
	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	stBack, err := svc.SimulateInput(int(au05.ControlKnobPress), "short_press")
	if err != nil || len(stBack.Activities) == 0 || !strings.Contains(stBack.Activities[0].Message, "Finder") {
		t.Fatalf("expected second knob press to toggle back to Finder, err=%v acts=%+v", err, stBack.Activities)
	}

	// 5. HTTP POST /api/presets/apply switches presets, clamps ActiveLayer 2 -> 1 on 3->2 switch, and rejects unknown IDs.
	if _, err := svc.SetLayer(2); err != nil {
		t.Fatalf("SetLayer(2): %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/presets/apply", bytes.NewBufferString(`{"presetId":"k3_dual_mode"}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/presets/apply k3_dual_mode status=%d body=%s", rec.Code, rec.Body.String())
	}
	var dualSt StudioState
	if err := json.NewDecoder(rec.Body).Decode(&dualSt); err != nil {
		t.Fatalf("decode dual preset state: %v", err)
	}
	if dualSt.KeymapPreset != config.PresetK3DualMode || len(dualSt.Layers) != 2 || dualSt.ActiveLayer != 1 {
		t.Fatalf("expected k3_dual_mode with 2 layers & clamped ActiveLayer=1, got preset=%q layers=%d active=%d",
			dualSt.KeymapPreset, len(dualSt.Layers), dualSt.ActiveLayer)
	}

	// Classic three-layer preset applies cleanly.
	classicSt, err := svc.ApplyKeymapPreset(config.PresetClassicThreeLayer)
	if err != nil || classicSt.KeymapPreset != config.PresetClassicThreeLayer || len(classicSt.Layers) != 3 {
		t.Fatalf("ApplyKeymapPreset(classic) failed: err=%v preset=%q layers=%d", err, classicSt.KeymapPreset, len(classicSt.Layers))
	}

	// Invalid preset returns 400 Bad Request via HTTP bridge.
	recBad := httptest.NewRecorder()
	reqBad := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/presets/apply", bytes.NewBufferString(`{"presetId":"unknown_preset"}`))
	reqBad.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown preset, got %d", recBad.Code)
	}
}
