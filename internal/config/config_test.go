package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultConfigAndNormalization(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.RoutingMode != RoutingAutoFollow {
		t.Fatalf("expected default routing mode %q, got %q", RoutingAutoFollow, cfg.RoutingMode)
	}
	if len(cfg.Layers) != 3 {
		t.Fatalf("expected 3 default layers, got %d", len(cfg.Layers))
	}
	for i, l := range cfg.Layers {
		if len(l.Keys) != 3 {
			t.Fatalf("layer %d expected 3 keys, got %d", i, len(l.Keys))
		}
	}
	if cfg.HookPort != DefaultHookPort {
		t.Fatalf("expected hook port %d, got %d", DefaultHookPort, cfg.HookPort)
	}
	if !cfg.PTT.Enabled || len(cfg.PTT.TriggerKeys) != 1 || cfg.PTT.TriggerKeys[0] != "right_opt" {
		t.Fatalf("unexpected default PTT config: %+v", cfg.PTT)
	}
	if !cfg.PTT.AutoFocusInput || cfg.PTT.AutoSendDelayMs != DefaultPTTDelayMs || cfg.PTT.InputSourceID != DefaultDoubaoSourceID || cfg.PTT.MaxHoldSec != DefaultPTTMaxHoldSec {
		t.Fatalf("unexpected default PTT details: %+v", cfg.PTT)
	}
	if cfg.Layers[0].Keys[0].Mode != KeyModePushToTalk || cfg.Layers[0].Keys[0].Short != "voice_toggle" {
		t.Fatalf("expected layer 0 key 0 default push_to_talk with voice_toggle short fallback, got %+v", cfg.Layers[0].Keys[0])
	}

	// Normalization repairs out-of-range values.
	bad := &AppConfig{
		Version:     0,
		RoutingMode: "invalid",
		ActiveLayer: 99,
		HookPort:    -1,
		Device: DevicePrefs{
			TransportMode: "bogus",
			LongPressMs:   10,
			LEDBrightness: 250,
		},
	}
	bad.Normalize()
	if bad.RoutingMode != RoutingAutoFollow || bad.ActiveLayer != 0 || bad.HookPort != DefaultHookPort {
		t.Fatalf("normalize failed: %+v", bad)
	}
	if bad.Device.TransportMode != "auto" || bad.Device.LongPressMs != DefaultLongPressMs || bad.Device.LEDBrightness != 100 {
		t.Fatalf("device normalize failed: %+v", bad.Device)
	}
	if len(bad.Layers) != 3 {
		t.Fatalf("expected default layers restored, got %d", len(bad.Layers))
	}
}

func TestStoreConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	// Missing config.json yields defaults.
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load missing: %v", err)
	}
	if cfg.RoutingMode != RoutingAutoFollow {
		t.Fatalf("unexpected default routing mode: %q", cfg.RoutingMode)
	}

	// Mutate, save, reload.
	cfg.RoutingMode = RoutingLocked
	cfg.LockedTarget = "t3-code"
	cfg.ActiveLayer = 1
	cfg.HookPort = 18888
	cfg.Layers[0].Keys[0].Short = "new_chat"
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		t.Fatalf("expected config.json to exist: %v", err)
	}

	reloaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load reloaded: %v", err)
	}
	if reloaded.RoutingMode != RoutingLocked || reloaded.LockedTarget != "t3-code" || reloaded.ActiveLayer != 1 || reloaded.HookPort != 18888 {
		t.Fatalf("reloaded mismatch: %+v", reloaded)
	}
	if reloaded.Layers[0].Keys[0].Short != "new_chat" {
		t.Fatalf("expected layer key override persisted, got %q", reloaded.Layers[0].Keys[0].Short)
	}
}

func TestStoreLegacyConfigBackfillsPTT(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	// Simulate an older config.json saved before PTTConfig existed.
	legacy := `{
  "version": 1,
  "routingMode": "locked",
  "lockedTarget": "codex",
  "activeLayer": 0,
  "hookPort": 17865
}`
	if err := os.WriteFile(store.ConfigPath(), []byte(legacy), 0o644); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}

	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load legacy: %v", err)
	}
	if !loaded.PTT.Enabled || len(loaded.PTT.TriggerKeys) != 1 || loaded.PTT.TriggerKeys[0] != "right_opt" {
		t.Fatalf("expected DefaultPTTConfig backfilled for legacy config, got %+v", loaded.PTT)
	}
	if !loaded.PTT.AutoFocusInput || loaded.PTT.InputSourceID != DefaultDoubaoSourceID || loaded.PTT.MaxHoldSec != DefaultPTTMaxHoldSec {
		t.Fatalf("unexpected backfilled PTT fields: %+v", loaded.PTT)
	}

	// Verify explicit custom PTT settings round-trip cleanly.
	loaded.PTT.Enabled = false
	loaded.PTT.TriggerKeys = []string{"cmd", "shift", "space"}
	loaded.PTT.AutoSendOnRelease = true
	loaded.PTT.AutoSendDelayMs = 400
	loaded.PTT.SwitchInputSource = true
	loaded.PTT.MaxHoldSec = 90
	if err := store.Save(loaded); err != nil {
		t.Fatalf("Save custom PTT: %v", err)
	}
	reloaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load custom PTT: %v", err)
	}
	if reloaded.PTT.Enabled || len(reloaded.PTT.TriggerKeys) != 3 || reloaded.PTT.TriggerKeys[2] != "space" || !reloaded.PTT.AutoSendOnRelease || reloaded.PTT.AutoSendDelayMs != 400 || !reloaded.PTT.SwitchInputSource || reloaded.PTT.MaxHoldSec != 90 {
		t.Fatalf("custom PTT round-trip mismatch: %+v", reloaded.PTT)
	}
}

func TestThemePersistenceAndNormalization(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Theme != ThemeSystem {
		t.Fatalf("expected default theme %q, got %q", ThemeSystem, cfg.Theme)
	}
	cfg.Theme = "bogus"
	cfg.Normalize()
	if cfg.Theme != ThemeSystem {
		t.Fatalf("expected invalid theme normalized to %q, got %q", ThemeSystem, cfg.Theme)
	}

	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	// Legacy config.json without theme defaults cleanly to system.
	if err := os.WriteFile(store.ConfigPath(), []byte(`{"version":1,"routingMode":"auto_follow"}`), 0o644); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load legacy: %v", err)
	}
	if loaded.Theme != ThemeSystem {
		t.Fatalf("expected legacy theme %q, got %q", ThemeSystem, loaded.Theme)
	}

	for _, want := range []string{ThemeLight, ThemeDark, ThemeSystem} {
		loaded.Theme = want
		if err := store.Save(loaded); err != nil {
			t.Fatalf("Save(%s): %v", want, err)
		}
		got, err := store.Load()
		if err != nil {
			t.Fatalf("Load(%s): %v", want, err)
		}
		if got.Theme != want {
			t.Fatalf("theme round-trip: want %q, got %q", want, got.Theme)
		}
	}
}

func TestStoreCustomProfileCRUD(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	// Empty initially.
	list, err := store.ListProfiles()
	if err != nil {
		t.Fatalf("ListProfiles empty: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("expected 0 profiles, got %d", len(list))
	}

	// Save with auto-derived ID.
	saved, err := store.SaveProfile(ProfileSpec{
		Name: "DeepSeek Harness",
		Match: MatchRule{
			BundleIDs:    []string{"com.deepseek.harness"},
			ProcessNames: []string{"DeepSeek Harness"},
		},
		Activation: ActivationConfig{ActivateBeforeAction: true, DelayMs: 60},
		Actions: map[string]ActionSpec{
			"send": {Type: "shortcut", Keys: []string{"return"}},
			"stop": {Type: "shortcut", Keys: []string{"escape"}},
		},
	})
	if err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}
	if saved.ID != "deepseek-harness" {
		t.Fatalf("expected normalized id deepseek-harness, got %q", saved.ID)
	}
	if _, ok := saved.Actions["focus"]; !ok {
		t.Fatalf("expected default focus action to be injected")
	}
	if saved.Status.HookEndpoint != "/v1/hook/deepseek-harness" {
		t.Fatalf("unexpected default hook endpoint: %q", saved.Status.HookEndpoint)
	}

	// Save second profile.
	if _, err := store.SaveProfile(ProfileSpec{
		ID:   "custom-gemini",
		Name: "Gemini",
		Match: MatchRule{
			BundleIDs: []string{"com.google.gemini"},
		},
	}); err != nil {
		t.Fatalf("SaveProfile gemini: %v", err)
	}

	list, err = store.ListProfiles()
	if err != nil {
		t.Fatalf("ListProfiles: %v", err)
	}
	if len(list) != 2 || list[0].ID != "custom-gemini" || list[1].ID != "deepseek-harness" {
		t.Fatalf("unexpected sorted profiles: %+v", list)
	}

	got, err := store.GetProfile("deepseek-harness")
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	if got.Name != "DeepSeek Harness" {
		t.Fatalf("unexpected name: %q", got.Name)
	}

	// Delete and verify gone.
	if err := store.DeleteProfile("deepseek-harness"); err != nil {
		t.Fatalf("DeleteProfile: %v", err)
	}
	if _, err := store.GetProfile("deepseek-harness"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist after delete, got %v", err)
	}

	// Invalid ID rejected.
	if _, err := store.SaveProfile(ProfileSpec{ID: "../escape", Name: "Bad"}); err == nil {
		t.Fatalf("expected error for path-traversal profile ID")
	}
}
