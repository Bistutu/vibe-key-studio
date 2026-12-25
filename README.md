<div align="center">

<img src="./assets/icon.svg" alt="Vibe Key Studio" width="92" />

# Vibe Key Studio

**用 Ulanzi AU05 Vibe Key 硬件旋钮与三键，丝滑掌控你的所有 AI 编程助手。**

纯 Go（`CGO_ENABLED=0`）原生 macOS 菜单栏控制中心，直连 AU05 硬件 HID 协议，无需安装 Ulanzi Studio。

[![CI](https://github.com/Bistutu/vibe-key-studio/actions/workflows/ci.yml/badge.svg)](https://github.com/Bistutu/vibe-key-studio/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Bistutu/vibe-key-studio?include_prereleases&label=Release)](https://github.com/Bistutu/vibe-key-studio/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-10B981.svg)](./LICENSE)
[![Go Pure](https://img.shields.io/badge/Go-CGO__ENABLED%3D0-00ADD8?logo=go&logoColor=white)](./go.mod)
[![macOS](https://img.shields.io/badge/macOS-Apple%20Silicon%20%26%20Intel-111827?logo=apple&logoColor=white)](https://github.com/Bistutu/vibe-key-studio/releases)

[功能特性](#功能特性) · [安装下载](#下载与安装) · [豆包按住说话](#豆包语音按住说话-ptt) · [支持的 AI 应用](#支持的-ai-应用与自定义扩展) · [本地开发](#本地开发与构建) · [English](./README_EN.md)

</div>

---

## 界面预览（`v0.3.0` Meso 原生 macOS 风格）

采用双栏悬浮圆角卡片架构，支持 **自动 / 浅色 / 深色** 外观、**素白 / 玻璃 / 通透** 原生窗口材质与「关闭时隐藏程序坞图标」，默认 `880×620`（最小 `760×540`）零滚动紧凑呈现：

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/images/home-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="./docs/images/home-light.png" />
    <img src="./docs/images/home-light.png" alt="Vibe Key Studio v0.3.0 首页 Bento 概览" width="880" />
  </picture>
</p>

<details>
<summary>展开查看首页概览、AU05 设备配置、AI 应用详情与通用设置截图</summary>

<table>
  <tr>
    <td><img src="./docs/images/home-light.png" alt="首页 Bento 概览（浅色模式）" /></td>
    <td><img src="./docs/images/deck-dark.png" alt="AU05 Vibe Key 设备配置与豆包 PTT（深色模式）" /></td>
  </tr>
  <tr>
    <td><img src="./docs/images/targets-light.png" alt="AI 应用专属配置页（Codex 路由、Hook 与快捷键）" /></td>
    <td><img src="./docs/images/settings-light.png" alt="设置 › 通用（窗口样式、外观模式与程序坞开关）" /></td>
  </tr>
</table>

</details>

---

## 功能特性

- **纯 Go 直连 AU05 硬件 HID（零 Ulanzi Studio 依赖）**
  - 通过 `purego` 直接调用 macOS `IOKit.framework` 精准打开 AU05 Vendor Interface 3（`VID 0xFFF1` / `PID 0x00DD` / `Usage Page 0xFFFC` / Report `0x55`），不与系统键盘驱动抢占 Interface 2。
  - 完整实现 **零分配 (`0 allocs/op`)** 32 轮 TEA/ECB 加解密、机械轴 `20ms` 防抖（PTT 首键按下保持 `0ms` 延迟）、`Software Online` 接管、1 Hz 心跳保活、macOS **休眠/唤醒与退出同步归还 `Software Offline`**、防 App Nap 保护，以及内置 **虚拟模拟器**。
- **豆包语音输入法「按住说话 (PTT)」+ 3 层自动聚焦输入框**
  - Layer 1 Key 1 默认即为 **按住说话（Push-to-Talk）**，默认触发 **右 Option (`right_opt`)**，自由可配为左 Option、右 Command、Fn/Globe 或任意自定义组合键。
  - 自动 3 层聚焦聊天输入框：已在输入框/终端 `0ms` 直通 → 应用原生聚焦快捷键 → Electron `AXUIElement`（`AXManualAccessibility`）智能定位底部编辑框；支持可选自动切到豆包输入法与松开自动回车发送，内置防卡键安全看门狗。
- **9 款主流 AI 编程助手开箱即用 + 零代码自定义扩展**
  - 内置 **Antigravity**、**Codex**、**Claude Desktop**、**T3 Code**、**Claude Code (CLI)**（支持 iTerm2 / Terminal / Ghostty / Warp / Tabby / Alacritty / WezTerm / Kitty，且严格要求 `claude` 进程运行）、**Cursor**、**Windsurf**、**Zed**、**OpenCode**。
  - 支持 **自动跟随前景 AI 应用**（切到 Finder / 浏览器 / Studio 自身时自动粘滞上次 AI 目标）或 **手动锁定 / 旋钮切换目标**。
  - 可在 UI 中一键添加任意应用（如 ChatGPT、Gemini、Qoder、DeepSeek Harness 等），并支持 **一键导出 / 导入配置快照**（含自定义 Profile 原子校验）。
- **动态情境键帽、本地 Hooks 实时状态与一键自检**
  - 内置仅监听本机回环 `127.0.0.1:17865` 的 Hook 接收器（fail-open 返回 `200 {}`，永不阻塞 Agent），提供 Antigravity、Codex、Claude Code、Cursor 一键安装（自动 `.bak` 备份、幂等无损合并）。
  - 虚拟与实体按键根据 Agent 状态实时切换：**等待审批**时动态高亮琥珀色 **「批准操作」** 与玫瑰红 **「拒绝操作」**，生成中显示 **「停止生成」**，空闲时为 **「发送消息 / 新建会话」**。
  - 内置 **3 步引导就绪卡片**、**系统一键自检**（权限 / 豆包输入法 / AI 应用 / Hook 服务 / 探测耗时 / AU05 硬件）、**一键恢复默认层**。
- **Meso 原生 macOS 界面、窗口材质与极致性能**
  - 支持 **自动 / 浅色 / 深色** 主题、**素白 / 玻璃 / 通透** 原生材质、`关闭时隐藏程序坞图标`、纯界面安全预览、GPU 微动效与 **减少动效 (`reducedMotion` / `prefers-reduced-motion`)** 开关。
  - 全链路消除热路径子进程 fork：实测（Apple M1 Pro，`CGO_ENABLED=0`）`FrontmostApp` **`~3.5 µs`**（较传统子进程提速 **>4,000×**）、9 目标批量 `PollOnce` **`~3–4 ms`**（热循环仅 **`10.5 µs`**）、T3 SQLite 缓存命中 **`~6.3 µs`**、AU05 TEA 编解码 **`0 B/op, 0 allocs/op`**，并通过 10,000 事件高压零泄漏压测。

---

## 下载与安装

### 1. 从 GitHub Releases 下载

前往 [Releases 页面](https://github.com/Bistutu/vibe-key-studio/releases) 下载对应芯片架构的安装包：

| Mac 芯片架构 | 推荐安装包 | 备选压缩包 |
| :--- | :--- | :--- |
| **Apple Silicon (M1 / M2 / M3 / M4)** | `Vibe-Key-Studio-<version>-darwin-arm64.dmg` | `Vibe-Key-Studio-<version>-darwin-arm64.zip` |
| **Intel Mac (x86_64)** | `Vibe-Key-Studio-<version>-darwin-amd64.dmg` | `Vibe-Key-Studio-<version>-darwin-amd64.zip` |

将 **Vibe Key Studio.app** 拖入 `/Applications`（应用程序）即可。

### 2. macOS 首次打开提示处理（Ad-hoc 签名说明）

开源社区版默认使用 ad-hoc 签名（未经过 Apple 公证）。若首次双击提示「已损坏」或「无法验证开发者」，请运行一次以下命令移除隔离属性后再打开：

```bash
xattr -cr "/Applications/Vibe Key Studio.app"
```

### 3. 授予 macOS 系统权限

- **辅助功能（Accessibility，推荐开启）**：用于发送快捷键、豆包右 Option 按住/松开事件、旋钮平滑滚动以及 `AXUIElement` 自动聚焦聊天输入框。打开应用后可直接点击顶部横幅「立即授权」或「打开系统设置」。
- **输入监控（Input Monitoring，按需）**：Vibe Key Studio 仅打开 Vendor HID Interface 3，如系统提示输入监控权限，在「状态与权限」页点击跳转授予即可。

> **隐私说明**：未授予辅助功能权限时，AU05 硬件连接、Hooks 实时状态监控、窗口聚焦与自定义 CLI/HTTP 动作仍可正常工作。详见 [SECURITY.md](./SECURITY.md)。

---

## 豆包语音按住说话 (PTT)

1. 在 **豆包输入法** 设置中将语音快捷键保持为 **右 Option**（或任意你喜欢的快捷键）。
2. 在 Vibe Key Studio **Deck 总览** 选中 **K1 按住说话 (豆包)**，可按需调整：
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
    CFG["~/.config/vibe-key-studio<br/>config.json + profiles/*.json"] <--> TGT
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

感谢以下优秀的开源项目与社区研究，让 Vibe Key Studio 得以纯 Go、零依赖运行在 macOS 上：

- [`egoist/mygo`](https://github.com/egoist/mygo) — 轻量级纯 Go 跨平台桌面框架
- [`ebitengine/purego`](https://github.com/ebitengine/purego) — 无需 CGO 调用 macOS 原生系统框架（IOKit / CoreGraphics / ApplicationServices / Carbon）
- [`MrCroxx/olanzi`](https://github.com/MrCroxx/olanzi) 与 [`elliclee/ulanzi-au05-keys`](https://github.com/elliclee/ulanzi-au05-keys) — AU05 Vendor HID 协议与 TEA 帧结构研究
- [`UlanziTechnology`](https://github.com/UlanziTechnology) — Ulanzi 硬件与生态参考

## 许可证

本项目基于 [MIT License](./LICENSE) 开源。
