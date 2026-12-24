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
		"CMD":     "cmd",
		"⌘":       "cmd",
		"Command": "cmd",
		"⌥":       "opt",
		"Option":  "opt",
		"alt":     "opt",
		"⌃":       "ctrl",
		"⇧":       "shift",
		"Enter":   "return",
		"↩":       "return",
		"Esc":     "escape",
		"⌫":       "backspace",
		"↑":       "up",
		"↓":       "down",
		"globe":   "fn",
	}
	for in, want := range cases {
		if got := NormalizeKeyName(in); got != want {
			t.Errorf("NormalizeKeyName(%q) = %q, want %q", in, got, want)
		}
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
			wantFlags: FlagControl,
		},
		{
			name:      "codex new chat cmd+shift+o",
			keys:      []string{"cmd", "shift", "o"},
			wantCode:  0x1F,
			wantFlags: FlagCommand | FlagShift,
		},
		{
			name:      "combined string syntax",
			keys:      []string{"cmd+shift+p"},
			wantCode:  0x23,
			wantFlags: FlagCommand | FlagShift,
		},
		{
			name:      "approve opt+return",
			keys:      []string{"opt", "return"},
			wantCode:  0x24,
			wantFlags: FlagAlternate,
		},
		{
			name:      "prev session cmd+shift+[",
			keys:      []string{"cmd", "shift", "["},
			wantCode:  0x21,
			wantFlags: FlagCommand | FlagShift,
		},
		{
			name:      "function key f5",
			keys:      []string{"f5"},
			wantCode:  0x60,
			wantFlags: 0,
		},
		{
			name:          "dictation double-tap fn",
			keys:          []string{"fn", "fn"},
			wantCode:      0x3F,
			wantFlags:     FlagSecondaryFn,
			wantDoubleTap: true,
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

func TestMockExecutorAndPermissionDegradation(t *testing.T) {
	ctx := context.Background()
	mock := NewMockExecutor()
	mock.Frontmost = FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity", PID: 100}
	mock.RunningApps["com.google.antigravity"] = true

	if err := mock.SendShortcut(ctx, []string{"ctrl", "m"}); err != nil {
		t.Fatalf("SendShortcut failed: %v", err)
	}
	if err := mock.SendScroll(ctx, -3); err != nil {
		t.Fatalf("SendScroll failed: %v", err)
	}
	running, err := mock.IsAppRunning(ctx, []string{"com.google.antigravity"}, nil)
	if err != nil || !running {
		t.Fatalf("IsAppRunning = (%v, %v), want (true, nil)", running, err)
	}

	// Simulate missing Accessibility permission -> graceful ErrAccessibilityRequired.
	mock.Permissions.Accessibility = false
	if err := mock.SendShortcut(ctx, []string{"return"}); !errors.Is(err, ErrAccessibilityRequired) {
		t.Fatalf("expected ErrAccessibilityRequired, got %v", err)
	}
	if err := mock.SendScroll(ctx, 2); !errors.Is(err, ErrAccessibilityRequired) {
		t.Fatalf("expected ErrAccessibilityRequired on scroll, got %v", err)
	}
	if err := mock.TriggerDictation(ctx); !errors.Is(err, ErrAccessibilityRequired) {
		t.Fatalf("expected ErrAccessibilityRequired on dictation, got %v", err)
	}
	// Focus still works without Accessibility.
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
}
