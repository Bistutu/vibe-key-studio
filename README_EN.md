<div align="center">

<img src="./assets/icon.png" alt="Keymote" width="92" />

# Keymote

**Tactile hardware control for every AI coding assistant on macOS via the Ulanzi AU05 Vibe Key.**

A pure-Go (`CGO_ENABLED=0`) macOS menu-bar studio that speaks directly to the AU05 Vendor HID protocol — zero Ulanzi Studio dependency required.

[![CI](https://github.com/Bistutu/keymote/actions/workflows/ci.yml/badge.svg)](https://github.com/Bistutu/keymote/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Bistutu/keymote?include_prereleases&label=Release)](https://github.com/Bistutu/keymote/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-10B981.svg)](./LICENSE)
[![Go Pure](https://img.shields.io/badge/Go-CGO__ENABLED%3D0-00ADD8?logo=go&logoColor=white)](./go.mod)
[![macOS](https://img.shields.io/badge/macOS-Apple%20Silicon%20%26%20Intel-111827?logo=apple&logoColor=white)](https://github.com/Bistutu/keymote/releases)

[Features](#key-features) · [Download & Install](#download--installation) · [Push-to-Talk](#push-to-talk-voice-input--auto-focus) · [Supported Apps](#supported-ai-apps--custom-profiles) · [Development](#development--build) · [简体中文](./README.md)

</div>

---

## Preview (`v0.4.0` Meso-Inspired Native macOS UI)

Airy **5-item sidebar + floating rounded sheet** architecture with **aspect-locked proportional resize (`780×550`–`1080×760`, default `880×620`)**, **Auto / Light / Dark** appearance, **Solid / Glass / Translucent** native vibrancy, optional **Hide Dock Icon on Close**, and an **animated macOS Accessibility permission guide** (solving stale post-reinstall TCC signatures):

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/images/home-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="./docs/images/home-light.png" />
    <img src="./docs/images/home-light.png" alt="Keymote v0.4.0 Home Bento Overview" width="880" />
  </picture>
</p>

<details>
<summary>View Home Overview, AU05 Keys & Knob Studio, AI Apps Hub & General Settings</summary>

<table>
  <tr>
    <td><img src="./docs/images/home-light.png" alt="Home Bento Overview (Light Mode)" /></td>
    <td><img src="./docs/images/deck-dark.png" alt="AU05 Keys & Knob Studio with Safe Virtual Preview and Doubao PTT (Dark Mode)" /></td>
  </tr>
  <tr>
    <td><img src="./docs/images/targets-light.png" alt="AI Apps Hub (Search, Filter, Per-App Enable & Shortcut Recording)" /></td>
    <td><img src="./docs/images/settings-light.png" alt="Settings › General (Global Foreground Mode, Window Style & Dock Toggle)" /></td>
  </tr>
</table>

</details>

---

## Key Features

- **Direct Pure-Go AU05 HID Driver (Exact 100% Battery + WorkBuddy Popup Suppression)**
  - Uses `ebitengine/purego` to speak directly to AU05 Vendor Interface 3 (`VID 0xFFF1`, `PID 0x00DD`, `Usage Page 0xFFFC`, Report `0x55`) via `IOKit.framework`, with optional non-fatal Interface 2 seize (`kIOHIDOptionsTypeSeizeDevice`) to block WorkBuddy-edition offline popups while running (gracefully skipped without Input Monitoring, synchronously released on close/sleep).
  - Decodes real hardware `OpBattery` frames (`mV` voltage + exact `0..100%`) and firmware versions (`1.4.6`), with **zero-allocation (`0 allocs/op`)** 32-round TEA/ECB framing, full 4-control Short/Double/Long gesture matrix (`0ms` down latency for PTT), automatic standby-wake `Software Online` re-arming, synchronous `Software Offline` restoration, and a built-in **Virtual Simulator**.
- **Default Global Foreground Mode + Doubao Push-to-Talk (PTT)**
  - Default `autoJumpOnKey: false`: **Key 1 (Doubao Right Option PTT)** and **Knob Scroll** act directly on whichever app is currently frontmost (Chrome, WeChat, Notes, Codex, Antigravity) without stealing focus; **Keys 2 & 3** dispatch app-specific shortcuts in enabled AI apps or clean `Return`/`Escape` fallbacks in regular apps; **Knob Short Press (`ActionFocus`)** is the dedicated explicit Show / Toggle-Back AI App button.
  - 3-tier chat input auto-focus (`0ms` pass-through → native shortcut → cached `AXUIElement` composer discovery), optional Doubao IME switch, optional auto-send, and safety modifier watchdog.
- **10 Built-in AI Assistants + Click-to-Record Shortcuts + Per-App Enable**
  - Verified built-in shortcuts for **Antigravity** (`⌥↑`/`⌥↓` session cycling), **Codex** (`com.openai.codex`/`com.openai.chat`, `⌘⌥[`/`]`, `⌘⌥B`), **WorkBuddy** (AU05 WorkBuddy-edition native support, `com.tencent.workbuddy.mac`, `⌘D` voice, `⌘N`/`⌘[`/`⌘]`/`⌘K`/`⌘B`/`⌘⇧B`), **T3 Code** (`⌃Tab`/`⌘⇧A`), **Cursor** (`⌘[`/`]`, `⌘.`, `⌘⇧L`), **Claude Desktop**, **Claude Code (CLI)**, **Windsurf**, **Zed**, and **OpenCode**.
  - Toggle per-app active scope individually, click any shortcut pill to record a custom combo (with 1-click reset), add zero-code custom profiles, and export/import atomic config snapshots.
- **Meso Native macOS UI, Animated TCC Permission Guide & 100×–18,000× Performance**
  - Airy 5-item sidebar (`Home`, `Keys & Knob`, `AI Apps`, `Recipes`, `Stats`), native **Solid / Glass / Translucent** vibrancy, aspect-locked resize, Vue `shallowRef` reactivity, and an interactive **macOS Accessibility Permission Guide** (animated micro-diagram demonstrating stale-signature `−` removal & `+` re-add with zero-waste 1s auto-detection).
  - Event-driven & zero-alloc architecture (measured on Apple M1 Pro `darwin/arm64`):

  | Benchmark | Before | `v0.4.0` Measured | Speedup |
  | :--- | ---: | ---: | :--- |
  | `BroadcastHiddenWindowSkip` (tray idle) | `371 µs / 283 KB / 1,237 allocs` | **`20.7 ns / 0 B / 0 allocs`** | **17,953×, 0 B** |
  | `BroadcastDirtyCheckSkip` (unchanged) | `371 µs / 283 KB / 1,237 allocs` | **`20.9 ns / 0 B / 0 allocs`** | **17,747×, 0 B** |
  | `FrontmostAppCached` (`NSWorkspace`) | `3,455 ns / 1,864 B / 48 allocs` | **`4.03 ns / 0 B / 0 allocs`** | **858×, 0 B** |
  | `GetSnapshot` (full state snapshot) | `261 µs / 173 KB / 1,057 allocs` | **`5.84 µs / 12.8 KB / 46 allocs`** | **44.7×, 23× fewer allocs** |
  | `GlobalForegroundPTTAndScroll` | `100–650 ms` *(with focus jump)* | **`555 ns`** *(`<1ms` live)* | **>100×, 0 focus hijack** |

---

## Download & Installation

### 1. Download from GitHub Releases

Grab the macOS package matching your Mac architecture from [GitHub Releases](https://github.com/Bistutu/keymote/releases):

| Mac Architecture | Recommended Installer | Archive Alternative |
| :--- | :--- | :--- |
| **Apple Silicon (M1 / M2 / M3 / M4)** | `Keymote-<version>-darwin-arm64.dmg` | `Keymote-<version>-darwin-arm64.zip` |
| **Intel Mac (x86_64)** | `Keymote-<version>-darwin-amd64.dmg` | `Keymote-<version>-darwin-amd64.zip` |

Drag **Keymote.app** into `/Applications`.

### 2. First Launch & Gatekeeper Note

Community builds use ad-hoc signing (not notarized with an Apple Developer ID). If macOS warns that the app is from an unidentified developer or damaged, clear the quarantine attribute once:

```bash
xattr -cr "/Applications/Keymote.app"
```

### 3. macOS Permissions

- **Accessibility (Recommended)**: Required for synthetic `CGEvent` shortcuts, Right Option Push-to-Talk, smooth knob scrolling, and `AXUIElement` input box auto-focus. Click **Grant Permission** or **Open System Settings** in the top banner.
- **Input Monitoring (If prompted)**: Keymote opens only Vendor Interface 3 (`0xFFFC`); if macOS TCC prompts for Input Monitoring, grant it in System Settings → Privacy & Security → Input Monitoring.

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
| **WorkBuddy** | `com.tencent.workbuddy.mac` | Process detection / Manual Webhook `/v1/hook/workbuddy` | AU05 WorkBuddy-edition native support (offline popup suppressed), built-in voice `⌘D`, `⌘N`/`⌘[`/`⌘]`/`⌘K`/`⌘B`/`⌘⇧B` |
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
    CFG["~/.config/keymote<br/>config.json + profiles/*.json"] <--> TGT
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

Keymote builds on the work of these open-source projects:

- [`egoist/mygo`](https://github.com/egoist/mygo) — Pure-Go desktop application framework
- [`ebitengine/purego`](https://github.com/ebitengine/purego) — Calling macOS system frameworks (`IOKit`, `CoreGraphics`, `ApplicationServices`, `Carbon`) without CGO
- [`MrCroxx/olanzi`](https://github.com/MrCroxx/olanzi) & [`elliclee/ulanzi-au05-keys`](https://github.com/elliclee/ulanzi-au05-keys) — AU05 Vendor HID protocol & TEA framing reverse engineering
- [`UlanziTechnology`](https://github.com/UlanziTechnology) — Ulanzi hardware ecosystem reference

## License

Licensed under the [MIT License](./LICENSE).
