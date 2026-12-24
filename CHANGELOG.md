# Changelog

All notable changes to **Vibe Key Studio** will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.1.0] - 2026-12-25

### Added

- **Pure-Go (`CGO_ENABLED=0`) Ulanzi AU05 Vibe Key HID Driver (`internal/au05`)**:
  - Granular `IOKit.framework` Vendor Interface 3 (`VID 0xFFF1`, `PID 0x00DD`, `Usage Page 0xFFFC`, Report `0x55`) driver via `ebitengine/purego` — no Ulanzi Studio required.
  - Complete 32-round TEA/ECB codec, `Software Online` handoff, 1 Hz heartbeat, synchronous `Software Offline` restoration on exit/disconnect, telemetry & read-before-write device settings, and a built-in `VirtualTransport` hardware simulator.
  - Read-only `cmd/au05-probe` hardware diagnostic CLI.
- **Doubao Voice Input Push-to-Talk & 3-Tier Input Box Auto-Focus (`internal/macos`, `internal/engine`, `internal/config`)**:
  - Configurable Hold-to-Talk on AU05 keys (default Layer 1 Key 1 → Right Option `right_opt` via `kCGEventFlagsChanged`), optional Carbon `TISSelectInputSource` switch for Doubao IME (`com.bytedance.inputmethod.doubaoime` + child mode fallback), optional auto-send on release, and safety release watchdog.
  - 3-tier `FocusInputBox`: Tier 0 (`0ms` already-focused/terminal) → Tier 1 (native app shortcut) → Tier 2 (`AXUIElement` with `AXManualAccessibility=true` + cursor-restoring click fallback).
  - Real macOS diagnostic CLI (`cmd/real-check`).
- **9 Built-in AI Assistants & Custom App Profiles (`internal/targets`, `internal/engine`)**:
  - Built-in support for **Antigravity**, **Codex** (`ChatGPT.app`), **Claude Desktop**, **T3 Code** (with zero-CGO read-only SQLite status probe), **Claude Code (CLI)** (with `RequireProcess` guard preventing false iTerm2 hijacking), **Cursor**, **Windsurf**, **Zed**, and **OpenCode**.
  - Sticky **Auto-Follow Active App** + **Locked Target** routing and zero-code Custom Profile CRUD (`~/.config/vibe-key-studio/profiles/*.json`).
  - Local loopback Hook Receiver (`127.0.0.1:17865`) and safe, idempotent 1-click Hook Installers (with `.bak` backups) for Antigravity, Codex, Claude Code, and Cursor.
- **Minimalist Studio UI & Packaging (`frontend/`, `internal/app/`, `.github/workflows/`)**:
  - Apple / Raycast-inspired Vue 3 + Tailwind CSS v4 studio UI with **Light / Dark / System** themes, top Accessibility permission banner, tactile AU05 deck, contextual inspector, and collapsible activity strip fitting `1120×740` and `940×640`.
  - macOS menu-bar accessory app (`LSUIElement: true`) with multi-arch (`darwin/arm64` & `darwin/amd64`) packaging scripts and GitHub Actions CI/Release workflows.
