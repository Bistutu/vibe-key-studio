import {
  ACTION_BY_ID,
  type AgentStatus,
  type DeviceInfo,
  type KeyPreview,
  type KeySlotConfig,
  type LayerConfig,
  type PTTConfig,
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
