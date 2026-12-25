# Changelog

All notable changes to **Vibe Key Studio** will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.2.0] - 2026-12-25

### Changed & Added

- **Weave Native macOS GUI & Authentic Vertical CNC AU05 Hardware Silhouette (`frontend/`, `assets/`)**:
  - Redesigned studio UI with calm flat Weave macOS Light & Dark visual tokens, native `MacSelect` (focus-trapped keyboard navigation & Escape handling) and `MacSwitch` controls, and crisp typography fitting `1120×740` and `940×640`.
  - Upgraded the interactive hardware deck and macOS app icon (`assets/icon.{svg,png,icns}`, plus 2× Retina vertical menu-bar tray icon) to match the real vertical brushed-silver CNC AU05 Vibe Key silhouette with dynamic amber Approve / rose Reject keycaps.
  - Refined into a compact `860×580` Design Engineering macOS UI (`.interface-design/system.md`) with GPU-only interruptible motion, safe virtual preview stage (separated from real-machine PTT test), and a first-class Dock + Menu-Bar Tray `.dmg` installer.
  - Added non-destructive custom profile editing, keyboard accessibility (`role="tablist"`/`"radiogroup"`, `aria-pressed`, `focus-visible` outlines), and zero-flash `system` theme hydration.
- **Multi-Round Adversarial Security, Concurrency & FFI Hardening (`internal/*`, `main.go`, `scripts/`, `.github/workflows/`)**:
  - **AU05 & macOS FFI (`internal/au05`, `internal/macos`)**: Eliminated disconnected CPU busy-spin (`stopCh` timer backoff), fixed `SendReport` vs `IOHIDDeviceClose` UAF with `ioMu`, fixed `unsafe.Pointer` Rule 4 compliance, serialized manager lifecycle & Write-ACK/Read-Back queries, hardened Carbon `TIS` main-thread marshaling & `HoldKeyUp` guaranteed release, and fixed `NSWorkspace` headless cache + multi-monitor `AXUIElement` bounds.
  - **Engine, Targets & Config (`internal/config`, `internal/targets`, `internal/engine`)**: Made `StudioService` sole owner of `config.json` with coalesced broadcast/tray/input/LED workers and serialized sleep/wake/quit lifecycle; added reserved built-in ID protection, safe-by-default `ImportBundle` (rejecting untrusted `cli`/`applescript`, dangerous URL schemes, and non-loopback SSRF), non-ASCII Chinese profile ID derivation, `0o700`/`0o600` atomic storage with `Sync()`, symlink-preserving & deduplicating `HookInstaller`, and CORS/CSRF + `MaxBytesReader` + target validation on `HookServer` & authenticated loopback `HTTPBridge`.
  - **Verification & Release CI/CD**: Verified **0 data races** (`CGO_ENABLED=1 go test -race -count=1 ./...`) across all 6 packages, live authenticated full-stack E2E (`scripts/e2e-regression.mjs`), inside-out Developer ID signing + pre-packaging notarization in `scripts/package-macos.sh`, and `actions/setup-go@v7` across `ci.yml` & `release.yml`.

## [0.1.0] - 2026-12-25

### Added

- **Pure-Go (`CGO_ENABLED=0`) Ulanzi AU05 Vibe Key HID Driver (`internal/au05`)**:
  - Granular `IOKit.framework` Vendor Interface 3 (`VID 0xFFF1`, `PID 0x00DD`, `Usage Page 0xFFFC`, Report `0x55`) driver via `ebitengine/purego` — no Ulanzi Studio required.
  - Zero-allocation (`0 allocs/op`) 32-round TEA/ECB codec & input parser, `20ms` mechanical switch debounce (`0ms` initial key-down latency for PTT), `Software Online` handoff, 1 Hz heartbeat, macOS Sleep/Wake & exit synchronous `Software Offline` restoration, App Nap protection, telemetry & read-before-write device settings, and a built-in `VirtualTransport` hardware simulator.
  - Strictly read-only `cmd/au05-probe` diagnostic CLI with `--json` output.
- **Doubao Voice Input Push-to-Talk & 3-Tier Input Box Auto-Focus (`internal/macos`, `internal/engine`, `internal/config`)**:
  - Configurable Hold-to-Talk on AU05 keys (default Layer 1 Key 1 → Right Option `right_opt` via `kCGEventFlagsChanged`), optional Carbon `TISSelectInputSource` switch for Doubao IME (`com.bytedance.inputmethod.doubaoime` + child mode fallback), optional auto-send on release, and safety release watchdog.
  - 3-tier `FocusInputBox`: Tier 0 (`0ms` already-focused/terminal) → Tier 1 (native app shortcut) → Tier 2 (`AXUIElement` with `AXManualAccessibility=true` + cursor-restoring click fallback).
  - Pure-Go `NSWorkspace` + `proc_listallpids` zero-fork automation (`FrontmostApp ~3.5 µs` / >4,000× vs subprocess) and `cmd/real-check` diagnostics.
- **9 Built-in AI Assistants, Custom Profiles & Config Backup (`internal/targets`, `internal/engine`, `internal/config`)**:
  - Built-in support for **Antigravity**, **Codex** (`ChatGPT.app`), **Claude Desktop**, **T3 Code** (with zero-subprocess cached SQLite + WAL status probe), **Claude Code (CLI)** (Alacritty / WezTerm / Kitty / iTerm2 / Terminal / Ghostty / Warp / Tabby with `RequireProcess` guard), **Cursor**, **Windsurf**, **Zed**, and **OpenCode**.
  - Single-pass bulk `PollOnce()`, sticky **Auto-Follow Active App** + **Locked Target** routing, zero-code Custom Profile CRUD, and atomic **Config Export / Import** bundles with pre-write validation.
  - Local loopback Hook Receiver (`127.0.0.1:17865`) and safe, idempotent 1-click Hook Installers (with `.bak` backups) for Antigravity, Codex, Claude Code, and Cursor.
- **Restrained Modern UI, Animations, Testing & CI/CD (`frontend/`, `internal/app/`, `scripts/`, `.github/workflows/`)**:
  - Apple / Raycast-inspired Vue 3 + Tailwind CSS v4 studio UI with **Light / Dark / System** themes, dynamic context-aware keycaps (`Approve` / `Reject` / `Stop`), spring micro-animations with `reducedMotion` / `prefers-reduced-motion` support, 3-step readiness card, One-Click System Self-Check, Reset Layer Defaults, and zero-waste dirty-checked SSE broadcasts.
  - Full test pyramid: Go unit tests, benchmarks, 10,000-event leak-free soak tests, frontend unit tests, committed full-stack Playwright/CDP E2E suite (`make test-e2e`), `ubuntu-latest` CI (`ci.yml`), and `macos-15-intel` dual-arch (`arm64` & `amd64`) GitHub Release packaging (`release.yml`).
