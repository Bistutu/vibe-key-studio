# Security & Privacy Policy

## Privacy-First Design

**Vibe Key Studio** is designed to run 100% locally on your Mac:

- **Zero Telemetry & Zero Cloud Calls**: The app never phones home, sends analytics, or transmits prompts, audio, or keystrokes to external servers. Custom HTTP actions and `status.pollUrl` probes are restricted strictly to loopback hosts (`127.0.0.1`, `localhost`, `::1`) by default with cross-host redirects disabled, and portable `ImportBundle` rejects untrusted `cli`/`applescript` actions unless explicitly opted in.
- **Loopback-Only Hook Receiver**: The built-in status webhook server binds strictly to `127.0.0.1` (default port `17865`) and never listens on `0.0.0.0` or LAN interfaces.
- **Safe, Reversible Hook Installation**: One-click Hook Installers for Antigravity, Codex, Claude Code, and Cursor always create a timestamped `.vibe-key.<timestamp>.bak` backup before modifying any existing JSON file, merge entries idempotently without removing your existing hooks, and return fail-open `200 {}` so your coding agents never stall.

## macOS Permissions Transparency

- **Accessibility (`AXIsProcessTrusted`)**: Used exclusively to (1) dispatch synthetic `CGEvent` keyboard/scroll actions you bind to your AU05 keys and knob, (2) send hold/release modifier events for Push-to-Talk voice input, and (3) locate the active AI chat input box via `AXUIElement`.
- **Input Monitoring (`IOHIDCheckAccess`)**: Used only if macOS TCC requires it for opening the AU05 Vendor HID interface (`VID 0xFFF1`, `PID 0x00DD`, `Usage Page 0xFFFC`). Vibe Key Studio does **not** log system-wide keyboard input on standard HID keyboard interfaces.

## Hardware Safety

- All writable AU05 device settings (Standby, Sleep, LED Mode, Brightness, Mic Noise Reduction) follow a strict **read-before-write** flow.
- `cmd/au05-probe` is strictly read-only (`acc=0x01`) and never writes to device NVRAM/flash.

## Reporting a Vulnerability

If you discover a security issue (such as unsafe command/shell handling, unexpected privilege escalation, or local IPC exposure), please **do not** open a public issue with exploit details.

Instead, use GitHub's **Private Vulnerability Reporting** (Security → Advisories → Report a vulnerability) on this repository, and include:

1. Affected version and macOS architecture (`arm64` / `amd64`).
2. Steps to reproduce or proof-of-concept details.
3. Suggested mitigation, if known.

We will acknowledge reports promptly and coordinate a fix before public disclosure.
