# Contributing to Vibe Key Studio

Thank you for your interest in contributing to **Vibe Key Studio**! Contributions for bug fixes, new AI app profiles, hardware protocol improvements, UI polish, and documentation are warmly welcomed.

## Prerequisites

- **macOS 13+** (Apple Silicon or Intel)
- **Go 1.27.3+** (`go.mod` specifies `toolchain go1.27.5`; all builds must keep **`CGO_ENABLED=0`**)
- **Node.js 22+** and `npm`

## Project Layout

```text
vibe-key-studio/
├── main.go                    # MyGo app entry, tray menu, headless bridge mode
├── mygo.json                  # MyGo bundle config (dev.vibekey.studio, LSUIElement)
├── assets/                    # App icon (SVG / PNG / ICNS) & entitlements.plist
├── cmd/
│   ├── au05-probe/            # Read-only AU05 Vendor HID diagnostic CLI
│   └── real-check/            # Real macOS permissions, apps & IME diagnostic CLI
├── internal/
│   ├── au05/                  # TEA codec, AU05 protocol, purego IOKit & VirtualTransport
│   ├── config/                # AppConfig, PTTConfig, Theme & custom ProfileSpec persistence
│   ├── macos/                 # purego CoreGraphics, AXUIElement, Carbon TIS & MockExecutor
│   ├── targets/               # TargetAdapter, built-in presets, TargetManager, HookServer & HookInstaller
│   ├── engine/                # Antigravity/Codex adapters & 3-layer ActionEngine + PTT lifecycle
│   └── app/                   # Bound StudioService RPCs, SSE events & HTTP bridge
├── frontend/                  # Vue 3 + TypeScript + Tailwind CSS v4 studio UI
└── scripts/
    ├── package-macos.sh       # Multi-arch macOS .app / .zip / .dmg packager
    └── e2e-regression.mjs     # Full-stack browser E2E regression runner
```

## Development Workflow

```bash
# 1. Install frontend dependencies
npm --prefix frontend ci

# 2. Regenerate TypeScript RPC bindings after changing internal/app/service.go
CGO_ENABLED=0 go tool mygo generate

# 3. Run frontend typecheck + production build
npm --prefix frontend run build

# 4. Run static analysis and Go tests (no CGO!)
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -count=1 ./...

# 5. Verify both Apple Silicon and Intel macOS targets compile
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./...
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build ./...

# 6. Run live desktop app in dev mode
make dev
```

### Safe Isolated Testing (Never Mutate Real User Configs)

All Go tests use `t.TempDir()` and `macos.NewMockExecutor()`. When running the app or E2E scripts locally against the real Go backend without touching your real `~/.config` or `~/.claude` / `~/.gemini` / `~/.codex` files, pass isolation env vars:

```bash
VIBE_KEY_MOCK_MACOS=1 \
VIBE_KEY_CONFIG_DIR=/tmp/vibe-key-dev/cfg \
VIBE_KEY_HOOK_HOME=/tmp/vibe-key-dev/home \
VIBE_KEY_TRANSPORT=virtual \
  CGO_ENABLED=0 go run . --headless-bridge 127.0.0.1:17866
```

## Adding a New Built-in AI Target Profile

1. **Test via Custom Profile first**: Add the app in Vibe Key Studio's **AI Targets → + Add Custom App** UI (saved to `~/.config/vibe-key-studio/profiles/<id>.json`) to verify its `bundleIds`, `processNames`, `requireProcess` (for terminal-hosted CLI agents), and keyboard shortcuts.
2. **Add to `BuiltinProfileSpecs()`** in `internal/targets/profile_adapter.go`:
   - Set `RequireProcess` whenever a CLI tool runs inside generic terminals (`iTerm2`, `Terminal`, `Ghostty`, `Warp`, `Tabby`) so bare terminal windows never hijack Auto-Follow.
   - Only set `focus_input` if the app has a dedicated non-toggling chat-focus shortcut; otherwise leave it omitted so Tier 0 / Tier 2 `AXUIElement` handles focusing cleanly.
3. **Add tests** in `internal/targets/targets_test.go` verifying all declared shortcuts parse cleanly via `macos.ParseShortcut` and matching behaves accurately.

## Hardware Safety Guidelines

- **Never add unverified `acc=0x04` write opcodes** to `internal/au05/` without first verifying the device's read-back format via `cmd/au05-probe`.
- Always send `Software Offline` (`01 01 10 00 00`) synchronously on disconnect/quit so the user's AU05 cleanly returns to offline hardware mode.

## Pull Request Checklist

- Keep changes focused and maintain `CGO_ENABLED=0` compatibility (avoid unnecessary external Go dependencies).
- Run `make test` and ensure `CGO_ENABLED=0 go tool mygo generate` leaves no uncommitted diff in `frontend/src/mygo.ts`.
- Never commit personal paths, tokens, or local build artifacts (`build/`, `dist/`).
