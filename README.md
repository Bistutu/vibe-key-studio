# Vibe Key Studio

**Vibe Key Studio** is a pure-Go (`CGO_ENABLED=0`) macOS desktop application built with [`egoist/mygo`](https://github.com/egoist/mygo) and Vue 3 + Tailwind CSS to control AI coding assistants using the **Ulanzi AU05 Vibe Key** (3 low-profile mechanical keys + rotary encoder knob + status LED + 2.4G USB-C dongle).

It runs as a lightweight macOS menu-bar accessory + studio window with zero Ulanzi Studio dependency, speaking the AU05 TEA-encrypted Vendor HID protocol directly over macOS `IOKit.framework` via `github.com/ebitengine/purego`.

---

## Key Features

- **Direct Pure-Go AU05 HID Driver (`internal/au05`)**:
  - Targets Ulanzi AU05 (`VID 0xFFF1`, `PID 0x00DD`, Vendor Interface 3 `Usage Page 0xFFFC`, Report `0x55`) via `purego` + `IOKit` / `CoreFoundation` (`CGO_ENABLED=0`).
  - Full 32-round TEA/ECB framing, Software Online (`01 01 10 00 03`) handoff, 1 Hz Studio heartbeat (`06 01 23 00 01`), synchronous Software Offline (`01 01 10 00 00`) on exit/disconnect, telemetry queries, safe read-before-write device settings, and a built-in **Virtual Simulator** (`VirtualTransport`) when hardware is unplugged.
  - Built-in gesture recognizer: Short Press, Long Press (≥450ms), and rotary CW/CCW pulses.
- **Doubao Voice Input Push-to-Talk (按住说话) & 3-Tier Auto-Focus Input Box**:
  - Layer 1 Key 1 defaults to `push_to_talk` mode triggering **Right Option (`right_opt`)** via pure-Go `CoreGraphics` `kCGEventFlagsChanged` (fully configurable: Left Option, Right Command, Fn/Globe, or custom combo).
  - **3-Tier Auto-Focus**: Tier 0 (`0ms` fast path when cursor is already in a text box or terminal) → Tier 1 (app-native chat focus shortcut for Cursor/Windsurf/Zed) → Tier 2 (pure-Go `AXUIElement` with `AXManualAccessibility=true` locating the bottom-most wide editable `AXTextArea` in Electron apps like Antigravity, Codex/ChatGPT, T3 Code, with cursor-restoring center-click fallback).
  - Optional automatic Doubao IME switching (`com.bytedance.inputmethod.doubaoime` via `Carbon` `TISSelectInputSource`), optional auto-send (`Return`) on release, and safety release watchdog (auto-releases on timeout, layer switch, disconnect, or quit so modifiers never stick).
- **Context-Smart 3-Layer Control Engine (`internal/engine`)**:
  - **Layer 1 (活跃 Agent)**: Key 1 Push-to-Talk (Doubao Voice Input, default Right Option); Key 2 Smart Confirm (`approve` when `waiting_approval`, else `send`) / Focus; Key 3 Smart Cancel (`reject` when `waiting_approval`, `stop` when `running`, else `new_chat`) / New Chat; Knob Scroll / Focus / Next Layer.
  - **Layer 2 (应用与会话切换)**: One-tap focus & lock for Antigravity / Codex, Quick Switcher (`⌘K`), Auto-Follow toggle, Knob target cycling.
  - **Layer 3 (工作区效率)**: Sidebar (`⌘B`), Terminal (`⌘J`), Command Palette (`⌘⇧P`), Diff & Mode toggles.
- **Unified AI Target Adapters & Custom Extensibility (`internal/targets`, `internal/config`)**:
  - **Built-in rich & preset targets**: **Antigravity** (`com.google.antigravity`), **Codex** (`com.openai.codex` / `ChatGPT.app`), **Claude Desktop** (`com.anthropic.claudefordesktop`), **T3 Code** (`com.t3tools.t3code`, including read-only SQLite state probe), **Claude Code (CLI)**, **Cursor**, **Windsurf**, **Zed**, and **OpenCode**.
  - **Auto-Follow Active App** (sticky to last-matched AI app) + **Locked Target** mode.
  - **Custom App Profiles**: Add any app (ChatGPT, Gemini, Qoder, DeepSeek Harness, etc.) right from the UI (`~/.config/vibe-key-studio/profiles/*.json`) with `activate`, `shortcut`, `scroll`, `applescript`, `cli`, `http`, `url`, `dictation`, or `sequence` actions.
- **Real-Time Status Hooks (`127.0.0.1:17865`)**:
  - Built-in loopback webhook receiver (`POST /v1/hook/{targetId}` returning fail-open `200 {}`).
  - Idempotent 1-click Hook Installers (with automatic timestamped `.bak` backups) for Antigravity (`~/.gemini/config/hooks.json`), Codex (`~/.codex/hooks.json`), Claude Code (`~/.claude/settings.json`), and Cursor (`~/.cursor/hooks.json`).
- **macOS Native Automation (`internal/macos`)**:
  - Pure-Go `CoreGraphics` (`CGEvent`) keystrokes & smooth scrolling, `ApplicationServices` Accessibility checks, `lsappinfo` frontmost detection, and graceful permission degradation when Accessibility isn't granted yet.

---

## Development & Build

### Prerequisites
- Go `1.27.3+` (`go.mod` specifies `toolchain go1.27.5`)
- Node.js `22+` and `npm`
- macOS 13+ (Apple Silicon or Intel)

### Common Commands

```bash
# Install frontend dependencies
npm --prefix frontend install

# Regenerate typed TypeScript bindings (frontend/src/mygo.ts)
CGO_ENABLED=0 go tool mygo generate

# Build frontend production bundle (typecheck + Vite + Tailwind v4)
npm --prefix frontend run build

# Run Go vet & all unit/integration tests (CGO_ENABLED=0)
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -count=1 ./...

# Launch live development app
CGO_ENABLED=0 go tool mygo dev

# Build self-contained macOS .app bundle (outputs under build/darwin-arm64/Vibe Key Studio.app)
CGO_ENABLED=0 go tool mygo build -skip-dmg
# Or build both .app and .dmg installer (requires hdiutil disk image mounting)
CGO_ENABLED=0 go tool mygo build
```

### Headless HTTP/SSE Bridge Mode (for E2E / Automation)

```bash
VIBE_KEY_MOCK_MACOS=1 VIBE_KEY_CONFIG_DIR=/tmp/vk-test VIBE_KEY_TRANSPORT=virtual \
  CGO_ENABLED=0 go run . --headless-bridge 127.0.0.1:17866
```

Then run Vite with `VITE_BRIDGE_HTTP_URL=http://127.0.0.1:17866 npm --prefix frontend run dev` to drive the real Go backend from a browser or Playwright.

### Read-Only AU05 Hardware Probe CLI

```bash
CGO_ENABLED=0 go run ./cmd/au05-probe
```

Queries firmware/hardware/serial/online/battery/charging/standby/sleep/mic-NR/LED/brightness strictly read-only (`acc=0x01`) and prints raw hex + parsed replies.

---

## macOS Permissions

- **Accessibility (辅助功能)**: Needed for sending synthetic shortcuts (`CGEvent`) and smooth knob scrolling. Without it, AU05 HID input, live Hook status sync, app activation (`open -b`), and URL/CLI actions continue working cleanly.
- **Input Monitoring (输入监控)**: May be requested by macOS TCC when opening raw HID input reports. Use the **Hooks 与系统权限** tab to check status or open System Settings directly.
