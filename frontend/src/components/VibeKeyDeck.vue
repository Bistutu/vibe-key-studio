<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from "vue";
import {
  ACTION_BY_ID,
  ACTION_CATALOG,
  getStatusMeta,
  type ActionID,
  type AgentStatus,
  type ControlIndex,
  type DeviceInfo,
  type GestureKind,
  type KeyMode,
  type KeyPreview,
  type KeyTone,
  type LayerConfig,
  type PTTConfig,
  type TargetSummary,
} from "../types/studio";
import {
  formatVirtualPreview,
  resolveKeyPreviewClient,
} from "../lib/studioHelpers";
import MacSelect, { type MacSelectOption } from "./ui/MacSelect.vue";
import MacSwitch from "./ui/MacSwitch.vue";

const props = defineProps<{
  layer: LayerConfig;
  device: DeviceInfo;
  ptt: PTTConfig;
  pttActive: boolean;
  keyPreviews?: KeyPreview[];
  activeTarget: TargetSummary | null;
  targets: TargetSummary[];
  onUpdateLayer: (layer: LayerConfig) => Promise<void>;
  onUpdatePtt: (ptt: PTTConfig) => Promise<void>;
}>();

const emit = defineEmits<{
  trigger: [control: ControlIndex, gesture: GestureKind];
  keyHold: [control: ControlIndex, down: boolean];
  virtualPttChange: [active: boolean];
}>();

type SelectedSlot = 0 | 1 | 2 | "knob";

const selectedSlot = ref<SelectedSlot>(0);

// Pure visual preview state on the AU05 illustration (NEVER fires real OS actions)
const previewPressed = ref<Set<ControlIndex>>(new Set());
const virtualPTTHoldIdx = ref<0 | 1 | 2 | null>(null);
const rippleSeq = reactive<Record<number, number>>({ 0: 0, 1: 0, 2: 0 });
const knobAngle = ref(0);
const knobPulseDir = ref<"cw" | "ccw" | null>(null);
const knobTickFlash = ref(false);
const virtualPreviewMsg = ref("");
const virtualPreviewTone = ref<"neutral" | "success" | "warning" | "danger">("neutral");

// Explicit real hardware test hold state (ONLY inside Inspector "实机触发" card)
const realPTTHoldIdx = ref<0 | 1 | 2 | null>(null);
const savedWhisper = ref(false);

let knobPulseTimer: ReturnType<typeof setTimeout> | null = null;
let knobTickTimer: ReturnType<typeof setTimeout> | null = null;
let previewMsgTimer: ReturnType<typeof setTimeout> | null = null;
let savedTimer: ReturnType<typeof setTimeout> | null = null;
const previewReleaseTimers = new Map<ControlIndex, ReturnType<typeof setTimeout>>();

const slotIndex = computed(() => (selectedSlot.value === "knob" ? 3 : selectedSlot.value));

watch(
  () => virtualPTTHoldIdx.value !== null || realPTTHoldIdx.value !== null,
  (active) => emit("virtualPttChange", active)
);

function flashSavedWhisper() {
  savedWhisper.value = true;
  if (savedTimer) clearTimeout(savedTimer);
  savedTimer = setTimeout(() => {
    savedWhisper.value = false;
  }, 1600);
}

function showVirtualPreview(
  msg: string,
  tone: "neutral" | "success" | "warning" | "danger" = "neutral",
  persist = false
) {
  virtualPreviewMsg.value = msg;
  virtualPreviewTone.value = tone;
  if (previewMsgTimer) {
    clearTimeout(previewMsgTimer);
    previewMsgTimer = null;
  }
  if (!persist) {
    previewMsgTimer = setTimeout(() => {
      virtualPreviewMsg.value = "";
      previewMsgTimer = null;
    }, 2400);
  }
}

function triggerKeycapRipple(idx: 0 | 1 | 2) {
  rippleSeq[idx] = (rippleSeq[idx] ?? 0) + 1;
}

function pulsePreviewPress(control: ControlIndex, ms = 150) {
  const existing = previewReleaseTimers.get(control);
  if (existing) clearTimeout(existing);
  previewPressed.value = new Set(previewPressed.value).add(control);
  const timer = setTimeout(() => {
    previewReleaseTimers.delete(control);
    const next = new Set(previewPressed.value);
    next.delete(control);
    previewPressed.value = next;
  }, ms);
  previewReleaseTimers.set(control, timer);
}

// ---- Contextual Doubao PTT Form (Async Verified Auto-Save) ----
const PRESET_TRIGGERS = ["right_opt", "left_opt", "right_cmd", "fn"] as const;

const pttTriggerOptions: MacSelectOption[] = [
  { value: "right_opt", label: "右 Option（豆包默认）" },
  { value: "left_opt", label: "左 Option" },
  { value: "right_cmd", label: "右 Command" },
  { value: "fn", label: "Fn / Globe" },
  { value: "custom", label: "自定义快捷键..." },
];

const autoSendDelayOptions: MacSelectOption[] = [
  { value: 180, label: "180ms" },
  { value: 260, label: "260ms" },
  { value: 400, label: "400ms" },
];

const actionOptions = computed<MacSelectOption[]>(() =>
  ACTION_CATALOG.map((act) => ({
    value: act.id,
    label: act.label,
    group: act.category,
  }))
);

const targetOverrideOptions = computed<MacSelectOption[]>(() => [
  { value: "", label: "跟随活跃目标" },
  ...props.targets.map((t) => ({
    value: t.id,
    label: `始终指向 ${t.name}`,
  })),
]);

const pttForm = reactive<PTTConfig>({
  enabled: true,
  triggerKeys: ["right_opt"],
  autoFocusInput: true,
  autoSendOnRelease: false,
  autoSendDelayMs: 260,
  switchInputSource: false,
  inputSourceId: "com.bytedance.inputmethod.doubaoime",
  maxHoldSec: 60,
});
const triggerPreset = ref<string>("right_opt");
const customKeysText = ref<string>("right_opt");
let lastSyncedPttJson = "";
let inFlightPttJson = "";

function syncPttFromProps(ptt: PTTConfig) {
  const serialized = JSON.stringify(ptt);
  if (serialized === lastSyncedPttJson) return;
  lastSyncedPttJson = serialized;

  pttForm.enabled = ptt.enabled;
  pttForm.triggerKeys = [...(ptt.triggerKeys?.length ? ptt.triggerKeys : ["right_opt"])];
  pttForm.autoFocusInput = ptt.autoFocusInput;
  pttForm.autoSendOnRelease = ptt.autoSendOnRelease;
  pttForm.autoSendDelayMs = ptt.autoSendDelayMs || 260;
  pttForm.switchInputSource = ptt.switchInputSource;
  pttForm.inputSourceId = ptt.inputSourceId || "com.bytedance.inputmethod.doubaoime";
  pttForm.maxHoldSec = ptt.maxHoldSec || 60;

  const joined = pttForm.triggerKeys.join("+");
  if (
    pttForm.triggerKeys.length === 1 &&
    (PRESET_TRIGGERS as readonly string[]).includes(pttForm.triggerKeys[0])
  ) {
    triggerPreset.value = pttForm.triggerKeys[0];
  } else {
    triggerPreset.value = "custom";
  }
  customKeysText.value = joined;
}

watch(
  () => props.ptt,
  (next) => {
    if (next) syncPttFromProps(next);
  },
  { immediate: true, deep: true }
);

async function commitPTT() {
  const keys =
    triggerPreset.value === "custom"
      ? customKeysText.value
          .split("+")
          .map((s) => s.trim().toLowerCase())
          .filter(Boolean)
      : [triggerPreset.value];
  const payload: PTTConfig = {
    ...pttForm,
    triggerKeys: keys.length > 0 ? keys : ["right_opt"],
  };
  const serialized = JSON.stringify(payload);
  if (serialized === lastSyncedPttJson || serialized === inFlightPttJson) {
    return;
  }
  inFlightPttJson = serialized;
  try {
    await props.onUpdatePtt(payload);
    lastSyncedPttJson = serialized;
    flashSavedWhisper();
  } catch {
    // Error toast is handled by App.vue.
  } finally {
    if (inFlightPttJson === serialized) {
      inFlightPttJson = "";
    }
  }
}

function onPresetChange(val: string | number) {
  const str = String(val);
  triggerPreset.value = str;
  if (str !== "custom") {
    pttForm.triggerKeys = [str];
    customKeysText.value = str;
    commitPTT();
  }
}

function onAutoFocusToggle(val: boolean) {
  pttForm.autoFocusInput = val;
  commitPTT();
}

function onAutoSendToggle(val: boolean) {
  pttForm.autoSendOnRelease = val;
  commitPTT();
}

function onAutoSendDelayChange(val: string | number) {
  pttForm.autoSendDelayMs = Number(val) || 260;
  commitPTT();
}

function onSwitchImeToggle(val: boolean) {
  pttForm.switchInputSource = val;
  commitPTT();
}

// ---- Dynamic Visual & Zero-Blur Ambient Aura State ----
const anyPTTVisualActive = computed(
  () => props.pttActive || virtualPTTHoldIdx.value !== null || realPTTHoldIdx.value !== null
);

const activeAuraKey = computed<"idle" | "doing" | "waiting" | "done" | "blocked">(() => {
  if (anyPTTVisualActive.value) return "done";
  const status: AgentStatus = props.activeTarget?.status ?? "idle";
  if (status === "running") return "doing";
  if (status === "waiting_approval") return "waiting";
  if (status === "done") return "done";
  if (status === "error") return "blocked";
  return "idle";
});

const ledGlow = computed(() => {
  if (anyPTTVisualActive.value) return "var(--ui-done)";
  if (!props.device.connected || props.device.settings.ledMode === "always_off") {
    return "var(--ui-muted)";
  }
  const status: AgentStatus = props.activeTarget?.status ?? "idle";
  return getStatusMeta(status).glowColor;
});

const ledShouldBreathe = computed(() => {
  if (anyPTTVisualActive.value) return true;
  if (!props.device.connected || props.device.settings.ledMode === "always_off") return false;
  const st = props.activeTarget?.status;
  return st === "running" || st === "waiting_approval";
});

const isPressed = (idx: ControlIndex) =>
  previewPressed.value.has(idx) || props.device.pressedControls.includes(idx);

const isPTTKey = (idx: 0 | 1 | 2) => props.layer.keys[idx]?.mode === "push_to_talk";

function isKeyRecordingVisual(idx: 0 | 1 | 2): boolean {
  if (!isPTTKey(idx)) return false;
  return props.pttActive || virtualPTTHoldIdx.value === idx || realPTTHoldIdx.value === idx;
}

function getKeyPreview(idx: 0 | 1 | 2): KeyPreview {
  if (props.keyPreviews && props.keyPreviews[idx]) {
    return props.keyPreviews[idx];
  }
  return resolveKeyPreviewClient(
    props.layer.keys[idx],
    props.activeTarget?.status ?? "idle",
    props.ptt,
    props.pttActive
  );
}

function calloutToneClass(tone: KeyTone, selected: boolean, recording: boolean): string {
  if (recording || tone === "success") return "callout-tone-success";
  if (tone === "warning") return "callout-tone-warning";
  if (tone === "danger") return "callout-tone-danger";
  return selected ? "callout-selected" : "callout-default";
}

function keycapToneClass(tone: KeyTone, selected: boolean, recording: boolean): string {
  if (recording || tone === "success") return "is-tone-success";
  if (tone === "warning") return "is-tone-warning";
  if (tone === "danger") return "is-tone-danger";
  return selected ? "is-selected" : "";
}

function mapPreviewTone(tone: KeyTone): "neutral" | "success" | "warning" | "danger" {
  if (tone === "success") return "success";
  if (tone === "warning") return "warning";
  if (tone === "danger") return "danger";
  return "neutral";
}

// ---- PURE VIRTUAL PREVIEW HANDLERS (Deck Illustration Only — Zero OS Side Effects!) ----
function releaseVirtualPTT(showEndMsg = false) {
  if (virtualPTTHoldIdx.value === null) return;
  const idx = virtualPTTHoldIdx.value;
  virtualPTTHoldIdx.value = null;
  const next = new Set(previewPressed.value);
  next.delete(idx);
  previewPressed.value = next;
  if (showEndMsg) {
    showVirtualPreview(
      formatVirtualPreview({
        kind: "ptt_release",
        label: "按住说话",
        targetName: props.activeTarget?.name,
        triggerKeys: pttForm.triggerKeys,
      }),
      "neutral"
    );
  }
}

function onDeckKeyPointerDown(idx: 0 | 1 | 2, ev: PointerEvent) {
  selectedSlot.value = idx;
  triggerKeycapRipple(idx);
  const target = ev.currentTarget as HTMLElement | null;
  try {
    target?.setPointerCapture(ev.pointerId);
  } catch {
    // ignore synthetic events
  }

  if (isPTTKey(idx)) {
    virtualPTTHoldIdx.value = idx;
    previewPressed.value = new Set(previewPressed.value).add(idx);
    showVirtualPreview(
      formatVirtualPreview({
        kind: "ptt_hold",
        label: getKeyPreview(idx).label,
        targetName: props.activeTarget?.name,
        triggerKeys: pttForm.triggerKeys,
      }),
      "success",
      true
    );
    return;
  }

  pulsePreviewPress(idx, 150);
  const preview = getKeyPreview(idx);
  showVirtualPreview(
    formatVirtualPreview({
      kind: "key_short",
      label: preview.label,
      targetName: props.activeTarget?.name,
    }),
    mapPreviewTone(preview.tone)
  );
}

function onDeckKeyPointerUp(idx: 0 | 1 | 2, ev: PointerEvent) {
  const target = ev.currentTarget as HTMLElement | null;
  try {
    if (target?.hasPointerCapture(ev.pointerId)) {
      target.releasePointerCapture(ev.pointerId);
    }
  } catch {
    // ignore
  }
  if (isPTTKey(idx) && virtualPTTHoldIdx.value === idx) {
    releaseVirtualPTT(true);
  }
}

function onDeckKeyPointerCancel(idx: 0 | 1 | 2) {
  if (isPTTKey(idx) && virtualPTTHoldIdx.value === idx) {
    releaseVirtualPTT(false);
  }
}

function onDeckKeyKeydown(idx: 0 | 1 | 2, ev: KeyboardEvent) {
  if (ev.repeat) return;
  selectedSlot.value = idx;
  triggerKeycapRipple(idx);
  if (isPTTKey(idx)) {
    virtualPTTHoldIdx.value = idx;
    previewPressed.value = new Set(previewPressed.value).add(idx);
    showVirtualPreview(
      formatVirtualPreview({
        kind: "ptt_hold",
        label: getKeyPreview(idx).label,
        targetName: props.activeTarget?.name,
        triggerKeys: pttForm.triggerKeys,
      }),
      "success",
      true
    );
    return;
  }
  pulsePreviewPress(idx, 150);
  const preview = getKeyPreview(idx);
  showVirtualPreview(
    formatVirtualPreview({
      kind: "key_short",
      label: preview.label,
      targetName: props.activeTarget?.name,
    }),
    mapPreviewTone(preview.tone)
  );
}

function onDeckKeyKeyup(idx: 0 | 1 | 2) {
  if (isPTTKey(idx) && virtualPTTHoldIdx.value === idx) {
    releaseVirtualPTT(true);
  }
}

function previewKeyLong(idx: 0 | 1 | 2) {
  selectedSlot.value = idx;
  triggerKeycapRipple(idx);
  pulsePreviewPress(idx, 200);
  showVirtualPreview(
    formatVirtualPreview({
      kind: "key_long",
      label: actionLabel(props.layer.keys[idx].long),
      targetName: props.activeTarget?.name,
    }),
    "neutral"
  );
}

function previewKnobPress() {
  selectedSlot.value = "knob";
  pulsePreviewPress(3, 150);
  showVirtualPreview(
    formatVirtualPreview({
      kind: "knob_press",
      label: actionLabel(props.layer.knob.press),
      targetName: props.activeTarget?.name,
    }),
    "neutral"
  );
}

function previewKnobLong() {
  selectedSlot.value = "knob";
  pulsePreviewPress(3, 200);
  showVirtualPreview(
    formatVirtualPreview({
      kind: "knob_long",
      label: actionLabel(props.layer.knob.longPress),
      targetName: props.activeTarget?.name,
    }),
    "neutral"
  );
}

function previewKnobRotate(dir: "cw" | "ccw") {
  selectedSlot.value = "knob";
  knobAngle.value += dir === "cw" ? 28 : -28;
  knobPulseDir.value = dir;
  knobTickFlash.value = true;
  if (knobPulseTimer) clearTimeout(knobPulseTimer);
  knobPulseTimer = setTimeout(() => {
    knobPulseDir.value = null;
  }, 240);
  if (knobTickTimer) clearTimeout(knobTickTimer);
  knobTickTimer = setTimeout(() => {
    knobTickFlash.value = false;
  }, 190);

  showVirtualPreview(
    formatVirtualPreview({
      kind: dir === "cw" ? "knob_cw" : "knob_ccw",
      label: actionLabel(dir === "cw" ? props.layer.knob.cw : props.layer.knob.ccw),
      targetName: props.activeTarget?.name,
    }),
    "neutral"
  );
}

function onKnobWheel(ev: WheelEvent) {
  if (Math.abs(ev.deltaY) < 2) return;
  previewKnobRotate(ev.deltaY > 0 ? "cw" : "ccw");
}

// ---- EXPLICIT REAL HARDWARE TEST HANDLERS (Inspector Card 2 Only!) ----
function releaseRealPTT() {
  if (realPTTHoldIdx.value === null) return;
  const idx = realPTTHoldIdx.value;
  realPTTHoldIdx.value = null;
  emit("keyHold", idx, false);
}

function onRealPTTDown(idx: 0 | 1 | 2, ev: PointerEvent) {
  const target = ev.currentTarget as HTMLElement | null;
  try {
    target?.setPointerCapture(ev.pointerId);
  } catch {
    // ignore synthetic events
  }
  triggerKeycapRipple(idx);
  if (realPTTHoldIdx.value !== idx) {
    if (realPTTHoldIdx.value !== null) releaseRealPTT();
    realPTTHoldIdx.value = idx;
    emit("keyHold", idx, true);
  }
}

function onRealPTTUp(idx: 0 | 1 | 2, ev: PointerEvent) {
  const target = ev.currentTarget as HTMLElement | null;
  try {
    if (target?.hasPointerCapture(ev.pointerId)) {
      target.releasePointerCapture(ev.pointerId);
    }
  } catch {
    // ignore
  }
  if (realPTTHoldIdx.value === idx) {
    releaseRealPTT();
  }
}

function onRealPTTKeydown(idx: 0 | 1 | 2, ev: KeyboardEvent) {
  if (ev.repeat) return;
  if (realPTTHoldIdx.value !== idx) {
    if (realPTTHoldIdx.value !== null) releaseRealPTT();
    realPTTHoldIdx.value = idx;
    emit("keyHold", idx, true);
  }
}

function onRealPTTKeyup(idx: 0 | 1 | 2) {
  if (realPTTHoldIdx.value === idx) {
    releaseRealPTT();
  }
}

function executeRealTrigger(control: ControlIndex, gesture: GestureKind) {
  if (control === 0 || control === 1 || control === 2) {
    triggerKeycapRipple(control);
    pulsePreviewPress(control, 150);
  } else if (control === 3) {
    pulsePreviewPress(3, 150);
  } else if (control === 4 || control === 5) {
    knobAngle.value += control === 4 ? 28 : -28;
    knobPulseDir.value = control === 4 ? "cw" : "ccw";
    if (knobPulseTimer) clearTimeout(knobPulseTimer);
    knobPulseTimer = setTimeout(() => {
      knobPulseDir.value = null;
    }, 240);
  }
  emit("trigger", control, gesture);
}

function onWindowBlur() {
  releaseVirtualPTT(false);
  releaseRealPTT();
}

function onVisibilityChange() {
  if (document.hidden) {
    releaseVirtualPTT(false);
    releaseRealPTT();
  }
}

async function updateKeyField(
  index: 0 | 1 | 2,
  field: "short" | "long" | "label" | "targetOverride" | "mode",
  value: string | number
) {
  const str = String(value);
  const next: LayerConfig = JSON.parse(JSON.stringify(props.layer));
  if (field === "label") {
    next.keys[index].label = str;
  } else if (field === "targetOverride") {
    next.keys[index].targetOverride = str || undefined;
  } else if (field === "mode") {
    next.keys[index].mode = str as KeyMode;
  } else {
    next.keys[index][field] = str as ActionID;
  }
  try {
    await props.onUpdateLayer(next);
    flashSavedWhisper();
  } catch {
    // Error toast is handled by App.vue.
  }
}

async function updateKnobField(field: "cw" | "ccw" | "press" | "longPress", value: string | number) {
  const next: LayerConfig = JSON.parse(JSON.stringify(props.layer));
  next.knob[field] = String(value) as ActionID;
  try {
    await props.onUpdateLayer(next);
    flashSavedWhisper();
  } catch {
    // Error toast is handled by App.vue.
  }
}

const actionLabel = (id: ActionID) => ACTION_BY_ID[id]?.shortLabel ?? id;
const keyIndices: (0 | 1 | 2)[] = [0, 1, 2];
const grilleSlots = [0, 1, 2, 3, 4, 5];

onMounted(() => {
  window.addEventListener("blur", onWindowBlur);
  document.addEventListener("visibilitychange", onVisibilityChange);
});

onUnmounted(() => {
  window.removeEventListener("blur", onWindowBlur);
  document.removeEventListener("visibilitychange", onVisibilityChange);
  releaseVirtualPTT(false);
  releaseRealPTT();
  for (const timer of previewReleaseTimers.values()) clearTimeout(timer);
  previewReleaseTimers.clear();
  if (knobPulseTimer) clearTimeout(knobPulseTimer);
  if (knobTickTimer) clearTimeout(knobTickTimer);
  if (previewMsgTimer) clearTimeout(previewMsgTimer);
  if (savedTimer) clearTimeout(savedTimer);
});
</script>

<template>
  <div class="flex h-full min-h-0 overflow-hidden">
    <!-- Left Center Stage: Sculpted Compact Vertical AU05 + Tight Inline Callouts -->
    <section
      class="studio-stage relative flex min-w-0 flex-1 flex-col items-center justify-center px-3 py-2"
      data-testid="vibe-key-deck"
    >
      <div class="au05-stage">
        <!-- GPU Opacity-Only Radial Studio Aura Layers (ZERO filter:blur, ZERO Idle Loop!) -->
        <div class="au05-aura-layer au05-aura-idle" :class="{ 'is-on': activeAuraKey === 'idle' }" aria-hidden="true" />
        <div class="au05-aura-layer au05-aura-doing" :class="{ 'is-on': activeAuraKey === 'doing' }" aria-hidden="true" />
        <div class="au05-aura-layer au05-aura-waiting" :class="{ 'is-on': activeAuraKey === 'waiting' }" aria-hidden="true" />
        <div class="au05-aura-layer au05-aura-done" :class="{ 'is-on': activeAuraKey === 'done' }" aria-hidden="true" />
        <div class="au05-aura-layer au05-aura-blocked" :class="{ 'is-on': activeAuraKey === 'blocked' }" aria-hidden="true" />

        <!-- Continuous Vertical CNC-Aluminum Chassis (84 × 278px, R = 16px) -->
        <div class="au05-bar-bg" aria-hidden="true">
          <div class="au05-top-head">
            <div class="flex items-center justify-center gap-1.5">
              <span class="au05-engraving">VIBE KEY</span>
              <span
                data-testid="deck-led-bar"
                class="au05-led"
                :class="ledShouldBreathe ? 'animate-led-breathe' : ''"
                :style="{
                  backgroundColor: ledGlow,
                  opacity: device.settings.ledMode === 'always_off' ? 0.22 : Math.max(0.55, device.settings.ledBrightness / 100),
                }"
              />
            </div>
            <div class="au05-grille">
              <span v-for="slot in grilleSlots" :key="slot" class="au05-grille-slot" />
            </div>
          </div>

          <!-- Concentric Recessed Keywell (10px outer = 8px keycap + 2px pad) -->
          <div class="au05-keywell" />
        </div>

        <!-- 4 Aligned Hardware-to-Callout Rows (Knob + Key 1 + Key 2 + Key 3) -->
        <div class="au05-rows">
          <div class="h-[44px]" aria-hidden="true" />

          <!-- ROW 0: Machined Circular Rotary Knob (66×66px) + Integrated Callout -->
          <div class="au05-row h-[70px]" @wheel.prevent="onKnobWheel">
            <div class="au05-hw-col relative">
              <svg
                class="au05-knob-arc"
                :class="knobPulseDir ? `is-${knobPulseDir}` : ''"
                viewBox="0 0 80 80"
                fill="none"
                aria-hidden="true"
              >
                <path
                  v-if="knobPulseDir === 'cw'"
                  d="M 40 3 A 37 37 0 0 1 74 25"
                  stroke="var(--ui-brand)"
                  stroke-width="2.2"
                  stroke-linecap="round"
                />
                <path
                  v-else-if="knobPulseDir === 'ccw'"
                  d="M 40 3 A 37 37 0 0 0 6 25"
                  stroke="var(--ui-brand)"
                  stroke-width="2.2"
                  stroke-linecap="round"
                />
              </svg>

              <button
                type="button"
                data-testid="deck-knob-press"
                aria-label="预览 AU05 旋钮按压"
                :aria-pressed="isPressed(3)"
                class="au05-knob"
                :class="[
                  isPressed(3) ? 'is-pressed' : '',
                  selectedSlot === 'knob' || knobPulseDir ? 'is-active' : '',
                  knobTickFlash ? 'is-tick-flash' : '',
                ]"
                @pointerdown="previewKnobPress"
                @keydown.enter.prevent="previewKnobPress"
                @keydown.space.prevent="previewKnobPress"
              >
                <span
                  class="au05-knob-rotor"
                  :style="{
                    transform: `rotate(${knobAngle}deg)`,
                    transition: 'transform var(--dur-base) var(--ease-out-quint)',
                  }"
                >
                  <span class="au05-tick au05-tick-n" />
                  <span class="au05-tick au05-tick-e" />
                  <span class="au05-tick au05-tick-s" />
                  <span class="au05-tick au05-tick-w" />
                </span>
                <span class="au05-knob-center" />
              </button>
            </div>

            <div class="au05-leader" :class="selectedSlot === 'knob' || knobPulseDir ? 'is-active' : ''">
              <span class="au05-leader-line" />
              <span class="au05-leader-dot" />
            </div>

            <div
              class="au05-callout au05-callout-knob"
              :class="selectedSlot === 'knob' ? 'callout-selected' : 'callout-default'"
              @click="previewKnobPress"
            >
              <div class="flex items-center justify-between gap-1.5">
                <div class="flex min-w-0 items-center gap-1.5">
                  <span class="au05-slot-tag">旋钮</span>
                  <span class="truncate text-[12px] font-medium text-[var(--ui-ink)]">
                    {{ actionLabel(layer.knob.press) }}
                  </span>
                </div>
                <span class="shrink-0 text-[10px] text-[var(--ui-muted)]">滚轮</span>
              </div>

              <div class="au05-knob-controls mt-1.5" @click.stop>
                <button
                  type="button"
                  data-testid="deck-knob-ccw"
                  class="au05-knob-ctrl"
                  @click="previewKnobRotate('ccw')"
                >
                  ↺ {{ actionLabel(layer.knob.ccw) }}
                </button>
                <button
                  type="button"
                  data-testid="deck-knob-long"
                  class="au05-knob-ctrl is-accent"
                  @click="previewKnobLong"
                >
                  切层
                </button>
                <button
                  type="button"
                  data-testid="deck-knob-cw"
                  class="au05-knob-ctrl"
                  @click="previewKnobRotate('cw')"
                >
                  {{ actionLabel(layer.knob.cw) }} ↻
                </button>
              </div>
            </div>
          </div>

          <div class="h-[6px]" aria-hidden="true" />

          <!-- ROWS 1-3: 3 Vertically Stacked Concentric Square Keycaps (46×46px) + Tight Callouts -->
          <div
            v-for="idx in keyIndices"
            :key="idx"
            role="button"
            tabindex="0"
            :data-testid="`deck-key-${idx + 1}`"
            :aria-pressed="isPressed(idx) || isKeyRecordingVisual(idx)"
            class="au05-key-row h-[50px]"
            @pointerdown="onDeckKeyPointerDown(idx, $event)"
            @pointerup="onDeckKeyPointerUp(idx, $event)"
            @pointercancel="onDeckKeyPointerCancel(idx)"
            @keydown.enter.prevent="onDeckKeyKeydown(idx, $event)"
            @keydown.space.prevent="onDeckKeyKeydown(idx, $event)"
            @keyup.enter="onDeckKeyKeyup(idx)"
            @keyup.space="onDeckKeyKeyup(idx)"
            @blur="isPTTKey(idx) && virtualPTTHoldIdx === idx && releaseVirtualPTT(false)"
          >
            <!-- Hardware Keycap Column (84px) -->
            <span class="au05-hw-col relative">
              <span
                v-if="isKeyRecordingVisual(idx)"
                class="au05-ptt-halo animate-ptt-halo"
                aria-hidden="true"
              />

              <span
                v-if="rippleSeq[idx] > 0"
                :key="`ripple-${idx}-${rippleSeq[idx]}`"
                class="au05-keycap-ripple animate-keycap-ripple"
                :style="{
                  borderColor: isKeyRecordingVisual(idx) ? 'var(--ui-done)' : 'var(--ui-brand)',
                }"
                aria-hidden="true"
              />

              <span
                class="au05-keycap"
                :class="[
                  keycapToneClass(
                    getKeyPreview(idx).tone,
                    selectedSlot === idx,
                    isKeyRecordingVisual(idx)
                  ),
                  isPressed(idx) || isKeyRecordingVisual(idx) ? 'is-pressed' : '',
                ]"
              >
                <span class="au05-keycap-dish">
                  <svg
                    v-if="idx === 0"
                    class="h-[15px] w-[15px]"
                    viewBox="0 0 20 20"
                    fill="none"
                    aria-hidden="true"
                  >
                    <rect x="7.5" y="3.25" width="5" height="8.5" rx="2.5" stroke="currentColor" stroke-width="1.5" />
                    <path d="M5 9.75C5 12.5114 7.23858 14.75 10 14.75C12.7614 14.75 15 12.5114 15 9.75" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                    <path d="M10 14.75V17.25" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                  </svg>
                  <svg
                    v-else-if="idx === 1"
                    class="h-[15px] w-[15px]"
                    viewBox="0 0 20 20"
                    fill="none"
                    aria-hidden="true"
                  >
                    <path d="M15.75 10.6C15.45 13.65 12.95 16 9.9 16C6.65 16 4 13.35 4 10.1C4 6.85 6.65 4.2 9.9 4.2C11.1 4.2 12.2 4.55 13.15 5.18" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                    <path d="M7.6 9.95L9.75 12.1L15.6 6.25" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                  <svg
                    v-else
                    class="h-[15px] w-[15px]"
                    viewBox="0 0 20 20"
                    fill="none"
                    aria-hidden="true"
                  >
                    <circle cx="10" cy="10" r="6" stroke="currentColor" stroke-width="1.5" />
                    <path d="M7.8 7.8L12.2 12.2M12.2 7.8L7.8 12.2" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                  </svg>
                </span>
              </span>
            </span>

            <!-- Hairline Horizontal Leader -->
            <span
              class="au05-leader"
              :class="selectedSlot === idx || isKeyRecordingVisual(idx) ? 'is-active' : ''"
            >
              <span class="au05-leader-line" />
              <span class="au05-leader-dot" />
            </span>

            <!-- Tight Compact Callout Pill with INLINE Secondary Long-Press Chip -->
            <span
              class="au05-callout au05-callout-key"
              :class="
                calloutToneClass(
                  getKeyPreview(idx).tone,
                  selectedSlot === idx,
                  isKeyRecordingVisual(idx)
                )
              "
            >
              <span class="flex min-w-0 items-center justify-between gap-1.5">
                <span class="flex min-w-0 items-center gap-1.5">
                  <span class="au05-slot-tag">K{{ idx + 1 }}</span>
                  <span
                    :data-testid="`deck-key-${idx + 1}-label`"
                    class="truncate text-[12px] font-medium text-[var(--ui-ink)]"
                  >
                    {{ getKeyPreview(idx).label }}
                  </span>

                  <span
                    v-if="isPTTKey(idx)"
                    :data-testid="`deck-key-${idx + 1}-ptt-badge`"
                    class="inline-flex h-[16px] shrink-0 items-center gap-1 rounded-[4px] px-1 text-[9.5px] font-medium"
                    :class="
                      isKeyRecordingVisual(idx)
                        ? 'status-pill-done'
                        : 'bg-[var(--ui-selection)] text-[var(--ui-brand)]'
                    "
                  >
                    <template v-if="isKeyRecordingVisual(idx)">
                      <span class="inline-flex h-2 items-center gap-0.5">
                        <span class="ptt-wave-bar h-1.5" style="animation-delay: 0ms" />
                        <span class="ptt-wave-bar h-2" style="animation-delay: 140ms" />
                        <span class="ptt-wave-bar h-1" style="animation-delay: 280ms" />
                      </span>
                      录音
                    </template>
                    <template v-else>PTT</template>
                  </span>
                </span>

                <span
                  class="h-[5px] w-[5px] shrink-0 rounded-full"
                  :style="{
                    backgroundColor:
                      isKeyRecordingVisual(idx)
                        ? 'var(--ui-done)'
                        : getKeyPreview(idx).tone === 'warning'
                          ? 'var(--ui-waiting)'
                          : getKeyPreview(idx).tone === 'danger'
                            ? 'var(--ui-blocked)'
                            : selectedSlot === idx
                              ? 'var(--ui-brand)'
                              : 'var(--ui-divider)',
                  }"
                />
              </span>

              <!-- Second Line: PTT hotkey subtitle OR Inline Clickable Long-Press Chip -->
              <span class="mt-0.5 flex items-center justify-between gap-1.5">
                <span
                  v-if="isPTTKey(idx)"
                  class="truncate text-[10.5px] text-[var(--ui-muted)]"
                >
                  {{ getKeyPreview(idx).sublabel }}
                </span>
                <template v-else>
                  <button
                    type="button"
                    :data-testid="`deck-key-${idx + 1}-long`"
                    title="预览长按动作"
                    class="au05-inline-long ui-pressable"
                    @pointerdown.stop
                    @keydown.enter.stop.prevent="previewKeyLong(idx)"
                    @keydown.space.stop.prevent="previewKeyLong(idx)"
                    @click.stop="previewKeyLong(idx)"
                  >
                    长按 · {{ actionLabel(layer.keys[idx].long) }}
                  </button>
                </template>
              </span>
            </span>
          </div>

          <div class="h-[8px]" aria-hidden="true" />
        </div>
      </div>

      <!-- Fixed 28px Reserved Virtual Preview Slot (Zero Layout Shift!) -->
      <div class="mt-2.5 flex h-7 w-full max-w-[310px] items-center justify-center">
        <Transition name="preview-pill" mode="out-in">
          <div
            v-if="virtualPreviewMsg"
            :key="virtualPreviewMsg"
            :title="virtualPreviewMsg"
            data-testid="deck-virtual-preview"
            role="status"
            aria-live="polite"
            class="au05-preview-pill"
            :class="`is-${virtualPreviewTone}`"
          >
            <span class="au05-preview-dot" />
            <span class="truncate">{{ virtualPreviewMsg }}</span>
          </div>
          <span v-else key="preview-hint" class="text-[10.5px] text-[var(--ui-muted)] opacity-70">
            点击按键或滚轮预览 · 不触发真实输入
          </span>
        </Transition>
      </div>
    </section>

    <!-- Right Sequoia Inset-Grouped Inspector (264px at 760px, 284px at 860px — ZERO Empty Chasm!) -->
    <section
      class="flex w-[264px] shrink-0 flex-col gap-2.5 overflow-y-auto overscroll-contain border-l border-[var(--ui-divider)] bg-[var(--ui-canvas)] p-3 min-[820px]:w-[284px]"
      data-testid="keymap-editor"
    >
      <!-- Compact Slot Header + GPU 4-Way Segmented Switcher -->
      <div class="flex items-center justify-between gap-2">
        <h3 class="truncate text-[12.5px] font-semibold text-[var(--ui-ink)] tabular-nums text-balance">
          {{ selectedSlot === 'knob' ? '旋钮设置' : `Key ${selectedSlot + 1} 设置` }}
        </h3>

        <div
          role="radiogroup"
          aria-label="选择要配置的按键或旋钮"
          class="seg-track h-6 shrink-0"
          :style="{ '--seg-count': 4, '--seg-index': slotIndex }"
        >
          <span class="seg-thumb" />
          <button
            v-for="idx in keyIndices"
            :key="idx"
            type="button"
            role="radio"
            :aria-checked="selectedSlot === idx"
            class="seg-btn px-2 font-mono text-[10.5px]"
            :class="selectedSlot === idx ? 'is-brand-active' : ''"
            @click="selectedSlot = idx"
          >
            K{{ idx + 1 }}
          </button>
          <button
            type="button"
            role="radio"
            :aria-checked="selectedSlot === 'knob'"
            class="seg-btn px-1.5 text-[10.5px]"
            :class="selectedSlot === 'knob' ? 'is-brand-active' : ''"
            @click="selectedSlot = 'knob'"
          >
            旋钮
          </button>
        </div>
      </div>

      <!-- Animated Slot Body (Card 1: Bindings + Card 2: Real Test directly beneath!) -->
      <Transition name="inspector-glide" mode="out-in">
        <div v-if="selectedSlot !== 'knob'" :key="`slot-${selectedSlot}`" class="flex flex-col gap-2.5">
          <!-- Inset Card 1: Mode & Key Bindings -->
          <div class="ui-group-card space-y-2.5 p-2.5">
            <div
              class="seg-track h-[26px]"
              role="radiogroup"
              aria-label="按键触发模式"
              :style="{ '--seg-count': 2, '--seg-index': isPTTKey(selectedSlot) ? 1 : 0 }"
            >
              <span class="seg-thumb" />
              <button
                type="button"
                role="radio"
                :aria-checked="!isPTTKey(selectedSlot)"
                data-testid="keymap-mode-tap-hold"
                class="seg-btn text-[11.5px]"
                :class="!isPTTKey(selectedSlot) ? 'is-active' : ''"
                @click="updateKeyField(selectedSlot, 'mode', 'tap_hold')"
              >
                短按 / 长按
              </button>
              <button
                type="button"
                role="radio"
                :aria-checked="isPTTKey(selectedSlot)"
                data-testid="keymap-mode-ptt"
                class="seg-btn text-[11.5px]"
                :class="isPTTKey(selectedSlot) ? 'is-brand-active' : ''"
                @click="updateKeyField(selectedSlot, 'mode', 'push_to_talk')"
              >
                按住说话 (PTT)
              </button>
            </div>

            <!-- Contextual Doubao PTT Inspector -->
            <div v-if="isPTTKey(selectedSlot)" class="space-y-2" data-testid="ptt-config-card">
              <div>
                <label for="ptt-trigger-select" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">
                  语音触发热键
                </label>
                <MacSelect
                  id="ptt-trigger-select"
                  test-id="ptt-trigger-select"
                  aria-label="语音触发热键"
                  :model-value="triggerPreset"
                  :options="pttTriggerOptions"
                  @update:model-value="onPresetChange"
                />
              </div>

              <div v-if="triggerPreset === 'custom'">
                <label for="ptt-custom-keys-input" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">
                  自定义组合键（用 + 分隔）
                </label>
                <div class="flex items-center gap-1.5">
                  <input
                    id="ptt-custom-keys-input"
                    v-model="customKeysText"
                    data-testid="ptt-custom-keys-input"
                    placeholder="ctrl+shift+space"
                    class="ui-input w-full font-mono text-[11.5px]"
                    @blur="commitPTT"
                    @keydown.enter.prevent="commitPTT"
                  />
                  <button
                    type="button"
                    data-testid="ptt-save-btn"
                    class="ui-btn-secondary shrink-0"
                    @click="commitPTT"
                  >
                    保存
                  </button>
                </div>
              </div>

              <div class="divide-y divide-[var(--ui-divider-subtle)] border-t border-[var(--ui-divider-subtle)] pt-0.5">
                <label class="flex h-[30px] cursor-pointer items-center justify-between gap-2 text-[11.5px]">
                  <span class="text-[var(--ui-ink)]">自动定位聊天输入框</span>
                  <MacSwitch
                    test-id="ptt-auto-focus-toggle"
                    aria-label="自动定位聊天输入框"
                    :model-value="pttForm.autoFocusInput"
                    @update:model-value="onAutoFocusToggle"
                  />
                </label>

                <div class="flex h-[30px] items-center justify-between gap-2 text-[11.5px]">
                  <label for="ptt-auto-send-input" class="cursor-pointer text-[var(--ui-ink)]">
                    松开后自动回车发送
                  </label>
                  <div class="flex items-center gap-1.5">
                    <div v-if="pttForm.autoSendOnRelease" class="w-[68px]">
                      <MacSelect
                        size="xs"
                        aria-label="自动发送延迟"
                        :model-value="pttForm.autoSendDelayMs"
                        :options="autoSendDelayOptions"
                        @update:model-value="onAutoSendDelayChange"
                      />
                    </div>
                    <MacSwitch
                      id="ptt-auto-send-input"
                      test-id="ptt-auto-send-toggle"
                      aria-label="松开后自动回车发送"
                      :model-value="pttForm.autoSendOnRelease"
                      @update:model-value="onAutoSendToggle"
                    />
                  </div>
                </div>

                <div class="py-1.5">
                  <label class="flex cursor-pointer items-center justify-between gap-2 text-[11.5px]">
                    <span class="text-[var(--ui-ink)]">按下时自动切到豆包</span>
                    <MacSwitch
                      test-id="ptt-switch-ime-toggle"
                      aria-label="按下时自动切到豆包"
                      :model-value="pttForm.switchInputSource"
                      @update:model-value="onSwitchImeToggle"
                    />
                  </label>

                  <input
                    v-if="pttForm.switchInputSource"
                    v-model="pttForm.inputSourceId"
                    type="text"
                    class="ui-input mt-1.5 w-full font-mono text-[11px]"
                    placeholder="com.bytedance.inputmethod.doubaoime"
                    @blur="commitPTT"
                    @keydown.enter.prevent="commitPTT"
                  />
                </div>
              </div>
            </div>

            <!-- Tap / Hold Inspector -->
            <div v-else class="space-y-2">
              <div>
                <label for="keymap-short-select" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">短按动作</label>
                <MacSelect
                  id="keymap-short-select"
                  test-id="keymap-short-select"
                  aria-label="短按动作"
                  :model-value="layer.keys[selectedSlot].short"
                  :options="actionOptions"
                  @update:model-value="updateKeyField(selectedSlot, 'short', $event)"
                />
              </div>

              <div>
                <label for="keymap-long-select" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">长按动作</label>
                <MacSelect
                  id="keymap-long-select"
                  test-id="keymap-long-select"
                  aria-label="长按动作"
                  :model-value="layer.keys[selectedSlot].long"
                  :options="actionOptions"
                  @update:model-value="updateKeyField(selectedSlot, 'long', $event)"
                />
              </div>

              <div>
                <label for="keymap-target-select" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">指定应用</label>
                <MacSelect
                  id="keymap-target-select"
                  aria-label="指定应用"
                  :model-value="layer.keys[selectedSlot].targetOverride ?? ''"
                  :options="targetOverrideOptions"
                  @update:model-value="updateKeyField(selectedSlot, 'targetOverride', $event)"
                />
              </div>
            </div>
          </div>

          <!-- Inset Card 2: Explicit Real-Machine Test Trigger (Directly Beneath Card 1!) -->
          <div class="ui-group-card p-2.5">
            <div class="mb-2 flex items-center justify-between text-[11px]">
              <span class="font-medium text-[var(--ui-ink)]">实机测试触发</span>
              <span class="truncate text-[10.5px] text-[var(--ui-muted)]">
                → {{ activeTarget?.name ?? "目标应用" }}
              </span>
            </div>

            <button
              v-if="isPTTKey(selectedSlot)"
              type="button"
              data-testid="inspector-test-hold"
              :aria-pressed="realPTTHoldIdx === selectedSlot || pttActive"
              class="ui-pressable flex h-7 w-full items-center justify-center gap-1.5 rounded-[6px] text-[11.5px] font-medium select-none touch-none cursor-pointer"
              :class="
                realPTTHoldIdx === selectedSlot || pttActive
                  ? ''
                  : 'bg-[var(--ui-surface)] text-[var(--ui-ink)] hover:bg-[var(--ui-hover)]'
              "
              :style="
                realPTTHoldIdx === selectedSlot || pttActive
                  ? {
                      background: 'var(--ui-card-done)',
                      color: 'var(--ui-done)',
                      boxShadow: '0 0 0 1px var(--ui-done)',
                    }
                  : {
                      boxShadow: 'var(--ui-shadow-control)',
                    }
              "
              @pointerdown="onRealPTTDown(selectedSlot, $event)"
              @pointerup="onRealPTTUp(selectedSlot, $event)"
              @pointercancel="releaseRealPTT"
              @keydown.enter.prevent="onRealPTTKeydown(selectedSlot, $event)"
              @keydown.space.prevent="onRealPTTKeydown(selectedSlot, $event)"
              @keyup.enter="onRealPTTKeyup(selectedSlot)"
              @keyup.space="onRealPTTKeyup(selectedSlot)"
              @blur="releaseRealPTT"
            >
              <template v-if="realPTTHoldIdx === selectedSlot || pttActive">
                <span class="inline-flex h-2.5 items-center gap-0.5">
                  <span class="ptt-wave-bar h-1.5" style="animation-delay: 0ms" />
                  <span class="ptt-wave-bar h-2.5" style="animation-delay: 140ms" />
                  <span class="ptt-wave-bar h-1.5" style="animation-delay: 280ms" />
                </span>
                松开结束实机说话
              </template>
              <template v-else>
                <svg class="h-[13px] w-[13px] shrink-0 opacity-75" viewBox="0 0 20 20" fill="none" aria-hidden="true">
                  <rect x="7.5" y="3.25" width="5" height="8.5" rx="2.5" stroke="currentColor" stroke-width="1.5" />
                  <path d="M5 9.75C5 12.5114 7.23858 14.75 10 14.75C12.7614 14.75 15 12.5114 15 9.75" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                  <path d="M10 14.75V17.25" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                </svg>
                <span>按住实机测试说话</span>
              </template>
            </button>

            <div v-else class="flex items-center gap-1.5">
              <button
                type="button"
                data-testid="inspector-test-trigger"
                class="ui-btn-secondary h-7 flex-1 text-[11.5px]"
                @click="executeRealTrigger(selectedSlot, 'short_press')"
              >
                实机短按（{{ getKeyPreview(selectedSlot).label }}）
              </button>
              <button
                type="button"
                data-testid="inspector-test-long"
                class="ui-btn-secondary h-7 shrink-0 px-2.5 text-[11.5px]"
                @click="executeRealTrigger(selectedSlot, 'long_press')"
              >
                长按
              </button>
            </div>

            <div class="mt-2 flex h-4 items-center justify-between text-[10.5px]">
              <span class="text-[var(--ui-muted)]">修改即时生效</span>
              <Transition name="icon-morph" mode="out-in">
                <span
                  v-if="savedWhisper"
                  key="saved"
                  data-testid="inspector-saved-whisper"
                  class="inline-flex items-center gap-1 font-medium"
                  style="color: var(--ui-done);"
                >
                  <svg class="h-3 w-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                    <path d="M2.5 6.3L4.9 8.7L9.5 3.6" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                  已保存
                </span>
                <span v-else key="idle" data-testid="inspector-saved-whisper" class="opacity-0">已保存</span>
              </Transition>
            </div>
          </div>
        </div>

        <!-- Knob Inspector -->
        <div v-else key="slot-knob" class="flex flex-col gap-2.5">
          <div class="ui-group-card space-y-2 p-2.5">
            <div>
              <label for="keymap-knob-cw-select" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">顺时针旋转 (CW)</label>
              <MacSelect
                id="keymap-knob-cw-select"
                test-id="keymap-knob-cw-select"
                aria-label="顺时针旋转"
                :model-value="layer.knob.cw"
                :options="actionOptions"
                @update:model-value="updateKnobField('cw', $event)"
              />
            </div>

            <div>
              <label for="keymap-knob-ccw-select" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">逆时针旋转 (CCW)</label>
              <MacSelect
                id="keymap-knob-ccw-select"
                test-id="keymap-knob-ccw-select"
                aria-label="逆时针旋转"
                :model-value="layer.knob.ccw"
                :options="actionOptions"
                @update:model-value="updateKnobField('ccw', $event)"
              />
            </div>

            <div>
              <label for="keymap-knob-press-select" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">旋钮短按</label>
              <MacSelect
                id="keymap-knob-press-select"
                aria-label="旋钮短按"
                :model-value="layer.knob.press"
                :options="actionOptions"
                @update:model-value="updateKnobField('press', $event)"
              />
            </div>

            <div>
              <label for="keymap-knob-long-select" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">旋钮长按</label>
              <MacSelect
                id="keymap-knob-long-select"
                aria-label="旋钮长按"
                :model-value="layer.knob.longPress"
                :options="actionOptions"
                @update:model-value="updateKnobField('longPress', $event)"
              />
            </div>
          </div>

          <div class="ui-group-card p-2.5">
            <div class="mb-2 flex items-center justify-between text-[11px]">
              <span class="font-medium text-[var(--ui-ink)]">实机测试触发</span>
              <span class="truncate text-[10.5px] text-[var(--ui-muted)]">
                → {{ activeTarget?.name ?? "目标应用" }}
              </span>
            </div>

            <div class="flex items-center gap-1.5">
              <button
                type="button"
                data-testid="inspector-test-trigger"
                class="ui-btn-secondary h-7 flex-1 text-[11.5px]"
                @click="executeRealTrigger(3, 'short_press')"
              >
                实机按压
              </button>
              <button
                type="button"
                data-testid="inspector-test-long"
                class="ui-btn-secondary h-7 shrink-0 px-2 text-[11.5px]"
                @click="executeRealTrigger(3, 'long_press')"
              >
                长按
              </button>
              <button
                type="button"
                title="实机逆时针旋转"
                class="ui-btn-secondary h-7 shrink-0 px-2"
                @click="executeRealTrigger(5, 'rotate_ccw')"
              >
                ↺
              </button>
              <button
                type="button"
                title="实机顺时针旋转"
                class="ui-btn-secondary h-7 shrink-0 px-2"
                @click="executeRealTrigger(4, 'rotate_cw')"
              >
                ↻
              </button>
            </div>

            <div class="mt-2 flex h-4 items-center justify-between text-[10.5px]">
              <span class="text-[var(--ui-muted)]">修改即时生效</span>
              <Transition name="icon-morph" mode="out-in">
                <span
                  v-if="savedWhisper"
                  key="saved"
                  data-testid="inspector-saved-whisper"
                  class="inline-flex items-center gap-1 font-medium"
                  style="color: var(--ui-done);"
                >
                  <svg class="h-3 w-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                    <path d="M2.5 6.3L4.9 8.7L9.5 3.6" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                  已保存
                </span>
                <span v-else key="idle" data-testid="inspector-saved-whisper" class="opacity-0">已保存</span>
              </Transition>
            </div>
          </div>
        </div>
      </Transition>
    </section>
  </div>
</template>

<style scoped>
/* ============================================================================
   Compact Jewel Vertical AU05 Studio Stage (84 × 278px, Concentric Radii)
   Zero filter:blur GPU loops · Zero box-shadow transitions · 100% GPU Motion
   ============================================================================ */

.studio-stage {
  background-image:
    radial-gradient(var(--studio-grid-dot) 1px, transparent 1px),
    var(--studio-stage-bg);
  background-size: 16px 16px, 100% 100%;
}

.au05-stage {
  position: relative;
  width: 288px;
}

@media (min-width: 820px) {
  .au05-stage {
    width: 306px;
  }
}

/* Soft Multi-Stop Radial Aura Layers (Zero filter:blur, Opacity-Only Crossfade) */
.au05-aura-layer {
  position: absolute;
  left: -38px;
  top: -22px;
  width: 160px;
  height: 322px;
  border-radius: 9999px;
  pointer-events: none;
  z-index: 0;
  opacity: 0;
  transition: opacity var(--dur-view) var(--ease-glide);
}

.au05-aura-layer.is-on {
  opacity: 1;
}

.au05-aura-idle {
  background: radial-gradient(ellipse at center, var(--aura-idle) 0%, transparent 70%);
}
.au05-aura-doing {
  background: radial-gradient(ellipse at center, var(--aura-doing) 0%, transparent 70%);
}
.au05-aura-waiting {
  background: radial-gradient(ellipse at center, var(--aura-waiting) 0%, transparent 70%);
}
.au05-aura-done {
  background: radial-gradient(ellipse at center, var(--aura-done) 0%, transparent 70%);
}
.au05-aura-blocked {
  background: radial-gradient(ellipse at center, var(--aura-blocked) 0%, transparent 70%);
}

/* Vertical CNC-Aluminum Chassis (84 × 278px, R = 16px) */
.au05-bar-bg {
  position: absolute;
  top: 0;
  bottom: 0;
  left: 0;
  width: 84px;
  border-radius: var(--r-chassis);
  background: linear-gradient(
    180deg,
    var(--hw-alu-top) 0%,
    var(--hw-alu-mid) 46%,
    var(--hw-alu-bot) 100%
  );
  box-shadow: var(--hw-alu-shadow);
  pointer-events: none;
  z-index: 1;
}

.au05-top-head {
  padding: 8px 10px 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
}

.au05-engraving {
  font-family: var(--ui-mono);
  font-size: 7.5px;
  font-weight: 600;
  letter-spacing: 0.14em;
  color: var(--hw-engrave);
  line-height: 1;
}

.au05-led {
  width: 5px;
  height: 5px;
  border-radius: 9999px;
  transition:
    background-color var(--dur-base) var(--ease-glide),
    opacity var(--dur-base) var(--ease-glide);
}

/* 6 Vertical Pill-Shaped Microphone Grille Slots (||||||) */
.au05-grille {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 4.5px;
}

.au05-grille-slot {
  width: 3px;
  height: 13px;
  border-radius: 999px;
  background: var(--hw-grille-slot);
  box-shadow: inset 0 1px 1.5px rgba(0, 0, 0, 0.7), 0 1px 0 var(--hw-grille-edge);
}

/* Concentric Recessed Vertical Keywell: 10px outer = 8px keycap + 2px pad */
.au05-keywell {
  position: absolute;
  left: 17px;
  width: 50px;
  top: 120px;
  height: 150px;
  border-radius: var(--r-card);
  background: var(--hw-keywell-bg);
  box-shadow: inset 0 1px 2px rgba(0, 0, 0, 0.36);
}

.au05-rows {
  position: relative;
  z-index: 2;
  display: flex;
  flex-direction: column;
}

.au05-row {
  display: flex;
  align-items: center;
  min-width: 0;
}

.au05-hw-col {
  width: 84px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
}

/* Glowing Directional Sweep Arc Around Knob */
.au05-knob-arc {
  position: absolute;
  width: 74px;
  height: 74px;
  pointer-events: none;
  opacity: 0;
  transition: opacity var(--dur-fast) var(--ease-glide);
}

.au05-knob-arc.is-cw,
.au05-knob-arc.is-ccw {
  opacity: 0.92;
}

/* Flush Circular Machined Aluminum Rotary Knob (66 × 66px) */
.au05-knob {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 66px;
  height: 66px;
  border-radius: 9999px;
  border: 1.5px solid var(--hw-knob-ring);
  background: var(--hw-knob-face);
  box-shadow: var(--hw-knob-shadow);
  cursor: pointer;
  user-select: none;
  transition:
    transform var(--dur-micro) var(--ease-out-quart),
    border-color var(--dur-instant) var(--ease-out-quart);
}

.au05-knob:hover {
  border-color: color-mix(in srgb, var(--ui-brand) 55%, var(--hw-knob-ring));
}

.au05-knob:focus-visible {
  outline: 2px solid var(--ui-focus);
  outline-offset: 2px;
}

.au05-knob.is-active {
  border-color: var(--ui-brand);
}

.au05-knob.is-pressed {
  transform: scale(0.955);
}

.au05-knob-rotor {
  position: absolute;
  inset: 0;
  border-radius: 9999px;
  pointer-events: none;
}

.au05-tick {
  position: absolute;
  background: var(--hw-knob-tick);
  border-radius: 999px;
  transition: background-color var(--dur-instant) var(--ease-out-quart);
}

.au05-knob.is-tick-flash .au05-tick {
  background: var(--ui-brand);
}

.au05-tick-n {
  top: 5px;
  left: 50%;
  width: 1.5px;
  height: 6px;
  transform: translateX(-50%);
  background: var(--ui-brand);
}
.au05-tick-s {
  bottom: 5px;
  left: 50%;
  width: 1.5px;
  height: 5px;
  transform: translateX(-50%);
}
.au05-tick-e {
  right: 5px;
  top: 50%;
  width: 5px;
  height: 1.5px;
  transform: translateY(-50%);
}
.au05-tick-w {
  left: 5px;
  top: 50%;
  width: 5px;
  height: 1.5px;
  transform: translateY(-50%);
}

.au05-knob-center {
  width: 11px;
  height: 11px;
  border-radius: 9999px;
  border: 1px solid color-mix(in srgb, var(--hw-knob-tick) 35%, transparent);
  background: color-mix(in srgb, var(--hw-alu-top) 60%, transparent);
}

/* Unified Key Row Interactive Container (role="button", valid HTML5 with inline long-press button!) */
.au05-key-row {
  display: flex;
  align-items: center;
  min-width: 0;
  text-align: left;
  cursor: pointer;
  user-select: none;
  touch-action: none;
}

.au05-key-row:focus-visible {
  outline: none;
}

.au05-key-row:focus-visible .au05-callout {
  outline: 2px solid var(--ui-focus);
  outline-offset: 1px;
}

/* Keycap Ripple (240ms GPU) & PTT Pulse Halo */
.au05-keycap-ripple {
  position: absolute;
  width: 46px;
  height: 46px;
  border-radius: var(--r-md);
  border: 2px solid var(--ui-brand);
  pointer-events: none;
  z-index: 3;
}

.au05-ptt-halo {
  position: absolute;
  width: 48px;
  height: 48px;
  border-radius: var(--r-md);
  border: 1.5px solid var(--ui-done);
  background: color-mix(in srgb, var(--ui-done) 14%, transparent);
  pointer-events: none;
  z-index: 0;
}

/* Concentric Square Ivory Keycap: 8px outer = 4px inner dish + 4px wall! */
.au05-keycap {
  position: relative;
  z-index: 2;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 46px;
  height: 46px;
  border-radius: var(--r-md);
  border: 1px solid var(--hw-keycap-border);
  background: var(--hw-keycap-bg);
  box-shadow: var(--hw-keycap-shadow);
  padding: 4px;
  color: var(--hw-keycap-ink);
  transition:
    transform 110ms var(--ease-out-quart),
    border-color var(--dur-instant) var(--ease-out-quart),
    color var(--dur-instant) var(--ease-out-quart);
}

/* Composited inner press tint overlay (Zero box-shadow animation!) */
.au05-keycap::after {
  content: "";
  position: absolute;
  inset: 0;
  border-radius: inherit;
  background: var(--hw-keycap-press-tint);
  opacity: 0;
  pointer-events: none;
  transition: opacity 110ms var(--ease-out-quart);
}

.au05-keycap.is-pressed {
  transform: translate3d(0, 2px, 0) scale(0.965);
}

.au05-keycap.is-pressed::after {
  opacity: 1;
}

.au05-keycap-dish {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  height: 100%;
  border-radius: var(--r-xs);
  background: var(--hw-keycap-dish);
  box-shadow: inset 0 1px 1.5px rgba(0, 0, 0, 0.06);
}

.au05-keycap.is-selected {
  border-color: var(--ui-brand);
}
.au05-keycap.is-tone-success {
  border-color: var(--ui-done);
  color: var(--ui-done);
}
.au05-keycap.is-tone-warning {
  border-color: var(--ui-waiting);
  color: var(--ui-waiting);
}
.au05-keycap.is-tone-danger {
  border-color: var(--ui-blocked);
  color: var(--ui-blocked);
}

/* Hairline Horizontal Leader Connector */
.au05-leader {
  display: flex;
  align-items: center;
  width: 12px;
  flex-shrink: 0;
}

@media (min-width: 820px) {
  .au05-leader {
    width: 18px;
  }
}

.au05-leader-line {
  flex: 1 1 auto;
  height: 1px;
  background: var(--ui-divider);
  transition: background-color var(--dur-instant) var(--ease-out-quart);
}

.au05-leader-dot {
  width: 4px;
  height: 4px;
  border-radius: 9999px;
  background: var(--ui-divider);
  margin-left: -1px;
  transition: background-color var(--dur-instant) var(--ease-out-quart);
}

.au05-leader.is-active .au05-leader-line,
.au05-leader.is-active .au05-leader-dot,
.au05-key-row:hover .au05-leader-line,
.au05-key-row:hover .au05-leader-dot {
  background: var(--ui-brand);
}

/* Tight Elevated Weave Callout Pill (192px narrow / 204px default, R = 10px) */
.au05-callout {
  position: relative;
  display: flex;
  flex-direction: column;
  justify-content: center;
  flex: 1 1 auto;
  min-width: 0;
  border-radius: var(--r-card);
  background: var(--ui-surface);
  box-shadow: var(--ui-shadow-card);
  cursor: pointer;
  transition: background-color var(--dur-instant) var(--ease-out-quart);
}

.au05-callout-knob {
  padding: 6px 8px;
}

.au05-callout-key {
  height: 46px;
  padding: 0 9px;
}

.au05-callout::after {
  content: "";
  position: absolute;
  inset: 0;
  border-radius: inherit;
  box-shadow: var(--ui-shadow-card-hover);
  opacity: 0;
  pointer-events: none;
  transition: opacity var(--dur-fast) var(--ease-glide);
}

.au05-key-row:hover .au05-callout::after,
.au05-callout:hover::after {
  opacity: 1;
}

.callout-selected {
  background: var(--hw-key-selected-bg);
  box-shadow: var(--ui-ring-brand), var(--ui-shadow-card);
}
.callout-selected::after {
  opacity: 0 !important;
}

.callout-tone-success {
  background: var(--ui-card-done);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--ui-done) 42%, transparent), var(--ui-shadow-card);
}

.callout-tone-warning {
  background: var(--ui-card-waiting);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--ui-waiting) 42%, transparent), var(--ui-shadow-card);
}

.callout-tone-danger {
  background: var(--ui-card-blocked);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--ui-blocked) 42%, transparent), var(--ui-shadow-card);
}

.au05-slot-tag {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 16px;
  padding: 0 4.5px;
  border-radius: var(--r-xs);
  background: var(--hw-chip-bg);
  color: var(--hw-chip-ink);
  font-family: var(--ui-mono);
  font-size: 9.5px;
  font-weight: 600;
  line-height: 1;
  flex-shrink: 0;
}

/* Inline Secondary Long-Press Trigger Chip (Kills Dangling External Buttons!) */
.au05-inline-long {
  display: inline-flex;
  align-items: center;
  height: 17px;
  padding: 0 5px;
  margin-left: -5px;
  border: 0;
  border-radius: var(--r-xs);
  background: transparent;
  color: var(--ui-muted);
  font-size: 10.5px;
  font-weight: 500;
  line-height: 1;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: pointer;
}

.au05-inline-long:hover {
  background: var(--ui-hover);
  color: var(--ui-brand);
}

/* Compact 20px Integrated Knob Micro Controls (Concentric: 10px card - 6px pad = 4px) */
.au05-knob-controls {
  display: inline-flex;
  align-items: center;
  height: 20px;
  width: 100%;
  border-radius: var(--r-xs);
  background: var(--ui-control);
  box-shadow: inset 0 0 0 1px var(--ui-divider-subtle);
  overflow: hidden;
}

.au05-knob-ctrl {
  flex: 1 1 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  padding: 0 4px;
  border: 0;
  background: transparent;
  color: var(--ui-muted);
  font-size: 10px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  transition:
    transform var(--dur-micro) var(--ease-out-quart),
    background-color var(--dur-instant) var(--ease-out-quart),
    color var(--dur-instant) var(--ease-out-quart);
}

.au05-knob-ctrl + .au05-knob-ctrl {
  border-left: 1px solid var(--ui-divider-subtle);
}

.au05-knob-ctrl:hover {
  background: var(--ui-hover);
  color: var(--ui-ink);
}

.au05-knob-ctrl:active {
  transform: scale(0.96);
}

.au05-knob-ctrl.is-accent {
  color: var(--ui-brand);
}

/* Floating Virtual Preview Feedback Pill */
.au05-preview-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  height: 24px;
  padding: 0 9px;
  border-radius: var(--r-md);
  background: var(--ui-elevated);
  color: var(--ui-ink);
  font-size: 11px;
  font-weight: 500;
  white-space: nowrap;
  box-shadow: var(--ui-shadow-menu);
}

.au05-preview-dot {
  width: 6px;
  height: 6px;
  border-radius: 9999px;
  flex-shrink: 0;
  background: var(--ui-brand);
}

.au05-preview-pill.is-success {
  background: var(--ui-card-done);
  color: var(--ui-done);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--ui-done) 38%, transparent), var(--ui-shadow-card);
}
.au05-preview-pill.is-success .au05-preview-dot { background: var(--ui-done); }

.au05-preview-pill.is-warning {
  background: var(--ui-card-waiting);
  color: var(--ui-waiting);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--ui-waiting) 38%, transparent), var(--ui-shadow-card);
}
.au05-preview-pill.is-warning .au05-preview-dot { background: var(--ui-waiting); }

.au05-preview-pill.is-danger {
  background: var(--ui-card-blocked);
  color: var(--ui-blocked);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--ui-blocked) 38%, transparent), var(--ui-shadow-card);
}
.au05-preview-pill.is-danger .au05-preview-dot { background: var(--ui-blocked); }
</style>
