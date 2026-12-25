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

export function formatTriggerKeys(keys?: string[]): string {
  const list = keys && keys.length > 0 ? keys : ["right_opt"];
  return list.map((k) => TRIGGER_LABELS[k] ?? k.toUpperCase()).join(" + ");
}

export function formatDeviceStatusPill(device: DeviceInfo): string {
  if (device.connected) {
    if (device.transportMode === "virtual") {
      return device.batteryLevel >= 0 ? `模拟模式 · ${device.batteryLevel}%` : "模拟模式";
    }
    if (!device.bodyOnline) {
      return "休眠中 · 按任意键唤醒";
    }
    return device.batteryLevel >= 0 ? `实机在线 · ${device.batteryLevel}%` : "实机在线";
  }
  return device.connectionHint || "未连接";
}

export function formatSidebarBattery(device: DeviceInfo): string {
  if (!device.connected) return "未连接";
  if (device.transportMode === "virtual") {
    return device.batteryLevel >= 0 ? `模拟 ${device.batteryLevel}%` : "模拟模式";
  }
  if (!device.bodyOnline) return "休眠中";
  return device.batteryLevel >= 0 ? `${device.batteryLevel}%` : "在线";
}

/**
 * Compact bounded status token for titlebar / stage pills (never truncated).
 */
export function formatCompactDeviceBadge(device: DeviceInfo): string {
  if (!device.connected) return "未连接";
  if (device.transportMode === "virtual") {
    return device.batteryLevel >= 0 ? `模拟 ${device.batteryLevel}%` : "模拟模式";
  }
  if (!device.bodyOnline) return "休眠中";
  return device.batteryLevel >= 0 ? `在线 ${device.batteryLevel}%` : "AU05 在线";
}

export function resolveKeyPreviewClient(
  slot: KeySlotConfig,
  status: AgentStatus,
  ptt: PTTConfig,
  pttActive: boolean
): KeyPreview {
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

  if (slot.short === "smart_confirm") {
    if (status === "waiting_approval") {
      return {
        label: "批准操作",
        sublabel: `长按 ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`,
        actionId: "approve",
        tone: "warning",
      };
    }
    return {
      label: "发送消息",
      sublabel: `长按 ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`,
      actionId: "send",
      tone: "accent",
    };
  }

  if (slot.short === "smart_cancel") {
    if (status === "waiting_approval") {
      return {
        label: "拒绝操作",
        sublabel: `长按 ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`,
        actionId: "reject",
        tone: "danger",
      };
    }
    if (status === "running") {
      return {
        label: "停止生成",
        sublabel: `长按 ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`,
        actionId: "stop",
        tone: "warning",
      };
    }
    return {
      label: "新建会话",
      sublabel: `长按 ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`,
      actionId: "new_chat",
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

export function resolveLayerPreviews(
  layer: LayerConfig,
  status: AgentStatus,
  ptt: PTTConfig,
  pttActive: boolean
): KeyPreview[] {
  return layer.keys.map((slot) => resolveKeyPreviewClient(slot, status, ptt, pttActive));
}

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

/**
 * Prevents older in-flight RPC or initial getState() responses from clobbering
 * newer SSE/Event state snapshots backwards.
 */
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

function formatActivityTime(iso: string): string {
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

/**
 * Formats an ActivityEntry into calm human-readable copy (hiding raw internal
 * tokens like `key1 · ptt_stop`, `right_opt`, `ax_focused`) while keeping
 * raw technical details in `rawDetail` for hover tooltips.
 */
export function formatHumanActivity(entry: ActivityEntry): HumanActivity {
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

  // PTT start / stop human formatting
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

  // Clean up technical parentheticals or verbose prefixes from actionLabel / message
  const cleanLabel = (entry.actionLabel || ACTION_BY_ID[entry.actionId]?.label || entry.actionId)
    .replace(/\s*\([^)]*(?:PTT|macOS|豆包)[^)]*\)/gi, "")
    .trim();

  // If failure or warning, preserve concise human reason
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

/**
 * Formats a concise virtual preview hint when the user clicks or holds a
 * control on the AU05 hardware illustration (pure preview, zero OS side effects).
 */
export function formatVirtualPreview(opts: {
  kind:
    | "ptt_hold"
    | "ptt_release"
    | "key_short"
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
  const target = opts.targetName?.trim() || "当前目标";
  switch (opts.kind) {
    case "ptt_hold":
      return `预览 · 按住将触发豆包语音（${formatTriggerKeys(opts.triggerKeys)}）`;
    case "ptt_release":
      return `预览 · 松开即结束语音输入（仅界面预览）`;
    case "key_short":
      return `预览 · 短按将对 ${target} 执行「${opts.label}」`;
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

export interface TimeGreeting {
  period: "morning" | "afternoon" | "evening";
  label: string;
}

/**
 * Returns a calm time-aware greeting for the Meso Home screen.
 */
export function getTimeGreeting(date: Date = new Date()): TimeGreeting {
  const hour = date.getHours();
  if (hour >= 5 && hour < 12) {
    return { period: "morning", label: "早上好" };
  }
  if (hour >= 12 && hour < 18) {
    return { period: "afternoon", label: "下午好" };
  }
  return { period: "evening", label: "晚上好" };
}

/**
 * Computes today's tap count, voice PTT count, total non-hook actions, and
 * 24-hour local histogram buckets from activity history (mirrors Go backend).
 */
export function computeUsageStatsClient(
  activities: ActivityEntry[],
  now: Date = new Date()
): UsageStats {
  const hourly = new Array<number>(24).fill(0);
  const ny = now.getFullYear();
  const nm = now.getMonth();
  const nd = now.getDate();

  let todayTaps = 0;
  let todayVoice = 0;
  let totalActions = 0;

  for (const a of activities) {
    if ((a.source || "").toLowerCase() === "hook") continue;
    totalActions++;
    const ts = new Date(a.timestamp);
    if (Number.isNaN(ts.getTime())) continue;
    if (ts.getFullYear() !== ny || ts.getMonth() !== nm || ts.getDate() !== nd) continue;

    todayTaps++;
    const h = ts.getHours();
    if (h >= 0 && h < 24) {
      hourly[h]++;
    }
    const gesture = (a.gesture || "").toLowerCase();
    if (
      a.actionId === "push_to_talk" ||
      a.actionId === "voice_toggle" ||
      a.actionId === "dictation" ||
      gesture.includes("ptt") ||
      (a.actionLabel || "").includes("语音") ||
      (a.actionLabel || "").includes("说话")
    ) {
      todayVoice++;
    }
  }

  return {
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
  tab: "⇥",
  up: "↑",
  down: "↓",
  left: "←",
  right: "→",
  space: "Space",
  fn: "Fn",
};

export function formatShortcutGlyphs(keys?: string[]): string {
  if (!keys || keys.length === 0) return "—";
  return keys
    .map((k) => KEY_CAP_MAP[k.toLowerCase()] ?? k.toUpperCase())
    .join(" ");
}

/**
 * Strips raw internal detection source tags like "(generic)", "(process)",
 * "(HTTP Hook)", "(sqlite)", or "(api)" from TargetSummary.statusDetail so
 * user-facing subtitles stay clean and natural.
 */
export function formatCleanStatusDetail(
  target: { running: boolean; status?: string; statusDetail?: string } | null | undefined,
  options?: { runningFallback?: string; offlineFallback?: string }
): string {
  const runningFallback = options?.runningFallback ?? "运行中 · 点击查看键位与 Hook 同步";
  const offlineFallback = options?.offlineFallback ?? "未运行 · 点击查看键位与 Hook 同步";
  if (!target) return offlineFallback;

  const cleaned = (target.statusDetail ?? "")
    .replace(/\s*[(\[（]\s*(?:generic|process|http\s*hook|hook|sqlite|api|poll)\s*[)\]）]/gi, "")
    .replace(/\s{2,}/g, " ")
    .trim();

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
  Delete: "delete",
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
  delete: "delete",
};

const ALLOWED_SINGLE_KEYS = new Set([
  "return",
  "tab",
  "backspace",
  "delete",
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

/**
 * Converts a browser KeyboardEvent into canonical Vibe Key shortcut tokens
 * (`cmd`, `ctrl`, `opt`, `shift` + key). Uses `ev.code` first so Option-modified
 * keys on macOS (e.g., Option+], Option+A) resolve cleanly instead of Unicode symbols.
 */
export function captureShortcutFromKeyEvent(ev: ShortcutKeyLike): ShortcutCaptureResult {
  const rawKey = (ev.key || "").trim();
  const lowerKey = rawKey.toLowerCase();

  if (MODIFIER_ONLY_KEYS.has(lowerKey)) {
    return { kind: "ignore" };
  }

  const hasMods = Boolean(ev.metaKey || ev.ctrlKey || ev.altKey || ev.shiftKey);
  if ((lowerKey === "escape" || lowerKey === "esc" || ev.code === "Escape") && !hasMods) {
    return { kind: "cancel" };
  }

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
