# Vibe Key Studio — Meso Native macOS Design System (`v0.3.0`)

> **North Star**: **Meso** (`meso.ac`) — ultra-calm, authentic Apple macOS Sequoia/Tahoe native desktop craft.
> **Core Principle**: Quiet monochrome chrome, a single floating rounded paper sheet over a soft `#F3F3F5` / `#1C1C1E` shell, Apple System Blue (`#007AFF`) reserved strictly for active switches and live charts, borderless tonal grouped rows (`#F6F6F7` / `#1E1E21`), and zero-surprise hardware configurator logic.

---

## 1. Window Geometry & Native macOS Chrome (`mygo@v0.11.1`)

- **Default Window Size (`main.go`)**: **`880 × 620 px`** (`Width: 880, Height: 620`)
- **Minimum Window Size (`main.go`)**: **`760 × 540 px`** (`MinWidth: 760, MinHeight: 540`)
- **Window State Persistence**: `StateKey: "main-v3-meso"`
- **Titlebar & Traffic Lights**:
  - `TitleBarStyle: mygo.TitleBarHidden`
  - `TrafficLightPosition: &mygo.Point{X: 16, Y: 16}` (sits naturally inside the top-left of the `44px` sidebar header!)
- **Window Dragging (`mygo@v0.11.1` requirement)**:
  - MUST use CSS custom properties **`--app-region: drag`** and **`--app-region: no-drag`** (NOT `-webkit-app-region`, which `mygo@v0.11.1` ignores!).
- **Window Style (`windowStyle`: `solid` | `glass` | `translucent`)**:
  - `solid` → opaque `#F3F3F5` / `#1C1C1E` shell (`VibrancyNone`)
  - `glass` → subtle translucent sidebar (`VibrancySidebar`) with crisp opaque floating main sheet
  - `translucent` → airy frosted shell (`VibrancyHUD`) with translucent sheet polish
- **Root Height Chain**: `html, body { height: 100%; width: 100%; overflow: hidden; overscroll-behavior: none; }`, root wrapper `fixed inset-0 flex overflow-hidden`.

---

## 2. 2-Pane Floating Sheet Architecture

```
┌──────────────────────────────────────────────────────────────────────┐
│  ● ● ●            🔔 ◧   ┌────────────────────────────────────────┐ │
│ ───────────────────────  │  < >  ⌂ 首页                       ··· │ │
│  [ ⌂  首页            ]  │                                        │ │
│    ✨  场景配方           │             🌙 晚上好                  │ │
│    📊  使用统计           │                                        │ │
│                          │            ┌──────────┐                │ │
│  设备                    │            │ VIBE KEY │                │ │
│    🎛  AU05 Vibe Key 87% │            │   ||||   │                │ │
│                          │            │   ( ○ )  │                │ │
│  AI 应用              +  │            │   [🎤]   │                │ │
│    ●  Antigravity     🔒 │            │   [✓]   │                │ │
│    ●  Codex              │            │   [✕]   │                │ │
│    ●  T3 Code            │            └──────────┘                │ │
│    ●  Cursor             │          AU05 Vibe Key · 87%           │ │
│    ...                   │                                        │ │
│ ───────────────────────  │   ┌─────────── Bento Cards ──────────┐ │ │
│  ● Vibe Key        ⚙  ?  │   └──────────────────────────────────┘ │ │
└──────────────────────────┴────────────────────────────────────────┘─┘
   Sidebar: 208px (#F3F3F5)      Floating Sheet: flex-1, m-2 ml-0,
   Collapsible via ◧             rounded-[14px], #FFFFFF / #141416
```

### 2.1 Left Sidebar (`208px`, Collapsible via `◧`)
- **Top `44px` Drag Strip (`--app-region: drag`)**: Left `72px` empty for native traffic lights (`X:16, Y:16`); right-aligned monochrome Permission Bell (tiny amber dot ONLY if `!permissions.accessibility`) + Sidebar Collapse button (`◧`).
- **Main Mode Navigation**:
  - Primary items (`32px` height, `rounded-[8px]`, `13px`, calm monochrome `#E4E4E7` light / `#2C2C2E` dark active pill — ZERO colored sidebar highlights):
    - `首页` (`tab-home`)
    - `场景配方` (`tab-recipes`)
    - `使用统计` (`tab-stats`)
  - Section `设备` (`11.5px` `#86868B`):
    - `AU05 Vibe Key` (`nav-device-au05`, right-aligned muted `tabular-nums` status: `87%` / `模拟` / `未连接`).
  - Section `AI 应用` (with right-aligned `+` custom app button):
    - Lists built-in + custom AI targets with subtle `6px` status dot and lock glyph when locked.
    - **STRICT PRODUCT RULE**: Clicking ANY app in `AI 应用` **ONLY navigates to `AI 应用 › <App>` inside the right sheet** — **NEVER calls `focusTarget()` / NEVER pops open external Mac windows!**
  - **Bottom Pinned Bar (`44px`, hairline top divider)**: Brand icon + `Vibe Key` (`13.5px` semibold) on left; monochrome `⚙` Settings toggle (`open-settings-btn`) + `?` Self-Check trigger on right.
- **Settings Mode Sidebar** (smooth transition when `⚙` clicked):
  - Top `← 返回` row + borderless `#E6E6EA` (`#2C2C2E` dark) rounded search bar (`搜索设置...`).
  - Monochrome rows (`32px`, `rounded-[8px]`): `通用`, `语音输入`, `设备`, `AI 集成`, `权限`, `数据`, `关于`.

### 2.2 Inset Floating Main Sheet
- `flex-1 min-w-0 min-h-0 m-2 ml-0 rounded-[14px] overflow-hidden flex flex-col` (when sidebar is collapsed, `ml-2` + left `76px` clearance in breadcrumb header!).
- **Light**: `#FFFFFF`, shadow `0 1px 4px rgba(0,0,0,0.04), 0 0 0 0.5px rgba(0,0,0,0.06)`.
- **Dark**: `#141416`, shadow `0 2px 10px rgba(0,0,0,0.36), 0 0 0 0.5px rgba(255,255,255,0.08)`.
- **Top `44px` Breadcrumb Header (`--app-region: drag`)**: `<` `>` history back/forward icons + monochrome context icon + quiet breadcrumb (`首页`, `设备 › AU05 Vibe Key`, `AI 应用 › Antigravity`, `设置 › 通用`). No heavy divider line.

---

## 3. Authentic Meso (`meso.ac`) Color & Surface Tokens (Light + Dark)

Directly calibrated to `https://meso.ac/`'s embedded native macOS design system (`--p-*`):

```css
:root,
:root[data-theme="light"] {
  color-scheme: light;
  --ui-font: -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Noto Sans CJK SC", system-ui, sans-serif;
  --ui-mono: ui-monospace, "SF Mono", Menlo, Monaco, monospace;

  /* Official Meso.ac Neutral & Floating Sheet Surfaces */
  --p-chrome: #f4f4f3;
  --p-canvas: #ffffff;
  --p-card: #f7f7f7;
  --p-text: #1a1a1a;
  --p-text-2: #6b6b6b;
  --p-text-3: #9e9e9e;
  --p-line: rgba(0, 0, 0, 0.09);
  --p-field: rgba(0, 0, 0, 0.047);
  --p-picked: rgba(0, 0, 0, 0.075);
  --p-accent: #1a7cff;
  --p-accent-soft: #e8f1ff;
  --p-green: #1f9d46;
  --p-red: #e5484d;
  --p-gold: #d99a1e;
  --p-purple: #9b51e0;

  /* Semantic Aliases & Sub-Pixel Ring Shadows */
  --meso-shell: var(--p-chrome);
  --meso-sheet: var(--p-canvas);
  --meso-group: var(--p-card);
  --meso-bento: var(--p-canvas);
  --meso-nav-active: var(--p-picked);
  --meso-nav-hover: rgba(0, 0, 0, 0.04);
  --meso-control: var(--p-field);
  --meso-control-hover: rgba(0, 0, 0, 0.08);
  --meso-seg-track: var(--p-field);
  --meso-seg-thumb: #ffffff;
  --meso-divider: var(--p-line);
  --meso-switch-off: rgba(0, 0, 0, 0.14);
  --meso-sheet-shadow: 0 1px 4px rgba(0, 0, 0, 0.04), 0 0 0 0.5px rgba(0, 0, 0, 0.08);
  --meso-bento-shadow: 0 1px 3px rgba(0, 0, 0, 0.035), 0 0 0 0.5px rgba(0, 0, 0, 0.08);
  --meso-menu-shadow: 0 10px 28px rgba(0, 0, 0, 0.14), 0 0 0 0.5px rgba(0, 0, 0, 0.09);
  --meso-thumb-shadow: 0 1px 2px rgba(0, 0, 0, 0.10), 0 0 0 0.5px rgba(0, 0, 0, 0.05);

  /* Concentric Radii */
  --r-sheet: 14px;
  --r-group: 12px;
  --r-nav: 8px;
  --r-control: 7px;
  --r-seg-track: 8px;
  --r-seg-thumb: 6px;  /* 8px - 2px pad = 6px */
  --r-menu: 10px;
  --r-menu-item: 6px;  /* 10px - 4px pad = 6px */

  /* GPU-Only Motion Grammar */
  --ease-meso: cubic-bezier(0.2, 0.7, 0.2, 1);
  --ease-out-quart: cubic-bezier(0.25, 1, 0.5, 1);
  --ease-out-quint: cubic-bezier(0.22, 1, 0.36, 1);
  --ease-out-expo: cubic-bezier(0.16, 1, 0.3, 1);
  --dur-micro: 120ms;
  --dur-fast: 150ms;
  --dur-base: 200ms;
  --dur-view: 220ms;
}

:root[data-theme="dark"] {
  color-scheme: dark;

  --p-chrome: #252627;
  --p-canvas: #1c1c1e;
  --p-card: rgba(255, 255, 255, 0.05);
  --p-text: #f2f2f2;
  --p-text-2: #a1a1a6;
  --p-text-3: #6e6e73;
  --p-line: rgba(255, 255, 255, 0.10);
  --p-field: rgba(255, 255, 255, 0.06);
  --p-picked: rgba(255, 255, 255, 0.10);
  --p-accent: #3d8bff;
  --p-accent-soft: #1d2a40;
  --p-green: #4cc36a;
  --p-red: #ff6369;
  --p-gold: #e8b341;
  --p-purple: #bf5af2;

  --meso-shell: var(--p-chrome);
  --meso-sheet: var(--p-canvas);
  --meso-group: var(--p-card);
  --meso-bento: rgba(255, 255, 255, 0.04);
  --meso-nav-active: var(--p-picked);
  --meso-nav-hover: rgba(255, 255, 255, 0.06);
  --meso-control: var(--p-field);
  --meso-control-hover: rgba(255, 255, 255, 0.10);
  --meso-seg-track: var(--p-field);
  --meso-seg-thumb: #3c3c40;
  --meso-divider: var(--p-line);
  --meso-switch-off: rgba(255, 255, 255, 0.16);
  --meso-sheet-shadow: 0 2px 12px rgba(0, 0, 0, 0.36), 0 0 0 0.5px rgba(255, 255, 255, 0.10);
  --meso-bento-shadow: 0 2px 8px rgba(0, 0, 0, 0.24), 0 0 0 0.5px rgba(255, 255, 255, 0.10);
  --meso-menu-shadow: 0 12px 34px rgba(0, 0, 0, 0.60), 0 0 0 0.5px rgba(255, 255, 255, 0.12);
  --meso-thumb-shadow: 0 1px 3px rgba(0, 0, 0, 0.44), inset 0 1px 0 rgba(255, 255, 255, 0.09);
}
```

---

## 4. Native macOS Controls & Concentric Math

| Control | Dimensions | Visual Craft | Motion Rule |
|---|---|---|---|
| **Meso Settings Group Card** | `rounded-[12px]`, `bg-[var(--meso-group)]` | Borderless tonal block; `46–50px` rows separated by `mx-4` `1px` `--meso-divider` hairlines; `13px` title + `11.5px` `--meso-muted` subtitle | Static tonal surface (zero hover shadow repaint) |
| **Apple Switch (`MacSwitch`)** | `36 × 20 px`, knob `16 × 16 px` | Off: `--meso-switch-off`; On: `--apple-blue` (`#007AFF` / `#0A84FF`); white knob with crisp soft shadow | `transform: translate3d(16px, 0, 0)` (`160ms --ease-glide`) + subtle `:active` thumb stretch (`scaleX(1.12)`) |
| **Apple Pop-Up Select (`MacSelect`)** | `28 px` tall, `rounded-[7px]` | Compact right-aligned `--meso-control` (`#EBEBED` / `#2C2C2E`) pill with **`⌃⌄` double-chevron**; menu `rounded-[10px]`, `p-1` (`4px`), items `rounded-[6px]` (`10 = 6 + 4`) | Origin-aware (`data-side="bottom|top"`), `scale(0.96) + translate3d(0, ±4px, 0)` (`150ms --ease-glide`) |
| **Segmented Pill** | `28 px` tall, `rounded-[8px]`, `p-[2px]` | Track `--meso-seg-track`, thumb `rounded-[6px]` (`8 = 6 + 2`), `--meso-seg-thumb` + `--meso-thumb-shadow` | GPU `translate3d(calc(var(--seg-index) * 100%), 0, 0)` (`200ms --ease-out-quint`), constant `font-weight: 500` (zero weight shift!) |
| **Secondary Pill Button** | `28 px` tall, `rounded-[7px]` | `--meso-control` fill, `--meso-ink` `12.5px` `font-medium`, zero harsh border | `:active { transform: scale(0.97); }` (`120ms --ease-out-quart`) |
| **Hero CNC AU05 Hardware** | `96×308px` (Home) / `98×316px` (Studio) | Brushed anodized aluminum (`18px` radius), chamfered specular bevel, 6 acoustic grille slots, pinhole breathing LED, machined `70px` rotary dial, concentric `52×52px` sculpted keycaps (`keywell 10px = keycap 8px + 2px`, `keycap 8px = dish 4px + 4px`) | Tactile `translate3d(0, 2px, 0) scale(0.965)` (`110ms`), composited `240ms` ripple, continuous `rotate()` dial inertia |

---

## 5. Views & Zero-Surprise Product Logic

1. **`首页` (`HomeView.vue`)**:
   - Centered time-aware greeting (`早上好` / `下午好` / `晚上好`) with soft SF icon.
   - Centered Hero vertical CNC AU05 showcase + `AU05 Vibe Key` + native battery glyph (`87%` / `模拟模式` / `未连接`); clicking navigates to `设备 › AU05 Vibe Key`.
   - Clean Apple Bento widgets (`rounded-[14px]`, `--meso-bento`, `--meso-bento-shadow`):
     - Active AI App card (`Antigravity · 状态` + `自动跟随` `#007AFF` toggle).
     - **今日点按** wide card: bold `tabular-nums` total + 24-slot `#007AFF` hourly bar chart.
     - 2-column bottom row: **语音输入** (`#AF52DE` 24-slot bar chart) + **电池 / 连接** (animated `#34C759` SVG circular ring).
2. **`设备 › AU05 Vibe Key` (`DeviceStudioView.vue`)**:
   - Clean Layer segmented pill (`助手` | `切换` | `工作区`) + `恢复默认`.
   - Left: Interactive CNC AU05 (`98×316px`) + floating virtual preview capsule underneath (**100% virtual preview on click/hold/scroll — ZERO OS actions!**). Clicking K1/K2/K3/Knob selects it smoothly.
   - Right: Borderless Meso `#F6F6F7` grouped rows editing the selected control (Key 1 PTT / Key 2 / Key 3 / Knob) + one quiet explicit `实机测试` row at the bottom.
3. **`场景配方` (`RecipesView.vue`)**: Layer 1/2/3 presets + visual Smart Context flow (`等待审批 → 批准/拒绝`, `运行中 → 停止`, `空闲 → 发送/新建`).
4. **`使用统计` (`StatsView.vue`)**: Daily counters + clean human-readable Activity Log (`清空` pill).
5. **`AI 应用 › <App>` (`AppProfileView.vue`)**: Dedicated Meso grouped page for the selected AI app (`锁定此应用` switch, 1-click `状态同步 Hook` switch, shortcut map, edit/delete for custom apps, and an explicit optional `前往窗口` button — NEVER triggered by clicking the sidebar!).
6. **`设置` (`SettingsView.vue`)**: Sub-pages `通用` (`关闭时隐藏程序坞图标`, `切层浮层提示`, `外观模式: 自动/浅色/深色`, `窗口样式: 素白/玻璃/通透`, `减少动效`), `语音输入`, `设备`, `AI 集成`, `权限`, `数据`, `关于` (`v0.3.0`).

---

## 6. Motion & Craft Guardrails (Non-Negotiable)

- **ZERO `transition-all` / `transition: all`**, **ZERO `box-shadow` transitions**, **ZERO layout property animations**, **ZERO `filter: blur(>4px)` animation loops**.
- **GPU-only**: `transform`, `opacity`, `clip-path` (plus `blur(2px)` only on `<=16px` icon morphs like `Copy → Check` & `✓ 已保存`).
- **Duration cap**: `120ms` micro press (`scale(0.97)`), `150ms` popovers/morphs, `200ms` segmented glide & knob rotation, `<= 220ms` view transitions (`out-in` leave `<= 75ms` + enter `<= 155ms`).
- **Reduced motion**: Both `@media (prefers-reduced-motion: reduce)` and `:root[data-reduced-motion="true"]` enforce `animation: none !important; transition-duration: 0.01ms !important;`.
- **Typography**: `-webkit-font-smoothing: antialiased`, `tabular-nums` on every counter/percentage/latency, constant `font-weight` across tab selection (zero horizontal jitter).
