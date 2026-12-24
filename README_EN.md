<div align="center">

<img src="./assets/icon.svg" alt="Vibe Key Studio" width="92" />

# Vibe Key Studio

**Tactile hardware control for every AI coding assistant on macOS via the Ulanzi AU05 Vibe Key.**

A pure-Go (`CGO_ENABLED=0`) macOS menu-bar studio that speaks directly to the AU05 Vendor HID protocol — zero Ulanzi Studio dependency required.

[![CI](https://github.com/Bistutu/vibe-key-studio/actions/workflows/ci.yml/badge.svg)](https://github.com/Bistutu/vibe-key-studio/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Bistutu/vibe-key-studio?include_prereleases&label=Release)](https://github.com/Bistutu/vibe-key-studio/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-10B981.svg)](./LICENSE)
[![Go Pure](https://img.shields.io/badge/Go-CGO__ENABLED%3D0-00ADD8?logo=go&logoColor=white)](./go.mod)
[![macOS](https://img.shields.io/badge/macOS-Apple%20Silicon%20%26%20Intel-111827?logo=apple&logoColor=white)](https://github.com/Bistutu/vibe-key-studio/releases)

[Features](#key-features) · [Download & Install](#download--installation) · [Push-to-Talk](#push-to-talk-voice-input--auto-focus) · [Supported Apps](#supported-ai-apps--custom-profiles) · [Development](#development--build) · [简体中文](./README.md)

</div>

---

## Preview

Minimalist Apple / Raycast-inspired interface with **Light / Dark / System** themes, engineered to fit comfortably inside `1120×740` (and down to `940×640`) without horizontal overflow:

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/images/deck-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="./docs/images/deck-light.png" />
    <img src="./docs/images/deck-light.png" alt="Vibe Key Studio Deck Overview" width="900" />
  </picture>
</p>

<details>
<summary>View Light Mode, Dark Mode & AI Targets Grid</summary>

<table>
  <tr>
    <td><img src="./docs/images/deck-light.png" alt="Light Mode Deck Overview" /></td>
    <td><img src="./docs/images/deck-dark.png" alt="Dark Mode Deck Overview" /></td>
  </tr>
  <tr>
    <td colspan="2" align="center"><img src="./docs/images/targets-light.png" alt="AI Targets & Custom App Profiles" width="760" /></td>
  </tr>
</table>

</details>

---

## Key Features

- **Direct Pure-Go AU05 HID Driver (No Ulanzi Studio Needed)**
  - Uses `ebitengine/purego` to open **only** AU05 Vendor Interface 3 (`VID 0xFFF1`, `PID 0x00DD`, `Usage Page 0xFFFC`, Report `0x55`) via `IOKit.framework`, avoiding conflicts with macOS keyboard HID drivers on Interface 2.
  - Implements full 32-round TEA/ECB framing, `Software Online` handoff, 1 Hz heartbeat, synchronous `Software Offline` restoration on exit/disconnect, telemetry queries, read-before-write device settings, and a built-in **Virtual Simulator** for testing without hardware plugged in.
- **Push-to-Talk (Doubao Voice Input) & 3-Tier Input Box Auto-Focus**
  - Layer 1 Key 1 defaults to `push_to_talk`, emitting pure-Go `CoreGraphics` `kCGEventFlagsChanged` events for **Right Option (`right_opt`)** — fully customizable to Left Option, Right Command, Fn/Globe, or any custom shortcut.
  - **3-Tier Auto-Focus**: Tier 0 (`0ms` pass-through if focus is already inside a text box or terminal) → Tier 1 (native focus shortcut for Cursor / Windsurf / Zed) → Tier 2 (`AXUIElement` with `AXManualAccessibility=true` locating the bottom-most editable `AXTextArea` in Electron apps like Antigravity, Codex, T3 Code, with cursor-restoring click fallback).
  - Optional automatic Doubao IME activation (`com.bytedance.inputmethod.doubaoime` via Carbon `TISSelectInputSource`), optional auto-send (`Return`) on release, and a safety release watchdog so modifiers never stay stuck.
- **9 Built-in AI Assistants + Zero-Code Custom Profiles**
  - Ships with rich & declarative adapters for **Antigravity**, **Codex**, **Claude Desktop**, **T3 Code**, **Claude Code (CLI)**, **Cursor**, **Windsurf**, **Zed**, and **OpenCode**.
  - Supports **Auto-Follow Active App** (sticky to the last matched AI app when switching to Finder, browser, or Vibe Key Studio itself) and **Locked Target** mode.
  - Add any custom macOS app (ChatGPT, Gemini, Qoder, DeepSeek Harness, etc.) directly from the UI (`~/.config/vibe-key-studio/profiles/*.json`) with `activate`, `shortcut`, `scroll`, `applescript`, `cli`, `http`, `url`, `dictation`, or `sequence` actions.
- **Local Loopback Hooks & Context-Smart Controls**
  - Built-in localhost-only webhook receiver (`http://127.0.0.1:17865/v1/hook/{targetId}`, fail-open `200 {}`).
  - One-click, idempotent Hook Installers (always creating a timestamped `.bak` backup first) for Antigravity, Codex, Claude Code, and Cursor.
  - Context-smart keys adapt automatically to live agent state: **Confirm** sends `approve` while `waiting_approval` and `send` otherwise; **Cancel** sends `reject` while waiting approval, `stop` while running, and `new_chat` when idle.
- **Minimalist Light / Dark / System UI & Menu-Bar Resident**
  - Lives unobtrusively in the macOS menu bar with hide-on-close, dynamic layer/routing controls, and a clear top permission banner whenever Accessibility isn't granted yet.

---

## Download & Installation

### 1. Download from GitHub Releases

Grab the macOS package matching your Mac architecture from [GitHub Releases](https://github.com/Bistutu/vibe-key-studio/releases):

| Mac Architecture | Recommended Installer | Archive Alternative |
| :--- | :--- | :--- |
| **Apple Silicon (M1 / M2 / M3 / M4)** | `Vibe-Key-Studio-<version>-darwin-arm64.dmg` | `Vibe-Key-Studio-<version>-darwin-arm64.zip` |
| **Intel Mac (x86_64)** | `Vibe-Key-Studio-<version>-darwin-amd64.dmg` | `Vibe-Key-Studio-<version>-darwin-amd64.zip` |

Drag **Vibe Key Studio.app** into `/Applications`.

### 2. First Launch & Gatekeeper Note

Community builds use ad-hoc signing (not notarized with an Apple Developer ID). If macOS warns that the app is from an unidentified developer or damaged, clear the quarantine attribute once:

```bash
xattr -cr "/Applications/Vibe Key Studio.app"
```

### 3. macOS Permissions

- **Accessibility (Recommended)**: Required for synthetic `CGEvent` shortcuts, Right Option Push-to-Talk, smooth knob scrolling, and `AXUIElement` input box auto-focus. Click **Grant Permission** or **Open System Settings** in the top banner.
- **Input Monitoring (If prompted)**: Vibe Key Studio opens only Vendor Interface 3 (`0xFFFC`); if macOS TCC prompts for Input Monitoring, grant it in System Settings → Privacy & Security → Input Monitoring.

> Without Accessibility, AU05 HID input, real-time Hook status sync, app activation (`open -b`), and CLI/HTTP/URL actions continue working gracefully. See [SECURITY.md](./SECURITY.md) for privacy details.

---

## Push-to-Talk Voice Input & Auto-Focus

1. Configure your voice IME (e.g., **Doubao Voice Input**) to trigger on **Right Option** (or your preferred hotkey).
2. In **Deck Overview**, select **K1 Push-to-Talk (Doubao)** to customize:
   - **Trigger Hotkey**: Default `right_opt`, plus presets for `left_opt`, `right_cmd`, `fn`, or any custom combo.
   - **Auto-Focus Chat Input**: Enabled by default (`Tier 0` already-focused/terminal → `Tier 1` native app shortcut → `Tier 2` Electron `AXUIElement` bottom composer).
   - **Auto-Send on Release**: Optional `Return` keystroke after a configurable delay (default `260ms`).
   - **Auto-Switch to Doubao IME**: Optional Carbon `TISSelectInputSource` switch on press.
3. Hold AU05 Key 1 to speak and release to transcribe; layer switches, disconnects, timeouts (default 60s), and app exit automatically release held modifiers.

---

## Supported AI Apps & Custom Profiles

| Target | Bundle ID / Match | Live Status Source | Highlights |
| :--- | :--- | :--- | :--- |
| **Antigravity** | `com.google.antigravity` | `~/.gemini/config/hooks.json` + Transcript JSONL | Native voice `⌃M`, approve `⌥↩`, stop `⌘.`/`Esc`, AX auto-focus |
| **Codex** | `com.openai.codex` (`ChatGPT.app`) | `~/.codex/hooks.json` + Rollout JSONL + optional Bridge | Bundled `codex-cli` support, approve/send/stop, AX auto-focus |
| **Claude Desktop** | `com.anthropic.claudefordesktop` | Shared `~/.claude/settings.json` hooks (Code tab) | Chat / Code Tab / Cowork support |
| **T3 Code** | `com.t3tools.t3code` | Read-only SQLite (`~/.t3/userdata/statev2.sqlite`) + `:3773` | Built-in dictation `⌘⇧D`, thread switching `⌘⇧[`/`⌘⇧]`, Diff `⌘D` |
| **Claude Code (CLI)** | `claude` process + terminal hosts | Native async HTTP hooks (`~/.claude/settings.json`) | Requires active `claude` process — never hijacks idle iTerm2 |
| **Cursor** | `com.todesktop.230313mzl4w4u92` | `~/.cursor/hooks.json` | Composer `⌘I`, Focus Chat `⌘L`, Accept `⌘↩` / Reject `⌘⌫` |
| **Windsurf** | `com.codeium.windsurf` | `~/.codeium/windsurf/hooks.json` | Cascade `⌘L`, Submit `⌘↩`, Reject `⌘⌫` |
| **Zed** | `dev.zed.Zed` | Process / Frontmost detection | Agent Panel `⌃⇧A`, Review Changes `⌃⇧R` |
| **OpenCode** | `opencode` process / `:4096` | Local HTTP API (`127.0.0.1:4096`) | Works with both TUI and `opencode serve` |
| **Custom Profiles** | Any Bundle ID / Process Name | Loopback Webhook `/v1/hook/<id>` / HTTP poll | Zero-code creation from UI with Shortcut / AppleScript / CLI / HTTP / Sequence actions |

---

## Architecture

```mermaid
flowchart LR
    HW["Ulanzi AU05<br/>Vendor HID 0xFFFC / 0x55"] <-->|TEA 32-round + purego IOKit| AU05["internal/au05<br/>Manager & Simulator"]
    AU05 -->|InputEvent / GestureDown-Up| ENG["internal/engine<br/>3-Layer ActionEngine + PTT"]
    HOOKS["AI Tool Hooks<br/>127.0.0.1:17865"] -->|POST /v1/hook/target| TGT["internal/targets<br/>TargetManager & Profiles"]
    CFG["~/.config/vibe-key-studio<br/>config.json + profiles/*.json"] <--> TGT
    ENG <--> TGT
    ENG -->|CGEvent / AXUIElement / TIS| MAC["internal/macos<br/>purego CoreGraphics & AX"]
    APP["internal/app<br/>MyGo RPC + SSE"] <--> ENG
    APP <--> UI["frontend/<br/>Vue 3 + Tailwind v4"]
```

---

## Development & Build

### Prerequisites

- **Go**: `1.27.3+` (`go.mod` specifies `toolchain go1.27.5`, built with `CGO_ENABLED=0`)
- **Node.js**: `22+` and `npm`
- **macOS**: `13.0+` (Apple Silicon or Intel)

### Common Commands

```bash
# Install frontend dependencies
npm --prefix frontend ci

# Run live development app
make dev

# Run go vet, unit/integration tests, and frontend typecheck/build
make test

# Build & package macOS .app, .zip, .dmg, and SHA256SUMS.txt into dist/
make package-macos

# Strictly read-only AU05 hardware probe (acc=0x01 queries only)
CGO_ENABLED=0 go run ./cmd/au05-probe

# Real macOS permissions, running AI apps & Doubao IME diagnostics
CGO_ENABLED=0 go run ./cmd/real-check
```

See [CONTRIBUTING.md](./CONTRIBUTING.md) for package boundaries, testing conventions, and adding new AI target profiles.

---

## Acknowledgments

Vibe Key Studio builds on the work of these open-source projects:

- [`egoist/mygo`](https://github.com/egoist/mygo) — Pure-Go desktop application framework
- [`ebitengine/purego`](https://github.com/ebitengine/purego) — Calling macOS system frameworks (`IOKit`, `CoreGraphics`, `ApplicationServices`, `Carbon`) without CGO
- [`MrCroxx/olanzi`](https://github.com/MrCroxx/olanzi) & [`elliclee/ulanzi-au05-keys`](https://github.com/elliclee/ulanzi-au05-keys) — AU05 Vendor HID protocol & TEA framing reverse engineering
- [`UlanziTechnology`](https://github.com/UlanziTechnology) — Ulanzi hardware ecosystem reference

## License

Licensed under the [MIT License](./LICENSE).
