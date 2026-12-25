import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  formatDeviceStatusPill,
  formatSidebarBattery,
  formatTriggerKeys,
  resolveKeyPreviewClient,
  resolveLayerPreviews,
  shouldShowReadinessStrip,
} from "../src/lib/studioHelpers.ts";
import type { DeviceInfo, LayerConfig, PTTConfig } from "../src/types/studio.ts";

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
  vid: "0x2207",
  pid: "0x0019",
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

    const confirmSlot = { label: "确认/发送", mode: "tap_hold" as const, short: "smart_confirm" as const, long: "focus" as const };
    assert.equal(resolveKeyPreviewClient(confirmSlot, "idle", defaultPTT, false).label, "发送消息");
    const approvePreview = resolveKeyPreviewClient(confirmSlot, "waiting_approval", defaultPTT, false);
    assert.equal(approvePreview.label, "批准操作");
    assert.equal(approvePreview.actionId, "approve");
    assert.equal(approvePreview.tone, "warning");

    const cancelSlot = { label: "停止/新建", mode: "tap_hold" as const, short: "smart_cancel" as const, long: "new_chat" as const };
    assert.equal(resolveKeyPreviewClient(cancelSlot, "idle", defaultPTT, false).actionId, "new_chat");
    assert.equal(resolveKeyPreviewClient(cancelSlot, "running", defaultPTT, false).actionId, "stop");
    const rejectPreview = resolveKeyPreviewClient(cancelSlot, "waiting_approval", defaultPTT, false);
    assert.equal(rejectPreview.actionId, "reject");
    assert.equal(rejectPreview.tone, "danger");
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
});
