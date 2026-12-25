package macos

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

func TestNormalizeKeyName(t *testing.T) {
	cases := map[string]string{
		"CMD":          "cmd",
		"⌘":            "cmd",
		"Command":      "cmd",
		"Right-Option": "right_opt",
		"right_option": "right_opt",
		"ropt":         "right_opt",
		"left_option":  "left_opt",
		"right_cmd":    "right_cmd",
		"left_cmd":     "left_cmd",
		"right_ctrl":   "right_ctrl",
		"left_ctrl":    "left_ctrl",
		"right_shift":  "right_shift",
		"left_shift":   "left_shift",
		"⌥":            "opt",
		"Option":       "opt",
		"alt":          "opt",
		"⌃":            "ctrl",
		"⇧":            "shift",
		"Enter":        "return",
		"↩":            "return",
		"Esc":          "escape",
		"⌫":            "backspace",
		"↑":            "up",
		"↓":            "down",
		"globe":        "fn",
	}
	for in, want := range cases {
		if got := NormalizeKeyName(in); got != want {
			t.Errorf("NormalizeKeyName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseHoldKeySoloModifiersAndCombos(t *testing.T) {
	tests := []struct {
		name     string
		keys     []string
		wantCode uint16
		wantMask uint64
		wantSolo bool
		wantErr  bool
	}{
		{
			name:     "right option for Doubao",
			keys:     []string{"right_opt"},
			wantCode: 0x3D,
			wantMask: FlagAlternate | DeviceMaskRightOpt,
			wantSolo: true,
		},
		{
			name:     "right_option alias",
			keys:     []string{"right_option"},
			wantCode: 0x3D,
			wantMask: FlagAlternate | DeviceMaskRightOpt,
			wantSolo: true,
		},
		{
			name:     "left option",
			keys:     []string{"left_opt"},
			wantCode: 0x3A,
			wantMask: FlagAlternate | DeviceMaskLeftOpt,
			wantSolo: true,
		},
		{
			name:     "right command",
			keys:     []string{"right_cmd"},
			wantCode: 0x36,
			wantMask: FlagCommand | DeviceMaskRightCmd,
			wantSolo: true,
		},
		{
			name:     "left command",
			keys:     []string{"left_cmd"},
			wantCode: 0x37,
			wantMask: FlagCommand | DeviceMaskLeftCmd,
			wantSolo: true,
		},
		{
			name:     "right control",
			keys:     []string{"right_ctrl"},
			wantCode: 0x3E,
			wantMask: FlagControl | DeviceMaskRightCtrl,
			wantSolo: true,
		},
		{
			name:     "left control",
			keys:     []string{"left_ctrl"},
			wantCode: 0x3B,
			wantMask: FlagControl | DeviceMaskLeftCtrl,
			wantSolo: true,
		},
		{
			name:     "right shift",
			keys:     []string{"right_shift"},
			wantCode: 0x3C,
			wantMask: FlagShift | DeviceMaskRightShift,
			wantSolo: true,
		},
		{
			name:     "left shift",
			keys:     []string{"left_shift"},
			wantCode: 0x38,
			wantMask: FlagShift | DeviceMaskLeftShift,
			wantSolo: true,
		},
		{
			name:     "solo fn",
			keys:     []string{"fn"},
			wantCode: 0x3F,
			wantMask: FlagSecondaryFn,
			wantSolo: true,
		},
		{
			name:     "combo ctrl+opt+space",
			keys:     []string{"ctrl", "opt", "space"},
			wantCode: 0x31,
			wantMask: FlagControl | DeviceMaskLeftCtrl | FlagAlternate | DeviceMaskLeftOpt,
			wantSolo: false,
		},
		{
			name:     "function key f18",
			keys:     []string{"f18"},
			wantCode: 0x4F,
			wantMask: FlagSecondaryFn,
			wantSolo: false,
		},
		{
			name:    "reject double-tap cmd",
			keys:    []string{"cmd", "cmd"},
			wantErr: true,
		},
		{
			name:    "reject double-tap fn",
			keys:    []string{"fn", "fn"},
			wantErr: true,
		},
		{
			name:    "empty",
			keys:    nil,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spec, err := ParseHoldKey(tc.keys)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %v, got %+v", tc.keys, spec)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseHoldKey(%v) unexpected error: %v", tc.keys, err)
			}
			if spec.KeyCode != tc.wantCode {
				t.Errorf("KeyCode = 0x%X, want 0x%X", spec.KeyCode, tc.wantCode)
			}
			if spec.Flags != tc.wantMask {
				t.Errorf("Flags = 0x%X, want 0x%X", spec.Flags, tc.wantMask)
			}
			if spec.IsSoloModifier != tc.wantSolo {
				t.Errorf("IsSoloModifier = %v, want %v", spec.IsSoloModifier, tc.wantSolo)
			}
		})
	}
}

func TestParseShortcut(t *testing.T) {
	tests := []struct {
		name          string
		keys          []string
		wantCode      uint16
		wantFlags     uint64
		wantDoubleTap bool
		wantErr       bool
	}{
		{
			name:      "antigravity voice ctrl+m",
			keys:      []string{"ctrl", "m"},
			wantCode:  0x2E,
			wantFlags: FlagControl | DeviceMaskLeftCtrl,
		},
		{
			name:      "codex new chat cmd+shift+o",
			keys:      []string{"cmd", "shift", "o"},
			wantCode:  0x1F,
			wantFlags: FlagCommand | DeviceMaskLeftCmd | FlagShift | DeviceMaskLeftShift,
		},
		{
			name:      "combined string syntax",
			keys:      []string{"cmd+shift+p"},
			wantCode:  0x23,
			wantFlags: FlagCommand | DeviceMaskLeftCmd | FlagShift | DeviceMaskLeftShift,
		},
		{
			name:      "approve opt+return",
			keys:      []string{"opt", "return"},
			wantCode:  0x24,
			wantFlags: FlagAlternate | DeviceMaskLeftOpt,
		},
		{
			name:      "prev session cmd+shift+[",
			keys:      []string{"cmd", "shift", "["},
			wantCode:  0x21,
			wantFlags: FlagCommand | DeviceMaskLeftCmd | FlagShift | DeviceMaskLeftShift,
		},
		{
			name:      "arrow shortcut opt+up carries NumericPad and SecondaryFn",
			keys:      []string{"opt", "up"},
			wantCode:  0x7E,
			wantFlags: FlagAlternate | DeviceMaskLeftOpt | FlagNumericPad | FlagSecondaryFn,
		},
		{
			name:      "nav shortcut cmd+pageup carries SecondaryFn",
			keys:      []string{"cmd", "pageup"},
			wantCode:  0x74,
			wantFlags: FlagCommand | DeviceMaskLeftCmd | FlagSecondaryFn,
		},
		{
			name:      "function key f5 carries SecondaryFn",
			keys:      []string{"f5"},
			wantCode:  0x60,
			wantFlags: FlagSecondaryFn,
		},
		{
			name:          "dictation double-tap fn",
			keys:          []string{"fn", "fn"},
			wantCode:      0x3F,
			wantFlags:     FlagSecondaryFn,
			wantDoubleTap: true,
		},
		{
			name:      "zoom in cmd++",
			keys:      []string{"cmd++"},
			wantCode:  0x18,
			wantFlags: FlagCommand | DeviceMaskLeftCmd,
		},
		{
			name:      "zoom out cmd + -",
			keys:      []string{"cmd + -"},
			wantCode:  0x1B,
			wantFlags: FlagCommand | DeviceMaskLeftCmd,
		},
		{
			name:      "trailing space cmd+ ",
			keys:      []string{"cmd+ "},
			wantCode:  0x31,
			wantFlags: FlagCommand | DeviceMaskLeftCmd,
		},
		{
			name:          "double-tap escape",
			keys:          []string{"esc", "esc"},
			wantCode:      0x35,
			wantFlags:     0,
			wantDoubleTap: true,
		},
		{
			name:    "empty",
			keys:    nil,
			wantErr: true,
		},
		{
			name:    "only modifiers",
			keys:    []string{"cmd", "shift"},
			wantErr: true,
		},
		{
			name:    "unknown key",
			keys:    []string{"cmd", "hyperkey99"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sc, err := ParseShortcut(tc.keys)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %v, got %+v", tc.keys, sc)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %v: %v", tc.keys, err)
			}
			if sc.KeyCode != tc.wantCode {
				t.Errorf("KeyCode = 0x%X, want 0x%X", sc.KeyCode, tc.wantCode)
			}
			if sc.Flags != tc.wantFlags {
				t.Errorf("Flags = 0x%X, want 0x%X", sc.Flags, tc.wantFlags)
			}
			if sc.IsDoubleTap != tc.wantDoubleTap {
				t.Errorf("IsDoubleTap = %v, want %v", sc.IsDoubleTap, tc.wantDoubleTap)
			}
		})
	}
}

func TestParseLSAppInfoAndMatchList(t *testing.T) {
	sample := `"Antigravity" ASN:0x0-0x22022: (in front)
    bundleID="com.google.antigravity"
    pid = 4210 type="Foreground"
`
	app := ParseLSAppInfo(sample)
	if app.Name != "Antigravity" || app.BundleID != "com.google.antigravity" || app.PID != 4210 {
		t.Fatalf("unexpected FrontmostApp: %+v", app)
	}

	listSample := ` 1) "ChatGPT" ASN:0x0-0x11:
    bundleID="com.openai.codex"
 2) "T3 Code (Beta)" ASN:0x0-0x22:
    bundleID="com.t3tools.t3code"
`
	if !MatchLSAppList(listSample, []string{"com.openai.codex"}, nil) {
		t.Error("expected match for com.openai.codex")
	}
	if !MatchLSAppList(listSample, nil, []string{"T3 Code (Beta)"}) {
		t.Error("expected match for T3 Code (Beta)")
	}
	if MatchLSAppList(listSample, []string{"com.anthropic.claudefordesktop"}, []string{"Claude"}) {
		t.Error("did not expect match for uninstalled app")
	}
}

func TestMockExecutorPTTFocusAndPermissionDegradation(t *testing.T) {
	ctx := context.Background()
	mock := NewMockExecutor()
	mock.Frontmost = FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity", PID: 100}
	mock.Running["com.google.antigravity"] = true
	mock.Running["claude"] = true

	snap, err := mock.RunningApps(ctx)
	if err != nil {
		t.Fatalf("RunningApps failed: %v", err)
	}
	if !snap.HasMatch([]string{"com.google.antigravity"}, nil) || !snap.HasMatch(nil, []string{"claude"}) {
		t.Fatalf("unexpected RunningSnapshot: %+v", snap)
	}
	if len(mock.ListInputSourceIDs()) == 0 {
		t.Fatalf("expected default mock input sources")
	}

	if err := mock.HoldKeyDown(ctx, []string{"right_opt"}); err != nil {
		t.Fatalf("HoldKeyDown failed: %v", err)
	}
	if err := mock.HoldKeyUp(ctx, []string{"right_opt"}); err != nil {
		t.Fatalf("HoldKeyUp failed: %v", err)
	}
	if err := mock.SelectInputSource(ctx, "com.bytedance.inputmethod.doubaoime"); err != nil {
		t.Fatalf("SelectInputSource failed: %v", err)
	}
	if err := mock.SelectInputSource(ctx, ""); !errors.Is(err, ErrInputSourceNotFound) {
		t.Fatalf("expected ErrInputSourceNotFound for empty sourceID, got %v", err)
	}

	// FocusInputBox tier behavior in MockExecutor.
	res, err := mock.FocusInputBox(ctx, "com.googlecode.iterm2", nil)
	if err != nil || !res.Focused || res.Method != "terminal" {
		t.Fatalf("FocusInputBox terminal = (%+v, %v)", res, err)
	}
	res, err = mock.FocusInputBox(ctx, "com.todesktop.230313mzl4w4u92", []string{"cmd", "l"})
	if err != nil || !res.Focused || res.Method != "shortcut" {
		t.Fatalf("FocusInputBox shortcut = (%+v, %v)", res, err)
	}
	res, err = mock.FocusInputBox(ctx, "com.google.antigravity", nil)
	if err != nil || !res.Focused || res.Method != "ax_focused" {
		t.Fatalf("FocusInputBox ax_focused = (%+v, %v)", res, err)
	}

	// Simulate missing Accessibility permission -> graceful degradation.
	mock.Permissions.Accessibility = false
	if err := mock.HoldKeyDown(ctx, []string{"right_opt"}); !errors.Is(err, ErrAccessibilityRequired) {
		t.Fatalf("expected ErrAccessibilityRequired on HoldKeyDown, got %v", err)
	}
	if err := mock.HoldKeyUp(ctx, []string{"right_opt"}); !errors.Is(err, ErrAccessibilityRequired) {
		t.Fatalf("expected ErrAccessibilityRequired on HoldKeyUp, got %v", err)
	}
	// FocusInputBox degrades gracefully without returning an error so PTT isn't blocked.
	res, err = mock.FocusInputBox(ctx, "com.google.antigravity", nil)
	if err != nil || res.Focused || res.Method != "fallback" {
		t.Fatalf("expected graceful fallback FocusInputBox without AX, got (%+v, %v)", res, err)
	}
	// ActivateApp still works without Accessibility.
	if err := mock.ActivateApp(ctx, "com.google.antigravity", "Antigravity"); err != nil {
		t.Fatalf("ActivateApp should work without Accessibility: %v", err)
	}
}

func TestDarwinSmokeReadOnly(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin-only smoke check")
	}
	exec := NewExecutor()
	perms := exec.CheckPermissions()
	t.Logf("Permissions: %+v", perms)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	front, err := exec.FrontmostApp(ctx)
	if err != nil {
		t.Fatalf("FrontmostApp failed: %v", err)
	}
	if front.Name == "" && front.BundleID == "" {
		t.Fatalf("FrontmostApp returned empty info: %+v", front)
	}
	t.Logf("FrontmostApp: %+v", front)

	// Non-destructive FocusInputBox smoke check (falls back cleanly when AX is not granted).
	fres, err := exec.FocusInputBox(ctx, front.BundleID, nil)
	if err != nil {
		t.Fatalf("FocusInputBox unexpected error: %v", err)
	}
	t.Logf("FocusInputBox: %+v", fres)
}

func TestRound2AMacOSRegressions(t *testing.T) {
	// 1. Solo modifier double-taps must set IsSoloModifier=true so SendShortcut uses kCGEventFlagsChanged.
	for _, tc := range [][]string{{"fn", "fn"}, {"opt", "opt"}, {"right_opt", "right_opt"}, {"fn"}} {
		sc, err := ParseShortcut(tc)
		if err != nil {
			t.Fatalf("ParseShortcut(%v): %v", tc, err)
		}
		if !sc.IsSoloModifier {
			t.Errorf("ParseShortcut(%v): expected IsSoloModifier=true, got %+v", tc, sc)
		}
	}

	// 2. Expanded terminal bundle IDs.
	for _, bid := range []string{"org.alacritty", "io.alacritty", "dev.warp.Warp-Preview", "co.zeit.hyper"} {
		if !IsTerminalBundleID(bid) {
			t.Errorf("expected IsTerminalBundleID(%q) == true", bid)
		}
	}

	// 3. Headless mode toggle & main-thread dispatcher hook.
	prev := IsHeadlessMode()
	SetHeadlessMode(true)
	if !IsHeadlessMode() {
		t.Fatal("expected IsHeadlessMode() == true")
	}
	SetHeadlessMode(prev)

	if runtime.GOOS == "darwin" {
		testIsMainThreadMode.Store(1)
		defer testIsMainThreadMode.Store(0)
		dispatched := false
		SetMainThreadDispatcher(func(fn func()) {
			dispatched = true
			fn()
		})
		defer SetMainThreadDispatcher(nil)
		ids, err := ListInputSourceIDs()
		if err != nil {
			t.Fatalf("ListInputSourceIDs: %v", err)
		}
		if !dispatched {
			t.Fatal("expected ListInputSourceIDs to invoke main-thread dispatcher when registered")
		}
		t.Logf("Enabled input sources: %d", len(ids))
	}
}

func TestRound2CBlockedURLSchemesAndTrailingSpace(t *testing.T) {
	// Blocked URL schemes rejected.
	for _, u := range []string{
		"file:///etc/passwd",
		"smb://server/share",
		"ssh://user@host",
		"javascript:alert(1)",
		"data:text/html,hi",
		"applescript://com.apple.scripteditor",
		"terminal://run",
		"vnc://host",
		"rdp://host",
		"x-man-page://ls",
		"",
		"not-a-url",
	} {
		if _, err := ValidateOpenURL(u); err == nil {
			t.Errorf("ValidateOpenURL(%q): expected error, got nil", u)
		}
	}
	// Allowed schemes accepted.
	for _, u := range []string{"https://example.com", "antigravity://open?prompt=hi", "codex://new"} {
		if _, err := ValidateOpenURL(u); err != nil {
			t.Errorf("ValidateOpenURL(%q): unexpected error: %v", u, err)
		}
	}

	// "cmd+ " must parse as Cmd + Space (not fail as modifiers-only).
	sc, err := ParseShortcut([]string{"cmd+ "})
	if err != nil {
		t.Fatalf("ParseShortcut([\"cmd+ \"]): %v", err)
	}
	if sc.KeyCode != 0x31 || sc.Flags != (FlagCommand|DeviceMaskLeftCmd) {
		t.Fatalf("ParseShortcut([\"cmd+ \"]) = %+v, want space+cmd(left)", sc)
	}
}
