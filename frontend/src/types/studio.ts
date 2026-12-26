export type AgentStatus =
  | "offline"
  | "idle"
  | "running"
  | "waiting_approval"
  | "done"
  | "error";

export type ThemeMode = "system" | "light" | "dark";

export type WindowStyle = "solid" | "glass" | "translucent";

export type RoutingMode = "auto_follow" | "locked";

export type KeyMode = "tap_hold" | "push_to_talk";

export type KeymapPresetID =
  | "classic_three_layer"
  | "k3_mode_switch"
  | "k3_dual_mode"
  | "vibe_coding_review"
  | "voice_dictation_first"
  | "multi_agent_commander"
  | "custom";

export interface KeymapPresetInfo {
  id: string;
  name: string;
  description: string;
  summary: string;
  category: string;
  builtin: boolean;
  layerCount: number;
  isDefault?: boolean;
}

export interface SaveKeymapPresetRequest {
  id?: string;
  name: string;
  description?: string;
  layers?: LayerConfig[];
}

export type ActionID =
  | "focus"
  | "focus_input"
  | "push_to_talk"
  | "voice_toggle"
  | "dictation"
  | "send"
  | "stop"
  | "approve"
  | "reject"
  | "new_chat"
  | "prev_session"
  | "next_session"
  | "scroll_up"
  | "scroll_down"
  | "quick_switcher"
  | "toggle_sidebar"
  | "toggle_terminal"
  | "command_palette"
  | "toggle_mode"
  | "toggle_diff"
  | "smart_confirm"
  | "smart_cancel"
  | "cycle_target"
  | "prev_target"
  | "lock_target"
  | "toggle_follow_mode"
  | "next_layer"
  | "prev_layer"
  | "custom";

export type ControlIndex = 0 | 1 | 2 | 3 | 4 | 5;
export type GestureKind = "short_press" | "double_press" | "long_press" | "rotate_cw" | "rotate_ccw";

export type TransportMode = "auto" | "hardware" | "virtual";
export type LEDMode = "working" | "always_on" | "always_off";

export type ActionSpecType =
  | "activate"
  | "shortcut"
  | "scroll"
  | "applescript"
  | "cli"
  | "http"
  | "url"
  | "dictation"
  | "sequence";

export interface ActionSpec {
  type: ActionSpecType;
  keys?: string[];
  script?: string;
  command?: string;
  args?: string[];
  method?: string;
  url?: string;
  headers?: Record<string, string>;
  body?: string;
  deltaY?: number;
  targetId?: string;
  delayMs?: number;
  steps?: ActionSpec[];
}

export interface KeySlotConfig {
  label: string;
  mode?: KeyMode;
  short: ActionID;
  double?: ActionID | "" | "none";
  doubleTarget?: string;
  long: ActionID;
  targetOverride?: string;
}

export interface PTTConfig {
  enabled: boolean;
  triggerKeys: string[];
  autoFocusInput: boolean;
  autoSendOnRelease: boolean;
  autoSendDelayMs: number;
  switchInputSource: boolean;
  inputSourceId: string;
  maxHoldSec: number;
}

export interface KnobConfig {
  cw: ActionID;
  ccw: ActionID;
  press: ActionID;
  doublePress?: ActionID | "" | "none";
  longPress: ActionID;
}

export interface LayerConfig {
  index: number;
  id?: string;
  name: string;
  subtitle: string;
  keys: [KeySlotConfig, KeySlotConfig, KeySlotConfig];
  knob: KnobConfig;
}

export interface AdapterCaps {
  hooks: boolean;
  localApi: boolean;
  builtinDictation: boolean;
  nativeApprove: boolean;
  customEditable?: boolean;
}

export interface TargetSummary {
  id: string;
  name: string;
  kind: "builtin" | "custom";
  accentColor: string;
  bundleIds: string[];
  processNames: string[];
  enabled: boolean;
  running: boolean;
  status: AgentStatus;
  statusDetail: string;
  statusSource: string;
  updatedAt: string;
  capabilities: AdapterCaps;
  actions: Partial<Record<ActionID, ActionSpec>>;
  overriddenActions?: ActionID[];
}

export interface CustomProfileInput {
  id?: string;
  name: string;
  accentColor: string;
  bundleIds: string[];
  processNames: string[];
  actions: Partial<Record<ActionID, ActionSpec>>;
}

export interface PermissionStatus {
  accessibility: boolean;
  inputMonitoring: boolean;
  details?: string;
}

export interface HookStatus {
  targetId: string;
  name: string;
  configPath: string;
  installed: boolean;
  supported: boolean;
  note: string;
  lastEventAt?: string;
}

export interface HardwareSettings {
  standbySec: number;
  sleepSec: number;
  micNoiseReduction: number; // 0 = off, 1 = low, 2 = standard
  ledMode: LEDMode;
  ledBrightness: number; // 0..100
  longPressMs?: number;
  doublePressMs?: number;
  scrollStep?: number;
  naturalScroll?: boolean;
}

export interface DeviceInfo {
  transportMode: TransportMode;
  connected: boolean;
  bodyOnline: boolean;
  vid: string;
  pid: string;
  product: string;
  firmwareVersion: string;
  hardwareVersion: string;
  serialNumber: string;
  batteryLevel: number; // -1 when unknown/disconnected
  batteryVoltageMv?: number;
  charging: boolean;
  interface2Seized?: boolean;
  connectionHint?: string;
  settings: HardwareSettings;
  pressedControls: ControlIndex[];
}

export interface ActivityEntry {
  id: string;
  timestamp: string;
  source: "hardware" | "simulator" | "ui" | "hook";
  control: string;
  gesture: string;
  layerIndex: number;
  targetId: string;
  targetName: string;
  actionId: ActionID;
  actionLabel: string;
  ok: boolean;
  message: string;
}

export type KeyTone = "neutral" | "accent" | "success" | "warning" | "danger";

export interface KeyPreview {
  label: string;
  sublabel?: string;
  actionId: ActionID;
  tone: KeyTone;
}

export type SelfCheckStatus = "pass" | "warn" | "fail";

export interface SelfCheckItem {
  id: string;
  label: string;
  status: SelfCheckStatus;
  detail: string;
}

export interface SelfCheckReport {
  checkedAt: string;
  frontmostLatencyUs: number;
  runningLatencyUs: number;
  items: SelfCheckItem[];
}

export interface UsageStats {
  todayDate?: string;
  todayTaps: number;
  todayVoice: number;
  totalActions: number;
  hourlyActivity: number[];
}

export interface StudioState {
  revision?: number;
  appName: string;
  appVersion: string;
  goVersion: string;
  platform: string;
  arch: string;
  theme: ThemeMode;
  windowStyle?: WindowStyle;
  hideDockOnClose?: boolean;
  reducedMotion: boolean;
  showHud: boolean;
  onboardingDismissed: boolean;
  routingMode: RoutingMode;
  autoJumpOnKey?: boolean;
  activeTargetId: string;
  frontmostBundleId: string;
  frontmostAppName: string;
  activeLayer: number;
  keymapPreset?: string;
  keymapPresets?: KeymapPresetInfo[];
  hookServerUrl: string;
  hookServerRunning: boolean;
  ptt: PTTConfig;
  pttActive: boolean;
  keyPreviews?: KeyPreview[];
  permissions: PermissionStatus;
  device: DeviceInfo;
  layers: LayerConfig[];
  targets: TargetSummary[];
  hooks: HookStatus[];
  activities: ActivityEntry[];
  usageStats?: UsageStats;
  updatedAt: string;
}

export interface ActionCatalogItem {
  id: ActionID;
  label: string;
  shortLabel: string;
  category: "智能" | "对话" | "导航" | "工作区" | "设备";
  description: string;
}

export const ACTION_CATALOG: ActionCatalogItem[] = [
  { id: "push_to_talk", label: "按住说话 (PTT 豆包)", shortLabel: "按住说话", category: "对话", description: "按住触发豆包语音输入法，松开自动停止上屏" },
  { id: "focus_input", label: "自动聚焦输入框", shortLabel: "聚焦输入框", category: "导航", description: "3 层渐进定位聊天输入框 (AX 焦点/原生快捷键/Electron AX)" },
  { id: "voice_toggle", label: "语音输入开关", shortLabel: "语音输入", category: "对话", description: "切换目标应用原生语音听写或语音模式" },
  { id: "dictation", label: "系统听写 (macOS)", shortLabel: "系统听写", category: "对话", description: "触发 macOS 全局听写作为通用兜底" },
  { id: "smart_confirm", label: "智能确认 / 发送", shortLabel: "确认/发送", category: "智能", description: "等待审批时批准，否则发送当前输入" },
  { id: "smart_cancel", label: "智能拒绝 / 停止 / 取消", shortLabel: "取消/停止", category: "智能", description: "审批中拒绝，运行中或空闲时停止/取消 (Esc)" },
  { id: "approve", label: "批准工具/权限", shortLabel: "批准", category: "对话", description: "批准当前 Agent 的待确认操作" },
  { id: "reject", label: "拒绝工具/权限", shortLabel: "拒绝", category: "对话", description: "拒绝当前待确认操作" },
  { id: "send", label: "发送消息", shortLabel: "发送", category: "对话", description: "提交当前提示词 (Return)" },
  { id: "stop", label: "停止生成", shortLabel: "停止", category: "对话", description: "中断正在进行的 Agent 输出" },
  { id: "new_chat", label: "新建会话", shortLabel: "新建会话", category: "对话", description: "在当前目标应用中创建新的对话线程" },
  { id: "focus", label: "显示 / 切回目标应用", shortLabel: "显示 / 切回", category: "导航", description: "按一下显示目标应用窗口，已在前台时再按一下切回上一个应用" },
  { id: "quick_switcher", label: "快速切换会话", shortLabel: "会话切换", category: "导航", description: "打开目标应用会话/命令搜索面板 (⌘K)" },
  { id: "prev_session", label: "上一个会话", shortLabel: "上一会话", category: "导航", description: "切换到前一个对话或线程" },
  { id: "next_session", label: "下一个会话", shortLabel: "下一会话", category: "导航", description: "切换到下一个对话或线程" },
  { id: "scroll_up", label: "向上滚动对话", shortLabel: "上滚", category: "导航", description: "平滑向上滚动聊天/代码视图" },
  { id: "scroll_down", label: "向下滚动对话", shortLabel: "下滚", category: "导航", description: "平滑向下滚动聊天/代码视图" },
  { id: "toggle_sidebar", label: "切换侧边栏", shortLabel: "侧边栏", category: "工作区", description: "展开或折叠侧边栏 (⌘B)" },
  { id: "toggle_terminal", label: "切换终端", shortLabel: "终端", category: "工作区", description: "显示或隐藏集成终端 (⌘J)" },
  { id: "command_palette", label: "命令面板", shortLabel: "命令面板", category: "工作区", description: "打开工作区命令面板 (⌘⇧P)" },
  { id: "toggle_mode", label: "切换 Agent 模式", shortLabel: "切换模式", category: "工作区", description: "在 Plan / Edit / Auto 等模式间切换" },
  { id: "toggle_diff", label: "查看变更 Diff", shortLabel: "Diff 视图", category: "工作区", description: "打开或关闭代码差异审查视图" },
  { id: "cycle_target", label: "切换下一个 AI 目标", shortLabel: "下个目标", category: "设备", description: "在已启用的 AI 应用之间顺向轮换" },
  { id: "prev_target", label: "切换上一个 AI 目标", shortLabel: "上个目标", category: "设备", description: "在已启用的 AI 应用之间逆向轮换" },
  { id: "lock_target", label: "锁定指定目标应用", shortLabel: "锁定目标", category: "设备", description: "将 AU05 锁定到当前或指定 AI 应用" },
  { id: "toggle_follow_mode", label: "切换自动跟随/锁定", shortLabel: "跟随/锁定", category: "设备", description: "在自动跟随前景应用与锁定目标间切换" },
  { id: "next_layer", label: "切换下一模式 / 层", shortLabel: "切换模式", category: "设备", description: "切换到 AU05 下一个旋钮模式或功能层" },
  { id: "prev_layer", label: "切换上一模式 / 层", shortLabel: "上一模式", category: "设备", description: "切换到 AU05 上一个旋钮模式或功能层" },
  { id: "custom", label: "自定义动作", shortLabel: "自定义", category: "设备", description: "执行目标配置中定义的 custom 扩展动作" },
];

export const ACTION_BY_ID: Record<ActionID, ActionCatalogItem> = Object.fromEntries(
  ACTION_CATALOG.map((item) => [item.id, item])
) as Record<ActionID, ActionCatalogItem>;

export const STATUS_META: Record<
  AgentStatus,
  { label: string; shortLabel: string; dotClass: string; badgeClass: string; glowColor: string }
> = {
  running: {
    label: "运行中",
    shortLabel: "运行中",
    dotClass: "status-dot-doing",
    badgeClass: "status-pill status-pill-doing",
    glowColor: "#e06d00",
  },
  waiting_approval: {
    label: "等待审批",
    shortLabel: "等待确认",
    dotClass: "status-dot-waiting",
    badgeClass: "status-pill status-pill-waiting",
    glowColor: "#d99a1e",
  },
  done: {
    label: "已完成",
    shortLabel: "已完成",
    dotClass: "status-dot-done",
    badgeClass: "status-pill status-pill-done",
    glowColor: "#1f9d46",
  },
  idle: {
    label: "空闲待命",
    shortLabel: "空闲",
    dotClass: "status-dot-todo",
    badgeClass: "status-pill status-pill-todo",
    glowColor: "#9e9e9e",
  },
  error: {
    label: "运行异常",
    shortLabel: "异常",
    dotClass: "status-dot-blocked",
    badgeClass: "status-pill status-pill-blocked",
    glowColor: "#e5484d",
  },
  offline: {
    label: "未运行",
    shortLabel: "未运行",
    dotClass: "status-dot-todo opacity-60",
    badgeClass: "status-pill status-pill-todo",
    glowColor: "#9e9e9e",
  },
};

// 根据 Agent 状态返回对应的中文标签与样式配置，未知状态安全回退为空闲
export function getStatusMeta(status?: string) {
  if (status && status in STATUS_META) {
    return STATUS_META[status as AgentStatus];
  }
  return STATUS_META.idle;
}
