import {
  ACTION_BY_ID,
  type ActivityEntry,
  type AgentStatus,
  type DeviceInfo,
  type KeyPreview,
  type KeySlotConfig,
  type LayerConfig,
  type PTTConfig,
  type UsageStats,
} from "../types/studio.ts";

const TRIGGER_LABELS: Record<string, string> = {
  right_opt: "右 Option",
  left_opt: "左 Option",
  right_cmd: "右 Cmd",
  left_cmd: "左 Cmd",
  right_ctrl: "右 Ctrl",
  left_ctrl: "左 Ctrl",
  right_shift: "右 Shift",
  left_shift: "左 Shift",
  fn: "Fn / Globe",
};

// 将语音触发键数组格式化为可读中文键名
export function formatTriggerKeys(keys?: string[]): string {
  const list = keys && keys.length > 0 ? keys : ["right_opt"];
  return list.map((k) => TRIGGER_LABELS[k] ?? k.toUpperCase()).join(" + ");
}

// 格式化设备详细连接状态与电量文案
export function formatDeviceStatusPill(device: DeviceInfo): string {
  // Step 1: 已连接时按模拟模式、休眠态与实机在线分别拼接文案
  if (device.connected) {
    if (device.transportMode === "virtual") {
      return device.batteryLevel >= 0 ? `模拟模式 · ${device.batteryLevel}%` : "模拟模式";
    }
    if (!device.bodyOnline) {
      return "休眠中 · 按任意键唤醒";
    }
    return device.batteryLevel >= 0 ? `实机在线 · ${device.batteryLevel}%` : "实机在线";
  }
  // Step 2: 未连接时优先返回后端提示语
  return device.connectionHint || "未连接";
}

// 格式化侧边栏紧凑电量/模式徽章文案
export function formatSidebarBattery(device: DeviceInfo): string {
  if (!device.connected) return "未连接";
  if (device.transportMode === "virtual") {
    return device.batteryLevel >= 0 ? `模拟 ${device.batteryLevel}%` : "模拟模式";
  }
  if (!device.bodyOnline) return "休眠中";
  return device.batteryLevel >= 0 ? `${device.batteryLevel}%` : "在线";
}

// 格式化顶栏/首页有界设备状态短标签，避免长文案被截断
export function formatCompactDeviceBadge(device: DeviceInfo): string {
  if (!device.connected) return "未连接";
  if (device.transportMode === "virtual") {
    return device.batteryLevel >= 0 ? `模拟 ${device.batteryLevel}%` : "模拟模式";
  }
  if (!device.bodyOnline) return "休眠中";
  return device.batteryLevel >= 0 ? `在线 ${device.batteryLevel}%` : "AU05 在线";
}

// 解析智能确认与智能取消按键在不同 Agent 状态下的动态预览文案
function resolveSmartKeyPreview(slot: KeySlotConfig, status: AgentStatus): KeyPreview | null {
  // Step 1: 处理智能确认（审批态 -> 批准，其余态 -> 发送，优先透出双击取消）
  const longHint = `长按 ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`;
  if (slot.short === "smart_confirm") {
    const hasDoubleCancel = slot.double === "smart_cancel";
    if (status === "waiting_approval") {
      return {
        label: "批准操作",
        sublabel: hasDoubleCancel ? "双击拒绝" : longHint,
        actionId: "approve",
        tone: "warning",
      };
    }
    return {
      label: "发送消息",
      sublabel: hasDoubleCancel ? "双击取消" : longHint,
      actionId: "send",
      tone: "accent",
    };
  }

  // Step 2: 处理智能取消（审批态 -> 拒绝，运行态 -> 停止，空闲态 -> 取消/停止）
  if (slot.short === "smart_cancel") {
    if (status === "waiting_approval") {
      return { label: "拒绝操作", sublabel: longHint, actionId: "reject", tone: "danger" };
    }
    if (status === "running") {
      return { label: "停止生成", sublabel: longHint, actionId: "stop", tone: "warning" };
    }
    return { label: "取消 / 停止", sublabel: longHint, actionId: "stop", tone: "neutral" };
  }

  return null;
}

// 解析单颗按键在当前上下文与 Agent 状态下的前端预览信息
export function resolveKeyPreviewClient(
  slot: KeySlotConfig,
  status: AgentStatus,
  ptt: PTTConfig,
  pttActive: boolean
): KeyPreview {
  // Step 1: 处理豆包按住说话模式（录音态与待机态）
  if (slot.mode === "push_to_talk") {
    if (pttActive) {
      return {
        label: "正在录音...",
        sublabel: "松开即上屏",
        actionId: "push_to_talk",
        tone: "success",
      };
    }
    return {
      label: slot.label || "按住说话",
      sublabel: `${formatTriggerKeys(ptt.triggerKeys)}${ptt.autoFocusInput ? " · 自动聚焦" : ""}`,
      actionId: "push_to_talk",
      tone: "accent",
    };
  }

  // Step 2: 优先交由智能确认/取消解析器处理上下文动态语义
  const smart = resolveSmartKeyPreview(slot, status);
  if (smart) return smart;

  // Step 3: 切模式按键优先展示清晰模式切换语义，其余普通动作回显目录短标签
  if (slot.short === "next_layer" || slot.short === "prev_layer") {
    const dblLabel =
      slot.double && slot.double !== "none"
        ? `双击 ${ACTION_BY_ID[slot.double]?.shortLabel ?? slot.double}`
        : `长按 ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`;
    return {
      label: slot.short === "next_layer" ? "切换模式" : "上一模式",
      sublabel: dblLabel,
      actionId: slot.short,
      tone: "neutral",
    };
  }

  return {
    label: ACTION_BY_ID[slot.short]?.shortLabel ?? slot.short,
    sublabel: `长按 ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`,
    actionId: slot.short,
    tone: "neutral",
  };
}

// 批量解析当前功能层 3 颗物理按键的预览数据
export function resolveLayerPreviews(
  layer: LayerConfig,
  status: AgentStatus,
  ptt: PTTConfig,
  pttActive: boolean
): KeyPreview[] {
  return layer.keys.map((slot) => resolveKeyPreviewClient(slot, status, ptt, pttActive));
}

// 判断是否需要显示首次使用就绪引导条
export function shouldShowReadinessStrip(state: {
  onboardingDismissed: boolean;
  permissions: { accessibility: boolean };
  device: { connected: boolean; transportMode: string };
}): boolean {
  if (state.onboardingDismissed) return false;
  const needsPerm = !state.permissions.accessibility;
  const needsDevice = !state.device.connected && state.device.transportMode !== "virtual";
  return needsPerm || needsDevice;
}

// 校验状态版本号单调性，防止过期的在途 RPC 覆盖更新的 SSE 快照
export function shouldApplyRevision(
  currentRevision?: number,
  nextRevision?: number
): boolean {
  if (typeof currentRevision !== "number" || typeof nextRevision !== "number") {
    return true;
  }
  return nextRevision >= currentRevision;
}

export interface HumanActivity {
  time: string;
  target: string;
  summary: string;
  controlTag: string;
  rawDetail: string;
}

const CONTROL_HUMAN: Record<string, string> = {
  key1: "K1",
  key2: "K2",
  key3: "K3",
  "Key 1": "K1",
  "Key 2": "K2",
  "Key 3": "K3",
  knob: "旋钮",
  knob_press: "旋钮",
  knob_cw: "旋钮",
  knob_ccw: "旋钮",
  "Knob Press": "旋钮",
  "Knob CW": "旋钮",
  "Knob CCW": "旋钮",
  Hook: "同步",
  hook: "同步",
};

// 将 ISO 时间戳格式化为本地 24 小时制“时:分”文本
function formatActivityTime(iso: string): string {
  // Step 1: 尝试按中文 24 小时制解析时间戳，失败时原样回退
  try {
    return new Date(iso).toLocaleTimeString("zh-CN", {
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
    });
  } catch {
    return iso;
  }
}

// 将后端活动记录转换为清晰的人类可读摘要，同时保留悬停诊断详情
export function formatHumanActivity(entry: ActivityEntry): HumanActivity {
  // Step 1: 提取时间、控件短标和完整技术详情（用于 tooltip）
  const time = formatActivityTime(entry.timestamp);
  const controlTag = CONTROL_HUMAN[entry.control] ?? "";
  const rawDetail = [
    entry.control && entry.gesture ? `${entry.control} · ${entry.gesture}` : entry.control || entry.gesture,
    entry.actionLabel,
    entry.message,
  ]
    .filter(Boolean)
    .join(" — ");

  const gesture = (entry.gesture || "").toLowerCase();
  const msg = entry.message || "";

  // Step 2: 专门格式化豆包按住说话的结束与开始事件
  if (gesture === "ptt_stop" || entry.actionLabel.includes("按住说话结束")) {
    const msMatch = msg.match(/(\d+)\s*ms/i);
    const dur = msMatch ? ` (${(Number(msMatch[1]) / 1000).toFixed(1)}s)` : "";
    const autoSent = msg.includes("自动回车") || msg.includes("自动发送") ? " · 已发送" : "";
    return {
      time,
      target: entry.targetName,
      summary: `按住说话${dur}${autoSent}`,
      controlTag: controlTag || "K1",
      rawDetail,
    };
  }

  if (gesture === "ptt_start" || entry.actionLabel.includes("按住说话开始")) {
    const focused = msg.includes("ax_focused") || msg.includes("聚焦") ? " · 已定位输入框" : "";
    return {
      time,
      target: entry.targetName,
      summary: `开始按住说话${focused}`,
      controlTag: controlTag || "K1",
      rawDetail,
    };
  }

  // Step 3: 清理括号内的技术后缀并在失败时附带人类可读原因
  const cleanLabel = (entry.actionLabel || ACTION_BY_ID[entry.actionId]?.label || entry.actionId)
    .replace(/\s*\([^)]*(?:PTT|macOS|豆包)[^)]*\)/gi, "")
    .trim();

  if (!entry.ok && msg) {
    return {
      time,
      target: entry.targetName,
      summary: `${cleanLabel} · ${msg}`,
      controlTag,
      rawDetail,
    };
  }

  return {
    time,
    target: entry.targetName,
    summary: cleanLabel,
    controlTag,
    rawDetail,
  };
}

// 生成 AU05 虚拟示意图点击/按住/旋转时的纯界面预览提示文案
export function formatVirtualPreview(opts: {
  kind:
    | "ptt_hold"
    | "ptt_release"
    | "key_short"
    | "key_double"
    | "key_long"
    | "knob_press"
    | "knob_double"
    | "knob_long"
    | "knob_cw"
    | "knob_ccw";
  label: string;
  targetName?: string;
  triggerKeys?: string[];
}): string {
  // Step 1: 规范目标应用展示名称，按手势类型映射预览提示
  const target = opts.targetName?.trim() || "当前目标";
  switch (opts.kind) {
    case "ptt_hold":
      return `预览 · 按住将触发豆包语音（${formatTriggerKeys(opts.triggerKeys)}）`;
    case "ptt_release":
      return `预览 · 松开即结束语音输入（仅界面预览）`;
    case "key_short":
      return `预览 · 短按将对 ${target} 执行「${opts.label}」`;
    case "key_double":
      return opts.label
        ? `预览 · 按两次将对 ${target} 执行「${opts.label}」`
        : "预览 · 按两次未启用";
    case "key_long":
      return `预览 · 长按将对 ${target} 执行「${opts.label}」`;
    case "knob_press":
      return `预览 · 按下旋钮将执行「${opts.label}」`;
    case "knob_double":
      return opts.label
        ? `预览 · 双击旋钮将对 ${target} 执行「${opts.label}」`
        : "预览 · 旋钮双击已关闭（单按零延迟）";
    case "knob_long":
      return `预览 · 长按旋钮将执行「${opts.label}」`;
    case "knob_cw":
      return `预览 · 顺时针旋转将执行「${opts.label}」`;
    case "knob_ccw":
      return `预览 · 逆时针旋转将执行「${opts.label}」`;
  }
}

export interface LayerSwitchHint {
  label: string;
  slot: "knob" | "key0" | "key1" | "key2" | null;
}

// 扫描当前层的切层绑定，生成直观的物理触发方式提示（优先匹配单按物理键，其次旋钮与长按/双击）
export function describeLayerSwitchHint(layer?: LayerConfig | null): LayerSwitchHint {
  // Step 1: 若层配置缺失则回退为菜单栏切换提示
  if (!layer) {
    return { label: "菜单栏切模式", slot: null };
  }

  // Step 2: 依次按 next_layer、prev_layer 检查 K1~K3 单按与旋钮/长按/双击切层绑定
  const targets: readonly ("next_layer" | "prev_layer")[] = ["next_layer", "prev_layer"];
  for (const targetAction of targets) {
    for (let idx = 0; idx < layer.keys.length; idx++) {
      const key = layer.keys[idx];
      if (!key || key.mode === "push_to_talk") continue;
      if (key.short === targetAction) {
        return { label: `按 K${idx + 1} 切模式`, slot: `key${idx}` as "key0" | "key1" | "key2" };
      }
    }

    const knob = layer.knob;
    if (knob.press === targetAction) return { label: "按一次旋钮切模式", slot: "knob" };
    if (knob.longPress === targetAction) return { label: "长按旋钮切模式", slot: "knob" };
    if (knob.doublePress === targetAction) return { label: "按两次旋钮切模式", slot: "knob" };
    if (knob.cw === targetAction || knob.ccw === targetAction) {
      return { label: "旋转旋钮切模式", slot: "knob" };
    }

    for (let idx = 0; idx < layer.keys.length; idx++) {
      const key = layer.keys[idx];
      if (!key || key.mode === "push_to_talk") continue;
      const slot = `key${idx}` as "key0" | "key1" | "key2";
      const keyName = `K${idx + 1}`;
      if (key.double === targetAction) return { label: `按两次 ${keyName} 切模式`, slot };
      if (key.long === targetAction) return { label: `长按 ${keyName} 切模式`, slot };
    }
  }

  return { label: "菜单栏切模式", slot: null };
}

const LEGACY_LAYER_SHORT_NAMES: Record<string, string> = {
  "active-agent": "助手",
  "app-switcher": "切换",
  workspace: "工作区",
};

// 提取简洁可读的功能层短名称，兼容 2 档、3 档新预设与经典三层旧命名
export function formatLayerShortName(layer?: LayerConfig | null, index = 0): string {
  // Step 1: 优先映射经典三层标识，再清理历史 Layer N 前缀并回退为序号名
  if (!layer) return `模式 ${index + 1}`;
  if (layer.id && layer.id in LEGACY_LAYER_SHORT_NAMES) {
    return LEGACY_LAYER_SHORT_NAMES[layer.id];
  }
  const cleaned = (layer.name || "").replace(/^Layer\s*\d+\s*[:：]\s*/i, "").trim();
  if (cleaned === "活跃 Agent") return "助手";
  if (cleaned === "应用与会话切换") return "切换";
  if (cleaned === "工作区效率") return "工作区";
  return cleaned || `模式 ${index + 1}`;
}

// 总结当前功能层旋钮左右旋转的核心用途短语（如“滚屏”“上下会话”“切应用”）
export function describeKnobRotaryMode(layer?: LayerConfig | null): string {
  // Step 1: 按旋钮正反转动作对匹配最直观的中文模式词
  if (!layer) return "滚屏";
  const { cw, ccw } = layer.knob;
  if (
    (cw === "scroll_down" && ccw === "scroll_up") ||
    (cw === "scroll_up" && ccw === "scroll_down")
  ) {
    return "滚屏";
  }
  if (
    (cw === "next_session" && ccw === "prev_session") ||
    (cw === "prev_session" && ccw === "next_session")
  ) {
    return "上下会话";
  }
  if (
    (cw === "cycle_target" && ccw === "prev_target") ||
    (cw === "prev_target" && ccw === "cycle_target")
  ) {
    return "切应用";
  }
  return ACTION_BY_ID[cw]?.shortLabel ?? cw;
}

export interface SmartScenarioRow {
  label: string;
  dotClass: string;
  mapping: string;
}

// 定位当前层中智能确认或智能取消动作所绑定的按键与手势类型
function findSmartBinding(
  layer: LayerConfig | null | undefined,
  actionId: "smart_confirm" | "smart_cancel"
): { keyIdx: number; gesture: "short" | "double" | "long" } | null {
  // Step 1: 逐枚扫描非 PTT 按键的短按、双击与长按槽位
  if (!layer) return null;
  for (let i = 0; i < layer.keys.length; i++) {
    const slot = layer.keys[i];
    if (!slot || slot.mode === "push_to_talk") continue;
    if (slot.short === actionId) return { keyIdx: i, gesture: "short" };
    if (slot.double === actionId) return { keyIdx: i, gesture: "double" };
    if (slot.long === actionId) return { keyIdx: i, gesture: "long" };
  }
  return null;
}

// 按当前活动层的真实 K2/K3 映射动态生成「智能场景」三行语义说明
export function buildSmartScenarios(layer?: LayerConfig | null): SmartScenarioRow[] {
  // Step 1: 解析智能确认与智能取消分别落在哪颗物理键与哪种手势
  const confirmBind = findSmartBinding(layer, "smart_confirm");
  const cancelBind = findSmartBinding(layer, "smart_cancel");
  const sameKey =
    confirmBind !== null && cancelBind !== null && confirmBind.keyIdx === cancelBind.keyIdx;

  // Step 2: 格式化单行“确认 · 取消”自然中文对照文案
  const gesturePrefix = (g: "short" | "double" | "long") =>
    g === "double" ? "双击" : g === "long" ? "长按" : "单击";

  const formatPair = (confirmVerb: string, cancelVerb: string): string => {
    if (sameKey && confirmBind && cancelBind) {
      const k = `K${confirmBind.keyIdx + 1}`;
      return `${k} ${gesturePrefix(confirmBind.gesture)}${confirmVerb} · ${gesturePrefix(cancelBind.gesture)}${cancelVerb}`;
    }
    const parts: string[] = [];
    if (confirmBind) {
      const prefix = confirmBind.gesture === "short" ? "" : `${gesturePrefix(confirmBind.gesture)}`;
      parts.push(`K${confirmBind.keyIdx + 1} ${prefix}${confirmVerb}`);
    }
    if (cancelBind) {
      const prefix = cancelBind.gesture === "short" ? "" : `${gesturePrefix(cancelBind.gesture)}`;
      parts.push(`K${cancelBind.keyIdx + 1} ${prefix}${cancelVerb}`);
    }
    return parts.length > 0 ? parts.join(" · ") : `K2 单击${confirmVerb} · 双击${cancelVerb}`;
  };

  return [
    { label: "等待确认", dotClass: "status-dot-waiting", mapping: formatPair("批准", "拒绝") },
    { label: "运行中", dotClass: "status-dot-doing", mapping: formatPair("发送", "停止") },
    { label: "空闲", dotClass: "status-dot-todo", mapping: formatPair("发送", "取消") },
  ];
}

export interface TimeGreeting {
  period: "morning" | "afternoon" | "evening";
  label: string;
}

// 根据当前本地时间返回首页问候语与时段标识
export function getTimeGreeting(date: Date = new Date()): TimeGreeting {
  // Step 1: 按早/午/晚三个时段映射克制的中文问候语
  const hour = date.getHours();
  if (hour >= 5 && hour < 12) {
    return { period: "morning", label: "早上好" };
  }
  if (hour >= 12 && hour < 18) {
    return { period: "afternoon", label: "下午好" };
  }
  return { period: "evening", label: "晚上好" };
}

// 规范化后端持久化的真实使用统计快照，严禁退化为扫描有界活动日志
export function resolveUsageStats(stats?: UsageStats | null): UsageStats {
  // Step 1: 构造定长 24 小时柱状数组，缺省或异常长度安全补零
  const hourly = new Array<number>(24).fill(0);
  if (stats && Array.isArray(stats.hourlyActivity)) {
    for (let i = 0; i < 24 && i < stats.hourlyActivity.length; i++) {
      const n = Number(stats.hourlyActivity[i]);
      hourly[i] = Number.isFinite(n) && n > 0 ? Math.floor(n) : 0;
    }
  }

  // Step 2: 读取后端无上限单调统计计数并保证非负
  const todayTaps = stats && Number.isFinite(stats.todayTaps) ? Math.max(0, Math.floor(stats.todayTaps)) : 0;
  const todayVoice = stats && Number.isFinite(stats.todayVoice) ? Math.max(0, Math.floor(stats.todayVoice)) : 0;
  const totalActions =
    stats && Number.isFinite(stats.totalActions) ? Math.max(0, Math.floor(stats.totalActions)) : 0;

  return {
    todayDate: stats?.todayDate,
    todayTaps,
    todayVoice,
    totalActions,
    hourlyActivity: hourly,
  };
}

const KEY_CAP_MAP: Record<string, string> = {
  cmd: "⌘",
  command: "⌘",
  ctrl: "⌃",
  control: "⌃",
  opt: "⌥",
  option: "⌥",
  alt: "⌥",
  shift: "⇧",
  return: "↩",
  enter: "↩",
  escape: "⎋",
  esc: "⎋",
  backspace: "⌫",
  delete: "⌫",
  forwarddelete: "⌦",
  tab: "⇥",
  space: "Space",
  up: "↑",
  down: "↓",
  left: "←",
  right: "→",
  fn: "Fn",
};

// 将规范快捷键数组渲染为原生 macOS 符号序列（如 ⌥ ↓、⌘ ⌥ ]）
export function formatShortcutGlyphs(keys?: string[]): string {
  if (!keys || keys.length === 0) return "—";
  return keys
    .map((k) => KEY_CAP_MAP[k.toLowerCase()] ?? k.toUpperCase())
    .join(" ");
}

// 清理目标状态副标题中的内部探测来源标签，保留自然可读的中文状态
export function formatCleanStatusDetail(
  target: { running: boolean; status?: string; statusDetail?: string } | null | undefined,
  options?: { runningFallback?: string; offlineFallback?: string }
): string {
  // Step 1: 准备运行态与未运行态的默认回退文案
  const runningFallback = options?.runningFallback ?? "运行中 · 点击查看键位与 Hook 同步";
  const offlineFallback = options?.offlineFallback ?? "未运行 · 点击查看键位与 Hook 同步";
  if (!target) return offlineFallback;

  // Step 2: 剥离括号中的内部探测标记（如 process / HTTP Hook / sqlite / api）
  const cleaned = (target.statusDetail ?? "")
    .replace(/\s*[(\[（]\s*(?:generic|process|http\s*hook|hook|sqlite|api|poll)\s*[)\]）]/gi, "")
    .replace(/\s{2,}/g, " ")
    .trim();

  // Step 3: 若清理后为空或仅重复通用状态词，则回退为引导性中文副标题
  if (
    !cleaned ||
    cleaned === "运行中" ||
    cleaned === "未运行" ||
    cleaned === "空闲" ||
    cleaned === "空闲待命" ||
    cleaned === "未检测到运行实例"
  ) {
    return target.running && target.status !== "offline" ? runningFallback : offlineFallback;
  }

  return cleaned;
}

export interface ShortcutKeyLike {
  key: string;
  code?: string;
  metaKey?: boolean;
  ctrlKey?: boolean;
  altKey?: boolean;
  shiftKey?: boolean;
}

export type ShortcutCaptureResult =
  | { kind: "ignore" }
  | { kind: "cancel" }
  | { kind: "recorded"; keys: string[] };

const MODIFIER_ONLY_KEYS = new Set([
  "meta",
  "control",
  "alt",
  "shift",
  "capslock",
  "fn",
  "fnlock",
  "dead",
  "process",
  "unidentified",
]);

const CODE_TO_CANONICAL: Record<string, string> = {
  ArrowUp: "up",
  ArrowDown: "down",
  ArrowLeft: "left",
  ArrowRight: "right",
  Tab: "tab",
  Enter: "return",
  NumpadEnter: "return",
  Escape: "escape",
  Backspace: "backspace",
  Delete: "forwarddelete",
  Space: "space",
  BracketLeft: "[",
  BracketRight: "]",
  Backslash: "\\",
  Period: ".",
  Comma: ",",
  Quote: "'",
  Slash: "/",
  Minus: "-",
  Equal: "=",
  Semicolon: ";",
  Backquote: "`",
  Home: "home",
  End: "end",
  PageUp: "pageup",
  PageDown: "pagedown",
};

const KEY_TO_CANONICAL: Record<string, string> = {
  arrowup: "up",
  arrowdown: "down",
  arrowleft: "left",
  arrowright: "right",
  enter: "return",
  esc: "escape",
  escape: "escape",
  " ": "space",
  spacebar: "space",
  tab: "tab",
  backspace: "backspace",
  delete: "forwarddelete",
};

const ALLOWED_SINGLE_KEYS = new Set([
  "return",
  "tab",
  "backspace",
  "forwarddelete",
  "space",
  "up",
  "down",
  "left",
  "right",
  "home",
  "end",
  "pageup",
  "pagedown",
  "f1",
  "f2",
  "f3",
  "f4",
  "f5",
  "f6",
  "f7",
  "f8",
  "f9",
  "f10",
  "f11",
  "f12",
]);

// 将浏览器键盘事件解析为规范的 macOS 快捷键数组，优先使用物理按键 code 避免 Option 组合输出符号
export function captureShortcutFromKeyEvent(ev: ShortcutKeyLike): ShortcutCaptureResult {
  // Step 1: 忽略纯修饰键，单独按 Esc 则取消录制
  const rawKey = (ev.key || "").trim();
  const lowerKey = rawKey.toLowerCase();

  if (MODIFIER_ONLY_KEYS.has(lowerKey)) {
    return { kind: "ignore" };
  }

  const hasMods = Boolean(ev.metaKey || ev.ctrlKey || ev.altKey || ev.shiftKey);
  if ((lowerKey === "escape" || lowerKey === "esc" || ev.code === "Escape") && !hasMods) {
    return { kind: "cancel" };
  }

  // Step 2: 优先从物理按键 ev.code 解析主键，兼顾无 code 的合成键盘事件
  let mainKey = "";
  const code = ev.code || "";
  if (code.startsWith("Key") && code.length === 4) {
    mainKey = code.slice(3).toLowerCase();
  } else if (code.startsWith("Digit") && code.length === 6) {
    mainKey = code.slice(5);
  } else if (/^F([1-9]|1[0-2])$/.test(code)) {
    mainKey = code.toLowerCase();
  } else if (code in CODE_TO_CANONICAL) {
    mainKey = CODE_TO_CANONICAL[code];
  } else if (lowerKey in KEY_TO_CANONICAL) {
    mainKey = KEY_TO_CANONICAL[lowerKey];
  } else if (/^[a-z0-9\[\]\\.,'\/\-=;`]$/.test(lowerKey)) {
    mainKey = lowerKey;
  } else if (/^f([1-9]|1[0-2])$/.test(lowerKey)) {
    mainKey = lowerKey;
  }

  if (!mainKey) {
    return { kind: "ignore" };
  }

  // Step 3: 按标准 macOS 顺序拼接修饰键，并阻止无修饰键的普通字符误录
  const mods: string[] = [];
  if (ev.metaKey) mods.push("cmd");
  if (ev.ctrlKey) mods.push("ctrl");
  if (ev.altKey) mods.push("opt");
  if (ev.shiftKey) mods.push("shift");

  if (mods.length === 0 && !ALLOWED_SINGLE_KEYS.has(mainKey)) {
    return { kind: "ignore" };
  }

  return { kind: "recorded", keys: [...mods, mainKey] };
}
