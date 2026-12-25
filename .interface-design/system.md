# Vibe Key Studio — Design Engineering System (`.interface-design/system.md`)

> **Product Identity**: A jewel-like native macOS hardware companion for the **Ulanzi AU05 Vibe Key** (1 machined rotary knob + 3 mechanical keys).
> **Aesthetic North Star**: **Weave Calm Paper & Steel Blue** × **Apple macOS Sequoia System Settings** × **Teenage Engineering / Raycast / CleanShot X** compact utility craft.
> **Anti-Goal**: NEVER an oversized `1120×740` enterprise dashboard, NEVER flat `1px` wireframe boxes, NEVER AI-slop decorative gradients or stacked cards-inside-cards.

---

## 1. Brutal Audit of Current Implementation (What We Are Fixing)

Based on visual inspection of the real app screenshot (`media_1798212323874_ea7c27ed.jpg`), Phase 9 light/dark captures, and line-by-line inspection of `frontend/src/**`:

| # | Category | Concrete Defect in Current UI | Engineering Root Cause | Required Fix |
|---|---|---|---|---|
| 1 | **Oversized Footprint** | App sprawls like a barren admin dashboard (`1120×740` → `1440×900` in user capture) for a 3-key + 1-knob device. | `main.go` defaulted to `1120×740`; `DeckView` uses 12-col fluid stretch without compact bounds. | Lock default window to **`860 × 580`**, min **`760 × 520`**, fixed compact column proportions. |
| 2 | **Sidebar Dead Void** | `188px` sidebar has 4 links at top (`130px`) and status at bottom (`110px`), leaving **>65% empty gray void**. | No useful secondary workspace control in sidebar. | Narrow to **`160px`**, crisp `26px` nav rows, add compact **「目标切换」Live Target Switcher** in the middle (native macOS Source List), slim bottom theme/status strip. |
| 3 | **Inspector Dead Void** | Right Inspector has a **300px–450px empty white chasm** between the form controls and the bottom test button. | `VibeKeyDeck.vue` uses `flex-1 flex-col justify-between`, pinning test footer to the bottom edge. | Fixed **`284px`** (`264px` at `760px` min) Sequoia inset-grouped layout (`gap: 10px`). Place compact **「实机触发」Test Card** directly beneath the bindings card — ZERO chasm. |
| 4 | **Oversized Callouts & Dangling Buttons** | Stage callout rectangles stretch ~`340px` wide (60% blank air), with K2/K3 having awkward external `长按` buttons sticking out to the right. | `.au05-stage` `max-width: 472px` with flex-1 boxes + external sibling button. | Scale AU05 to **`84 × 278px`** jewel size; lock callouts to **`192–204px`** tight pills; move secondary `长按` preview trigger **inline** inside row 2 of the callout so all 4 cards share one crisp right edge. |
| 5 | **Triple Header Chrome & Redundant Copy** | 38px topbar + 48px Layer bar (with long subtitle) + 52px Stage sub-header (`AU05 Vibe Key • L1` + instructions + device pill) = `138px` wasted + 3 repeating status labels. | Stacked headers in `App.vue`, `DeckView.vue`, and `VibeKeyDeck.vue`. | Merge Layer bar + concise `L1`/`录音中` + `恢复默认层` into ONE **`40px`** sub-bar; remove redundant Stage sub-header completely. |
| 6 | **Hard Text Truncation** | `• 未检测到 AU05 接收器（可切...` gets brutally sliced off in `VibeKeyDeck.vue`; `搜索应用或 Bundle I[` clips inside `TargetsView.vue:87`. | `max-w-[190px]` on verbose `connectionHint`; `w-48` input with too-long placeholder. | Format compact semantic status tokens (`未连接` / `模拟 87%` / `在线 87%` / `休眠中`) with full hint on `title` tooltip & Hardware tab; shorten search placeholder to `搜索应用或 ID...` (`w-[196px]`). |
| 7 | **Activity Footer Bloat & Viewport Scroll** | Bottom activity bar consumes `65–90px` permanently even when empty, causing `DeckView` (`min-h-full`) to scroll vertically on compact screens. | Static expanded section in `DeckView.vue:115`. | Lock to ultra-compact **`32px`** single-line footer strip showing the latest event inline; `展开` opens an upward-anchored **floating overlay sheet** (zero layout push, ZERO vertical scroll in DeckView!). |
| 8 | **Flat Wireframe Borders** | Raw `1px solid #e2e7ed` outlines everywhere on flat `#ffffff` canvas look clinical and lifeless; dark mode `#272f3d` boxes feel harsh. | Overuse of solid `1px` border without elevation contrast (`canvas` vs `elevated surface`). | Introduce subtle tinted canvas (`#f6f7f9` light / `#12151c` dark) beneath elevated cards (`#ffffff` / `#181c25`) using **layered shadow + alpha hairline ring** (`0 0 0 1px rgba(...)`). Reserve `1px solid` strictly for structural dividers. |
| 9 | **Broken Concentric Radius** | `.au05-keycap` (`6px`) contains `.au05-keycap-dish` (`10px`) — **inner radius > outer radius!** Modal is `8px` with `16px` padding around `6px` inputs; callouts are `8px` with `7px` padding around `4px` controls. | Arbitrary radius values ignoring `R_outer = R_inner + padding`. | Enforce exact **Concentric Radius Math** (Section 4): e.g., Keywell `10px` = Keycap `8px` + `2px` gap; Keycap `8px` = Dish `4px` + `4px` wall; Modal `14px` = inner controls `6px` + `8px` optical nest. |
| 10 | **Motion & Performance Anti-Patterns** | Infinite `animate-aura-breathe` blurs at `22px` (`>20px` GPU penalty) + transitions `background` (`450ms`); `.animate-keycap-ripple` is `460ms` (`>300ms`); `MacSelect` lacks `transform-origin` & flips wrong direction when `openAbove`; `:active` press is imperceptible `0.985` or missing; `box-shadow` animated on hot hover/press; `font-weight` toggles on active tabs causing horizontal jitter; Copy button has no morph; `seg-thumb` uses inaccurate `33.333% - 1.5px` math. | Single generic `--motion-ease` curve, non-composited transitions, uninterruptible `:key` remount `@keyframes`. | Implement full **Emil Kowalski + Rauno + UserInterface.wiki Motion Grammar** (Section 6): GPU-only `transform`/`opacity`/`clip-path`, `<= 240ms`, `:active scale(0.97)`, origin-aware popovers, blur-scale icon morphs, zero font-weight shift, interruptible CSS transitions. |

---

## 2. Compact Native macOS Window & Spatial Architecture

Vibe Key Studio is a compact sidekick that sits effortlessly beside Antigravity, Codex, Cursor, or Claude Code.

### 2.1 Window Dimensions (`main.go` & E2E Viewports)
- **Default Window Size**: **`860 × 580 px`** (`Width: 860, Height: 580`)
- **Minimum Window Size**: **`760 × 520 px`** (`MinWidth: 760, MinHeight: 520`)
- **Titlebar**: `TitleBarHiddenInset`, `38 px` height, `pl-[78px]` left inset clearing macOS traffic lights, `pr-3` right padding.
- **Root Flex Height Chain (`App.vue` + `style.css`)**:
  - `html, body { height: 100%; width: 100%; margin: 0; overflow: hidden; overscroll-behavior: none; }` (NO `transition: background-color, color` on `html, body, #app` — avoids out-of-sync document repaints on theme switch!)
  - `#app` / Root container: `fixed inset-0 flex flex-col overflow-hidden` (immunizes macOS `WKWebView` against rubber-band overscroll or teleported focus shifting `<header>` off the top edge!)
  - `<header>`: `h-[38px] shrink-0` — **remove redundant `backdrop-blur-md`** (since `<header>` is a flex sibling above `<main>`, not floating over scrolling content, dropping `backdrop-blur-md` eliminates an extra WKWebView compositing layer over `-webkit-app-region: drag`!)
  - Body split: `flex min-h-0 flex-1 overflow-hidden`
  - `<aside>`: `w-[160px] h-full min-h-0 shrink-0 flex flex-col`
  - `<main>`: `min-w-0 min-h-0 flex-1 overflow-hidden` (DeckView uses `h-full` — NEVER indefinite `min-h-full` — fitting 100% height with **ZERO scroll**; Targets/Integrations/Hardware own their internal `h-full overflow-y-auto overscroll-contain` scroller!)

### 2.2 Exact Pixel Budget Across Breakpoints

| Region | At Default `860 × 580` | At Minimum `760 × 520` | Scroll / Overflow Rule |
|---|---|---|---|
| **Titlebar (`<header>`)** | `860 × 38 px` (`pl-[78px]`) | `760 × 38 px` (`pl-[78px]`) | Fixed, single row, zero ellipsis on status/mode controls |
| **Body Height (`<aside>` / `<main>`)** | `542 px` | `482 px` | `min-h-0 flex-1 overflow-hidden` |
| **Sidebar (`<aside>`)** | `160 × 542 px` | `160 × 482 px` | Fixed `160px`; middle target list scrolls cleanly if >6 targets; bottom pinned (`shrink-0`) |
| **Workspace (`<main>`)** | `700 × 542 px` | `600 × 482 px` | Zero horizontal overflow (`overflow-x: hidden`) |
| **Deck Sub-bar (Layer Switcher)** | `700 × 40 px` | `600 × 40 px` | Single row: 3-way segmented tabs + `L1`/`录音中` pill + `恢复默认层` ghost button |
| **Deck Center Stage + Right Inspector** | `416 px` Stage + `284 px` Inspector (`470 px` tall) | `336 px` Stage + `264 px` Inspector (`410 px` tall) | **Zero vertical scroll** on DeckView! Inspector scrolls internally ONLY if custom PTT + IME input expands past `410px` at `760×520`. |
| **AU05 Hardware Assembly** | `84 px` chassis + `18 px` leader + `204 px` callout = **`306 × 278 px`** | `84 px` chassis + `12 px` leader + `192 px` callout = **`288 × 278 px`** | Centered with `≥ 24px` horizontal & `≥ 44px` vertical museum breathing room |
| **Deck Activity Footer** | `700 × 32 px` | `600 × 32 px` | Single horizontal line; `展开` opens floating upward sheet (`max-h-[240px]`) anchored right above footer |

---

## 3. Surface, Elevation & Color System (Weave × macOS Sequoia)

### 3.1 Elevation Hierarchy (Killing Wireframe Flatness)
Never place raw `1px solid` bordered white boxes on a white background. Use **4 calm luminance tiers** separated by **layered micro-shadows + alpha hairline rings**:

| Tier | Token | Light Mode | Dark Mode | Role |
|---|---|---|---|---|
| **0 · Recess / Sidebar** | `--ui-sidebar` | `#f2f4f7` | `#12151c` | Frosted macOS source-list sidebar |
| **1 · Workspace Canvas** | `--ui-canvas` | `#f7f8fa` | `#101319` | Inspector backdrop, Settings/Targets/Integrations canvas |
| **2 · Elevated Surface** | `--ui-surface` | `#ffffff` | `#181d27` | Inset grouped cards, target cards, callout pills, inputs, primary paper |
| **3 · Floating Overlay** | `--ui-elevated` | `#ffffff` | `#1e2431` | `MacSelect` popover, Modal dialog, Activity overlay sheet, Toast |
| **Inset Control Track** | `--ui-control` | `#eceff4` | `#141923` | Segmented control tracks, subtle chip wells |

### 3.2 Complete CSS Custom Properties (`frontend/src/style.css`)

```css
:root,
:root[data-theme="light"] {
  color-scheme: light;
  --ui-font: "PingFang SC", -apple-system, BlinkMacSystemFont, "SF Pro Text", "Noto Sans CJK SC", system-ui, sans-serif;
  --ui-mono: ui-monospace, "SF Mono", Menlo, Monaco, monospace;

  /* 4-Tier Surface Hierarchy */
  --ui-sidebar: #f2f4f7;
  --ui-canvas: #f7f8fa;
  --ui-surface: #ffffff;
  --ui-paper: #ffffff;
  --ui-elevated: #ffffff;
  --ui-thumb-bg: #ffffff;
  --ui-range-track: rgba(23, 35, 53, 0.13);
  --ui-topbar: rgba(246, 248, 251, 0.86);
  --ui-control: #eceff4;
  --ui-hover: rgba(31, 38, 43, 0.045);
  --ui-active-tint: rgba(50, 78, 120, 0.09);
  --ui-selection: rgba(50, 78, 120, 0.11);

  /* Structural Dividers ONLY (not card borders) */
  --ui-divider: rgba(23, 35, 53, 0.085);
  --ui-divider-subtle: rgba(23, 35, 53, 0.055);
  --ui-line: rgba(23, 35, 53, 0.10);
  --ui-line-subtle: rgba(23, 35, 53, 0.06);
  --ui-scrollbar: rgba(31, 38, 43, 0.22);
  --ui-scrim: rgba(18, 28, 44, 0.26);

  /* Multi-Layer Soft Shadow + Alpha Hairline Rings (Emil Kowalski / Better-UI) */
  --ui-ring: 0 0 0 1px rgba(23, 35, 53, 0.085);
  --ui-ring-hover: 0 0 0 1px rgba(50, 78, 120, 0.24);
  --ui-ring-brand: 0 0 0 1.5px rgba(50, 78, 120, 0.72);
  --ui-specular: inset 0 1px 0 rgba(255, 255, 255, 0.92);

  --ui-shadow-control:
    0 0 0 1px rgba(23, 35, 53, 0.09),
    0 1px 1px rgba(23, 35, 53, 0.04),
    inset 0 1px 0 rgba(255, 255, 255, 0.9);
  --ui-shadow-card:
    0 0 0 1px rgba(23, 35, 53, 0.065),
    0 1px 2px rgba(23, 35, 53, 0.04),
    0 3px 8px rgba(23, 35, 53, 0.03);
  --ui-shadow-card-hover:
    0 0 0 1px rgba(50, 78, 120, 0.18),
    0 2px 5px rgba(23, 35, 53, 0.06),
    0 8px 18px rgba(23, 35, 53, 0.05);
  --ui-shadow-thumb:
    0 0 0 0.5px rgba(23, 35, 53, 0.06),
    0 1px 2px rgba(23, 35, 53, 0.09),
    0 0.5px 1px rgba(23, 35, 53, 0.06);
  --ui-shadow-menu:
    0 0 0 1px rgba(23, 35, 53, 0.08),
    0 6px 20px rgba(23, 35, 53, 0.12),
    0 2px 5px rgba(23, 35, 53, 0.06);
  --ui-shadow-dialog:
    0 0 0 1px rgba(23, 35, 53, 0.09),
    0 20px 54px rgba(23, 35, 53, 0.20),
    0 4px 12px rgba(23, 35, 53, 0.08);
  --ui-shadow-primary:
    0 1px 2px rgba(24, 42, 70, 0.24),
    inset 0 1px 0 rgba(255, 255, 255, 0.16);

  /* Stage Background (Calm Studio Radial + Hairline Dot Grid) */
  --studio-stage-bg: radial-gradient(ellipse 74% 68% at 34% 48%, #f1f4f9 0%, #f7f9fc 55%, #ffffff 100%);
  --studio-grid-dot: rgba(50, 78, 120, 0.075);

  /* Ink & Weave Steel Blue Brand (WCAG AA >= 4.5:1 Verified) */
  --ui-ink: #1d2429;          /* ~14.8:1 on #fff */
  --ui-ink-secondary: #3b4650; /* ~9.4:1 on #fff */
  --ui-muted: #5e6a75;         /* ~5.4:1 on #fff */
  --ui-brand: #324e78;         /* ~8.3:1 on #fff */
  --ui-brand-strong: #263d60;
  --ui-brand-thread: #8171b2;
  --ui-brand-wash: #edf2fb;
  --ui-on-brand: #ffffff;
  --ui-focus: #5f82b5;

  /* Switch */
  --ui-switch-track: #cfd7e1;
  --ui-switch-thumb: #ffffff;
  --ui-switch-shadow: 0 1px 2.5px rgba(18, 30, 48, 0.24), 0 0 0 0.5px rgba(18, 30, 48, 0.06);

  /* Semantic Status (Weave Soft-Tinted Palette) */
  --ui-todo: #5d6770;
  --ui-card-todo: #f1f3f6;
  --ui-doing: #1d63b8;
  --ui-card-doing: #e8f2fd;
  --ui-waiting: #946113;
  --ui-card-waiting: #fdf6e9;
  --ui-review: #67509d;
  --ui-card-review: #f6f3fb;
  --ui-done: #226f48;
  --ui-card-done: #ebf7ef;
  --ui-blocked: #b54333;
  --ui-card-blocked: #fdf1ef;
  --ui-warn-border: rgba(148, 97, 19, 0.26);

  /* Subtle Static Ambient Stage Halo (Opacity-Only Shift, Zero Continuous Blur Loop) */
  --aura-idle: rgba(50, 78, 120, 0.11);
  --aura-doing: rgba(29, 99, 184, 0.16);
  --aura-waiting: rgba(200, 138, 34, 0.17);
  --aura-done: rgba(34, 111, 72, 0.18);
  --aura-blocked: rgba(181, 67, 51, 0.16);

  /* AU05 Hardware — CNC Machined Silver Aluminum + Warm Ivory Keycaps */
  --hw-alu-top: #eef1f5;
  --hw-alu-mid: #e1e6ed;
  --hw-alu-bot: #d3dae3;
  --hw-alu-border: rgba(142, 156, 174, 0.45);
  --hw-alu-shadow:
    0 14px 30px rgba(24, 38, 60, 0.13),
    0 3px 8px rgba(24, 38, 60, 0.08),
    0 0 0 1px rgba(24, 38, 60, 0.09),
    inset 0 1px 0 rgba(255, 255, 255, 0.96),
    inset 0 -1px 0 rgba(120, 134, 150, 0.28);
  --hw-engrave: #687482;
  --hw-grille-slot: #262c35;
  --hw-grille-edge: rgba(255, 255, 255, 0.72);
  --hw-knob-ring: rgba(140, 154, 170, 0.52);
  --hw-knob-face: conic-gradient(from 20deg, #f3f6f9 0deg, #dde3eb 65deg, #f9fbfd 140deg, #d3dae4 225deg, #f0f3f7 305deg, #f3f6f9 360deg);
  --hw-knob-shadow:
    0 4px 10px rgba(24, 38, 60, 0.16),
    0 1px 2px rgba(24, 38, 60, 0.10),
    inset 0 1px 1px rgba(255, 255, 255, 0.95);
  --hw-knob-tick: #596573;
  --hw-keywell-bg: #515a66;
  --hw-keycap-bg: #f6f1e8;
  --hw-keycap-dish: linear-gradient(155deg, #fcf9f4 0%, #f2ece1 55%, #e8e0d2 100%);
  --hw-keycap-border: rgba(164, 152, 134, 0.48);
  --hw-keycap-shadow:
    0 2px 0 #c2b8aa,
    0 2.5px 4px rgba(31, 38, 43, 0.16),
    inset 0 1px 0 rgba(255, 255, 255, 0.90);
  --hw-keycap-ink: #383633;
  --hw-key-selected-bg: #f3f7fe;
  --hw-chip-bg: #edf1f6;
  --hw-chip-ink: #46535e;

  /* Concentric Radius Tokens */
  --r-xs: 4px;
  --r-sm: 6px;
  --r-md: 8px;
  --r-card: 10px;
  --r-panel: 14px;
  --r-chassis: 16px;

  /* Motion Grammar — Easing & Duration Tokens */
  --ease-out-quart: cubic-bezier(0.25, 1, 0.5, 1);
  --ease-out-quint: cubic-bezier(0.22, 1, 0.36, 1);
  --ease-out-expo: cubic-bezier(0.16, 1, 0.3, 1);
  --ease-glide: cubic-bezier(0.23, 1, 0.32, 1);
  --dur-instant: 90ms;
  --dur-micro: 120ms;
  --dur-fast: 160ms;
  --dur-base: 200ms;
  --dur-view: 240ms;
}

:root[data-theme="dark"] {
  color-scheme: dark;

  /* 4-Tier Surface Hierarchy (Weave Calm Graphite) */
  --ui-sidebar: #12151c;
  --ui-canvas: #0f1218;
  --ui-surface: #181d27;
  --ui-paper: #161b24;
  --ui-elevated: #1e2431;
  --ui-thumb-bg: #283142;
  --ui-range-track: rgba(255, 255, 255, 0.14);
  --ui-topbar: rgba(18, 22, 30, 0.86);
  --ui-control: #131720;
  --ui-hover: rgba(232, 237, 244, 0.06);
  --ui-active-tint: rgba(122, 162, 227, 0.14);
  --ui-selection: rgba(122, 162, 227, 0.16);

  /* Structural Dividers ONLY */
  --ui-divider: rgba(255, 255, 255, 0.08);
  --ui-divider-subtle: rgba(255, 255, 255, 0.05);
  --ui-line: rgba(255, 255, 255, 0.09);
  --ui-line-subtle: rgba(255, 255, 255, 0.055);
  --ui-scrollbar: rgba(232, 237, 244, 0.22);
  --ui-scrim: rgba(4, 6, 10, 0.72);

  /* Multi-Layer Dark Shadows + Subtle Specular Edge Rings */
  --ui-ring: 0 0 0 1px rgba(255, 255, 255, 0.085);
  --ui-ring-hover: 0 0 0 1px rgba(122, 162, 227, 0.32);
  --ui-ring-brand: 0 0 0 1.5px rgba(122, 162, 227, 0.75);
  --ui-specular: inset 0 1px 0 rgba(255, 255, 255, 0.06);

  --ui-shadow-control:
    0 0 0 1px rgba(255, 255, 255, 0.09),
    0 1px 2px rgba(0, 0, 0, 0.36),
    inset 0 1px 0 rgba(255, 255, 255, 0.05);
  --ui-shadow-card:
    0 0 0 1px rgba(255, 255, 255, 0.075),
    0 2px 6px rgba(0, 0, 0, 0.28),
    inset 0 1px 0 rgba(255, 255, 255, 0.05);
  --ui-shadow-card-hover:
    0 0 0 1px rgba(122, 162, 227, 0.26),
    0 4px 14px rgba(0, 0, 0, 0.42),
    inset 0 1px 0 rgba(255, 255, 255, 0.07);
  --ui-shadow-thumb:
    0 0 0 0.5px rgba(255, 255, 255, 0.10),
    0 1px 3px rgba(0, 0, 0, 0.45);
  --ui-shadow-menu:
    0 0 0 1px rgba(255, 255, 255, 0.10),
    0 12px 32px rgba(0, 0, 0, 0.58),
    0 2px 8px rgba(0, 0, 0, 0.38);
  --ui-shadow-dialog:
    0 0 0 1px rgba(255, 255, 255, 0.11),
    0 24px 64px rgba(0, 0, 0, 0.68),
    0 4px 14px rgba(0, 0, 0, 0.44);
  --ui-shadow-primary:
    0 1px 3px rgba(0, 0, 0, 0.44),
    inset 0 1px 0 rgba(255, 255, 255, 0.18);

  /* Stage Background (Dark Calm Graphite) */
  --studio-stage-bg: radial-gradient(ellipse 74% 68% at 34% 48%, #181f2c 0%, #131720 55%, #101319 100%);
  --studio-grid-dot: rgba(148, 163, 184, 0.085);

  /* Ink & Brand (WCAG AA >= 4.5:1 Verified) */
  --ui-ink: #e8edf4;           /* ~14.2:1 on #181d27 */
  --ui-ink-secondary: #c6d0de; /* ~10.4:1 on #181d27 */
  --ui-muted: #8f9eb3;         /* ~5.6:1 on #181d27 */
  --ui-brand: #7aa2e3;
  --ui-brand-strong: #93b5ec;
  --ui-brand-thread: #a899d6;
  --ui-brand-wash: #1d293f;
  --ui-on-brand: #0e1521;
  --ui-focus: #7aa2e3;

  /* Switch */
  --ui-switch-track: #303a4b;
  --ui-switch-thumb: #f1f5f9;
  --ui-switch-shadow: 0 1px 3px rgba(0, 0, 0, 0.48);

  /* Semantic Status (Dark Desaturated) */
  --ui-todo: #9aa5b4;
  --ui-card-todo: #1f2531;
  --ui-doing: #6cb4ff;
  --ui-card-doing: rgba(29, 99, 184, 0.22);
  --ui-waiting: #e2b15c;
  --ui-card-waiting: rgba(200, 138, 34, 0.18);
  --ui-review: #b69ee6;
  --ui-card-review: rgba(129, 113, 178, 0.20);
  --ui-done: #6ec498;
  --ui-card-done: rgba(38, 116, 76, 0.22);
  --ui-blocked: #ea8679;
  --ui-card-blocked: rgba(181, 67, 51, 0.22);
  --ui-warn-border: rgba(226, 177, 92, 0.30);

  /* Ambient Stage Halo (Dark) */
  --aura-idle: rgba(122, 162, 227, 0.14);
  --aura-doing: rgba(108, 180, 255, 0.20);
  --aura-waiting: rgba(226, 177, 92, 0.20);
  --aura-done: rgba(110, 196, 152, 0.22);
  --aura-blocked: rgba(234, 134, 121, 0.18);

  /* AU05 Hardware — Anodized Space-Gray Titanium + Matte Slate Keycaps */
  --hw-alu-top: #323b4c;
  --hw-alu-mid: #252d3b;
  --hw-alu-bot: #1b212d;
  --hw-alu-border: rgba(255, 255, 255, 0.11);
  --hw-alu-shadow:
    0 18px 38px rgba(0, 0, 0, 0.54),
    0 4px 10px rgba(0, 0, 0, 0.36),
    0 0 0 1px rgba(255, 255, 255, 0.09),
    inset 0 1px 0 rgba(255, 255, 255, 0.11),
    inset 0 -1px 0 rgba(0, 0, 0, 0.52);
  --hw-engrave: #8a99b0;
  --hw-grille-slot: #0b0e14;
  --hw-grille-edge: rgba(255, 255, 255, 0.07);
  --hw-knob-ring: rgba(255, 255, 255, 0.14);
  --hw-knob-face: conic-gradient(from 20deg, #364053 0deg, #272f3f 65deg, #404b60 140deg, #202735 225deg, #343e51 305deg, #364053 360deg);
  --hw-knob-shadow:
    0 5px 14px rgba(0, 0, 0, 0.52),
    0 1px 3px rgba(0, 0, 0, 0.42),
    inset 0 1px 1px rgba(255, 255, 255, 0.13);
  --hw-knob-tick: #9aa8bc;
  --hw-keywell-bg: #0d1118;
  --hw-keycap-bg: #323a49;
  --hw-keycap-dish: linear-gradient(155deg, #3e4759 0%, #323948 55%, #282f3d 100%);
  --hw-keycap-border: rgba(255, 255, 255, 0.11);
  --hw-keycap-shadow:
    0 2px 0 #12161f,
    0 2.5px 5px rgba(0, 0, 0, 0.46),
    inset 0 1px 0 rgba(255, 255, 255, 0.09);
  --hw-keycap-ink: #e2e8f2;
  --hw-key-selected-bg: #1c283e;
  --hw-chip-bg: #232b3a;
  --hw-chip-ink: #b2bfd4;
}
```

---

## 4. Concentric Border-Radius Math (`R_outer = R_inner + padding`)

Every nested surface MUST obey `R_outer = R_inner + padding` (from `jakubkrehel/better-ui`, Rauno Freiberg, and Emil Kowalski). Zero pinched corners, zero inverted `inner > outer` bugs.

| Component Pair | `R_outer` | `padding` / gap | `R_inner` | Math Check |
|---|---|---|---|---|
| **Segmented Track → Sliding Thumb / Tab** | `6px` (`--r-sm`) | `2px` | `4px` (`--r-xs`) | `4 + 2 = 6px` ✓ |
| **MacSelect Popover Menu → Option Row** | `10px` (`--r-card`) | `4px` | `6px` (`--r-sm`) | `6 + 4 = 10px` ✓ |
| **Inspector Grouped Card → Inputs / Selects** | `10px` (`--r-card`) | `10px` (card pad, separate surface) or `4px` compact strip | `6px` (`--r-sm`) | Clean hierarchy (`10px > 6px`) ✓ |
| **AU05 Callout Card → Inline Controls (`knob-controls` / inline long chip)** | `10px` (`--r-card`) | `6px` vertical / `8px` horiz | `4px` (`--r-xs`) | `4 + 6 = 10px` ✓ |
| **AU05 Chassis → Recessed Keywell → Keycap → Keycap Dish** | Chassis `16px` · Keywell **`10px`** · Keycap **`8px`** | Keywell pad **`2px`** · Keycap wall **`4px`** | Keycap **`8px`** · Dish **`4px`** | `8 + 2 = 10px` ✓ & `4 + 4 = 8px` ✓ *(Fixes old `6px → 10px` inversion!)* |
| **Target Card → Compact Action Buttons** | `10px` (`--r-card`) | `10px` (separate surface) | `6px` (`--r-sm`) | Clean nested proportion ✓ |
| **Modal Dialog (`CustomProfileModal`) → Content / Buttons** | `14px` (`--r-panel`) | `14px–16px` | `6px` (`--r-sm`) controls | True macOS Sequoia sheet ✓ *(Fixes pinched `8px` modal!)* |
| **Floating Activity Sheet → Activity Rows** | `12px` | `6px` | `6px` (`--r-sm`) | `6 + 6 = 12px` ✓ |
| **Toast / Virtual Preview Pill** | `8px` (`--r-md`) | `6px 10px` | dot `9999px` | Compact floating badge ✓ |
| **Status Pill / Slot Tag (`K1`, `PTT`)** | `4px` (`--r-xs`) | `0 5px` | dot `9999px` | Crisp micro tag ✓ |

---

## 5. Typography & Optical Calibration (`better-typography` + `web-interface-guidelines`)

### 5.1 Native macOS Sequoia Type Scale (Compact Utility)
- **Global Rendering**:
  ```css
  -webkit-font-smoothing: antialiased;
  -moz-osx-font-smoothing: grayscale;
  font-synthesis: none;
  text-rendering: optimizeLegibility;
  ```
- **Strict Scale** (NEVER use font-weight `< 400`, ALWAYS unitless line-height):
  - **13px / `1.35` / `500`–`600` (`letter-spacing: -0.01em`)**: Panel/Section headers (`Key 1 设置`, `AU05 硬件状态`, Modal title). Apply `text-wrap: balance`.
  - **12px / `1.4` / `400`–`500`**: Primary controls, nav labels, callout titles, switch labels, select options, buttons.
  - **11px / `1.4` / `400`–`500`**: Form field labels, callout subtitles, compact buttons, sidebar status rows, secondary descriptions. Apply `text-wrap: pretty`.
  - **10px / `1.2` / `500`–`600` (`--ui-mono`)**: Micro slot tags (`K1`, `K2`, `K3`, `旋钮`, `PTT`), version number, bundle IDs, latency metrics.

### 5.2 Optical & Layout-Stability Rules (Non-Negotiable)
1. **ZERO Font-Weight Shift on Selection/Hover (`rauno.me`)**:
   - NEVER toggle `font-normal (400)` ↔ `font-medium (500)` on tabs, segmented controls, or nav items! Switching weight causes subtle horizontal text jumping.
   - Instead, keep **constant `font-weight: 500`** on all tabs, segmented controls, and nav items, and differentiate active vs inactive cleanly by **color contrast** (`--ui-ink` / `--ui-brand` vs `--ui-muted`) + elevated surface thumb!
2. **`tabular-nums` Everywhere Numbers Move**:
   - Required on: battery percentage (`87%`), activity count (`12`), timestamps (`21:19`), target filter counts (`全部 9`), LED brightness (`80%`), self-check latencies (`1.24 ms`).
3. **Optical Padding on Icon + Label Buttons (`better-ui`)**:
   - A button with a leading icon uses `2px` less padding on the icon side (`padding: 0 10px 0 8px`) so visual weight looks centered.
   - Directional triangles / chevrons / audio waveforms are optically centered to visual mass, not bounding box.
4. **Zero Unintentional Truncation on Status Telemetry**:
   - Never stuff a 22-character fallback sentence into a narrow pill (`未检测到 AU05 接收器（可切...`).
   - Topbar & Stage status pills MUST use concise bounded tokens: `模拟 87%`, `在线 87%`, `休眠中`, `未连接`, with full diagnostic explanation in `title` tooltip and `HardwareView`.
   - Every flex child holding user-defined text (app names, bundle IDs, activity messages) MUST carry `min-w-0` + `truncate`.

---

## 6. Motion Grammar (`emilkowalski/skills` + `userinterface.wiki` + `better-motion`)

### 6.1 Core Laws (Zero Exceptions)
1. **GPU-Composited Properties ONLY**: Animate **ONLY `transform`, `opacity`, and `clip-path`** (plus ultra-subtle `filter: blur(2px -> 0)` strictly on tiny `<= 16px` icon morphs — NEVER on containers or `> 4px`!).
2. **BANNED Forever**:
   - **ZERO `transition: all` or Tailwind `transition-all`** anywhere in CSS or templates.
   - **ZERO animating layout properties**: `width`, `height`, `top`, `left`, `right`, `bottom`, `margin`, `padding`, `border-width`.
   - **ZERO animating `box-shadow` or `background` gradient on hot hover/press loops** (for card hover elevation, either use crisp `border-color`/`background-color` instant-fast transition OR animate `opacity` on a `::after` shadow layer; on AU05 keycap press, use `transform: translate3d(0, 2px, 0) scale(0.965)` + pseudo-element shadow opacity fade!).
   - **ZERO `ease-in` on entering elements**, **ZERO `linear` on UI motion** (linear only for continuous progress bars), **ZERO cartoonish elastic overshoot**.
   - **ZERO `scale(0)` starts**: popovers enter from `scale(0.96)`, modals from `scale(0.97)`, icons from `scale(0.84)`.
   - **ZERO animations `> 300ms`** for user-triggered feedback (keycap ripple is `240ms`, not `460ms`!).
   - **ZERO continuous idle GPU loops**: Kill `animate-aura-breathe` (`22px` infinite blur)! Ambient aura stays crisp and static, shifting color/opacity smoothly (`240ms` on `opacity`) only when target status changes. Keep LED `opacity` breathe strictly when status is actively `running`, `waiting_approval`, or `pttActive`.
3. **100% Interruptible & Total Serialized Latency `<= 260ms`**:
   - Prefer CSS transitions (`transform`, `opacity`) over `@keyframes`.
   - When using Vue `<Transition mode="out-in">` (`view-fade`, `inspector-glide`, `preview-pill`), remember total latency = `leave + enter`! Cap `leave` to **`80ms–90ms`** and `enter` to **`150ms–170ms`** (`total <= 260ms` — NEVER `160 + 240 = 400ms`!).
   - For Layer switching (`Layer 1 → Layer 2 → Layer 3`), DO NOT destroy/remount callout DOM nodes with `:key="${layer.index}-..."` + `@keyframes` stagger (which steals focus and totals `336ms`). Keep DOM stable and smoothly cross-transition text/tone state.
   - **Toast (`studio-toast`)**: Set `transform-origin: bottom right`, enter from `translate3d(0, 6px, 0) scale(0.97)` + `opacity: 0` (`160ms --ease-glide`).

### 6.2 Duration & Easing Ladder

| Interaction Frequency / Type | Duration Token | Easing Token | Exact Properties |
|---|---|---|---|
| **Hover bg / color / border tint** | `--dur-instant` (`90ms`) | `--ease-out-quart` | `background-color`, `color`, `border-color` (never `all`) |
| **Button `:active` press / Knob press / Keycap press** | `--dur-micro` (`120ms`) | `--ease-out-quart` (`cubic-bezier(0.25, 1, 0.5, 1)`) | `transform: scale(0.97)` (keycap: `translate3d(0, 2px, 0) scale(0.965)`) |
| **Switch thumb / Origin-aware Popover / Icon Morph (`Copy → Check`)** | `--dur-fast` (`160ms`) | `--ease-glide` (`cubic-bezier(0.23, 1, 0.32, 1)`) | `transform`, `opacity` (+ `blur(2px)` on 14px icon only) |
| **Segmented Control Glide / Sidebar Nav Pill / Knob Rotation / Preview Pill** | `--dur-base` (`200ms`) | `--ease-out-quint` (`cubic-bezier(0.22, 1, 0.36, 1)`) | `transform: translate3d(...)` / `rotate(...)`, `opacity` |
| **View Switch / Inspector Slot Switch / Modal / Activity Drawer / Keycap Ripple** | `--dur-view` (`240ms` enter / `140ms` exit) | `--ease-out-expo` (`cubic-bezier(0.16, 1, 0.3, 1)`) | `transform: translate3d(...) scale(...)`, `opacity` |

### 6.3 Exact Signature Interaction Recipes

#### A. Tactile Button Press (`:active` — EVERY clickable button!)
```css
.ui-pressable {
  transition:
    transform var(--dur-micro) var(--ease-out-quart),
    background-color var(--dur-instant) var(--ease-out-quart),
    color var(--dur-instant) var(--ease-out-quart);
}
.ui-pressable:active:not(:disabled) {
  transform: scale(0.97);
}
```
Applies to `.ui-btn-primary`, `.ui-btn-secondary`, `.ui-btn-compact`, `.ui-btn-ghost`, `.au05-knob-ctrl`, inline long-press chips, and target action buttons.

#### B. GPU-Gliding Segmented Control Thumb (`translate3d` Exact Math!)
Fixes the old `calc(33.333% - 1.5px)` alignment drift!
```css
.seg-track {
  --seg-count: 3;
  --seg-index: 0;
  position: relative;
  display: grid;
  grid-template-columns: repeat(var(--seg-count), minmax(0, 1fr));
  padding: 2px;
  border-radius: var(--r-sm); /* 6px */
  background: var(--ui-control);
  box-shadow: inset 0 0 0 1px var(--ui-divider-subtle);
}
.seg-thumb {
  position: absolute;
  top: 2px;
  bottom: 2px;
  left: 2px;
  width: calc((100% - 4px) / var(--seg-count));
  border-radius: var(--r-xs); /* 4px = 6px - 2px */
  background: var(--ui-thumb-bg);
  box-shadow: var(--ui-shadow-thumb);
  transform: translate3d(calc(var(--seg-index) * 100%), 0, 0);
  transition: transform var(--dur-base) var(--ease-out-quint);
  pointer-events: none;
}
```
- **Sidebar Active Nav Pill**: `transform: translate3d(0, calc(var(--nav-index) * 28px), 0)` (`26px` item height + `2px` gap = `28px` pitch!).

#### C. Origin-Aware `MacSelect` Popover (`data-side="bottom" | "top"`)
`MacSelect.vue` MUST pass `data-side="top"` when `openAbove === true` and `data-side="bottom"` otherwise, setting dynamic `transform-origin` so the menu blooms *out of* its trigger:
```css
.mac-select-menu[data-side="bottom"] { transform-origin: top center; }
.mac-select-menu[data-side="top"]    { transform-origin: bottom center; }

.popover-fade-enter-active {
  transition:
    opacity var(--dur-fast) var(--ease-glide),
    transform var(--dur-fast) var(--ease-glide);
}
.popover-fade-leave-active {
  transition:
    opacity 110ms var(--ease-out-quart),
    transform 110ms var(--ease-out-quart);
}
.popover-fade-enter-from[data-side="bottom"],
.popover-fade-leave-to[data-side="bottom"] {
  opacity: 0;
  transform: translate3d(0, -4px, 0) scale(0.96);
}
.popover-fade-enter-from[data-side="top"],
.popover-fade-leave-to[data-side="top"] {
  opacity: 0;
  transform: translate3d(0, 4px, 0) scale(0.96);
}
```

#### D. `Copy → Check` & `Saved ✓` Blur-Scale Icon Morph (`emil-design-eng`)
Used in `IntegrationsView` (Copy Webhook curl), `HardwareView` (Export Config), and `VibeKeyDeck` (`✓ 已保存` whisper):
```css
.icon-morph-enter-active,
.icon-morph-leave-active {
  transition:
    opacity var(--dur-fast) var(--ease-glide),
    transform var(--dur-fast) var(--ease-glide),
    filter var(--dur-fast) var(--ease-glide);
}
.icon-morph-enter-from {
  opacity: 0;
  transform: scale(0.84);
  filter: blur(2px);
}
.icon-morph-leave-to {
  opacity: 0;
  transform: scale(0.84);
  filter: blur(2px);
}
```

#### E. Tactile AU05 Keycap Press, Composited Ripple & Continuous Rotary Knob
- **Keycap Press (`46 × 46px`, `R = 8px`, Dish `R = 4px`)**:
  - Rest state has a crisp physical 3D skirt (`--hw-keycap-shadow`).
  - Pressed state uses **compositor-only `transform: translate3d(0, 2px, 0) scale(0.965)`** over `110ms --ease-out-quart` while a `::after` inner press shade fades `opacity: 0 → 1` (zero `box-shadow` repaint!).
- **Keycap Press Ripple**: `240ms --ease-out-expo` (`scale(0.82) → scale(1.38)`, `opacity: 0.55 → 0`) — crisp, under 300ms!
- **Rotary Knob (`66 × 66px`)**:
  - Rotor rotates continuously via `transform: rotate(${knobAngle}deg)` over `200ms --ease-out-quint` (100% interruptible during rapid scroll-wheel flicks!).
  - Directional SVG arc (`74 × 74px`) fades `opacity: 0 ↔ 0.9` (`160ms`) on CW / CCW rotation.
  - Knob press scales `scale(0.955)` (`120ms --ease-out-quart`).
- **Virtual Preview Pill**:
  - Sits in a fixed `28px` reserved slot directly under AU05 (ZERO layout shift!).
  - Enters from `translate3d(0, 5px, 0) scale(0.97)` + `opacity: 0` (`160ms --ease-glide`), exits to `translate3d(0, -3px, 0) scale(0.98)` + `opacity: 0` (`120ms`).

#### F. Strict Reduced Motion Compliance
Both OS `@media (prefers-reduced-motion: reduce)` AND in-app `:root[data-reduced-motion="true"]` MUST use **`animation: none !important; transition-duration: 0.01ms !important;`** (NEVER `animation-duration: 0.01ms` alone, which freezes `led-breathe` at `opacity: 0.55` instead of resting `opacity: 1`!). Also hydrate `data-reduced-motion` pre-paint in `frontend/index.html` alongside `data-theme`.

---

## 7. Complete Layout Blueprint for All 4 Views (Zero Dead Voids!)

### 7.1 App Shell (`App.vue` — `860×580` Default / `760×520` Min)
- **Top Titlebar (`38px`, `pl-[78px] pr-3`, solid/tinted `--ui-topbar` without redundant `backdrop-blur-md`)**:
  - **Left**: Active target color dot (`7px`) + Target Name (`12.5px`, `font-medium`) + compact Semantic Status Pill (`运行中` / `等待审批` / `未运行`) + compact Routing Mode Toggle (`自动跟随` / `已锁定`, `22px` tall) + conditional `录音中` live pill.
  - **Right**: Conditional quiet `需授权辅助功能` pill (amber soft-tint, only if `!permissions.accessibility`) + single compact Transport/Device Button (`模拟 87%` / `AU05 87%` / `休眠中` / `未连接`, `22px` tall, `tabular-nums`, NEVER truncated!).
- **Left Sidebar (`160px`, `bg-[var(--ui-sidebar)]`, `border-r border-[var(--ui-divider)]`, `p-2`)**:
  1. **Primary Navigation (`shrink-0`)**: 4 crisp `26px` rows (`2px` gap = `110px`), `14px` monochrome icons, GPU-gliding selection pill (`translate3d(0, calc(idx * 28px), 0)`), constant `font-medium` (zero weight jitter).
  2. **Middle Live Section — 「活跃目标」Quick Switcher (`min-h-0 flex-1 overflow-y-auto mt-2.5 pt-2.5 border-t border-[var(--ui-divider-subtle)]`)**:
     - Header row: `目标` (`10.5px`, muted) + running count (`tabular-nums`).
     - Compact `24px` target rows (prioritizing running + active targets, up to all targets smoothly scrollable): `6px` status dot + short target name (`11.5px`) + subtle lock glyph if locked (`routingMode === 'locked' && id === activeTargetId`). Clicking focuses/selects that target immediately!
     - *Eliminates the 65% blank sidebar chasm while making target switching 1-click from any view!*
  3. **Pinned Footer (`shrink-0 pt-2 border-t border-[var(--ui-divider-subtle)] space-y-1.5`)**:
     - Compact 3-way Theme segmented control (`浅色 | 深色 | 自动`, `24px` tall, GPU-gliding thumb).
     - Single compact telemetry footer (`AU05 · 权限` status dots + `v0.2.0` mono on one clean tight block, ~`34px` tall).

### 7.2 View 1 — Deck Studio (`DeckView.vue` + `VibeKeyDeck.vue`)
**Single-Viewport Jewel Layout — ZERO vertical scroll at `860×580` AND `760×520`!**
- **Top Layer Sub-bar (`40px`, `px-3.5`, `border-b border-[var(--ui-divider)]`, `bg-[var(--ui-surface)]`)**:
  - Left: 3-way Layer Segmented Control (`Layer 1 助手 | Layer 2 切换 | Layer 3 工作区`, `26px` tall, GPU `translate3d` thumb).
  - Right: Compact `L1` / `录音中` badge (`data-testid="ptt-active-badge"`) + compact `恢复默认层` ghost button (`data-testid="reset-layer-btn"`).
  - *(Removes the old redundant subtitle sentence AND removes the duplicate `VibeKeyDeck` stage header!)*
- **Main Split (`min-h-0 flex-1 flex overflow-hidden`)**:
  - **Left Center Stage (`min-w-0 flex-1 flex flex-col items-center justify-center px-3.5 py-2 studio-stage`)**:
    - Centered `au05-stage` (`306px` wide at default / `288px` at `760px` min, **`278px` tall**):
      - Static subtle ambient aura behind chassis (transitions `opacity` only on status change — zero `22px` blur animation loop!).
      - **Vertical CNC AU05 Chassis (`84 × 278px`, `R = 16px`)**:
        - Top head (`44px`): `VIBE KEY` mono `7.5px` engraving + `5px` status LED (`data-testid="deck-led-bar"`) + 6 vertical mic grille slots (`3 × 13px`).
        - Row 0 (`70px`): `66 × 66px` machined aluminum rotary knob + `74px` directional sweep arc + hairline `18px` (`12px` narrow) leader + **`192–204px` Knob Callout Card** (`R = 10px`, `p-[6px_8px]`, top row: `旋钮` tag + press action; bottom row: compact integrated `↺ 上滚 | 切层 | 下滚 ↻` micro segmented bar, `20px` tall, `R = 4px`!).
        - `6px` gap.
        - Keywell (`52 × 152px`, `R = 10px`, recessed `2px` around keys) containing **Rows 1–3 (`50px` each)**:
          - `46 × 46px` sculpted keycap (`R = 8px`, dish `R = 4px`, `15px` crisp monochrome icon) + `240ms` composited ripple ring + PTT pulse halo when recording.
          - Hairline `18px` (`12px` narrow) leader connector.
          - **`192–204px` Compact Key Callout Pill (`R = 10px`, `h-[46px]`, `px-2.5`)**:
            - Top line: `K1`/`K2`/`K3` mono chip + live action label (`12px`) + `PTT` / live waveform badge (if PTT) + subtle `5px` semantic status dot.
            - Bottom line: For PTT key → `右 Option · 自动聚焦` (`10.5px` muted); for Tap/Hold keys → **clickable inline secondary chip** (`长按 · 聚焦`, `data-testid="deck-key-N-long"`, `@click.stop="previewKeyLong(idx)"`, subtle hover tint + `:active scale(0.97)`). **ZERO dangling external `长按` buttons!**
    - **Fixed `28px` Preview Feedback Slot directly beneath AU05 (`mt-3 h-7 flex items-center justify-center`)**:
      - When active: floating `.au05-preview-pill` (`data-testid="deck-virtual-preview"`) with smooth `160ms` enter/exit.
      - When idle: ultra-quiet micro caption (`点击按键或滚轮预览 · 不触发真实输入`, `10.5px`, `opacity-65`) — keeps layout height 100% locked with zero jump!
  - **Right Contextual Inspector (`w-[264px] min-[820px]:w-[284px] shrink-0 border-l border-[var(--ui-divider)] bg-[var(--ui-canvas)] p-3 flex flex-col gap-2.5 overflow-y-auto`, `data-testid="keymap-editor"`)**:
    - **Compact Header (`flex items-center justify-between gap-1.5`)**:
      - Left: `Key 1` / `Key 2` / `Key 3` / `旋钮` (`12.5px`, `font-semibold`).
      - Right: Compact 4-way slot segmented track (`K1 | K2 | K3 | 旋钮`, `24px` tall, GPU-gliding thumb!).
    - **Inset Group Card 1 — Mode & Bindings (`rounded-[10px] bg-[var(--ui-surface)] p-2.5`, `box-shadow: var(--ui-shadow-card)`)**:
      - Smooth `inspector-glide` transition (`200ms` enter / `120ms` exit, `translate3d(0, 5px, 0)`).
      - Mode segmented control (`短按 / 长按 | 按住说话`, `26px` tall, GPU thumb).
      - Tight form controls (`space-y-2`, `26px` `MacSelect` height, `30px` hairline-divided switch rows).
    - **Inset Group Card 2 — Real-Machine Test Trigger (`rounded-[10px] bg-[var(--ui-surface)] p-2.5`, `box-shadow: var(--ui-shadow-card)`)**:
      - Sits **naturally `10px` below Card 1** — ZERO vertical empty chasm!
      - Top line: `实机触发` (`11px`, `font-medium`) + right-aligned target badge (`→ Antigravity`, `10.5px`, muted).
      - Action button(s): Full-width tactile hold bar (`按住实机测试说话`, `28px` tall) OR balanced 2-button row (`实机短按` + `长按`, `28px` tall).
      - Quiet status micro-footer (`mt-2 flex items-center justify-between text-[10.5px]`): `修改即时生效` on left, blur-scale morphing `✓ 已保存` (`data-testid="inspector-saved-whisper"`) on right!
- **Ultra-Compact Single-Line Activity Footer (`relative h-8 shrink-0 border-t border-[var(--ui-divider)] bg-[var(--ui-surface)] px-3.5 flex items-center justify-between gap-2`, `data-testid="activity-feed"`)**:
  - Left: `最近活动` (`11px`, `font-medium`) + count chip (`tabular-nums`) + inline preview of the single latest entry (`21:19 · Antigravity · 聚焦目标应用`) OR concise `暂无活动` when empty.
  - Right: `清空` ghost button (if count > 0) + `展开` / `收起` button (`data-testid="activity-expand-btn"`).
  - **Expanded Floating Sheet**: Positioned `absolute bottom-8 left-0 right-0 z-30 max-h-[220px] overflow-y-auto border-t border-[var(--ui-divider)] bg-[var(--ui-elevated)] p-2.5` with `box-shadow: var(--ui-shadow-dialog)` and GPU `translate3d(0, 8px, 0)` + `opacity` reveal! Never pushes or scrolls the Deck stage!

### 7.3 View 2 — AI Targets (`TargetsView.vue`)
- **Canvas**: `h-full flex flex-col bg-[var(--ui-canvas)]`
- **Compact Toolbar (`h-10 shrink-0 px-3.5 border-b border-[var(--ui-divider)] bg-[var(--ui-surface)] flex items-center justify-between gap-2`)**:
  - Search input: `w-[180px] min-[820px]:w-[200px]`, `h-[26px]`, placeholder `搜索应用或 ID...` (zero clipping!).
  - 3-way filter segmented control (`全部 N | 运行中 N | 自定义 N`, `h-[26px]`, GPU thumb, `tabular-nums`).
  - Primary CTA: `+ 自定义应用` (`h-[26px]`, `:active scale(0.97)`).
- **2-Column Compact Card Grid (`flex-1 overflow-y-auto p-3.5`)**:
  - `grid grid-cols-1 min-[560px]:grid-cols-2 gap-2.5` (fits 2 clean columns at BOTH `860px` (`700px` workspace → `~330px` per card) AND `760px` (`600px` workspace → `~280px` per card)!).
  - Elevated Sequoia cards (`rounded-[10px] bg-[var(--ui-surface)] p-3`, `box-shadow: var(--ui-shadow-card)`), selected/locked card gets `box-shadow: var(--ui-ring-brand), var(--ui-shadow-card)`.
  - Compact 3-row anatomy (`~102px` tall): Header (`22px` badge + Name + Status pill), 1-line bundle/detail (`11px` muted), compact `22px` action row (`已锁定`/`锁定`, `聚焦`, `测试` + edit/delete for custom).

### 7.4 View 3 — Status & Permissions (`IntegrationsView.vue`)
- **Canvas**: `h-full overflow-y-auto bg-[var(--ui-canvas)] p-3.5 space-y-3` (Sequoia Inset Grouped Settings!)
- **Section 1 — Permissions + 1-Click Self-Check (2-col top grid + inline self-check card)**:
  - Compact inset group card (`rounded-[10px] bg-[var(--ui-surface)] p-3`) for **系统一键自检** (`一键自检` primary button; expanded results render as crisp 2-col hairline-divided rows with `tabular-nums` µs/ms latencies).
  - Compact 2-column split (`grid-cols-1 min-[560px]:grid-cols-2 gap-2.5`) for **辅助功能** & **输入监控** inset cards (`12.5px` title, status pill, concise 1-line caption, compact `26px` buttons).
- **Section 2 — AI 状态实时同步 (Hooks Inset Card)**:
  - Header with `监听中` pill + compact 2-column hook rows inside the group (NO cards-inside-cards — use hairline-divided rows or subtle `--ui-canvas` nested tiles with concentric `6px` radius!).
  - Collapsible `高级 · Webhook 与配置路径` disclosure with signature **`Copy → Check` blur-scale morph** button!
- **Section 3 — Status Simulator Compact Bar**:
  - Single inset card: header + `MacSelect` (`w-44`) + 5 compact `24px` status pills (`运行中` / `待审批` / `已完成` / `空闲` / `异常`) on one tidy wrap row.

### 7.5 View 4 — AU05 Hardware (`HardwareView.vue`)
- **Canvas**: `h-full overflow-y-auto bg-[var(--ui-canvas)] p-3.5 space-y-3`
- **Row 1 — 2-Column Split (`grid-cols-1 min-[600px]:grid-cols-12 gap-2.5`)**:
  - Left (`col-span-5`): Inset card for **AU05 硬件状态** (status pill, hairline `<dl>` telemetry rows with `tabular-nums`, `重连`/`安全断开` compact buttons, collapsible `硬件诊断` `<details>`).
  - Right (`col-span-7`): Inset card for **连接方式** (3 compact `46px` radio rows with crisp radio indicators + `:active scale(0.99)`).
- **Row 2 — Device Parameters Inset Card**:
  - Compact header + `应用参数` button; 2-column (`min-[560px]:grid-cols-2`) tight `26px` `MacSelect` grid + full-width sleek `指示灯亮度` slider with `tabular-nums` readout.
- **Row 3 — Experience & Config Backup Inset Card**:
  - Hairline-divided `34px` switch rows (`减少动效`, `切换提示浮层`) + `导出配置` (with `Copy → Check` blur-scale morph!) & `导入配置` buttons + expandable monospace JSON textarea.

### 7.6 Modal Dialog (`CustomProfileModal.vue`)
- Panel radius **`14px`** (`--r-panel`), max-width **`440px`**, `p-3.5` (`14px`), `box-shadow: var(--ui-shadow-dialog)`, centered scale enter (`scale(0.97) translate3d(0, 6px, 0)` → `scale(1) translate3d(0, 0, 0)`, `220ms --ease-out-expo`).
- Compact `26px` inputs, `22px` quick starter chips, zero overflow at `760×520` (`max-h-[calc(100vh-32px)] overflow-y-auto`).

---

## 8. Implementation Guardrails & Test Selector Contract

1. **Preserve All Existing `data-testid` Attributes**:
   - `top-status-bar`, `active-target-name`, `active-status-pill`, `routing-mode-toggle`, `topbar-ptt-badge`, `topbar-accessibility-pill`, `transport-quick-toggle`, `tab-deck`, `tab-targets`, `tab-integrations`, `tab-hardware`, `theme-light`, `theme-dark`, `theme-system`, `sidebar-battery`, `sidebar-version`, `studio-toast`, `retry-load-btn`
   - `layer-switcher`, `layer-tab-0..2`, `activity-feed`, `activity-clear-btn`, `activity-expand-btn`, `activity-item`
   - `vibe-key-deck`, `ptt-active-badge`, `deck-led-bar`, `deck-knob-press`, `deck-knob-ccw`, `deck-knob-long`, `deck-knob-cw`, `deck-key-1..3`, `deck-key-1..3-label`, `deck-key-1..3-ptt-badge`, `deck-key-1..3-long`, `deck-virtual-preview`
   - `keymap-editor`, `reset-layer-btn`, `keymap-mode-tap-hold`, `keymap-mode-ptt`, `ptt-config-card`, `ptt-trigger-select`, `ptt-custom-keys-input`, `ptt-save-btn`, `ptt-auto-focus-toggle`, `ptt-auto-send-toggle`, `ptt-switch-ime-toggle`, `inspector-saved-whisper`, `keymap-short-select`, `keymap-long-select`, `inspector-test-hold`, `inspector-test-trigger`, `inspector-test-long`, `keymap-knob-cw-select`, `keymap-knob-ccw-select`
   - `add-custom-app-btn`, `targets-grid`, `target-card-*`, `target-lock-*`, `target-delete-*`, `custom-profile-modal`, `custom-profile-close`, `custom-app-name`, `custom-app-bundle-id`, `custom-app-process`, `custom-app-submit`, `starter-*`
   - `self-check-card`, `run-self-check-btn`, `self-check-results`, `self-check-item-*`, `permission-accessibility-card`, `permission-accessibility-badge`, `request-accessibility-btn`, `permission-input-card`, `permission-input-badge`, `hook-card-*`, `hook-status-*`, `hook-install-*`, `hook-uninstall-*`, `integrations-advanced-details`, `status-simulator`, `sim-target-select`, `sim-status-*`
   - `hardware-connection-badge`, `hardware-reconnect-btn`, `hardware-disconnect-btn`, `hardware-advanced-details`, `transport-mode-*`, `hardware-settings-panel`, `hardware-settings-save`, `experience-config-card`, `export-config-btn`, `import-config-btn`, `reduced-motion-toggle`, `show-hud-toggle`, `config-json-textarea`, `config-import-submit`
2. **Pre-Ship Verification Bar (Stage 3 Gate)**:
   - Zero `transition-all` / `transition: all` in `frontend/src/**`.
   - Zero layout-property transitions (`width`, `height`, `top`, `left`, `margin`, `padding`) or `> 300ms` interactive animations.
   - Zero horizontal or vertical overflow on `DeckView` at **`860 × 580`** AND **`760 × 520`**.
   - Zero clipped or truncated status badges/placeholders in Light AND Dark themes.
   - All 4 views visually verified in Light + Dark at `860 × 580` plus `760 × 520` stress check!
