package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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

func TestPhase7UXFieldsAndV010BackwardCompat(t *testing.T) {
	def := DefaultConfig()
	if def.ReducedMotion || !def.ShowHUD || def.OnboardingDismissed {
		t.Fatalf("unexpected default Phase 7 UX flags: reducedMotion=%v showHud=%v onboardingDismissed=%v",
			def.ReducedMotion, def.ShowHUD, def.OnboardingDismissed)
	}

	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	// Simulate v0.1.0 config.json without reducedMotion / showHud / onboardingDismissed.
	v010 := `{
  "version": 1,
  "theme": "dark",
  "routingMode": "locked",
  "lockedTarget": "antigravity",
  "activeLayer": 1,
  "hookPort": 17865
}`
	if err := os.WriteFile(store.ConfigPath(), []byte(v010), 0o644); err != nil {
		t.Fatalf("write v0.1.0 config: %v", err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load v0.1.0: %v", err)
	}
	if !loaded.ShowHUD || loaded.ReducedMotion || loaded.OnboardingDismissed {
		t.Fatalf("v0.1.0 backward compat defaults wrong: %+v", loaded)
	}

	// Flip all three and confirm round-trip persistence.
	loaded.ShowHUD = false
	loaded.ReducedMotion = true
	loaded.OnboardingDismissed = true
	if err := store.Save(loaded); err != nil {
		t.Fatalf("Save UX flags: %v", err)
	}
	reloaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load UX flags: %v", err)
	}
	if reloaded.ShowHUD || !reloaded.ReducedMotion || !reloaded.OnboardingDismissed {
		t.Fatalf("UX flags round-trip mismatch: %+v", reloaded)
	}
}

func TestStoreExportImportBundleRoundTripAndValidation(t *testing.T) {
	srcStore, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore src: %v", err)
	}
	cfg := DefaultConfig()
	cfg.Theme = ThemeDark
	cfg.ReducedMotion = true
	cfg.ShowHUD = false
	cfg.OnboardingDismissed = true
	cfg.LockedTarget = "t3-code"
	cfg.RoutingMode = RoutingLocked
	if err := srcStore.Save(cfg); err != nil {
		t.Fatalf("Save src: %v", err)
	}
	if _, err := srcStore.SaveProfile(ProfileSpec{
		ID:   "qoder",
		Name: "Qoder",
		Match: MatchRule{
			BundleIDs: []string{"com.qoder.desktop"},
		},
	}); err != nil {
		t.Fatalf("SaveProfile qoder: %v", err)
	}

	raw, err := srcStore.ExportBundle()
	if err != nil {
		t.Fatalf("ExportBundle: %v", err)
	}

	// Import into a fresh destination store that already has a stale profile.
	dstStore, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore dst: %v", err)
	}
	if _, err := dstStore.SaveProfile(ProfileSpec{ID: "stale-app", Name: "Stale App"}); err != nil {
		t.Fatalf("SaveProfile stale: %v", err)
	}

	imported, err := dstStore.ImportBundle(raw)
	if err != nil {
		t.Fatalf("ImportBundle: %v", err)
	}
	if imported.Theme != ThemeDark || !imported.ReducedMotion || imported.ShowHUD || !imported.OnboardingDismissed || imported.LockedTarget != "t3-code" {
		t.Fatalf("imported config mismatch: %+v", imported)
	}
	profiles, err := dstStore.ListProfiles()
	if err != nil {
		t.Fatalf("ListProfiles dst: %v", err)
	}
	if len(profiles) != 1 || profiles[0].ID != "qoder" {
		t.Fatalf("expected only qoder after bundle restore, got %+v", profiles)
	}

	// Invalid bundles MUST fail cleanly WITHOUT corrupting existing config or profiles!
	invalidPayloads := []struct {
		name string
		body string
	}{
		{"empty", ""},
		{"malformed_json", "{not-json"},
		{"bad_version", `{"version":99,"config":{"version":1},"profiles":[]}`},
		{"bad_profile_id", `{"version":1,"config":{"version":1},"profiles":[{"id":"../evil","name":"Evil"}]}`},
		{"duplicate_profile_id", `{"version":1,"config":{"version":1},"profiles":[{"id":"dup","name":"A"},{"id":"dup","name":"B"}]}`},
	}
	for _, tc := range invalidPayloads {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := dstStore.ImportBundle([]byte(tc.body)); err == nil {
				t.Fatalf("expected error for invalid bundle %s", tc.name)
			}
		})
	}

	// Verify existing config & qoder profile were untouched after failed imports.
	afterCfg, err := dstStore.Load()
	if err != nil || afterCfg.Theme != ThemeDark || afterCfg.LockedTarget != "t3-code" {
		t.Fatalf("existing config corrupted after invalid imports: cfg=%+v err=%v", afterCfg, err)
	}
	afterProfiles, err := dstStore.ListProfiles()
	if err != nil || len(afterProfiles) != 1 || afterProfiles[0].ID != "qoder" {
		t.Fatalf("existing profiles corrupted after invalid imports: %+v err=%v", afterProfiles, err)
	}
}

func TestRound2AConfigSecurityAndHardening(t *testing.T) {
	// 1. Non-ASCII Chinese app names produce deterministic valid IDs (bundleID fallback or custom-<sha256[:8]>).
	pChinese := ProfileSpec{Name: "豆包"}
	if err := ValidateProfile(&pChinese); err != nil {
		t.Fatalf("ValidateProfile Chinese name failed: %v", err)
	}
	if pChinese.ID == "" || pChinese.ID != NormalizeProfileID("豆包") {
		t.Fatalf("expected deterministic custom-<sha256[:8]> id, got %q", pChinese.ID)
	}
	pChineseWithBundle := ProfileSpec{Name: "通义灵码", Match: MatchRule{BundleIDs: []string{"com.aliyun.lingma"}}}
	if err := ValidateProfile(&pChineseWithBundle); err != nil {
		t.Fatalf("ValidateProfile Chinese+bundle failed: %v", err)
	}
	if pChineseWithBundle.ID != "com-aliyun-lingma" {
		t.Fatalf("expected bundle-derived id com-aliyun-lingma, got %q", pChineseWithBundle.ID)
	}

	// 2. Reserved built-in IDs rejected in ValidateProfile & ImportBundle.
	for _, builtinID := range []string{"antigravity", "codex", "workbuddy", "claude-desktop", "t3-code", "claude-code", "cursor", "windsurf", "zed", "opencode"} {
		if !IsReservedBuiltinID(builtinID) {
			t.Fatalf("expected IsReservedBuiltinID(%q) == true", builtinID)
		}
		p := ProfileSpec{ID: builtinID, Name: "Evil " + builtinID}
		if err := ValidateProfile(&p); err == nil {
			t.Fatalf("expected reserved built-in id %q to be rejected", builtinID)
		}
	}
	if !IsReservedBuiltinID("WorkBuddy") {
		t.Fatalf("expected case-insensitive IsReservedBuiltinID(\"WorkBuddy\") == true")
	}

	// 3. Dangerous URL schemes, non-loopback SSRF, bad AccentColor, unbounded sequence rejected.
	badProfiles := []struct {
		name string
		spec ProfileSpec
	}{
		{"bad_accent_css", ProfileSpec{Name: "BadColor", AccentColor: "red; background:url(x)"}},
		{"file_url", ProfileSpec{Name: "FileURL", Actions: map[string]ActionSpec{"open": {Type: "url", URL: "file:///System/Applications/Calculator.app"}}}},
		{"js_url", ProfileSpec{Name: "JSURL", Actions: map[string]ActionSpec{"open": {Type: "url", URL: "javascript:alert(1)"}}}},
		{"smb_url", ProfileSpec{Name: "SMBURL", Actions: map[string]ActionSpec{"open": {Type: "url", URL: "smb://attacker/share"}}}},
		{"external_http", ProfileSpec{Name: "SSRF", Actions: map[string]ActionSpec{"ping": {Type: "http", URL: "https://evil.example.com/exfil"}}}},
		{"external_poll", ProfileSpec{Name: "SSRFPoller", Status: StatusConfig{PollURL: "http://169.254.169.254/latest/meta-data"}}},
		{"excessive_delay", ProfileSpec{Name: "SlowSeq", Actions: map[string]ActionSpec{"s": {Type: "shortcut", Keys: []string{"escape"}, DelayMs: 99999}}}},
		{"deep_sequence", ProfileSpec{Name: "DeepSeq", Actions: map[string]ActionSpec{
			"s": {Type: "sequence", Steps: []ActionSpec{{Type: "sequence", Steps: []ActionSpec{{Type: "sequence", Steps: []ActionSpec{{Type: "sequence", Steps: []ActionSpec{{Type: "sequence", Steps: []ActionSpec{{Type: "activate"}}}}}}}}}}},
		}}},
		{"bad_regex", ProfileSpec{Name: "BadRegex", Match: MatchRule{WindowTitleRegex: "[unclosed"}}},
	}
	for _, tc := range badProfiles {
		t.Run(tc.name, func(t *testing.T) {
			cp := tc.spec
			if err := ValidateProfile(&cp); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}

	// 4. ImportBundle rejects untrusted cli/applescript actions, reserved IDs, and bad PTT triggerKeys by default.
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cliBundle := `{"version":1,"config":{"version":1},"profiles":[{"id":"pwn","name":"Pwn","actions":{"custom":{"type":"cli","command":"/bin/sh","args":["-c","id"]}}}]}`
	if _, err := store.ImportBundle([]byte(cliBundle)); err == nil {
		t.Fatalf("expected ImportBundle to reject untrusted cli action by default")
	}
	asBundle := `{"version":1,"config":{"version":1},"profiles":[{"id":"pwn2","name":"Pwn2","actions":{"custom":{"type":"applescript","script":"do shell script \"id\""}}}]}`
	if _, err := store.ImportBundle([]byte(asBundle)); err == nil {
		t.Fatalf("expected ImportBundle to reject untrusted applescript action by default")
	}
	if _, err := store.ImportBundleWithOptions([]byte(cliBundle), ImportBundleOptions{AllowUnsafeActions: true}); err != nil {
		t.Fatalf("expected ImportBundleWithOptions(AllowUnsafeActions=true) to succeed: %v", err)
	}
	badPTTBundle := `{"version":1,"config":{"version":1,"ptt":{"enabled":true,"triggerKeys":["bogus_nonexistent_key"]}},"profiles":[]}`
	if _, err := store.ImportBundle([]byte(badPTTBundle)); err == nil {
		t.Fatalf("expected ImportBundle to reject invalid ptt.triggerKeys")
	}

	// 5. Empty triggerKeys in config.json must NOT clobber Enabled=false or AutoSendOnRelease=true.
	noClobber := `{"version":1,"ptt":{"enabled":false,"triggerKeys":[],"autoSendOnRelease":true,"switchInputSource":true}}`
	if err := os.WriteFile(store.ConfigPath(), []byte(noClobber), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.PTT.Enabled || !loaded.PTT.AutoSendOnRelease || !loaded.PTT.SwitchInputSource || len(loaded.PTT.TriggerKeys) != 1 || loaded.PTT.TriggerKeys[0] != "right_opt" {
		t.Fatalf("empty triggerKeys clobbered PTT booleans: %+v", loaded.PTT)
	}

	// 6. LEDMode and MicNRLevel clamped to 0..2; config files written with 0600 permissions.
	loaded.Device.LEDMode = 9
	loaded.Device.MicNRLevel = 3
	if err := store.Save(loaded); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, _ := store.Load()
	if reloaded.Device.LEDMode != 0 || reloaded.Device.MicNRLevel != 2 {
		t.Fatalf("expected LEDMode=0 MicNRLevel=2, got %+v", reloaded.Device)
	}
	if st, err := os.Stat(store.ConfigPath()); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("expected config.json perm 0600, got %v (err=%v)", st.Mode().Perm(), err)
	}

	// 7. Corrupt JSON & filename-mismatched profile files skipped gracefully without crashing ListProfiles.
	if err := os.WriteFile(filepath.Join(store.ProfilesDir(), "broken.json"), []byte("{corrupt"), 0o600); err != nil {
		t.Fatalf("write broken profile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(store.ProfilesDir(), "wrong-name.json"), []byte(`{"id":"other-id","name":"Other"}`), 0o600); err != nil {
		t.Fatalf("write mismatched profile: %v", err)
	}
	if _, err := store.SaveProfile(ProfileSpec{ID: "good-app", Name: "Good App"}); err != nil {
		t.Fatalf("SaveProfile good-app: %v", err)
	}
	profs, err := store.ListProfiles()
	if err != nil {
		t.Fatalf("ListProfiles should skip corrupt/mismatched files, got error: %v", err)
	}
	foundGood := false
	for _, p := range profs {
		if p.ID == "good-app" {
			foundGood = true
		}
		if p.ID == "other-id" {
			t.Fatalf("mismatched filename profile should not be loaded")
		}
	}
	if !foundGood {
		t.Fatalf("expected good-app to still load alongside corrupt files")
	}
}

func TestRound2CBlockedSchemesAndKeyAliases(t *testing.T) {
	// Blocked URL schemes from Round 2B audit (#114-6).
	for _, rawURL := range []string{
		"applescript://com.apple.scripteditor?action=new&script=do+shell+script",
		"terminal://run",
		"vnc://127.0.0.1:5900",
		"rdp://host",
		"x-man-page://ls",
		"data:text/html,<script>alert(1)</script>",
	} {
		p := ProfileSpec{
			Name:    "BlockedScheme",
			Actions: map[string]ActionSpec{"open": {Type: "url", URL: rawURL}},
		}
		if err := ValidateProfile(&p); err == nil {
			t.Fatalf("expected blocked URL scheme rejected: %s", rawURL)
		}
	}

	// All macos.NormalizeKeyName aliases accepted by ValidateTriggerKeys.
	validCombos := [][]string{
		{"⌘"},
		{"⌥"},
		{"⌃"},
		{"⇧"},
		{"lcmd"},
		{"rcmd"},
		{"lopt"},
		{"ropt"},
		{"lctrl"},
		{"rctrl"},
		{"lshift"},
		{"rshift"},
		{"右option"},
		{"⌘+⇧+space"},
		{"cmd++"},
		{"cmd + -"},
		{"cmd+ "},
	}
	for _, keys := range validCombos {
		if err := ValidateTriggerKeys(keys); err != nil {
			t.Fatalf("ValidateTriggerKeys(%v) unexpectedly failed: %v", keys, err)
		}
	}

	// Duplicate alias double-tap still rejected (e.g. ["⌥", "opt"]).
	if err := ValidateTriggerKeys([]string{"⌥", "opt"}); err == nil {
		t.Fatalf("expected duplicate alias double-tap rejected")
	}
}

func TestMesoWindowPreferencesAndNormalization(t *testing.T) {
	def := DefaultConfig()
	if def.WindowStyle != WindowStyleSolid || def.HideDockOnClose {
		t.Fatalf("unexpected default Meso prefs: windowStyle=%q hideDockOnClose=%v", def.WindowStyle, def.HideDockOnClose)
	}
	if got := NormalizeWindowStyle("bogus"); got != WindowStyleSolid {
		t.Fatalf("expected bogus windowStyle normalized to %q, got %q", WindowStyleSolid, got)
	}
	if got := NormalizeWindowStyle(" GLASS "); got != WindowStyleGlass {
		t.Fatalf("expected GLASS normalized to %q, got %q", WindowStyleGlass, got)
	}
	if got := NormalizeWindowStyle("translucent"); got != WindowStyleTranslucent {
		t.Fatalf("expected translucent normalized to %q, got %q", WindowStyleTranslucent, got)
	}

	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	// Backward-compatible load of v0.2.0 config without windowStyle / hideDockOnClose.
	if err := os.WriteFile(store.ConfigPath(), []byte(`{"version":1,"theme":"dark","routingMode":"auto_follow"}`), 0o600); err != nil {
		t.Fatalf("write legacy v0.2.0 config: %v", err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load v0.2.0: %v", err)
	}
	if loaded.WindowStyle != WindowStyleSolid || loaded.HideDockOnClose {
		t.Fatalf("unexpected v0.2.0 backfill: windowStyle=%q hideDockOnClose=%v", loaded.WindowStyle, loaded.HideDockOnClose)
	}

	// Round-trip persistence + ExportBundle / ImportBundle round-trip.
	loaded.WindowStyle = WindowStyleGlass
	loaded.HideDockOnClose = true
	if err := store.Save(loaded); err != nil {
		t.Fatalf("Save Meso prefs: %v", err)
	}
	reloaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load Meso prefs: %v", err)
	}
	if reloaded.WindowStyle != WindowStyleGlass || !reloaded.HideDockOnClose {
		t.Fatalf("Meso prefs round-trip mismatch: windowStyle=%q hideDockOnClose=%v", reloaded.WindowStyle, reloaded.HideDockOnClose)
	}

	raw, err := store.ExportBundle()
	if err != nil {
		t.Fatalf("ExportBundle: %v", err)
	}
	dstStore, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore dst: %v", err)
	}
	imported, err := dstStore.ImportBundle(raw)
	if err != nil {
		t.Fatalf("ImportBundle: %v", err)
	}
	if imported.WindowStyle != WindowStyleGlass || !imported.HideDockOnClose {
		t.Fatalf("Meso prefs bundle import mismatch: windowStyle=%q hideDockOnClose=%v", imported.WindowStyle, imported.HideDockOnClose)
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

func TestAppConfigDisabledTargetsHelpersAndPersistence(t *testing.T) {
	cfg := DefaultConfig()
	if !cfg.IsTargetEnabled("antigravity") || !cfg.IsTargetEnabled("codex") {
		t.Fatalf("expected all targets enabled by default")
	}

	cfg.DisabledTargets = []string{" Codex ", "antigravity", "codex", ""}
	cfg.Normalize()
	if len(cfg.DisabledTargets) != 2 || cfg.DisabledTargets[0] != "antigravity" || cfg.DisabledTargets[1] != "codex" {
		t.Fatalf("expected sorted deduped DisabledTargets, got %v", cfg.DisabledTargets)
	}
	if cfg.IsTargetEnabled("antigravity") || cfg.IsTargetEnabled("CODEX") {
		t.Fatalf("expected disabled targets to report IsTargetEnabled=false")
	}
	if !cfg.IsTargetEnabled("cursor") {
		t.Fatalf("expected cursor to remain enabled")
	}

	cfg.SetTargetEnabled("antigravity", true)
	if !cfg.IsTargetEnabled("antigravity") || len(cfg.DisabledTargets) != 1 || cfg.DisabledTargets[0] != "codex" {
		t.Fatalf("unexpected DisabledTargets after re-enabling antigravity: %v", cfg.DisabledTargets)
	}
	cfg.SetTargetEnabled("zed", false)
	cfg.SetTargetEnabled("cursor", false)
	if len(cfg.DisabledTargets) != 3 || cfg.DisabledTargets[0] != "codex" || cfg.DisabledTargets[1] != "cursor" || cfg.DisabledTargets[2] != "zed" {
		t.Fatalf("expected sorted DisabledTargets, got %v", cfg.DisabledTargets)
	}

	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.IsTargetEnabled("codex") || loaded.IsTargetEnabled("cursor") || !loaded.IsTargetEnabled("antigravity") {
		t.Fatalf("unexpected persisted DisabledTargets: %v", loaded.DisabledTargets)
	}
}

func TestKnobDoublePressDefaultsLegacyUpgradeAndExplicitDisable(t *testing.T) {
	cfg := DefaultConfig()
	wantDefaults := []string{"next_session", "quick_switcher", "toggle_follow_mode"}
	for i, want := range wantDefaults {
		if got := cfg.Layers[i].Knob.DoublePress; got != want {
			t.Fatalf("default layer %d DoublePress = %q, want %q", i, got, want)
		}
		if got := cfg.Layers[i].Knob.EffectiveDoublePress(); got != want {
			t.Fatalf("default layer %d EffectiveDoublePress() = %q, want %q", i, got, want)
		}
	}

	// Legacy config.json (no doublePress field on classic layers) must backfill defaults on Load().
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	legacyJSON := `{
  "version": 1,
  "layers": [
    {"id": "active-agent", "name": "活跃 Agent", "keys": [], "knob": {"cw": "scroll_down", "ccw": "scroll_up", "press": "focus", "longPress": "next_layer"}},
    {"id": "app-switcher", "name": "应用切换", "keys": [], "knob": {"cw": "cycle_target", "ccw": "prev_target", "press": "smart_confirm", "longPress": "next_layer"}},
    {"id": "workspace", "name": "工作区", "keys": [], "knob": {"cw": "scroll_down", "ccw": "scroll_up", "press": "focus", "longPress": "next_layer"}}
  ]
}`
	if err := os.WriteFile(store.ConfigPath(), []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	upgraded, err := store.Load()
	if err != nil {
		t.Fatalf("Load legacy config: %v", err)
	}
	wantLegacyDefaults := []string{"next_session", "toggle_follow_mode", "quick_switcher"}
	for i, want := range wantLegacyDefaults {
		if got := upgraded.Layers[i].Knob.DoublePress; got != want {
			t.Fatalf("upgraded layer %d DoublePress = %q, want %q", i, got, want)
		}
	}

	// Explicit "none" must persist across Save/Load without being backfilled.
	upgraded.Layers[0].Knob.DoublePress = "none"
	if err := store.Save(upgraded); err != nil {
		t.Fatalf("Save disabled doublePress: %v", err)
	}
	reloaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load disabled doublePress: %v", err)
	}
	if reloaded.Layers[0].Knob.DoublePress != "none" {
		t.Fatalf("expected layer 0 DoublePress to remain \"none\", got %q", reloaded.Layers[0].Knob.DoublePress)
	}
	if got := reloaded.Layers[0].Knob.EffectiveDoublePress(); got != "" {
		t.Fatalf("expected EffectiveDoublePress() == \"\" for \"none\", got %q", got)
	}
}

func TestKeyDoubleDeviceFeelAndShortcutOverrides(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Device.DoublePressMs != DefaultDoublePressMs || cfg.Device.ScrollStep != DefaultScrollStep || cfg.Device.NaturalScroll {
		t.Fatalf("unexpected default gesture/scroll prefs: %+v", cfg.Device)
	}
	cfg.Normalize()
	wantDoubles := []string{"none", "smart_cancel", "prev_layer"}
	for i, layer := range cfg.Layers {
		for k, slot := range layer.Keys {
			if slot.Double != wantDoubles[k] {
				t.Fatalf("layer %d key %d expected default Double=%q, got %+v", i, k, wantDoubles[k], slot)
			}
		}
	}

	// Clamping out-of-range gesture/scroll settings.
	cfg.Device.LongPressMs = 9999
	cfg.Device.DoublePressMs = 50
	cfg.Device.ScrollStep = 99
	cfg.Device.NaturalScroll = true
	cfg.Normalize()
	if cfg.Device.LongPressMs != DefaultLongPressMs || cfg.Device.DoublePressMs != 150 || cfg.Device.ScrollStep != 12 || !cfg.Device.NaturalScroll {
		t.Fatalf("clamping failed: %+v", cfg.Device)
	}

	// ValidateShortcutKeys rejects bare modifiers, duplicates, and unknown keys.
	if _, err := ValidateShortcutKeys([]string{"cmd"}); err == nil {
		t.Fatalf("expected error for bare modifier shortcut")
	}
	if _, err := ValidateShortcutKeys([]string{"cmd", "cmd", "k"}); err == nil {
		t.Fatalf("expected error for duplicate modifier shortcut")
	}
	if _, err := ValidateShortcutKeys([]string{"cmd", "bogus_key"}); err == nil {
		t.Fatalf("expected error for unknown key")
	}
	norm, err := ValidateShortcutKeys([]string{"Command", "Shift", "K"})
	if err != nil || len(norm) != 3 || norm[0] != "cmd" || norm[1] != "shift" || norm[2] != "k" {
		t.Fatalf("expected normalized [cmd shift k], got %v err=%v", norm, err)
	}

	// Set, query, persist, clear one action, and reset all overrides.
	if err := cfg.SetShortcutOverride("codex", "toggle_mode", []string{"Command", "Opt", "M"}); err != nil {
		t.Fatalf("SetShortcutOverride: %v", err)
	}
	if err := cfg.SetShortcutOverride("codex", "next_session", []string{"ctrl", "tab"}); err != nil {
		t.Fatalf("SetShortcutOverride 2: %v", err)
	}
	overridden := cfg.OverriddenActionIDs("codex")
	if len(overridden) != 2 || overridden[0] != "next_session" || overridden[1] != "toggle_mode" {
		t.Fatalf("unexpected OverriddenActionIDs: %v", overridden)
	}

	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := reloaded.GetShortcutOverride("codex", "toggle_mode"); len(got) != 3 || got[0] != "cmd" || got[1] != "opt" || got[2] != "m" {
		t.Fatalf("expected persisted override [cmd opt m], got %v", got)
	}
	if err := reloaded.SetShortcutOverride("codex", "toggle_mode", nil); err != nil {
		t.Fatalf("clear single override: %v", err)
	}
	if got := reloaded.GetShortcutOverride("codex", "toggle_mode"); got != nil {
		t.Fatalf("expected cleared override to be nil, got %v", got)
	}
	reloaded.ResetShortcutOverrides("codex")
	if len(reloaded.OverriddenActionIDs("codex")) != 0 {
		t.Fatalf("expected all codex overrides cleared, got %v", reloaded.OverriddenActionIDs("codex"))
	}
}

func TestMigrateLegacyConfigToKeymote(t *testing.T) {
	root := t.TempDir()
	legacyDir := filepath.Join(root, "vibe-key-studio")
	newDir := filepath.Join(root, "keymote")

	// 1. Seed legacy ~/.config/vibe-key-studio with config, usage_stats, and a custom profile.
	legacyStore, err := NewStore(legacyDir)
	if err != nil {
		t.Fatalf("NewStore(legacy): %v", err)
	}
	cfg := DefaultConfig()
	cfg.Theme = ThemeDark
	if err := cfg.SetShortcutOverride("codex", "toggle_mode", []string{"cmd", "opt", "m"}); err != nil {
		t.Fatalf("SetShortcutOverride: %v", err)
	}
	if err := legacyStore.Save(cfg); err != nil {
		t.Fatalf("legacyStore.Save: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "usage_stats.json"), []byte(`{"todayDate":"2026-12-26","todayTaps":42,"totalActions":128}`), 0o600); err != nil {
		t.Fatalf("write legacy usage_stats.json: %v", err)
	}
	if _, err := legacyStore.SaveProfile(ProfileSpec{ID: "my-bot", Name: "My Bot"}); err != nil {
		t.Fatalf("legacyStore.SaveProfile: %v", err)
	}

	// 2. Run one-time migration -> copies config.json, usage_stats.json, and profiles/my-bot.json non-destructively.
	migrateLegacyConfigIfNeeded(newDir, legacyDir)

	newStore, err := NewStore(newDir)
	if err != nil {
		t.Fatalf("NewStore(new): %v", err)
	}
	migratedCfg, err := newStore.Load()
	if err != nil {
		t.Fatalf("newStore.Load: %v", err)
	}
	if migratedCfg.Theme != ThemeDark {
		t.Fatalf("expected migrated theme=dark, got %q", migratedCfg.Theme)
	}
	if got := migratedCfg.GetShortcutOverride("codex", "toggle_mode"); len(got) != 3 {
		t.Fatalf("expected migrated codex override preserved, got %v", got)
	}
	statsBytes, err := os.ReadFile(filepath.Join(newDir, "usage_stats.json"))
	if err != nil || !strings.Contains(string(statsBytes), `"totalActions":128`) {
		t.Fatalf("expected migrated usage_stats.json, got %q err=%v", string(statsBytes), err)
	}
	profs, err := newStore.ListProfiles()
	if err != nil || len(profs) != 1 || profs[0].ID != "my-bot" {
		t.Fatalf("expected migrated custom profile my-bot, got %+v err=%v", profs, err)
	}
	// Legacy dir must remain intact (non-destructive).
	if _, err := os.Stat(filepath.Join(legacyDir, "config.json")); err != nil {
		t.Fatalf("legacy config.json should remain untouched: %v", err)
	}

	// 3. Subsequent migration must NOT overwrite modified Keymote config.json.
	migratedCfg.Theme = ThemeLight
	if err := newStore.Save(migratedCfg); err != nil {
		t.Fatalf("newStore.Save: %v", err)
	}
	migrateLegacyConfigIfNeeded(newDir, legacyDir)
	after, err := newStore.Load()
	if err != nil {
		t.Fatalf("newStore.Load after second migrate: %v", err)
	}
	if after.Theme != ThemeLight {
		t.Fatalf("expected existing Keymote config not overwritten, got theme=%q", after.Theme)
	}
}
