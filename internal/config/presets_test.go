package config

import (
	"os"
	"testing"
)

func TestKeymapPresetsCatalogAndDefaultLayout(t *testing.T) {
	catalog := KeymapPresetCatalog()
	if len(catalog) != 3 {
		t.Fatalf("expected 3 keymap presets in catalog, got %d", len(catalog))
	}
	wantOrder := []struct {
		id         string
		layerCount int
		isDefault  bool
	}{
		{PresetK3ModeSwitch, 3, true},
		{PresetK3DualMode, 2, false},
		{PresetClassicThreeLayer, 3, false},
	}
	for i, want := range wantOrder {
		got := catalog[i]
		if got.ID != want.id || got.LayerCount != want.layerCount || got.IsDefault != want.isDefault {
			t.Fatalf("catalog[%d] = %+v, want id=%s layers=%d default=%v", i, got, want.id, want.layerCount, want.isDefault)
		}
		if got.Name == "" || got.Description == "" || got.Summary == "" {
			t.Fatalf("catalog[%d] missing metadata text: %+v", i, got)
		}
	}

	// DefaultConfig uses k3_mode_switch with exact Knob / K1 / K2 / K3 bindings.
	cfg := DefaultConfig()
	if cfg.KeymapPreset != PresetK3ModeSwitch {
		t.Fatalf("expected default KeymapPreset=%q, got %q", PresetK3ModeSwitch, cfg.KeymapPreset)
	}
	if len(cfg.Layers) != 3 {
		t.Fatalf("expected 3 default layers, got %d", len(cfg.Layers))
	}

	wantLayers := []struct {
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
	for i, want := range wantLayers {
		l := cfg.Layers[i]
		if l.ID != want.id || l.Name != want.name {
			t.Fatalf("layer[%d] id/name = %q/%q, want %q/%q", i, l.ID, l.Name, want.id, want.name)
		}
		if l.Knob.CW != want.cw || l.Knob.CCW != want.ccw || l.Knob.Press != "focus" ||
			l.Knob.DoublePress != want.dbl || l.Knob.LongPress != "next_layer" {
			t.Fatalf("layer[%d] unexpected knob: %+v", i, l.Knob)
		}
		if l.Keys[0].Mode != KeyModePushToTalk || l.Keys[0].Short != "voice_toggle" || l.Keys[0].Long != "dictation" {
			t.Fatalf("layer[%d] unexpected K1: %+v", i, l.Keys[0])
		}
		if l.Keys[1].Short != "smart_confirm" || l.Keys[1].Double != "smart_cancel" || l.Keys[1].Long != "new_chat" {
			t.Fatalf("layer[%d] unexpected K2: %+v", i, l.Keys[1])
		}
		if l.Keys[2].Short != "next_layer" || l.Keys[2].Double != "prev_layer" || l.Keys[2].Long != want.k3Long {
			t.Fatalf("layer[%d] unexpected K3: %+v", i, l.Keys[2])
		}
	}
}

func TestDetectKeymapPresetTwoLayerNormalizeAndLegacyNonDestructiveLoad(t *testing.T) {
	// 1. All 3 built-in presets detect accurately; mutating any binding yields "custom".
	for _, id := range []string{PresetK3ModeSwitch, PresetK3DualMode, PresetClassicThreeLayer} {
		layers, ok := PresetLayers(id)
		if !ok {
			t.Fatalf("PresetLayers(%q) not found", id)
		}
		if got := DetectKeymapPreset(layers); got != id {
			t.Fatalf("DetectKeymapPreset(%q) = %q, want %q", id, got, id)
		}
		layers[0].Keys[1].Double = "new_chat"
		if got := DetectKeymapPreset(layers); got != PresetCustom {
			t.Fatalf("mutated %q detected as %q, want %q", id, got, PresetCustom)
		}
	}

	// 2. 2-layer k3_dual_mode config normalizes cleanly without expanding back to 3 layers.
	dualLayers, _ := PresetLayers(PresetK3DualMode)
	if len(dualLayers) != 2 {
		t.Fatalf("expected 2 layers for k3_dual_mode, got %d", len(dualLayers))
	}
	cfg := DefaultConfig()
	cfg.Layers = dualLayers
	cfg.ActiveLayer = 2 // out of range for 2-layer config
	cfg.Normalize()
	if len(cfg.Layers) != 2 {
		t.Fatalf("Normalize must preserve 2-layer config, got %d layers", len(cfg.Layers))
	}
	if cfg.ActiveLayer < 0 || cfg.ActiveLayer >= len(cfg.Layers) {
		t.Fatalf("Normalize must clamp ActiveLayer to [0..1], got %d", cfg.ActiveLayer)
	}
	if cfg.KeymapPreset != PresetK3DualMode {
		t.Fatalf("expected detected preset %q, got %q", PresetK3DualMode, cfg.KeymapPreset)
	}

	// 3. Loading a legacy classic_three_layer config.json from disk NEVER overwrites user layers.
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	classicCfg := DefaultConfig()
	classicLayers, _ := PresetLayers(PresetClassicThreeLayer)
	classicCfg.Layers = classicLayers
	classicCfg.KeymapPreset = "" // simulate pre-preset config.json
	if err := store.Save(classicCfg); err != nil {
		t.Fatalf("Save classic: %v", err)
	}
	reloadedClassic, err := store.Load()
	if err != nil {
		t.Fatalf("Load classic: %v", err)
	}
	if reloadedClassic.KeymapPreset != PresetClassicThreeLayer {
		t.Fatalf("expected legacy classic config detected as %q, got %q", PresetClassicThreeLayer, reloadedClassic.KeymapPreset)
	}
	if reloadedClassic.Layers[0].Keys[2].Short != "smart_cancel" {
		t.Fatalf("legacy classic layers were unexpectedly overwritten: %+v", reloadedClassic.Layers[0].Keys[2])
	}

	// 4. Loading a legacy custom config.json with omitted double fields preserves custom layers
	//    without leaking DefaultLayers() fields (e.g. smart_cancel) and detects "custom".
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
	if reloadedCustom.KeymapPreset != PresetCustom {
		t.Fatalf("expected custom config detected as %q, got %q", PresetCustom, reloadedCustom.KeymapPreset)
	}
	if len(reloadedCustom.Layers) != 2 || reloadedCustom.ActiveLayer != 1 || reloadedCustom.Layers[0].Keys[2].Short != "command_palette" {
		t.Fatalf("custom config was altered on load: layers=%d active=%d k3=%+v",
			len(reloadedCustom.Layers), reloadedCustom.ActiveLayer, reloadedCustom.Layers[0].Keys[2])
	}
	if reloadedCustom.Layers[0].Keys[1].Double != "none" || reloadedCustom.Layers[0].Keys[2].Double != "none" {
		t.Fatalf("legacy omitted key double fields leaked default preset values: k2=%+v k3=%+v",
			reloadedCustom.Layers[0].Keys[1], reloadedCustom.Layers[0].Keys[2])
	}
}
