import type {
  ActivityEntry,
  DeviceInfo,
  HookStatus,
  KeymapPresetInfo,
  LayerConfig,
  StudioState,
  TargetSummary,
} from "../types/studio";

export const BUILTIN_KEYMAP_PRESETS: KeymapPresetInfo[] = [
  {
    id: "classic_three_layer",
    name: "经典默认",
    description: "保留原有三层经典布局（活跃 Agent / 应用与会话切换 / 工作区效率），长按旋钮切换层",
    summary: "默认三层：活跃 Agent · 应用与会话切换 · 工作区效率",
    category: "classic",
    builtin: true,
    layerCount: 3,
    isDefault: true,
  },
  {
    id: "k3_mode_switch",
    name: "K3 切模式 · 三档",
    description: "旋钮按压显隐切回应用，K1 按住说话，K2 单击发送/双击取消，K3 循环切换旋钮模式（对话滚动 ⇄ 会话切换 ⇄ 应用切换）",
    summary: "旋钮切应用 · K1 语音 · K2 发送/双击取消 · K3 切旋钮模式（3档）",
    category: "mode-switch",
    builtin: true,
    layerCount: 3,
  },
  {
    id: "k3_dual_mode",
    name: "K3 双模极简",
    description: "仅保留「对话滚动 ⇄ 会话切换」两档模式，按一下 K3 切上下会话，再按一下切回滚屏",
    summary: "旋钮切应用 · K1 语音 · K2 发送/双击取消 · K3 一键滚屏 ⇄ 会话",
    category: "mode-switch",
    builtin: true,
    layerCount: 2,
  },
  {
    id: "vibe_coding_review",
    name: "代码审查 · 审批流",
    description: "面向高频代码审查与工具审批：K2 一键批准/双击拒绝，K3 快捷开关 Diff 与终端，旋钮可切会话",
    summary: "K1 语音 · K2 批准/双击拒绝 · K3 Diff/双击终端 · 2档审查与面板",
    category: "review",
    builtin: true,
    layerCount: 2,
  },
  {
    id: "voice_dictation_first",
    name: "语音优先 · 轻对话",
    description: "以语音口述与连续对话为主：K1 豆包语音，K2 发送/双击取消/长按听写，K3 直接切换上下会话",
    summary: "K1 豆包语音 · K2 发送/双击取消/长按听写 · K3 切上下会话（2档）",
    category: "voice",
    builtin: true,
    layerCount: 2,
  },
  {
    id: "multi_agent_commander",
    name: "多 AI 指挥台",
    description: "并行操控多个 AI 编程助手：默认旋转直接切换 AI 应用，一键切入滚屏阅读模式",
    summary: "旋钮直接切 AI 应用 · K1 语音 · K2 发送/双击取消 · K3 切滚屏/双击快切",
    category: "multi-agent",
    builtin: true,
    layerCount: 2,
  },
];

// 构建默认三档「K3 切模式」键位层（对话滚动 ⇄ 会话切换 ⇄ 应用切换）
function createK3ModeSwitchLayers(): LayerConfig[] {
  // Step 1: 依次定义对话滚动、会话切换与应用切换三档旋钮模式层
  return [
    {
      index: 0,
      id: "scroll-mode",
      name: "对话滚动",
      subtitle: "旋转旋钮上下滚屏浏览对话；按 K3 切换为上下会话，K1 语音，K2 单击发送 / 双击取消",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "发送 / 确认", mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "new_chat" },
        { label: "切换模式", mode: "tap_hold", short: "next_layer", double: "prev_layer", long: "new_chat" },
      ],
      knob: {
        cw: "scroll_down",
        ccw: "scroll_up",
        press: "focus",
        doublePress: "next_session",
        longPress: "next_layer",
      },
    },
    {
      index: 1,
      id: "session-mode",
      name: "会话切换",
      subtitle: "旋转旋钮切换上/下会话；再按 K3 切换应用模式，旋钮按压显隐切回应用",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "发送 / 确认", mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "new_chat" },
        { label: "切换模式", mode: "tap_hold", short: "next_layer", double: "prev_layer", long: "new_chat" },
      ],
      knob: {
        cw: "next_session",
        ccw: "prev_session",
        press: "focus",
        doublePress: "quick_switcher",
        longPress: "next_layer",
      },
    },
    {
      index: 2,
      id: "app-mode",
      name: "应用切换",
      subtitle: "旋转旋钮切换目标 AI 应用；再按 K3 回到对话滚动，长按 K3 切换自动跟随 / 锁定",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "发送 / 确认", mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "new_chat" },
        { label: "切换模式", mode: "tap_hold", short: "next_layer", double: "prev_layer", long: "toggle_follow_mode" },
      ],
      knob: {
        cw: "cycle_target",
        ccw: "prev_target",
        press: "focus",
        doublePress: "toggle_follow_mode",
        longPress: "next_layer",
      },
    },
  ];
}

// 构建「经典三层」历史键位方案
function createClassicThreeLayerLayers(): LayerConfig[] {
  // Step 1: 依次定义助手层、应用切换层与工作区效率层的经典映射
  return [
    {
      index: 0,
      id: "active-agent",
      name: "活跃 Agent",
      subtitle: "自动跟随当前或锁定的 AI 编程助手，一键语音、审批确认、打断与滚动",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "确认 / 发送", mode: "tap_hold", short: "smart_confirm", double: "none", long: "focus" },
        { label: "取消 / 新建", mode: "tap_hold", short: "smart_cancel", double: "none", long: "new_chat" },
      ],
      knob: {
        cw: "scroll_down",
        ccw: "scroll_up",
        press: "focus",
        doublePress: "next_session",
        longPress: "next_layer",
      },
    },
    {
      index: 1,
      id: "app-switcher",
      name: "应用与会话切换",
      subtitle: "快速切换或锁定 Antigravity / Codex 等 AI 目标，旋转切换目标或会话",
      keys: [
        { label: "Antigravity", mode: "tap_hold", short: "focus", double: "none", long: "lock_target", targetOverride: "antigravity" },
        { label: "Codex", mode: "tap_hold", short: "focus", double: "none", long: "lock_target", targetOverride: "codex" },
        { label: "快捷切换", mode: "tap_hold", short: "quick_switcher", double: "none", long: "toggle_follow_mode" },
      ],
      knob: {
        cw: "cycle_target",
        ccw: "prev_target",
        press: "smart_confirm",
        doublePress: "toggle_follow_mode",
        longPress: "next_layer",
      },
    },
    {
      index: 2,
      id: "workspace",
      name: "工作区效率",
      subtitle: "控制侧边栏、终端、命令面板与 Diff 视图",
      keys: [
        { label: "侧边栏", mode: "tap_hold", short: "toggle_sidebar", double: "none", long: "toggle_diff" },
        { label: "终端", mode: "tap_hold", short: "toggle_terminal", double: "none", long: "toggle_mode" },
        { label: "命令面板", mode: "tap_hold", short: "command_palette", double: "none", long: "new_chat" },
      ],
      knob: {
        cw: "scroll_down",
        ccw: "scroll_up",
        press: "focus",
        doublePress: "quick_switcher",
        longPress: "next_layer",
      },
    },
  ];
}

// 构建「代码审查 · 审批流」两档键位层（审查审批 ⇄ 面板与会话）
function createVibeCodingReviewLayers(): LayerConfig[] {
  // Step 1: 组装代码 Diff 审查与终端/会话面板两档图层
  return [
    {
      index: 0,
      id: "review-approval",
      name: "审查审批",
      subtitle: "旋转滚屏浏览改动，旋钮按压切应用、双击 Diff；K2 单击批准发送/双击拒绝取消；K3 开关 Diff/双击终端",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "批准 / 发送", mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "toggle_mode" },
        { label: "Diff / 终端", mode: "tap_hold", short: "toggle_diff", double: "toggle_terminal", long: "new_chat" },
      ],
      knob: { cw: "scroll_down", ccw: "scroll_up", press: "focus", doublePress: "toggle_diff", longPress: "next_layer" },
    },
    {
      index: 1,
      id: "review-workspace",
      name: "面板与会话",
      subtitle: "旋转切换上/下会话，旋钮按压切应用；K2 开关侧边栏；K3 切回审查审批、双击命令面板",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "侧边栏", mode: "tap_hold", short: "toggle_sidebar", double: "toggle_terminal", long: "toggle_diff" },
        { label: "切回审查", mode: "tap_hold", short: "next_layer", double: "command_palette", long: "new_chat" },
      ],
      knob: { cw: "next_session", ccw: "prev_session", press: "focus", doublePress: "quick_switcher", longPress: "next_layer" },
    },
  ];
}

// 构建「语音优先 · 轻对话」两档键位层（语音对话 ⇄ 切换助手）
function createVoiceDictationFirstLayers(): LayerConfig[] {
  // Step 1: 组装突出豆包语音、听写兜底与上下会话切换的两档图层
  return [
    {
      index: 0,
      id: "voice-chat",
      name: "语音对话",
      subtitle: "旋转滚屏浏览回答，旋钮按压切应用、双击新建；K1 豆包语音，K2 发送/双击取消/长按系统听写，K3 切下/上会话",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "发送 / 听写", mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "dictation" },
        { label: "上下会话", mode: "tap_hold", short: "next_session", double: "prev_session", long: "next_layer" },
      ],
      knob: { cw: "scroll_down", ccw: "scroll_up", press: "focus", doublePress: "new_chat", longPress: "next_layer" },
    },
    {
      index: 1,
      id: "voice-switcher",
      name: "切换助手",
      subtitle: "旋转切换 AI 助手，旋钮按压切应用、双击跟随锁定；K1 语音，K2 发送/双击取消，K3 切回语音对话",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "发送 / 确认", mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "dictation" },
        { label: "切回语音", mode: "tap_hold", short: "next_layer", double: "prev_layer", long: "toggle_follow_mode" },
      ],
      knob: { cw: "cycle_target", ccw: "prev_target", press: "focus", doublePress: "toggle_follow_mode", longPress: "next_layer" },
    },
  ];
}

// 构建「多 AI 指挥台」两档键位层（多助手调度 ⇄ 对话滚屏）
function createMultiAgentCommanderLayers(): LayerConfig[] {
  // Step 1: 组装默认旋转切 AI 应用、按 K3 一键切入对话滚屏的两档图层
  return [
    {
      index: 0,
      id: "agent-dispatch",
      name: "多助手调度",
      subtitle: "旋转直接切换 AI 应用，旋钮按压切应用、双击跟随锁定；K2 单击发送批准/双击取消拒绝；K3 切模式/双击快切",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "发送 / 批准", mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "new_chat" },
        { label: "切模式 / 快切", mode: "tap_hold", short: "next_layer", double: "quick_switcher", long: "command_palette" },
      ],
      knob: { cw: "cycle_target", ccw: "prev_target", press: "focus", doublePress: "toggle_follow_mode", longPress: "next_layer" },
    },
    {
      index: 1,
      id: "agent-scroll",
      name: "对话滚屏",
      subtitle: "旋转滚屏浏览当前助手对话，旋钮按压切应用、双击下个会话；K3 切回多助手调度",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "发送 / 确认", mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "new_chat" },
        { label: "切回调度", mode: "tap_hold", short: "next_layer", double: "prev_layer", long: "new_chat" },
      ],
      knob: { cw: "scroll_down", ccw: "scroll_up", press: "focus", doublePress: "next_session", longPress: "next_layer" },
    },
  ];
}

// 按内置预设标识符生成对应的键位层配置切片
export function createPresetLayers(presetId: string): LayerConfig[] {
  // Step 1: 按 6 套内置预设 ID 分发对应图层构建器，未知标识回退经典默认
  if (presetId === "k3_mode_switch") return createK3ModeSwitchLayers();
  if (presetId === "k3_dual_mode") {
    const dual = createK3ModeSwitchLayers().slice(0, 2);
    dual[1].subtitle = "旋转旋钮切换上/下会话；再按一下 K3 回到对话滚动，K1 语音，K2 单击发送 / 双击取消";
    return dual;
  }
  if (presetId === "vibe_coding_review") return createVibeCodingReviewLayers();
  if (presetId === "voice_dictation_first") return createVoiceDictationFirstLayers();
  if (presetId === "multi_agent_commander") return createMultiAgentCommanderLayers();
  return createClassicThreeLayerLayers();
}

// 创建默认 3 层 AU05 按键与旋钮配置（保留原经典三层默认）
export function createDefaultLayers(): LayerConfig[] {
  return createClassicThreeLayerLayers();
}

// 构建 Antigravity 与 Codex 两个主力 Agent 的模拟配置
function buildCoreAgentMockTargets(nowIso: string): TargetSummary[] {
  // Step 1: 组装 Antigravity 与 Codex 的默认匹配规则与已校验快捷键
  return [
    {
      id: "antigravity",
      name: "Antigravity",
      kind: "builtin",
      accentColor: "#6366f1",
      bundleIds: ["com.google.antigravity"],
      processNames: ["Antigravity"],
      enabled: true,
      running: true,
      status: "running",
      statusDetail: "正在生成 Go IOKit 驱动单元测试",
      statusSource: "hook",
      updatedAt: nowIso,
      capabilities: { hooks: true, localApi: false, builtinDictation: true, nativeApprove: true },
      actions: {
        focus: { type: "activate" },
        voice_toggle: { type: "shortcut", keys: ["ctrl", "m"] },
        send: { type: "shortcut", keys: ["return"] },
        approve: { type: "shortcut", keys: ["opt", "return"] },
        reject: { type: "shortcut", keys: ["escape"] },
        stop: { type: "shortcut", keys: ["escape"] },
        new_chat: { type: "shortcut", keys: ["cmd", "n"] },
        prev_session: { type: "shortcut", keys: ["opt", "up"] },
        next_session: { type: "shortcut", keys: ["opt", "down"] },
        quick_switcher: { type: "shortcut", keys: ["cmd", "k"] },
        toggle_mode: { type: "shortcut", keys: ["shift", "tab"] },
      },
    },
    {
      id: "codex",
      name: "Codex",
      kind: "builtin",
      accentColor: "#10b981",
      bundleIds: ["com.openai.codex", "com.openai.chat"],
      processNames: ["ChatGPT", "codex"],
      enabled: true,
      running: true,
      status: "waiting_approval",
      statusDetail: "等待批准命令: npm run build",
      statusSource: "hook",
      updatedAt: nowIso,
      capabilities: { hooks: true, localApi: true, builtinDictation: true, nativeApprove: true },
      actions: {
        focus: { type: "activate" },
        voice_toggle: { type: "shortcut", keys: ["cmd", "shift", "d"] },
        send: { type: "shortcut", keys: ["return"] },
        approve: { type: "shortcut", keys: ["return"] },
        reject: { type: "shortcut", keys: ["escape"] },
        stop: { type: "shortcut", keys: ["escape"] },
        new_chat: { type: "shortcut", keys: ["cmd", "shift", "o"] },
        prev_session: { type: "shortcut", keys: ["cmd", "opt", "["] },
        next_session: { type: "shortcut", keys: ["cmd", "opt", "]"] },
        quick_switcher: { type: "shortcut", keys: ["cmd", "k"] },
        toggle_sidebar: { type: "shortcut", keys: ["cmd", "shift", "s"] },
        toggle_diff: { type: "shortcut", keys: ["cmd", "opt", "b"] },
      },
    },
  ];
}

// 构建 T3 Code 与 Claude 系列的模拟配置
function buildDesktopAndCLIMockTargets(nowIso: string): TargetSummary[] {
  // Step 1: 组装 T3 Code、Claude Desktop 与 Claude Code (CLI) 预设
  return [
    {
      id: "t3-code",
      name: "T3 Code",
      kind: "builtin",
      accentColor: "#a855f7",
      bundleIds: ["com.t3tools.t3code"],
      processNames: ["T3 Code (Beta)", "T3 Code"],
      enabled: true,
      running: true,
      status: "idle",
      statusDetail: "本地服务 127.0.0.1:3773 在线",
      statusSource: "sqlite",
      updatedAt: nowIso,
      capabilities: { hooks: true, localApi: true, builtinDictation: true, nativeApprove: true },
      actions: {
        focus: { type: "activate" },
        voice_toggle: { type: "shortcut", keys: ["cmd", "shift", "d"] },
        send: { type: "shortcut", keys: ["return"] },
        stop: { type: "shortcut", keys: ["escape"] },
        new_chat: { type: "shortcut", keys: ["cmd", "n"] },
        prev_session: { type: "shortcut", keys: ["ctrl", "shift", "tab"] },
        next_session: { type: "shortcut", keys: ["ctrl", "tab"] },
        toggle_mode: { type: "shortcut", keys: ["cmd", "shift", "a"] },
      },
    },
    {
      id: "claude-desktop",
      name: "Claude Desktop",
      kind: "builtin",
      accentColor: "#d97706",
      bundleIds: ["com.anthropic.claudefordesktop"],
      processNames: ["Claude"],
      enabled: true,
      running: false,
      status: "offline",
      statusDetail: "未检测到运行实例",
      statusSource: "process",
      updatedAt: nowIso,
      capabilities: { hooks: true, localApi: false, builtinDictation: true, nativeApprove: false },
      actions: {
        focus: { type: "activate" },
        new_chat: { type: "shortcut", keys: ["cmd", "shift", "o"] },
        send: { type: "shortcut", keys: ["return"] },
        stop: { type: "shortcut", keys: ["escape"] },
      },
    },
    {
      id: "claude-code",
      name: "Claude Code (CLI)",
      kind: "builtin",
      accentColor: "#f59e0b",
      bundleIds: ["com.googlecode.iterm2", "com.apple.Terminal", "com.mitchellh.ghostty"],
      processNames: ["claude"],
      enabled: true,
      running: false,
      status: "done",
      statusDetail: "上次任务已完成",
      statusSource: "hook",
      updatedAt: nowIso,
      capabilities: { hooks: true, localApi: false, builtinDictation: false, nativeApprove: true },
      actions: {
        focus: { type: "activate" },
        approve: { type: "shortcut", keys: ["return"] },
        reject: { type: "shortcut", keys: ["escape"] },
        stop: { type: "shortcut", keys: ["escape"] },
        toggle_mode: { type: "shortcut", keys: ["shift", "tab"] },
      },
    },
  ];
}

// 构建 Cursor 与 Windsurf 编辑器类 AI 应用的模拟配置
function buildIDEAgentMockTargets(nowIso: string): TargetSummary[] {
  // Step 1: 组装 Cursor 与 Windsurf 默认快捷键配置
  return [
    {
      id: "cursor",
      name: "Cursor",
      kind: "builtin",
      accentColor: "#06b6d4",
      bundleIds: ["com.todesktop.230313mzl4w4u92"],
      processNames: ["Cursor"],
      enabled: true,
      running: true,
      status: "idle",
      statusDetail: "Composer 待命",
      statusSource: "hook",
      updatedAt: nowIso,
      capabilities: { hooks: true, localApi: false, builtinDictation: false, nativeApprove: true },
      actions: {
        focus: { type: "activate" },
        approve: { type: "shortcut", keys: ["cmd", "return"] },
        reject: { type: "shortcut", keys: ["cmd", "backspace"] },
        stop: { type: "shortcut", keys: ["cmd", "shift", "backspace"] },
        new_chat: { type: "shortcut", keys: ["cmd", "shift", "l"] },
        prev_session: { type: "shortcut", keys: ["cmd", "["] },
        next_session: { type: "shortcut", keys: ["cmd", "]"] },
        toggle_mode: { type: "shortcut", keys: ["cmd", "."] },
      },
    },
    {
      id: "windsurf",
      name: "Windsurf",
      kind: "builtin",
      accentColor: "#14b8a6",
      bundleIds: ["com.codeium.windsurf"],
      processNames: ["Windsurf"],
      enabled: true,
      running: false,
      status: "offline",
      statusDetail: "未检测到运行实例",
      statusSource: "process",
      updatedAt: nowIso,
      capabilities: { hooks: true, localApi: false, builtinDictation: false, nativeApprove: true },
      actions: {
        focus: { type: "activate" },
        send: { type: "shortcut", keys: ["return"] },
        reject: { type: "shortcut", keys: ["cmd", "backspace"] },
        stop: { type: "shortcut", keys: ["escape"] },
        new_chat: { type: "shortcut", keys: ["cmd", "shift", "l"] },
      },
    },
  ];
}

// 构建 Zed 与 OpenCode 两个轻量 AI 工具的模拟配置
function buildLightweightMockTargets(nowIso: string): TargetSummary[] {
  // Step 1: 组装 Zed 与 OpenCode 预设条目
  return [
    {
      id: "zed",
      name: "Zed",
      kind: "builtin",
      accentColor: "#3b82f6",
      bundleIds: ["dev.zed.Zed"],
      processNames: ["zed", "Zed"],
      enabled: true,
      running: false,
      status: "offline",
      statusDetail: "未检测到运行实例",
      statusSource: "process",
      updatedAt: nowIso,
      capabilities: { hooks: false, localApi: false, builtinDictation: false, nativeApprove: false },
      actions: {
        focus: { type: "activate" },
        new_chat: { type: "shortcut", keys: ["ctrl", "n"] },
        send: { type: "shortcut", keys: ["cmd", "return"] },
        stop: { type: "shortcut", keys: ["escape"] },
      },
    },
    {
      id: "opencode",
      name: "OpenCode",
      kind: "builtin",
      accentColor: "#ec4899",
      bundleIds: ["com.googlecode.iterm2", "com.apple.Terminal"],
      processNames: ["opencode"],
      enabled: true,
      running: false,
      status: "offline",
      statusDetail: "127.0.0.1:4096 未监听",
      statusSource: "api",
      updatedAt: nowIso,
      capabilities: { hooks: false, localApi: true, builtinDictation: false, nativeApprove: true },
      actions: {
        focus: { type: "activate" },
        send: { type: "shortcut", keys: ["return"] },
        stop: { type: "shortcut", keys: ["escape"] },
      },
    },
  ];
}

// 构建腾讯 WorkBuddy（AU05 联名版原生支持）的模拟配置
function buildWorkBuddyMockTarget(nowIso: string): TargetSummary {
  // Step 1: 组装 WorkBuddy 实机核验的匹配规则与默认快捷键
  return {
    id: "workbuddy",
    name: "WorkBuddy",
    kind: "builtin",
    accentColor: "#2563EB",
    bundleIds: ["com.tencent.workbuddy.mac"],
    processNames: ["WorkBuddy"],
    enabled: true,
    running: true,
    status: "idle",
    statusDetail: "WorkBuddy 待命",
    statusSource: "process",
    updatedAt: nowIso,
    capabilities: { hooks: false, localApi: false, builtinDictation: true, nativeApprove: false },
    actions: {
      focus: { type: "activate" },
      voice_toggle: { type: "shortcut", keys: ["cmd", "d"] },
      dictation: { type: "dictation" },
      send: { type: "shortcut", keys: ["return"] },
      approve: { type: "shortcut", keys: ["return"] },
      reject: { type: "shortcut", keys: ["escape"] },
      stop: { type: "shortcut", keys: ["escape"] },
      new_chat: { type: "shortcut", keys: ["cmd", "n"] },
      prev_session: { type: "shortcut", keys: ["cmd", "["] },
      next_session: { type: "shortcut", keys: ["cmd", "]"] },
      quick_switcher: { type: "shortcut", keys: ["cmd", "k"] },
      toggle_sidebar: { type: "shortcut", keys: ["cmd", "b"] },
      toggle_diff: { type: "shortcut", keys: ["cmd", "shift", "b"] },
    },
  };
}

// 创建内置 10 个 AI 应用的完整默认目标列表
export function createDefaultTargets(nowIso: string): TargetSummary[] {
  return [
    ...buildCoreAgentMockTargets(nowIso),
    buildWorkBuddyMockTarget(nowIso),
    ...buildDesktopAndCLIMockTargets(nowIso),
    ...buildIDEAgentMockTargets(nowIso),
    ...buildLightweightMockTargets(nowIso),
  ];
}

// 构建模拟设备初始遥测与参数状态
function buildDefaultMockDevice(): DeviceInfo {
  // Step 1: 返回虚拟 AU05 设备的完整连接状态与手感默认值
  return {
    transportMode: "virtual",
    connected: true,
    bodyOnline: true,
    vid: "0xFFF1",
    pid: "0x00DD",
    product: "Ulanzi AU05 Vibe Key",
    firmwareVersion: "1.4.6",
    hardwareVersion: "rev-A",
    serialNumber: "AU05-SIM-2026",
    batteryLevel: 87,
    batteryVoltageMv: 4117,
    charging: false,
    interface2Seized: true,
    connectionHint: "虚拟模拟器已就绪",
    settings: {
      standbySec: 300,
      sleepSec: 3600,
      micNoiseReduction: 1,
      ledMode: "working",
      ledBrightness: 75,
      longPressMs: 450,
      doublePressMs: 260,
      scrollStep: 3,
      naturalScroll: false,
    },
    pressedControls: [],
  };
}

// 构建内置支持的一键状态同步 Hook 初始列表
function buildDefaultMockHooks(nowIso: string): HookStatus[] {
  // Step 1: 返回 4 个内置支持 Hook 的应用状态项
  return [
    {
      targetId: "antigravity",
      name: "Antigravity",
      configPath: "~/.gemini/config/hooks.json",
      installed: true,
      supported: true,
      note: "监听 SessionStart / PreToolUse / PostToolUse / Stop 实时推送状态",
      lastEventAt: nowIso,
    },
    {
      targetId: "codex",
      name: "Codex",
      configPath: "~/.codex/hooks.json",
      installed: false,
      supported: true,
      note: "安装后需在 Codex 内执行一次 /hooks 信任确认；另自动监听 rollout-*.jsonl",
    },
    {
      targetId: "claude-code",
      name: "Claude Code (CLI)",
      configPath: "~/.claude/settings.json",
      installed: true,
      supported: true,
      note: "原生 async HTTP Hook，零延迟同步 running / waiting_approval / done",
      lastEventAt: nowIso,
    },
    {
      targetId: "cursor",
      name: "Cursor",
      configPath: "~/.cursor/hooks.json",
      installed: false,
      supported: true,
      note: "通过 beforeSubmitPrompt / preToolUse / stop 同步 Agent 执行状态",
    },
  ];
}

// 构建独立前端开发模式下的示例近期活动列表
function buildInitialMockActivities(nowDate: Date): ActivityEntry[] {
  // Step 1: 构造当日相对时间点，避免演示时间越界到未来
  const curH = nowDate.getHours();
  const todayAt = (hour: number, min: number) => {
    const d = new Date(nowDate);
    d.setHours(Math.min(hour, curH), min, 0, 0);
    return d.toISOString();
  };

  // Step 2: 返回覆盖 PTT、Hook 与按键短按的示例活动
  return [
    {
      id: "act-init-3",
      timestamp: todayAt(curH, 12),
      source: "simulator",
      control: "key1",
      gesture: "ptt_stop",
      layerIndex: 0,
      targetId: "antigravity",
      targetName: "Antigravity",
      actionId: "push_to_talk",
      actionLabel: "按住说话 (豆包 PTT)",
      ok: true,
      message: "按住说话结束 (right_opt · 1240ms)",
    },
    {
      id: "act-init-2",
      timestamp: todayAt(curH, 8),
      source: "hook",
      control: "Hook",
      gesture: "PreToolUse",
      layerIndex: 0,
      targetId: "codex",
      targetName: "Codex",
      actionId: "approve",
      actionLabel: "状态更新: 等待审批",
      ok: true,
      message: "等待批准命令: npm run build",
    },
    {
      id: "act-init-1",
      timestamp: todayAt(Math.max(0, curH - 1), 40),
      source: "simulator",
      control: "Key 2",
      gesture: "短按",
      layerIndex: 0,
      targetId: "antigravity",
      targetName: "Antigravity",
      actionId: "send",
      actionLabel: "发送消息",
      ok: true,
      message: "已发送消息到 Antigravity",
    },
  ];
}

// 构建独立预览模式下的 24 小时初始演示统计分布
function buildInitialMockUsageStats(nowDate: Date): StudioState["usageStats"] {
  // Step 1: 按当前小时生成平滑的当日演示计数
  const mockHourly = new Array<number>(24).fill(0);
  const curH = nowDate.getHours();
  if (curH >= 9) mockHourly[9] = 4;
  if (curH >= 10) mockHourly[10] = 7;
  if (curH >= 11) mockHourly[11] = 3;
  if (curH >= 14) mockHourly[14] = 8;
  if (curH >= 15) mockHourly[15] = 5;
  mockHourly[curH] = Math.max(mockHourly[curH], 6);

  // Step 2: 汇总今日点击、语音与历史累计计数
  const totalToday = mockHourly.reduce((acc, n) => acc + n, 0);
  const y = nowDate.getFullYear();
  const m = String(nowDate.getMonth() + 1).padStart(2, "0");
  const d = String(nowDate.getDate()).padStart(2, "0");
  return {
    todayDate: `${y}-${m}-${d}`,
    todayTaps: totalToday,
    todayVoice: Math.max(2, Math.round(totalToday * 0.35)),
    totalActions: totalToday + 14,
    hourlyActivity: mockHourly,
  };
}

// 创建独立 Vite 预览与单元测试使用的完整初始状态快照
export function createInitialMockState(): StudioState {
  // Step 1: 组装当前时间戳与默认子模块状态
  const nowDate = new Date();
  const now = nowDate.toISOString();

  // Step 2: 返回完整 StudioState 快照
  return {
    revision: 1,
    appName: "Keymote",
    appVersion: "0.5.3",
    goVersion: "go1.27.5 (standalone mock)",
    platform: "darwin",
    arch: "arm64",
    theme: "system",
    windowStyle: "solid",
    hideDockOnClose: false,
    reducedMotion: false,
    showHud: true,
    onboardingDismissed: false,
    routingMode: "auto_follow",
    autoJumpOnKey: false,
    activeTargetId: "antigravity",
    frontmostBundleId: "com.google.antigravity",
    frontmostAppName: "Antigravity",
    activeLayer: 0,
    keymapPreset: "classic_three_layer",
    keymapPresets: BUILTIN_KEYMAP_PRESETS,
    hookServerUrl: "http://127.0.0.1:17865",
    hookServerRunning: true,
    ptt: {
      enabled: true,
      triggerKeys: ["right_opt"],
      autoFocusInput: true,
      autoSendOnRelease: false,
      autoSendDelayMs: 260,
      switchInputSource: false,
      inputSourceId: "com.bytedance.inputmethod.doubaoime",
      maxHoldSec: 60,
    },
    pttActive: false,
    permissions: {
      accessibility: false,
      inputMonitoring: true,
      details: "辅助功能尚未授权：按键快捷键与滚轮将显示引导提示，应用聚焦与 Hook 状态监控仍可正常工作。",
    },
    device: buildDefaultMockDevice(),
    layers: createDefaultLayers(),
    targets: createDefaultTargets(now),
    hooks: buildDefaultMockHooks(now),
    activities: buildInitialMockActivities(nowDate),
    usageStats: buildInitialMockUsageStats(nowDate),
    updatedAt: now,
  };
}
