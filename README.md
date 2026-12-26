<div align="center">

<img src="./assets/icon.png" alt="Keymote" width="92" />

# Keymote

**用 Ulanzi AU05 Vibe Key 硬件旋钮与三键，丝滑掌控你的所有 AI 编程助手。**

纯 Go（`CGO_ENABLED=0`）原生 macOS 菜单栏控制中心，直连 AU05 硬件 HID 协议，无需安装 Ulanzi Studio。

[![CI](https://github.com/Bistutu/keymote/actions/workflows/ci.yml/badge.svg)](https://github.com/Bistutu/keymote/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Bistutu/keymote?include_prereleases&label=Release)](https://github.com/Bistutu/keymote/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-10B981.svg)](./LICENSE)
[![Go Pure](https://img.shields.io/badge/Go-CGO__ENABLED%3D0-00ADD8?logo=go&logoColor=white)](./go.mod)
[![macOS](https://img.shields.io/badge/macOS-Apple%20Silicon%20%26%20Intel-111827?logo=apple&logoColor=white)](https://github.com/Bistutu/keymote/releases)

[功能特性](#功能特性) · [安装下载](#下载与安装) · [豆包按住说话](#豆包语音按住说话-ptt) · [支持的 AI 应用](#支持的-ai-应用与自定义扩展) · [本地开发](#本地开发与构建) · [English](./README_EN.md)

</div>

---

## 界面预览（`v0.4.0` Meso 原生 macOS 风格）

采用极简 **5 项侧边栏 + 双栏悬浮圆角卡片** 架构，支持 **等比例缩放 (`780×550`–`1080×760`, 默认 `880×620`)**、**自动 / 浅色 / 深色** 外观、**素白 / 玻璃 / 通透** 原生窗口材质、「关闭时隐藏程序坞图标」，以及 **可交互 macOS 辅助功能动效引导**（一键解决重装后 TCC 签名失效）：

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/images/home-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="./docs/images/home-light.png" />
    <img src="./docs/images/home-light.png" alt="Keymote v0.4.0 首页 Bento 概览" width="880" />
  </picture>
</p>

<details>
<summary>展开查看首页概览、AU05 按键与旋钮、AI 应用中心与通用设置截图</summary>

<table>
  <tr>
    <td><img src="./docs/images/home-light.png" alt="首页 Bento 概览（浅色模式）" /></td>
    <td><img src="./docs/images/deck-dark.png" alt="AU05 按键与旋钮配置 + 豆包 PTT（深色模式）" /></td>
  </tr>
  <tr>
    <td><img src="./docs/images/targets-light.png" alt="AI 应用中心（搜索、筛选、一键生效与自定义快捷键）" /></td>
    <td><img src="./docs/images/settings-light.png" alt="设置 › 通用（全局前景模式、窗口样式与程序坞开关）" /></td>
  </tr>
</table>

</details>

---

## 功能特性

- **纯 Go 直连 AU05 硬件 HID（真实 100% 电量 + 防 WorkBuddy 弹窗）**
  - 通过 `purego` 直接调用 macOS `IOKit.framework` 精准打开 AU05 Vendor Interface 3（`VID 0xFFF1` / `PID 0x00DD` / `Usage Page 0xFFFC` / Report `0x55`），可选独占抑制 WorkBuddy 定制版 Interface 2 离线弹窗（未授输入监控时优雅降级，退出/休眠同步释放）。
  - 准确解析真实硬件 `OpBattery` 帧（毫伏电压 `4.12V` + 精确百分比 `100%`）与固件版本（如 `1.4.6`），完整实现 **零分配 (`0 allocs/op`)** 32 轮 TEA/ECB 加解密、全 4 键/旋钮短按/双击/长按矩阵（PTT 首键按下保持 `0ms` 延迟）、待机唤醒自动重武装 `Software Online`、macOS 休眠/唤醒与退出同步归还 `Software Offline`，以及内置 **虚拟模拟器**。
- **默认「全局前景模式」+ 豆包语音按住说话 (PTT)**
  - 默认 `autoJumpOnKey: false`：未主动按旋钮跳转时，**Key 1 豆包右 Option 语音**与**旋钮滚动**直接作用于当前前台任意应用（Chrome / 微信 / 备忘录 / Codex / Antigravity），绝不抢焦点；**Key 2 / Key 3** 在前台为已启用 AI 应用时执行专属快捷键，在普通应用内回退为通用 `Return / Escape`；**短按旋钮**专职「一键显示 / 切回目标 AI 应用」。
  - 自动 3 层聚焦聊天输入框（`0ms` 直通 → 原生聚焦快捷键 → 缓存式 `AXUIElement` 底部输入框定位），支持可选自动切豆包输入法与松开自动回车发送。
- **10 款主流 AI 编程助手开箱即用 + 点击录制快捷键 + 按应用启停**
  - 内置并实机校对 **Antigravity**（`⌥↑`/`⌥↓` 切会话）、**Codex**（`com.openai.codex`/`com.openai.chat`、`⌘⌥[`/`]`、`⌘⌥B`）、**WorkBuddy**（AU05 联名版原生支持，`com.tencent.workbuddy.mac`、`⌘D` 语音、`⌘N`/`⌘[`/`⌘]`/`⌘K`/`⌘B`/`⌘⇧B`）、**T3 Code**（`⌃Tab`/`⌘⇧A`）、**Cursor**（`⌘[`/`]`、`⌘.`、`⌘⇧L`）、**Claude Desktop**、**Claude Code (CLI)**、**Windsurf**、**Zed**、**OpenCode**。
  - 每个应用均可独立开关「在此应用中生效」、点击任意快捷键胶囊现场录制自定义组合键（一键恢复默认），并支持零代码自定义 Profile 与配置导出/导入。
- **Meso 原生 macOS 界面、动效权限引导与 100×–18,000× 极致性能**
  - 极简 5 项侧边栏（`首页` / `按键与旋钮` / `AI 应用` / `场景配方` / `使用统计`）、原生 **素白 / 玻璃 / 通透** 材质、等比例窗口锁定、`shallowRef` 零深度响应式开销，以及可交互 **macOS 辅助功能动效引导**（演示重装后 `−` 移除旧记录再 `+` 重新添加，授权后自动 1s 检测转绿）。
  - 全链路事件驱动与零分配热路径（Apple M1 Pro `darwin/arm64` 实测）：

  | 基准项 | 优化前 | `v0.4.0` 实测 | 提升倍数 |
  | :--- | ---: | ---: | :--- |
  | `BroadcastHiddenWindowSkip`（托盘静默） | `371 µs / 283 KB / 1,237 allocs` | **`20.7 ns / 0 B / 0 allocs`** | **17,953×，零分配** |
  | `BroadcastDirtyCheckSkip`（无变化跳过） | `371 µs / 283 KB / 1,237 allocs` | **`20.9 ns / 0 B / 0 allocs`** | **17,747×，零分配** |
  | `FrontmostAppCached`（`NSWorkspace` 事件） | `3,455 ns / 1,864 B / 48 allocs` | **`4.03 ns / 0 B / 0 allocs`** | **858×，零分配** |
  | `GetSnapshot`（状态快照构建） | `261 µs / 173 KB / 1,057 allocs` | **`5.84 µs / 12.8 KB / 46 allocs`** | **44.7×，23× 降分配** |
  | `GlobalForegroundPTTAndScroll`（全局热路径） | `100–650 ms` *(含抢焦点)* | **`555 ns`** *(实机 `<1ms`)* | **>100×，0 抢焦点** |

---

## 下载与安装

### 1. 从 GitHub Releases 下载

前往 [Releases 页面](https://github.com/Bistutu/keymote/releases) 下载对应芯片架构的安装包：

| Mac 芯片架构 | 推荐安装包 | 备选压缩包 |
| :--- | :--- | :--- |
| **Apple Silicon (M1 / M2 / M3 / M4)** | `Keymote-<version>-darwin-arm64.dmg` | `Keymote-<version>-darwin-arm64.zip` |
| **Intel Mac (x86_64)** | `Keymote-<version>-darwin-amd64.dmg` | `Keymote-<version>-darwin-amd64.zip` |

将 **Keymote.app** 拖入 `/Applications`（应用程序）即可。

### 2. macOS 首次打开提示处理（Ad-hoc 签名说明）

开源社区版默认使用 ad-hoc 签名（未经过 Apple 公证）。若首次双击提示「已损坏」或「无法验证开发者」，请运行一次以下命令移除隔离属性后再打开：

```bash
xattr -cr "/Applications/Keymote.app"
```

### 3. 授予 macOS 系统权限

- **辅助功能（Accessibility，推荐开启）**：用于发送快捷键、豆包右 Option 按住/松开事件、旋钮平滑滚动以及 `AXUIElement` 自动聚焦聊天输入框。打开应用后可直接点击顶部横幅「立即授权」或「打开系统设置」。
- **输入监控（Input Monitoring，按需）**：Keymote 仅打开 Vendor HID Interface 3，如系统提示输入监控权限，在「状态与权限」页点击跳转授予即可。

> **隐私说明**：未授予辅助功能权限时，AU05 硬件连接、Hooks 实时状态监控、窗口聚焦与自定义 CLI/HTTP 动作仍可正常工作。详见 [SECURITY.md](./SECURITY.md)。

---

## 豆包语音按住说话 (PTT)

1. 在 **豆包输入法** 设置中将语音快捷键保持为 **右 Option**（或任意你喜欢的快捷键）。
2. 在 Keymote **Deck 总览** 选中 **K1 按住说话 (豆包)**，可按需调整：
   - **触发热键**：默认 `右 Option (right_opt)`，支持 `左 Option`、`右 Command`、`Fn / Globe` 或自定义组合键。
   - **自动聚焦聊天输入框**：默认开启（Tier 0 已在输入框 `0ms` 直通 → Tier 1 应用快捷键 → Tier 2 Electron `AXUIElement` 定位底部输入区）。
   - **松开后自动回车发送**：可选开启并调节延迟（默认 `260ms`）。
   - **按下时自动切到豆包输入法**：可选开启（通过 Carbon `TISSelectInputSource` 自动激活 `com.bytedance.inputmethod.doubaoime` 及其拼音子模式）。
3. 按住 AU05 Key 1 说话，松开即自动上屏；切换层、断连、超时（默认 60s）或退出应用均会自动释放修饰键，杜绝卡键。

---

## 支持的 AI 应用与自定义扩展

| 应用 | Bundle ID / 识别方式 | 状态信号来源 | 特色能力 |
| :--- | :--- | :--- | :--- |
| **Antigravity** | `com.google.antigravity` | Global Hooks (`~/.gemini/config/hooks.json`) + Transcript JSONL | 原生语音 `⌃M`、审批 `⌥↩`、打断 `⌘.`/`Esc`、AX 自动聚焦 |
| **Codex** | `com.openai.codex` (`ChatGPT.app`) | Global Hooks (`~/.codex/hooks.json`) + Rollout JSONL + 可选 Bridge | 兼容内置 `codex-cli`、审批/发送/打断、AX 自动聚焦 |
| **WorkBuddy** | `com.tencent.workbuddy.mac` | 进程识别 / 手动 Webhook `/v1/hook/workbuddy` | AU05 联名版原生支持（自动抑制离线弹窗）、内置语音 `⌘D`、会话 `⌘N`/`⌘[`/`⌘]`、搜索 `⌘K`、侧栏 `⌘B`、产物 `⌘⇧B` |
| **Claude Desktop** | `com.anthropic.claudefordesktop` | Code Tab 共享 `~/.claude/settings.json` Hooks | 覆盖 Chat / Code Tab / Cowork |
| **T3 Code** | `com.t3tools.t3code` | 只读 SQLite (`~/.t3/userdata/statev2.sqlite`) + `:3773` | 内置听写 `⌘⇧D`、线程切换 `⌘⇧[`/`⌘⇧]`、Diff `⌘D` |
| **Claude Code (CLI)** | `claude` 进程 + 终端宿主 | 原生异步 HTTP Hooks (`~/.claude/settings.json`) | 仅在 `claude` 实际运行时激活，绝不误劫持空闲 iTerm2 |
| **Cursor** | `com.todesktop.230313mzl4w4u92` | `~/.cursor/hooks.json` | Composer `⌘I`、聚焦对话 `⌘L`、一键接收 `⌘↩`/拒绝 `⌘⌫` |
| **Windsurf** | `com.codeium.windsurf` | 手动 Webhook `/v1/hook/windsurf` / 进程识别 | Cascade `⌘L`、提交 `⌘↩`、拒绝 `⌘⌫` |
| **Zed** | `dev.zed.Zed` | 进程 / 前景识别 | Agent Panel `⌃⇧A`、Diff Review `⌃⇧R` |
| **OpenCode** | `opencode` 进程 / `:4096` | 本地 HTTP API (`127.0.0.1:4096`) | 终端 & 后台服务双模式 |
| **自定义应用** | 任意 Bundle ID / 进程名 | 本地 Webhook `/v1/hook/<id>` / HTTP 轮询 | UI 零代码创建，支持快捷键 / AppleScript / CLI / HTTP / 组合动作 |

---

## 默认 3 层键位布局

| 层级 | Key 1（上） | Key 2（中） | Key 3（下） | 旋钮（旋转 / 按下 / 长按） |
| :--- | :--- | :--- | :--- | :--- |
| **Layer 1 · 助手** | **按住说话（豆包 PTT）** | 智能确认（审批批准 / 否则发送） · 长按聚焦 | 智能取消（审批拒绝 / 生成打断 / 空闲新建） · 长按新建 | 上下滚动 / 聚焦目标 / 切换下一层 |
| **Layer 2 · 切换** | 聚焦 Antigravity · 长按锁定 | 聚焦 Codex · 长按锁定 | 快捷会话切换 `⌘K` · 长按切换自动跟随 | 切换上/下目标 / 确认 / 切换下一层 |
| **Layer 3 · 工作区** | 切换侧边栏 `⌘B` · 长按 Diff | 切换终端 `⌘J` · 长按切换模式 | 命令面板 `⌘⇧P` · 长按新建对话 | 上下滚动 / 聚焦目标 / 返回 Layer 1 |

---

## 系统架构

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

## 本地开发与构建

### 环境要求

- **Go**: `1.27.3+`（`go.mod` 指定 `toolchain go1.27.5`，全程 `CGO_ENABLED=0`）
- **Node.js**: `22+` 与 `npm`
- **macOS**: `13.0+`（Apple Silicon 或 Intel）

### 常用命令

```bash
# 1. 安装前端依赖
npm --prefix frontend ci

# 2. 启动实时开发模式
make dev

# 3. 运行静态检查、前端单元测试与 Go 全量测试（CGO_ENABLED=0）
make test

# 4. 运行端到端浏览器回归测试（真实 Go 后端 + Vite + Headless Chrome）
make test-e2e

# 5. 同时构建 arm64 与 amd64 的 .app / .zip / .dmg 与 SHA256SUMS.txt（输出至 dist/）
make package-macos

# 6. 只读硬件诊断工具（安全读取 AU05 固件、电量与配置，支持 --json，绝不写入）
CGO_ENABLED=0 go run ./cmd/au05-probe --json

# 7. 本机 macOS 权限、探测耗时 (µs)、AI 目标与豆包输入法诊断
CGO_ENABLED=0 go run ./cmd/real-check
```

CI/CD 流水线默认在 `ubuntu-latest` 运行完整测试金字塔（前端单测/构建、MyGo 绑定校验、跨平台 `go vet` / `go test` / 基准测试与 E2E 回归，`ci.yml`），并在 `macos-15-intel` 一键打包签名 `darwin/arm64` 与 `darwin/amd64` 的 `.dmg` / `.zip` / `SHA256SUMS.txt` 发布至 GitHub Releases（`release.yml`）。更多目录规范与新增 AI 目标指南请参阅 [CONTRIBUTING.md](./CONTRIBUTING.md)。

---

## 致谢

感谢以下优秀的开源项目与社区研究，让 Keymote 得以纯 Go、零依赖运行在 macOS 上：

- [`egoist/mygo`](https://github.com/egoist/mygo) — 轻量级纯 Go 跨平台桌面框架
- [`ebitengine/purego`](https://github.com/ebitengine/purego) — 无需 CGO 调用 macOS 原生系统框架（IOKit / CoreGraphics / ApplicationServices / Carbon）
- [`MrCroxx/olanzi`](https://github.com/MrCroxx/olanzi) 与 [`elliclee/ulanzi-au05-keys`](https://github.com/elliclee/ulanzi-au05-keys) — AU05 Vendor HID 协议与 TEA 帧结构研究
- [`UlanziTechnology`](https://github.com/UlanziTechnology) — Ulanzi 硬件与生态参考

## 许可证

本项目基于 [MIT License](./LICENSE) 开源。
