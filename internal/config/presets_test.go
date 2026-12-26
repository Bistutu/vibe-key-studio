package config

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestKeymapPresetsCatalogAndClassicDefault(t *testing.T) {
	catalog := KeymapPresetCatalog()
	if len(catalog) != 6 {
		t.Fatalf("expected 6 built-in keymap presets in catalog, got %d", len(catalog))
	}
	wantOrder := []struct {
		id         string
		category   string
		layerCount int
		isDefault  bool
	}{
		{PresetClassicThreeLayer, "classic", 3, true},
		{PresetK3ModeSwitch, "mode-switch", 3, false},
		{PresetK3DualMode, "mode-switch", 2, false},
		{PresetVibeCodingReview, "review", 2, false},
		{PresetVoiceDictationFirst, "voice", 2, false},
		{PresetMultiAgentCommander, "multi-agent", 2, false},
	}
	for i, want := range wantOrder {
		got := catalog[i]
		if got.ID != want.id || got.Category != want.category || got.LayerCount != want.layerCount ||
			got.IsDefault != want.isDefault || !got.Builtin {
			t.Fatalf("catalog[%d] = %+v, want id=%s cat=%s layers=%d default=%v builtin=true",
				i, got, want.id, want.category, want.layerCount, want.isDefault)
		}
		if got.Name == "" || got.Description == "" || got.Summary == "" {
			t.Fatalf("catalog[%d] missing metadata text: %+v", i, got)
		}
	}

	// DefaultConfig preserves classic_three_layer as the out-of-box default.
	cfg := DefaultConfig()
	if cfg.KeymapPreset != PresetClassicThreeLayer {
		t.Fatalf("expected default KeymapPreset=%q, got %q", PresetClassicThreeLayer, cfg.KeymapPreset)
	}
	if len(cfg.Layers) != 3 || cfg.Layers[0].ID != "active-agent" || cfg.Layers[1].ID != "app-switcher" || cfg.Layers[2].ID != "workspace" {
		t.Fatalf("expected classic 3 default layers, got %+v", cfg.Layers)
	}

	// Verify k3_mode_switch has exact Knob / K1 / K2 / K3 layout.
	k3Layers, ok := PresetLayers(PresetK3ModeSwitch)
	if !ok || len(k3Layers) != 3 {
		t.Fatalf("expected 3 layers for k3_mode_switch, ok=%v len=%d", ok, len(k3Layers))
	}
	wantK3 := []struct {
		id     string
		name   string
		cw     string
		ccw    string
		dbl    string
		k3Long string
	}{
		{"scroll-mode", "对话滚动", "scroll_down", "scroll_up", "next_session", "new_chat"},
		{"session-mode", "会话切换", "next_session", "prev_session", "quick_switcher", "new_chat"},
		{"app-mode", "应用切换", "cycle_target", "prev_target", "toggle_follow_mode", "toggle_follow_mode"},
	}
	for i, want := range wantK3 {
		l := k3Layers[i]
		if l.ID != want.id || l.Name != want.name {
			t.Fatalf("k3 layer[%d] id/name = %q/%q, want %q/%q", i, l.ID, l.Name, want.id, want.name)
		}
		if l.Knob.CW != want.cw || l.Knob.CCW != want.ccw || l.Knob.Press != "focus" ||
			l.Knob.DoublePress != want.dbl || l.Knob.LongPress != "next_layer" {
			t.Fatalf("k3 layer[%d] unexpected knob: %+v", i, l.Knob)
		}
		if l.Keys[0].Mode != KeyModePushToTalk || l.Keys[0].Short != "voice_toggle" || l.Keys[0].Long != "dictation" {
			t.Fatalf("k3 layer[%d] unexpected K1: %+v", i, l.Keys[0])
		}
		if l.Keys[1].Short != "smart_confirm" || l.Keys[1].Double != "smart_cancel" || l.Keys[1].Long != "new_chat" {
			t.Fatalf("k3 layer[%d] unexpected K2: %+v", i, l.Keys[1])
		}
		if l.Keys[2].Short != "next_layer" || l.Keys[2].Double != "prev_layer" || l.Keys[2].Long != want.k3Long {
			t.Fatalf("k3 layer[%d] unexpected K3: %+v", i, l.Keys[2])
		}
	}
}

func TestDetectAllSixPresetsAndLegacyNonDestructiveLoad(t *testing.T) {
	// 1. All 6 built-in presets detect uniquely and mutating any key yields "custom".
	for _, p := range BuiltinKeymapPresets() {
		if got := DetectKeymapPreset(p.Layers); got != p.ID {
			t.Fatalf("DetectKeymapPreset(%q) = %q, want %q", p.ID, got, p.ID)
		}
		mutated := cloneLayers(p.Layers)
		mutated[0].Keys[1].Double = "command_palette"
		if got := DetectKeymapPreset(mutated); got != PresetCustom {
			t.Fatalf("mutated %q detected as %q, want %q", p.ID, got, PresetCustom)
		}
	}

	// 2. 2-layer config normalizes cleanly without expanding back to 3 layers.
	dualLayers, _ := PresetLayers(PresetK3DualMode)
	cfg := DefaultConfig()
	cfg.Layers = dualLayers
	cfg.ActiveLayer = 2
	cfg.Normalize()
	if len(cfg.Layers) != 2 || cfg.ActiveLayer < 0 || cfg.ActiveLayer >= 2 || cfg.KeymapPreset != PresetK3DualMode {
		t.Fatalf("2-layer normalize failed: len=%d active=%d preset=%q", len(cfg.Layers), cfg.ActiveLayer, cfg.KeymapPreset)
	}

	// 3. Loading a legacy custom config.json with omitted double fields never leaks default values.
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	customJSON := `{
  "version": 1,
  "activeLayer": 1,
  "layers": [
    {
      "id": "my-layer-1",
      "name": "自定义一",
      "keys": [
        {"label": "语音", "mode": "push_to_talk", "short": "voice_toggle", "long": "dictation"},
        {"label": "发送", "mode": "tap_hold", "short": "send", "long": "new_chat"},
        {"label": "命令", "mode": "tap_hold", "short": "command_palette", "long": "toggle_diff"}
      ],
      "knob": {"cw": "scroll_down", "ccw": "scroll_up", "press": "focus", "doublePress": "none", "longPress": "next_layer"}
    },
    {
      "id": "my-layer-2",
      "name": "自定义二",
      "keys": [
        {"label": "侧边栏", "mode": "tap_hold", "short": "toggle_sidebar", "long": "toggle_diff"},
        {"label": "终端", "mode": "tap_hold", "short": "toggle_terminal", "long": "toggle_mode"},
        {"label": "切层", "mode": "tap_hold", "short": "next_layer", "long": "new_chat"}
      ],
      "knob": {"cw": "next_session", "ccw": "prev_session", "press": "focus", "doublePress": "quick_switcher", "longPress": "next_layer"}
    }
  ]
}`
	if err := os.WriteFile(store.ConfigPath(), []byte(customJSON), 0o600); err != nil {
		t.Fatalf("write custom config: %v", err)
	}
	reloadedCustom, err := store.Load()
	if err != nil {
		t.Fatalf("Load custom: %v", err)
	}
	if reloadedCustom.KeymapPreset != PresetCustom || len(reloadedCustom.Layers) != 2 || reloadedCustom.ActiveLayer != 1 {
		t.Fatalf("custom config altered on load: preset=%q layers=%d active=%d",
			reloadedCustom.KeymapPreset, len(reloadedCustom.Layers), reloadedCustom.ActiveLayer)
	}
	if reloadedCustom.Layers[0].Keys[1].Double != "none" || reloadedCustom.Layers[0].Keys[2].Double != "none" {
		t.Fatalf("legacy omitted key double fields leaked defaults: k2=%+v k3=%+v",
			reloadedCustom.Layers[0].Keys[1], reloadedCustom.Layers[0].Keys[2])
	}
}

func TestCustomKeymapPresetStoreExportImportAndSecurity(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	// 1. Save, list, reload, detect, update, and delete custom preset.
	customLayers, _ := PresetLayers(PresetK3DualMode)
	customLayers[0].Keys[2].Long = "command_palette" // make distinct from built-in presets
	saved, err := store.SaveCustomKeymapPreset(KeymapPreset{
		Name:        "我的夜间流",
		Description: "夜间静音高效编排",
		Layers:      customLayers,
	})
	if err != nil {
		t.Fatalf("SaveCustomKeymapPreset: %v", err)
	}
	if saved.ID == "" || saved.Builtin || saved.Category != PresetCustom {
		t.Fatalf("unexpected saved preset metadata: %+v", saved)
	}

	list, err := store.ListCustomKeymapPresets()
	if err != nil || len(list) != 1 || list[0].ID != saved.ID {
		t.Fatalf("ListCustomKeymapPresets = (%+v, %v)", list, err)
	}
	if got := DetectKeymapPreset(customLayers, list); got != saved.ID {
		t.Fatalf("DetectKeymapPreset with customPresets = %q, want %q", got, saved.ID)
	}
	catalog := KeymapPresetCatalogWithCustom(list)
	if len(catalog) != 7 || catalog[6].ID != saved.ID || catalog[6].Builtin || catalog[6].Category != PresetCustom {
		t.Fatalf("KeymapPresetCatalogWithCustom mismatch: len=%d last=%+v", len(catalog), catalog[len(catalog)-1])
	}

	// 2. Reject built-in ID collisions and path traversal on save/get/delete.
	if _, err := store.SaveCustomKeymapPreset(KeymapPreset{ID: PresetClassicThreeLayer, Name: "Hack", Layers: customLayers}); err == nil {
		t.Fatalf("expected error colliding with built-in preset ID")
	}
	if _, err := store.SaveCustomKeymapPreset(KeymapPreset{ID: "../escape", Name: "Traversal", Layers: customLayers}); err == nil {
		t.Fatalf("expected error on path traversal ID")
	}
	if _, err := store.GetCustomKeymapPreset("../etc/passwd"); err == nil {
		t.Fatalf("expected GetCustomKeymapPreset to reject path traversal")
	}
	if err := store.DeleteCustomKeymapPreset(PresetK3ModeSwitch); err == nil {
		t.Fatalf("expected DeleteCustomKeymapPreset to reject built-in preset")
	}
	if err := store.DeleteCustomKeymapPreset("../escape"); err == nil {
		t.Fatalf("expected DeleteCustomKeymapPreset to reject path traversal")
	}

	// 3. Export bundle round-trip + bare KeymapPreset JSON import + ID dedup (-2/-3).
	rawBundle, err := MarshalKeymapPresetBundle(saved)
	if err != nil {
		t.Fatalf("MarshalKeymapPresetBundle: %v", err)
	}
	if !strings.Contains(rawBundle, KeymapPresetBundleSchema) {
		t.Fatalf("expected bundle schema in export JSON: %s", rawBundle)
	}
	parsedBundle, err := ParseKeymapPresetImport(rawBundle)
	if err != nil || parsedBundle.Name != saved.Name || len(parsedBundle.Layers) != 2 {
		t.Fatalf("ParseKeymapPresetImport(bundle) failed: preset=%+v err=%v", parsedBundle, err)
	}

	// Bare KeymapPreset JSON without bundle wrapper must also parse cleanly.
	bareBytes, _ := json.Marshal(saved)
	parsedBare, err := ParseKeymapPresetImport(string(bareBytes))
	if err != nil || parsedBare.Name != saved.Name || len(parsedBare.Layers) != 2 {
		t.Fatalf("ParseKeymapPresetImport(bare) failed: preset=%+v err=%v", parsedBare, err)
	}

	// UniqueCustomKeymapPresetID appends -2 on collision and never returns a built-in ID.
	dedupID := store.UniqueCustomKeymapPresetID(saved.ID, saved.Name)
	if dedupID != saved.ID+"-2" {
		t.Fatalf("expected dedup ID %q, got %q", saved.ID+"-2", dedupID)
	}
	builtinDedup := store.UniqueCustomKeymapPresetID(PresetK3ModeSwitch, "K3")
	if IsBuiltinKeymapPresetID(builtinDedup) || !strings.HasPrefix(builtinDedup, "custom-") {
		t.Fatalf("expected custom- prefixed ID when colliding with built-in, got %q", builtinDedup)
	}

	// 4. Reject malformed, empty, oversized, wrong-schema, empty-name, and >6-layer imports with Chinese errors.
	badInputs := []string{
		"",
		"{bad json",
		`{"schema":"other/v9","version":1,"preset":{"name":"x","layers":[{}]}}`,
		`{"schema":"keymote.keymap-preset/v1","version":99,"preset":{"name":"x","layers":[{}]}}`,
		`{"name":"","layers":[{"name":"L1"}]}`,
		`{"name":"Zero","layers":[]}`,
		`{"name":"TooMany","layers":[{},{},{},{},{},{},{}]}`,
		strings.Repeat("a", MaxKeymapPresetImportBytes+16),
	}
	for idx, raw := range badInputs {
		if _, err := ParseKeymapPresetImport(raw); err == nil {
			t.Fatalf("badInputs[%d] unexpectedly succeeded", idx)
		}
	}

	// 5. Delete custom preset cleanly.
	if err := store.DeleteCustomKeymapPreset(saved.ID); err != nil {
		t.Fatalf("DeleteCustomKeymapPreset: %v", err)
	}
	afterDel, err := store.ListCustomKeymapPresets()
	if err != nil || len(afterDel) != 0 {
		t.Fatalf("expected 0 custom presets after delete, got %+v err=%v", afterDel, err)
	}
}
