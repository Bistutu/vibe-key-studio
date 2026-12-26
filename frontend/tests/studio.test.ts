import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { BUILTIN_KEYMAP_PRESETS, createDefaultLayers, createInitialMockState, createPresetLayers } from "../src/lib/mockData.ts";
import {
  buildSmartScenarios,
  captureShortcutFromKeyEvent,
  describeKnobRotaryMode,
  describeLayerSwitchHint,
  formatCleanStatusDetail,
  formatCompactDeviceBadge,
  formatDeviceStatusPill,
  formatHumanActivity,
  formatLayerShortName,
  formatShortcutGlyphs,
  formatSidebarBattery,
  formatTriggerKeys,
  formatVirtualPreview,
  getTimeGreeting,
  resolveKeyPreviewClient,
  resolveLayerPreviews,
  resolveUsageStats,
  shouldApplyRevision,
  shouldShowReadinessStrip,
} from "../src/lib/studioHelpers.ts";
import { getStatusMeta, type ActivityEntry, type DeviceInfo, type LayerConfig, type PTTConfig } from "../src/types/studio.ts";

const defaultPTT: PTTConfig = {
  enabled: true,
  triggerKeys: ["right_opt"],
  autoFocusInput: true,
  autoSendOnRelease: false,
  autoSendDelayMs: 260,
  switchInputSource: false,
  inputSourceId: "com.bytedance.inputmethod.doubaoime",
  maxHoldSec: 60,
};

const baseDevice: DeviceInfo = {
  transportMode: "auto",
  connected: true,
  bodyOnline: true,
  vid: "0xFFF1",
  pid: "0x00DD",
  product: "Ulanzi AU05",
  firmwareVersion: "1.0.2",
  hardwareVersion: "1.0",
  serialNumber: "AU05-001",
  batteryLevel: 85,
  charging: false,
  settings: {
    standbySec: 300,
    sleepSec: 3600,
    micNoiseReduction: 1,
    ledMode: "working",
    ledBrightness: 80,
  },
  pressedControls: [],
};

describe("studioHelpers", () => {
  it("formats trigger keys cleanly with default fallback", () => {
    assert.equal(formatTriggerKeys(["right_opt"]), "右 Option");
    assert.equal(formatTriggerKeys(["left_cmd", "fn"]), "左 Cmd + Fn / Globe");
    assert.equal(formatTriggerKeys([]), "右 Option");
  });

  it("formats device status pill and sidebar battery without negative battery bugs", () => {
    assert.equal(formatDeviceStatusPill(baseDevice), "实机在线 · 85%");
    assert.equal(formatSidebarBattery(baseDevice), "85%");

    const sleeping: DeviceInfo = { ...baseDevice, bodyOnline: false, batteryLevel: -1 };
    assert.equal(formatDeviceStatusPill(sleeping), "休眠中 · 按任意键唤醒");
    assert.equal(formatSidebarBattery(sleeping), "休眠中");

    const virtualDev: DeviceInfo = { ...baseDevice, transportMode: "virtual", batteryLevel: 92 };
    assert.equal(formatDeviceStatusPill(virtualDev), "模拟模式 · 92%");
    assert.equal(formatSidebarBattery(virtualDev), "模拟 92%");

    const disconnected: DeviceInfo = { ...baseDevice, connected: false, connectionHint: "未检测到 AU05" };
    assert.equal(formatDeviceStatusPill(disconnected), "未检测到 AU05");
    assert.equal(formatSidebarBattery(disconnected), "未连接");
    assert.equal(formatCompactDeviceBadge(baseDevice), "在线 85%");
    assert.equal(formatCompactDeviceBadge(sleeping), "休眠中");
    assert.equal(formatCompactDeviceBadge(virtualDev), "模拟 92%");
    assert.equal(formatCompactDeviceBadge(disconnected), "未连接");
  });

  it("resolves context-smart key previews across idle, running, waiting_approval, and PTT active", () => {
    const pttSlot = { label: "按住说话", mode: "push_to_talk" as const, short: "voice_toggle" as const, long: "dictation" as const };
    const idlePtt = resolveKeyPreviewClient(pttSlot, "idle", defaultPTT, false);
    assert.equal(idlePtt.label, "按住说话");
    assert.equal(idlePtt.tone, "accent");
    assert.match(idlePtt.sublabel ?? "", /右 Option/);

    const activePtt = resolveKeyPreviewClient(pttSlot, "idle", defaultPTT, true);
    assert.equal(activePtt.label, "正在录音...");
    assert.equal(activePtt.tone, "success");

    const confirmSlot = {
      label: "确认/发送",
      mode: "tap_hold" as const,
      short: "smart_confirm" as const,
      double: "smart_cancel" as const,
      long: "new_chat" as const,
    };
    const idleConfirm = resolveKeyPreviewClient(confirmSlot, "idle", defaultPTT, false);
    assert.equal(idleConfirm.label, "发送消息");
    assert.equal(idleConfirm.sublabel, "双击取消");
    const approvePreview = resolveKeyPreviewClient(confirmSlot, "waiting_approval", defaultPTT, false);
    assert.equal(approvePreview.label, "批准操作");
    assert.equal(approvePreview.sublabel, "双击拒绝");
    assert.equal(approvePreview.actionId, "approve");
    assert.equal(approvePreview.tone, "warning");

    const cancelSlot = { label: "停止/取消", mode: "tap_hold" as const, short: "smart_cancel" as const, long: "new_chat" as const };
    assert.equal(resolveKeyPreviewClient(cancelSlot, "idle", defaultPTT, false).actionId, "stop");
    assert.equal(resolveKeyPreviewClient(cancelSlot, "running", defaultPTT, false).actionId, "stop");
    const rejectPreview = resolveKeyPreviewClient(cancelSlot, "waiting_approval", defaultPTT, false);
    assert.equal(rejectPreview.actionId, "reject");
    assert.equal(rejectPreview.tone, "danger");

    const modeSlot = {
      label: "切换模式",
      mode: "tap_hold" as const,
      short: "next_layer" as const,
      double: "prev_layer" as const,
      long: "new_chat" as const,
    };
    const modePreview = resolveKeyPreviewClient(modeSlot, "idle", defaultPTT, false);
    assert.equal(modePreview.label, "切换模式");
    assert.equal(modePreview.sublabel, "双击 上一模式");
  });

  it("resolves all 3 layer key previews in order", () => {
    const layer: LayerConfig = {
      index: 0,
      name: "Layer 1: 活跃 Agent",
      subtitle: "默认层",
      keys: [
        { label: "按住说话", mode: "push_to_talk", short: "voice_toggle", long: "dictation" },
        { label: "确认", mode: "tap_hold", short: "smart_confirm", long: "focus" },
        { label: "取消", mode: "tap_hold", short: "smart_cancel", long: "new_chat" },
      ],
      knob: { cw: "scroll_down", ccw: "scroll_up", press: "focus", longPress: "next_layer" },
    };
    const previews = resolveLayerPreviews(layer, "waiting_approval", defaultPTT, false);
    assert.equal(previews.length, 3);
    assert.deepEqual(
      previews.map((p) => p.actionId),
      ["push_to_talk", "approve", "reject"]
    );
  });

  it("computes guided readiness strip visibility accurately", () => {
    assert.equal(
      shouldShowReadinessStrip({
        onboardingDismissed: false,
        permissions: { accessibility: false },
        device: { connected: true, transportMode: "auto" },
      }),
      true
    );
    assert.equal(
      shouldShowReadinessStrip({
        onboardingDismissed: false,
        permissions: { accessibility: true },
        device: { connected: false, transportMode: "auto" },
      }),
      true
    );
    assert.equal(
      shouldShowReadinessStrip({
        onboardingDismissed: false,
        permissions: { accessibility: true },
        device: { connected: false, transportMode: "virtual" },
      }),
      false
    );
    assert.equal(
      shouldShowReadinessStrip({
        onboardingDismissed: true,
        permissions: { accessibility: false },
        device: { connected: false, transportMode: "auto" },
      }),
      false
    );
  });

  it("formats raw technical activity entries into clean human-readable copy", () => {
    const pttStop: ActivityEntry = {
      id: "a1",
      timestamp: "2026-12-25T04:54:11.000Z",
      source: "simulator",
      control: "key1",
      gesture: "ptt_stop",
      layerIndex: 0,
      targetId: "antigravity",
      targetName: "Antigravity",
      actionId: "push_to_talk",
      actionLabel: "按住说话 (豆包 PTT)",
      ok: true,
      message: "按住说话结束 (right_opt · 384ms)",
    };
    const resStop = formatHumanActivity(pttStop);
    assert.equal(resStop.target, "Antigravity");
    assert.equal(resStop.controlTag, "K1");
    assert.equal(resStop.summary, "按住说话 (0.4s)");
    assert.match(resStop.rawDetail, /key1 · ptt_stop/);

    const pttStart: ActivityEntry = {
      ...pttStop,
      id: "a2",
      gesture: "ptt_start",
      message: "按住说话开始 (right_opt · 聚焦:ax_focused)",
    };
    const resStart = formatHumanActivity(pttStart);
    assert.equal(resStart.summary, "开始按住说话 · 已定位输入框");

    const approve: ActivityEntry = {
      id: "a3",
      timestamp: "2026-12-25T04:55:00.000Z",
      source: "simulator",
      control: "Key 2",
      gesture: "短按",
      layerIndex: 0,
      targetId: "antigravity",
      targetName: "Antigravity",
      actionId: "approve",
      actionLabel: "批准工具/权限",
      ok: true,
      message: "已批准",
    };
    const resApprove = formatHumanActivity(approve);
    assert.equal(resApprove.controlTag, "K2");
    assert.match(resApprove.summary, /批准/);
  });

  it("guards revision monotonicity and falls back safely on unknown agent status", () => {
    assert.equal(shouldApplyRevision(undefined, 1), true);
    assert.equal(shouldApplyRevision(5, undefined), true);
    assert.equal(shouldApplyRevision(5, 5), true);
    assert.equal(shouldApplyRevision(5, 6), true);
    assert.equal(shouldApplyRevision(5, 4), false);

    assert.equal(getStatusMeta("running").label, "运行中");
    assert.equal(getStatusMeta("unknown_future_status").label, "空闲待命");
    assert.equal(getStatusMeta(undefined).label, "空闲待命");
  });

  it("formats virtual hardware preview feedback cleanly without raw codes", () => {
    assert.equal(
      formatVirtualPreview({
        kind: "ptt_hold",
        label: "按住说话",
        targetName: "Antigravity",
        triggerKeys: ["right_opt"],
      }),
      "预览 · 按住将触发豆包语音（右 Option）"
    );
    assert.equal(
      formatVirtualPreview({
        kind: "key_short",
        label: "发送消息",
        targetName: "Antigravity",
      }),
      "预览 · 短按将对 Antigravity 执行「发送消息」"
    );
    assert.equal(
      formatVirtualPreview({
        kind: "knob_cw",
        label: "下滚",
      }),
      "预览 · 顺时针旋转将执行「下滚」"
    );
    assert.equal(
      formatVirtualPreview({
        kind: "knob_double",
        label: "下一会话",
        targetName: "Codex",
      }),
      "预览 · 双击旋钮将对 Codex 执行「下一会话」"
    );
    assert.equal(
      formatVirtualPreview({
        kind: "key_double",
        label: "新建会话",
        targetName: "Antigravity",
      }),
      "预览 · 按两次将对 Antigravity 执行「新建会话」"
    );
    assert.equal(
      formatVirtualPreview({
        kind: "knob_double",
        label: "",
      }),
      "预览 · 旋钮双击已关闭（单按零延迟）"
    );
  });

  it("describes dynamic physical layer-switch hints from active layer bindings", () => {
    const baseLayer: LayerConfig = {
      index: 0,
      name: "助手层",
      subtitle: "",
      keys: [
        { mode: "push_to_talk", short: "push_to_talk", double: "next_layer", long: "next_layer", label: "语音" },
        { mode: "tap_hold", short: "smart_confirm", double: "none", long: "accept_all", label: "确认" },
        { mode: "tap_hold", short: "smart_cancel", double: "none", long: "new_chat", label: "取消" },
      ],
      knob: { cw: "scroll_down", ccw: "scroll_up", press: "focus_target", doublePress: "next_chat", longPress: "next_layer" },
    };

    assert.deepEqual(describeLayerSwitchHint(baseLayer), {
      label: "长按旋钮切模式",
      slot: "knob",
    });

    const knobDoubleLayer: LayerConfig = {
      ...baseLayer,
      knob: { ...baseLayer.knob, longPress: "toggle_follow_mode", doublePress: "next_layer" },
    };
    assert.deepEqual(describeLayerSwitchHint(knobDoubleLayer), {
      label: "按两次旋钮切模式",
      slot: "knob",
    });

    const key2DoubleLayer: LayerConfig = {
      ...baseLayer,
      knob: { ...baseLayer.knob, longPress: "toggle_follow_mode", doublePress: "none" },
      keys: [
        baseLayer.keys[0],
        { ...baseLayer.keys[1], double: "next_layer" },
        baseLayer.keys[2],
      ],
    };
    assert.deepEqual(describeLayerSwitchHint(key2DoubleLayer), {
      label: "按两次 K2 切模式",
      slot: "key1",
    });

    const k3ModeLayer: LayerConfig = {
      index: 0,
      id: "scroll-mode",
      name: "对话滚动",
      subtitle: "",
      keys: [
        { mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation", label: "语音" },
        { mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "new_chat", label: "发送" },
        { mode: "tap_hold", short: "next_layer", double: "prev_layer", long: "new_chat", label: "切换模式" },
      ],
      knob: { cw: "scroll_down", ccw: "scroll_up", press: "focus", doublePress: "next_session", longPress: "next_layer" },
    };
    assert.deepEqual(describeLayerSwitchHint(k3ModeLayer), {
      label: "按 K3 切模式",
      slot: "key2",
    });

    assert.equal(formatLayerShortName(k3ModeLayer, 0), "对话滚动");
    assert.equal(formatLayerShortName({ ...k3ModeLayer, id: "active-agent", name: "活跃 Agent" }, 0), "助手");
    assert.equal(describeKnobRotaryMode(k3ModeLayer), "滚屏");
    assert.equal(
      describeKnobRotaryMode({ ...k3ModeLayer, knob: { ...k3ModeLayer.knob, cw: "next_session", ccw: "prev_session" } }),
      "上下会话"
    );
    assert.equal(
      describeKnobRotaryMode({ ...k3ModeLayer, knob: { ...k3ModeLayer.knob, cw: "cycle_target", ccw: "prev_target" } }),
      "切应用"
    );

    const k3Scenarios = buildSmartScenarios(k3ModeLayer);
    assert.deepEqual(
      k3Scenarios.map((s) => s.mapping),
      ["K2 单击批准 · 双击拒绝", "K2 单击发送 · 双击停止", "K2 单击发送 · 双击取消"]
    );
    const classicScenarios = buildSmartScenarios(baseLayer);
    assert.deepEqual(
      classicScenarios.map((s) => s.mapping),
      ["K2 批准 · K3 拒绝", "K2 发送 · K3 停止", "K2 发送 · K3 取消"]
    );

    const unboundLayer: LayerConfig = {
      ...baseLayer,
      knob: { ...baseLayer.knob, longPress: "toggle_follow_mode", doublePress: "none" },
    };
    assert.deepEqual(describeLayerSwitchHint(unboundLayer), {
      label: "菜单栏切模式",
      slot: null,
    });
  });

  it("computes time-aware greeting, 24-hour usage histogram, and macOS shortcut glyphs", () => {
    assert.deepEqual(getTimeGreeting(new Date(2026, 11, 26, 8, 30)), {
      period: "morning",
      label: "早上好",
    });
    assert.deepEqual(getTimeGreeting(new Date(2026, 11, 26, 14, 15)), {
      period: "afternoon",
      label: "下午好",
    });
    assert.deepEqual(getTimeGreeting(new Date(2026, 11, 26, 22, 0)), {
      period: "evening",
      label: "晚上好",
    });

    const stats = resolveUsageStats({
      todayDate: "2026-12-26",
      todayTaps: 248,
      todayVoice: 64,
      totalActions: 1520,
      hourlyActivity: [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 12, 0, 0, 0, 19],
    });
    assert.equal(stats.todayTaps, 248);
    assert.equal(stats.todayVoice, 64);
    assert.equal(stats.totalActions, 1520);
    assert.equal(stats.hourlyActivity.length, 24);
    assert.equal(stats.hourlyActivity[10], 12);
    assert.equal(stats.hourlyActivity[14], 19);
    assert.equal(stats.hourlyActivity[23], 0);

    const emptyStats = resolveUsageStats(undefined);
    assert.equal(emptyStats.todayTaps, 0);
    assert.equal(emptyStats.hourlyActivity.length, 24);

    assert.equal(formatShortcutGlyphs(["cmd", "shift", "o"]), "⌘ ⇧ O");
    assert.equal(formatShortcutGlyphs(["opt", "return"]), "⌥ ↩");
    assert.equal(formatShortcutGlyphs(["forwarddelete"]), "⌦");
    assert.equal(formatShortcutGlyphs([]), "—");
  });

  it("strips internal probe tags like (generic) from user-facing status subtitles", () => {
    assert.equal(
      formatCleanStatusDetail({ running: true, status: "running", statusDetail: "运行中 (generic)" }),
      "运行中 · 点击查看键位与 Hook 同步"
    );
    assert.equal(
      formatCleanStatusDetail({ running: false, status: "offline", statusDetail: "未检测到运行实例 (process)" }),
      "未运行 · 点击查看键位与 Hook 同步"
    );
    assert.equal(
      formatCleanStatusDetail({ running: true, status: "done", statusDetail: "上次任务已完成 (HTTP Hook)" }),
      "上次任务已完成"
    );
    assert.equal(
      formatCleanStatusDetail({ running: true, status: "waiting_approval", statusDetail: "等待批准命令: npm run build" }),
      "等待批准命令: npm run build"
    );
  });

  it("captures canonical macOS shortcuts cleanly from KeyboardEvents", () => {
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "Meta", code: "MetaLeft", metaKey: true }),
      { kind: "ignore" }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "Escape", code: "Escape" }),
      { kind: "cancel" }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "Escape", code: "Escape", shiftKey: true }),
      { kind: "recorded", keys: ["shift", "escape"] }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "‘", code: "BracketRight", metaKey: true, altKey: true }),
      { kind: "recorded", keys: ["cmd", "opt", "]"] }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "ArrowDown", code: "ArrowDown", altKey: true }),
      { kind: "recorded", keys: ["opt", "down"] }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "Enter", code: "Enter" }),
      { kind: "recorded", keys: ["return"] }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "Delete", code: "Delete" }),
      { kind: "recorded", keys: ["forwarddelete"] }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "a", code: "KeyA" }),
      { kind: "ignore" }
    );
  });

  it("preserves classic_three_layer default and exposes all 6 curated built-in presets", () => {
    const initial = createInitialMockState();
    assert.equal(initial.keymapPreset, "classic_three_layer");
    assert.equal(BUILTIN_KEYMAP_PRESETS.length, 6);
    assert.equal(BUILTIN_KEYMAP_PRESETS[0]?.id, "classic_three_layer");
    assert.equal(BUILTIN_KEYMAP_PRESETS[0]?.isDefault, true);
    assert.equal(createDefaultLayers().length, 3);
    assert.equal(describeLayerSwitchHint(createDefaultLayers()[0]).label, "长按旋钮切模式");
    assert.equal(describeLayerSwitchHint(createPresetLayers("k3_mode_switch")[0]).label, "按 K3 切模式");
    assert.equal(createPresetLayers("k3_dual_mode").length, 2);
    assert.equal(createPresetLayers("vibe_coding_review").length, 2);
    assert.equal(createPresetLayers("voice_dictation_first").length, 2);
    assert.equal(createPresetLayers("multi_agent_commander").length, 2);
  });
});
