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

## Preview (`v0.3.0` Meso-Inspired Native macOS UI)

Clean 2-pane floating sheet architecture with **Auto / Light / Dark** appearance, **Solid / Glass / Translucent** native window styles, and optional **Hide Dock Icon on Close**, fitting cleanly inside `880×620` (min `760×540`) with zero clutter:

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/images/home-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="./docs/images/home-light.png" />
    <img src="./docs/images/home-light.png" alt="Vibe Key Studio v0.3.0 Home Bento Overview" width="880" />
  </picture>
</p>

<details>
<summary>View Home Overview, AU05 Device Studio, AI App Profile & General Settings</summary>

<table>
  <tr>
    <td><img src="./docs/images/home-light.png" alt="Home Bento Overview (Light Mode)" /></td>
    <td><img src="./docs/images/deck-dark.png" alt="AU05 Device Studio with Safe Virtual Preview and Doubao PTT (Dark Mode)" /></td>
  </tr>
  <tr>
    <td><img src="./docs/images/targets-light.png" alt="Dedicated AI App Profile (Codex Routing, Hooks & Shortcuts)" /></td>
    <td><img src="./docs/images/settings-light.png" alt="Settings › General (Window Style, Appearance & Dock Toggle)" /></td>
  </tr>
</table>

</details>

---

## Key Features

- **Direct Pure-Go AU05 HID Driver (No Ulanzi Studio Needed)**
  - Uses `ebitengine/purego` to open **only** AU05 Vendor Interface 3 (`VID 0xFFF1`, `PID 0x00DD`, `Usage Page 0xFFFC`, Report `0x55`) via `IOKit.framework`, avoiding conflicts with macOS keyboard HID drivers on Interface 2.
  - Implements **zero-allocation (`0 allocs/op`)** 32-round TEA/ECB framing, `20ms` mechanical switch debounce (`0ms` initial down latency for PTT), `Software Online` handoff, 1 Hz heartbeat, macOS **Sleep/Wake & exit synchronous `Software Offline`** restoration, App Nap protection, and a built-in **Virtual Simulator**.
- **Push-to-Talk (Doubao Voice Input) & 3-Tier Input Box Auto-Focus**
  - Layer 1 Key 1 defaults to `push_to_talk`, emitting pure-Go `CoreGraphics` `kCGEventFlagsChanged` events for **Right Option (`right_opt`)** — fully customizable to Left Option, Right Command, Fn/Globe, or any custom shortcut.
  - **3-Tier Auto-Focus**: Tier 0 (`0ms` pass-through if focus is already inside a text box or terminal) → Tier 1 (native focus shortcut for Cursor / Windsurf / Zed) → Tier 2 (`AXUIElement` with `AXManualAccessibility=true` locating the bottom-most editable `AXTextArea` in Electron apps like Antigravity, Codex, T3 Code, with cursor-restoring click fallback).
  - Optional automatic Doubao IME activation (`com.bytedance.inputmethod.doubaoime` via Carbon `TISSelectInputSource`), optional auto-send (`Return`) on release, and a safety release watchdog so modifiers never stay stuck.
- **9 Built-in AI Assistants + Zero-Code Custom Profiles & Config Backup**
  - Ships with rich & declarative adapters for **Antigravity**, **Codex**, **Claude Desktop**, **T3 Code**, **Claude Code (CLI)** (supporting iTerm2, Terminal, Ghostty, Warp, Tabby, Alacritty, WezTerm, Kitty — strictly gated on active `claude` process), **Cursor**, **Windsurf**, **Zed**, and **OpenCode**.
  - Supports **Auto-Follow Active App** (sticky to the last matched AI app when switching to Finder, browser, or Vibe Key Studio itself) and **Locked Target** mode.
  - Add any custom macOS app directly from the UI (`~/.config/vibe-key-studio/profiles/*.json`), plus atomic **Config Export / Import** bundles with pre-write validation.
- **Dynamic Context-Aware Keycaps, Loopback Hooks & One-Click Self-Check**
  - Built-in localhost-only webhook receiver (`http://127.0.0.1:17865/v1/hook/{targetId}`, fail-open `200 {}`) and one-click idempotent Hook Installers (with `.bak` backups) for Antigravity, Codex, Claude Code, and Cursor.
  - Keycaps dynamically reflect live agent state: glowing amber **Approve** & rose **Reject** when `waiting_approval`, **Stop** while `running`, and **Send / New Chat** when idle.
  - Includes a calm **3-step readiness card**, **One-Click System Self-Check** (permissions, Doubao IME, AI targets, Hook server, probe latency, AU05 hardware), and **Reset Layer Defaults**.
- **Meso-Inspired Native macOS UI, Window Styles & 100× Performance**
  - Supports **Auto / Light / Dark** themes, **Solid / Glass / Translucent** native window vibrancy, **Hide Dock Icon on Close**, safe virtual preview stage, GPU-only micro-animations, and full **`reducedMotion` / `prefers-reduced-motion`** support.
  - Hot-loop subprocess forks eliminated: measured on Apple M1 Pro (`CGO_ENABLED=0`) — `FrontmostApp` **`~3.5 µs`** (**>4,000×** faster than `lsappinfo`), bulk 9-target `PollOnce` **`~3–4 ms`** (`10.5 µs` hot loop), T3 SQLite cache hit **`~6.3 µs`**, AU05 TEA codec **`0 B/op, 0 allocs/op`**, validated by 10,000-event leak-free soak tests.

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
| **Windsurf** | `com.codeium.windsurf` | Manual Webhook `/v1/hook/windsurf` / Process | Cascade `⌘L`, Submit `⌘↩`, Reject `⌘⌫` |
| **Zed** | `dev.zed.Zed` | Process / Frontmost detection | Agent Panel `⌃⇧A`, Review Changes `⌃⇧R` |
| **OpenCode** | `opencode` process / `:4096` | Local HTTP API (`127.0.0.1:4096`) | Works with both TUI and `opencode serve` |
| **Custom Profiles** | Any Bundle ID / Process Name | Loopback Webhook `/v1/hook/<id>` / HTTP poll | Zero-code creation from UI with Shortcut / AppleScript / CLI / HTTP / Sequence actions |

---

## Default 3-Layer Keymap

| Layer | Key 1 (Top) | Key 2 (Middle) | Key 3 (Bottom) | Knob (Rotate / Press / Long-Press) |
| :--- | :--- | :--- | :--- | :--- |
| **Layer 1 · Active Agent** | **Push-to-Talk (Doubao PTT)** | Smart Confirm (`approve` when waiting, else `send`) · Hold: Focus | Smart Cancel (`reject` / `stop` / `new_chat`) · Hold: New Chat | Scroll Up/Down / Focus Target / Next Layer |
| **Layer 2 · App Switcher** | Focus Antigravity · Hold: Lock | Focus Codex · Hold: Lock | Quick Switcher `⌘K` · Hold: Toggle Auto-Follow | Cycle Target / Confirm / Next Layer |
| **Layer 3 · Workspace** | Toggle Sidebar `⌘B` · Hold: Diff | Toggle Terminal `⌘J` · Hold: Mode | Command Palette `⌘⇧P` · Hold: New Chat | Scroll Up/Down / Focus Target / Back to Layer 1 |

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

# Run go vet, frontend unit tests, and Go test suite (CGO_ENABLED=0)
make test

# Run full-stack browser E2E regression suite (real Go bridge + Vite + headless Chrome)
make test-e2e

# Build & package BOTH darwin/arm64 and darwin/amd64 .app, .zip, .dmg, and SHA256SUMS.txt into dist/
make package-macos

# Strictly read-only AU05 hardware probe (acc=0x01 queries only, supports --json)
CGO_ENABLED=0 go run ./cmd/au05-probe --json

# Real macOS permissions, µs probe latency, running AI apps & Doubao IME diagnostics
CGO_ENABLED=0 go run ./cmd/real-check
```

GitHub Actions CI (`ci.yml` on `ubuntu-latest`) runs the full verification pyramid (frontend unit tests & build, MyGo binding drift check, cross-platform `go vet` / `go test` / benchmarks, and full-stack Playwright E2E), while `release.yml` on `macos-15-intel` builds and publishes both `darwin/arm64` and `darwin/amd64` `.dmg`, `.zip`, `au05-probe`, and `SHA256SUMS.txt` artifacts. See [CONTRIBUTING.md](./CONTRIBUTING.md) for package boundaries, testing conventions, and adding new AI target profiles.

---

## Acknowledgments

Vibe Key Studio builds on the work of these open-source projects:

- [`egoist/mygo`](https://github.com/egoist/mygo) — Pure-Go desktop application framework
- [`ebitengine/purego`](https://github.com/ebitengine/purego) — Calling macOS system frameworks (`IOKit`, `CoreGraphics`, `ApplicationServices`, `Carbon`) without CGO
- [`MrCroxx/olanzi`](https://github.com/MrCroxx/olanzi) & [`elliclee/ulanzi-au05-keys`](https://github.com/elliclee/ulanzi-au05-keys) — AU05 Vendor HID protocol & TEA framing reverse engineering
- [`UlanziTechnology`](https://github.com/UlanziTechnology) — Ulanzi hardware ecosystem reference

## License

Licensed under the [MIT License](./LICENSE).
