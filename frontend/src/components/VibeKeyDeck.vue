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
import { formatDeviceStatusPill, resolveKeyPreviewClient } from "../lib/studioHelpers";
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
  resetLayer: [layerIndex: number];
}>();

type SelectedSlot = 0 | 1 | 2 | "knob";

const selectedSlot = ref<SelectedSlot>(0);
const localPressed = ref<Set<ControlIndex>>(new Set());
const activePTTHoldIdx = ref<0 | 1 | 2 | null>(null);
const knobAngle = ref(0);
const knobPulseDir = ref<"cw" | "ccw" | null>(null);
const savedWhisper = ref(false);

let knobPulseTimer: ReturnType<typeof setTimeout> | null = null;
const holdTimers = new Map<ControlIndex, ReturnType<typeof setTimeout>>();
const holdFiredControls = new Set<ControlIndex>();
let savedTimer: ReturnType<typeof setTimeout> | null = null;

function flashSavedWhisper() {
  savedWhisper.value = true;
  if (savedTimer) clearTimeout(savedTimer);
  savedTimer = setTimeout(() => {
    savedWhisper.value = false;
  }, 1600);
}

// ---- Contextual Doubao PTT Form (Instant Auto-Save) ----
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
    // Error toast is shown by App.vue; keep lastSyncedPttJson untouched so user can fix and retry.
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

// ---- Dynamic Visual State ----
const ledGlow = computed(() => {
  if (!props.device.connected || props.device.settings.ledMode === "always_off") {
    return "var(--ui-muted)";
  }
  if (props.pttActive) return "var(--ui-done)";
  const status: AgentStatus = props.activeTarget?.status ?? "idle";
  return getStatusMeta(status).glowColor;
});

const ledShouldBreathe = computed(() => {
  if (!props.device.connected || props.device.settings.ledMode === "always_off") return false;
  const st = props.activeTarget?.status;
  return props.pttActive || st === "running" || st === "waiting_approval";
});

const deviceStatusText = computed(() => formatDeviceStatusPill(props.device));

const isPressed = (idx: ControlIndex) =>
  localPressed.value.has(idx) || props.device.pressedControls.includes(idx);

const isPTTKey = (idx: 0 | 1 | 2) => props.layer.keys[idx]?.mode === "push_to_talk";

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

function releaseActivePTT() {
  if (activePTTHoldIdx.value === null) return;
  const idx = activePTTHoldIdx.value;
  activePTTHoldIdx.value = null;
  const next = new Set(localPressed.value);
  next.delete(idx);
  localPressed.value = next;
  emit("keyHold", idx, false);
}

function clearAllHoldTimers() {
  for (const timer of holdTimers.values()) {
    clearTimeout(timer);
  }
  holdTimers.clear();
  holdFiredControls.clear();
  if (localPressed.value.size > 0) {
    localPressed.value = new Set();
  }
}

function onWindowBlur() {
  releaseActivePTT();
  clearAllHoldTimers();
}

function onVisibilityChange() {
  if (document.hidden) {
    releaseActivePTT();
    clearAllHoldTimers();
  }
}

function onKeyPointerDown(idx: 0 | 1 | 2, ev: PointerEvent) {
  selectedSlot.value = idx;
  if (isPTTKey(idx)) {
    const target = ev.currentTarget as HTMLElement | null;
    try {
      target?.setPointerCapture(ev.pointerId);
    } catch {
      // ignore synthetic events
    }
    if (activePTTHoldIdx.value !== idx) {
      if (activePTTHoldIdx.value !== null) releaseActivePTT();
      localPressed.value = new Set(localPressed.value).add(idx);
      activePTTHoldIdx.value = idx;
      emit("keyHold", idx, true);
    }
    return;
  }
  startHold(idx, ev);
}

function onKeyPointerUp(idx: 0 | 1 | 2, ev: PointerEvent) {
  if (isPTTKey(idx)) {
    const target = ev.currentTarget as HTMLElement | null;
    try {
      if (target?.hasPointerCapture(ev.pointerId)) {
        target.releasePointerCapture(ev.pointerId);
      }
    } catch {
      // ignore
    }
    if (activePTTHoldIdx.value === idx) {
      releaseActivePTT();
    }
    return;
  }
  endHold(idx, ev);
}

function onKeyPointerCancel(idx: 0 | 1 | 2) {
  if (isPTTKey(idx)) {
    if (activePTTHoldIdx.value === idx) {
      releaseActivePTT();
    }
    return;
  }
  cancelHold(idx);
}

function onKeyKeydown(idx: 0 | 1 | 2, ev: KeyboardEvent) {
  if (ev.repeat) return;
  selectedSlot.value = idx;
  if (isPTTKey(idx)) {
    if (activePTTHoldIdx.value !== idx) {
      if (activePTTHoldIdx.value !== null) releaseActivePTT();
      localPressed.value = new Set(localPressed.value).add(idx);
      activePTTHoldIdx.value = idx;
      emit("keyHold", idx, true);
    }
    return;
  }
  emit("trigger", idx, "short_press");
}

function onKeyKeyup(idx: 0 | 1 | 2) {
  if (isPTTKey(idx) && activePTTHoldIdx.value === idx) {
    releaseActivePTT();
  }
}

function startHold(control: 0 | 1 | 2 | 3, ev?: PointerEvent) {
  if (ev) {
    const target = ev.currentTarget as HTMLElement | null;
    try {
      target?.setPointerCapture(ev.pointerId);
    } catch {
      // ignore synthetic events
    }
  }
  holdFiredControls.delete(control);
  localPressed.value = new Set(localPressed.value).add(control);
  selectedSlot.value = control === 3 ? "knob" : control;
  const existing = holdTimers.get(control);
  if (existing) clearTimeout(existing);
  const timer = setTimeout(() => {
    holdTimers.delete(control);
    holdFiredControls.add(control);
    emit("trigger", control, "long_press");
  }, 460);
  holdTimers.set(control, timer);
}

function endHold(control: 0 | 1 | 2 | 3, ev?: PointerEvent) {
  if (ev) {
    const target = ev.currentTarget as HTMLElement | null;
    try {
      if (target?.hasPointerCapture(ev.pointerId)) {
        target.releasePointerCapture(ev.pointerId);
      }
    } catch {
      // ignore
    }
  }
  const existing = holdTimers.get(control);
  if (existing) {
    clearTimeout(existing);
    holdTimers.delete(control);
  }
  const next = new Set(localPressed.value);
  const wasPressed = next.delete(control);
  localPressed.value = next;
  const firedLong = holdFiredControls.delete(control);
  if (wasPressed && !firedLong) {
    emit("trigger", control, "short_press");
  }
}

function cancelHold(control: 0 | 1 | 2 | 3) {
  const existing = holdTimers.get(control);
  if (existing) {
    clearTimeout(existing);
    holdTimers.delete(control);
  }
  holdFiredControls.delete(control);
  const next = new Set(localPressed.value);
  next.delete(control);
  localPressed.value = next;
}

function triggerQuickLong(control: 0 | 1 | 2 | 3) {
  selectedSlot.value = control === 3 ? "knob" : control;
  emit("trigger", control, "long_press");
}

function rotateKnob(dir: "cw" | "ccw") {
  selectedSlot.value = "knob";
  knobAngle.value += dir === "cw" ? 24 : -24;
  knobPulseDir.value = dir;
  if (knobPulseTimer) clearTimeout(knobPulseTimer);
  knobPulseTimer = setTimeout(() => {
    knobPulseDir.value = null;
  }, 240);
  emit("trigger", dir === "cw" ? 4 : 5, dir === "cw" ? "rotate_cw" : "rotate_ccw");
}

function onKnobWheel(ev: WheelEvent) {
  if (Math.abs(ev.deltaY) < 2) return;
  rotateKnob(ev.deltaY > 0 ? "cw" : "ccw");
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
  releaseActivePTT();
  clearAllHoldTimers();
  if (knobPulseTimer) clearTimeout(knobPulseTimer);
  if (savedTimer) clearTimeout(savedTimer);
});
</script>

<template>
  <div class="grid h-full grid-cols-1 min-[880px]:grid-cols-12">
    <!-- Left: Apple Configurator / Real Vertical CNC-Aluminum AU05 Stage (Flat Paper Canvas) -->
    <section
      class="flex flex-col justify-between p-5 min-[880px]:col-span-7 min-[880px]:border-r min-[880px]:border-[var(--ui-line)]"
      data-testid="vibe-key-deck"
    >
      <!-- Quiet Stage Header -->
      <div class="mb-4 flex items-center justify-between gap-3">
        <div class="min-w-0">
          <h2 class="text-[13px] font-medium text-[var(--ui-ink)]">AU05 Vibe Key</h2>
          <p class="mt-0.5 text-[11px] text-[var(--ui-muted)]">
            键帽随助手状态实时变化 · 按住 K1 语音说话 · 滚轮控制旋钮
          </p>
        </div>

        <div class="flex shrink-0 items-center gap-1.5">
          <span
            data-testid="ptt-active-badge"
            class="status-pill"
            :class="pttActive ? 'status-pill-done' : 'status-pill-todo'"
          >
            <span
              class="h-1.5 w-1.5 rounded-full"
              :class="pttActive ? 'status-dot-done' : 'status-dot-todo'"
            />
            {{ pttActive ? "录音中" : `L${layer.index + 1}` }}
          </span>

          <div class="inline-flex h-5 shrink-0 items-center gap-1.5 rounded-[4px] bg-[var(--ui-control)] px-2 text-[11px] text-[var(--ui-ink-secondary)] tabular-nums">
            <span
              class="h-1.5 w-1.5 rounded-full transition-colors"
              :style="{ backgroundColor: ledGlow }"
            />
            <span class="whitespace-nowrap">{{ deviceStatusText }}</span>
          </div>
        </div>
      </div>

      <!-- Vertical Real AU05 Hardware + Horizontally Aligned Callouts -->
      <div class="my-auto flex items-center justify-center py-1">
        <div class="au05-stage">
          <!-- Continuous Vertical CNC-Aluminum Chassis Backdrop (108px wide, exact 1:3.4 real ratio) -->
          <div class="au05-bar-bg" aria-hidden="true">
            <!-- Top Engraving + Discrete LED + 6 Vertical Pill Microphone Grille Slots -->
            <div class="au05-top-head">
              <div class="flex items-center justify-center gap-1.5">
                <span class="au05-engraving">VIBE KEY</span>
                <span
                  data-testid="deck-led-bar"
                  class="au05-led"
                  :class="ledShouldBreathe ? 'animate-led-breathe' : ''"
                  :style="{
                    backgroundColor: ledGlow,
                    opacity: device.settings.ledMode === 'always_off' ? 0.2 : Math.max(0.5, device.settings.ledBrightness / 100),
                  }"
                />
              </div>
              <div class="au05-grille">
                <span v-for="slot in grilleSlots" :key="slot" class="au05-grille-slot" />
              </div>
            </div>

            <!-- Subtle Recessed Vertical Keywell Behind Keys 1–3 -->
            <div class="au05-keywell" />
          </div>

          <!-- Interactive Aligned Rows (Knob + Key 1 + Key 2 + Key 3) -->
          <div class="au05-rows">
            <!-- Top Spacer Matching Engraving & Mic Grille (62px) -->
            <div class="h-[62px]" aria-hidden="true" />

            <!-- ROW 0: Flush Circular Machined Rotary Knob + Callout -->
            <div class="au05-row h-[96px]" @wheel.prevent="onKnobWheel">
              <!-- Hardware Knob Column (108px) -->
              <div class="au05-hw-col">
                <button
                  type="button"
                  data-testid="deck-knob-press"
                  aria-label="AU05 旋钮按压"
                  :aria-pressed="isPressed(3)"
                  class="au05-knob"
                  :class="[
                    isPressed(3) ? 'is-pressed' : '',
                    selectedSlot === 'knob' || knobPulseDir ? 'is-active' : '',
                  ]"
                  @pointerdown="startHold(3, $event)"
                  @pointerup="endHold(3, $event)"
                  @pointercancel="cancelHold(3)"
                  @pointerleave="cancelHold(3)"
                  @keydown.enter.prevent="emit('trigger', 3, 'short_press')"
                  @keydown.space.prevent="emit('trigger', 3, 'short_press')"
                >
                  <!-- Rotating Brushed Dial & 4 Cardinal Ticks (N/E/S/W) -->
                  <span
                    class="au05-knob-rotor"
                    :style="{
                      transform: `rotate(${knobAngle}deg)`,
                      transition: 'transform 0.2s var(--motion-ease)',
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

              <!-- Horizontal Hairline Leader -->
              <div class="au05-leader" :class="selectedSlot === 'knob' || knobPulseDir ? 'is-active' : ''">
                <span class="au05-leader-line" />
                <span class="au05-leader-dot" />
              </div>

              <!-- Right Callout Card + Micro Controls -->
              <div
                class="au05-callout"
                :class="selectedSlot === 'knob' ? 'callout-selected' : 'callout-default'"
                @click="selectedSlot = 'knob'"
              >
                <div class="flex items-center justify-between gap-2">
                  <div class="min-w-0">
                    <div class="flex items-center gap-1.5">
                      <span class="au05-slot-tag">旋钮</span>
                      <span class="truncate text-[12px] font-medium text-[var(--ui-ink)]">
                        {{ actionLabel(layer.knob.press) }}
                      </span>
                    </div>
                    <div class="mt-0.5 truncate text-[11px] text-[var(--ui-muted)]">
                      长按 {{ actionLabel(layer.knob.longPress) }} · 滚轮旋转
                    </div>
                  </div>
                </div>

                <div class="au05-knob-controls mt-2" @click.stop>
                  <button
                    type="button"
                    data-testid="deck-knob-ccw"
                    class="au05-knob-ctrl"
                    @click="rotateKnob('ccw')"
                  >
                    ↺ {{ actionLabel(layer.knob.ccw) }}
                  </button>
                  <button
                    type="button"
                    data-testid="deck-knob-long"
                    class="au05-knob-ctrl is-accent"
                    @click="triggerQuickLong(3)"
                  >
                    切层
                  </button>
                  <button
                    type="button"
                    data-testid="deck-knob-cw"
                    class="au05-knob-ctrl"
                    @click="rotateKnob('cw')"
                  >
                    {{ actionLabel(layer.knob.cw) }} ↻
                  </button>
                </div>
              </div>
            </div>

            <!-- Gap Between Knob & Keywell (14px) -->
            <div class="h-[14px]" aria-hidden="true" />

            <!-- ROWS 1-3: 3 Vertically Stacked Square Ivory Mechanical Keycaps + Aligned Callouts -->
            <div
              v-for="idx in keyIndices"
              :key="idx"
              class="au05-row h-[62px]"
            >
              <!-- Unified Interactive Keycap + Leader + Callout Button -->
              <button
                type="button"
                :data-testid="`deck-key-${idx + 1}`"
                :aria-pressed="isPressed(idx) || (isPTTKey(idx) && (pttActive || activePTTHoldIdx === idx))"
                class="au05-key-row-btn"
                @pointerdown="onKeyPointerDown(idx, $event)"
                @pointerup="onKeyPointerUp(idx, $event)"
                @pointercancel="onKeyPointerCancel(idx)"
                @pointerleave="!isPTTKey(idx) && cancelHold(idx)"
                @keydown.enter.prevent="onKeyKeydown(idx, $event)"
                @keydown.space.prevent="onKeyKeydown(idx, $event)"
                @keyup.enter="onKeyKeyup(idx)"
                @keyup.space="onKeyKeyup(idx)"
                @blur="isPTTKey(idx) && activePTTHoldIdx === idx && releaseActivePTT()"
              >
                <!-- Left Hardware Column: Sculpted 56x56 Square Ivory Keycap -->
                <span class="au05-hw-col">
                  <span
                    class="au05-keycap"
                    :class="[
                      keycapToneClass(
                        getKeyPreview(idx).tone,
                        selectedSlot === idx,
                        isPTTKey(idx) && (pttActive || activePTTHoldIdx === idx)
                      ),
                      isPressed(idx) || (isPTTKey(idx) && (pttActive || activePTTHoldIdx === idx))
                        ? 'is-pressed'
                        : '',
                    ]"
                  >
                    <span class="au05-keycap-dish">
                      <!-- Key 1: Minimalist Microphone Glyph -->
                      <svg
                        v-if="idx === 0"
                        class="h-[17px] w-[17px]"
                        viewBox="0 0 20 20"
                        fill="none"
                        aria-hidden="true"
                      >
                        <rect x="7.5" y="3.25" width="5" height="8.5" rx="2.5" stroke="currentColor" stroke-width="1.45" />
                        <path d="M5 9.75C5 12.5114 7.23858 14.75 10 14.75C12.7614 14.75 15 12.5114 15 9.75" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" />
                        <path d="M10 14.75V17.25" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" />
                      </svg>
                      <!-- Key 2: Minimalist Confirm Check-Circle Glyph -->
                      <svg
                        v-else-if="idx === 1"
                        class="h-[17px] w-[17px]"
                        viewBox="0 0 20 20"
                        fill="none"
                        aria-hidden="true"
                      >
                        <path d="M15.75 10.6C15.45 13.65 12.95 16 9.9 16C6.65 16 4 13.35 4 10.1C4 6.85 6.65 4.2 9.9 4.2C11.1 4.2 12.2 4.55 13.15 5.18" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" />
                        <path d="M7.6 9.95L9.75 12.1L15.6 6.25" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                      <!-- Key 3: Minimalist Cancel X-Circle Glyph -->
                      <svg
                        v-else
                        class="h-[17px] w-[17px]"
                        viewBox="0 0 20 20"
                        fill="none"
                        aria-hidden="true"
                      >
                        <circle cx="10" cy="10" r="6" stroke="currentColor" stroke-width="1.45" />
                        <path d="M7.8 7.8L12.2 12.2M12.2 7.8L7.8 12.2" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" />
                      </svg>
                    </span>
                  </span>
                </span>

                <!-- Horizontal Hairline Leader -->
                <span
                  class="au05-leader"
                  :class="
                    selectedSlot === idx || (isPTTKey(idx) && (pttActive || activePTTHoldIdx === idx))
                      ? 'is-active'
                      : ''
                  "
                >
                  <span class="au05-leader-line" />
                  <span class="au05-leader-dot" />
                </span>

                <!-- Live Semantic Callout -->
                <span
                  class="au05-callout"
                  :class="
                    calloutToneClass(
                      getKeyPreview(idx).tone,
                      selectedSlot === idx,
                      isPTTKey(idx) && (pttActive || activePTTHoldIdx === idx)
                    )
                  "
                >
                  <span class="flex min-w-0 items-center justify-between gap-2">
                    <span class="min-w-0">
                      <span class="flex items-center gap-1.5">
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
                          class="inline-flex h-[18px] shrink-0 items-center gap-1 rounded-[4px] px-1.5 text-[10px] font-medium"
                          :class="
                            pttActive || activePTTHoldIdx === idx
                              ? 'status-pill-done'
                              : 'bg-[var(--ui-selection)] text-[var(--ui-brand)]'
                          "
                        >
                          <template v-if="pttActive || activePTTHoldIdx === idx">
                            <span class="inline-flex h-2 items-center gap-0.5">
                              <span class="ptt-wave-bar h-1.5" style="animation-delay: 0ms" />
                              <span class="ptt-wave-bar h-2" style="animation-delay: 140ms" />
                              <span class="ptt-wave-bar h-1" style="animation-delay: 280ms" />
                            </span>
                            录音中
                          </template>
                          <template v-else>PTT</template>
                        </span>
                      </span>

                      <span class="mt-0.5 block truncate text-[11px] text-[var(--ui-muted)]">
                        {{ getKeyPreview(idx).sublabel }}
                      </span>
                    </span>

                    <span
                      class="h-1.5 w-1.5 shrink-0 rounded-full transition-colors"
                      :style="{
                        backgroundColor:
                          isPTTKey(idx) && (pttActive || activePTTHoldIdx === idx)
                            ? 'var(--ui-done)'
                            : getKeyPreview(idx).tone === 'warning'
                              ? 'var(--ui-waiting)'
                              : getKeyPreview(idx).tone === 'danger'
                                ? 'var(--ui-blocked)'
                                : selectedSlot === idx
                                  ? 'var(--ui-brand)'
                                  : 'var(--ui-line)',
                      }"
                    />
                  </span>
                </span>
              </button>

              <!-- Compact 24px Quick Long-Press Trigger Beside Non-PTT Callout -->
              <button
                v-if="!isPTTKey(idx)"
                type="button"
                :data-testid="`deck-key-${idx + 1}-long`"
                title="触发长按"
                class="ui-btn-compact ml-1.5 shrink-0"
                @click="triggerQuickLong(idx)"
              >
                长按
              </button>
            </div>

            <!-- Bottom Chassis Margin (14px) -->
            <div class="h-[14px]" aria-hidden="true" />
          </div>
        </div>
      </div>
    </section>

    <!-- Right: Clean Hairline Contextual Inspector (Zero Nested Boxes) -->
    <section
      class="flex flex-col border-t border-[var(--ui-line)] p-5 min-[880px]:col-span-5 min-[880px]:border-t-0"
      data-testid="keymap-editor"
    >
      <div class="flex items-center justify-between gap-2 border-b border-[var(--ui-line-subtle)] pb-2.5">
        <div class="flex min-w-0 items-center gap-2">
          <h3 class="truncate text-[13px] font-medium text-[var(--ui-ink)]">
            {{ selectedSlot === 'knob' ? '旋钮设置' : `Key ${selectedSlot + 1} 设置` }}
          </h3>
          <button
            type="button"
            data-testid="reset-layer-btn"
            title="恢复本层默认键位"
            class="ui-btn-ghost"
            @click="emit('resetLayer', layer.index)"
          >
            恢复默认层
          </button>
        </div>

        <div
          role="radiogroup"
          aria-label="选择要配置的按键或旋钮"
          class="flex shrink-0 items-center gap-0.5 rounded-[6px] border border-[var(--ui-line)] bg-[var(--ui-control)] p-0.5"
        >
          <button
            v-for="idx in keyIndices"
            :key="idx"
            type="button"
            role="radio"
            :aria-checked="selectedSlot === idx"
            class="h-[22px] rounded-[4px] px-2 font-mono text-[11px] transition-colors"
            :class="
              selectedSlot === idx
                ? 'bg-[var(--ui-paper)] font-medium text-[var(--ui-brand)] shadow-[var(--ui-shadow-thumb)]'
                : 'text-[var(--ui-muted)] hover:text-[var(--ui-ink)]'
            "
            @click="selectedSlot = idx"
          >
            K{{ idx + 1 }}
          </button>
          <button
            type="button"
            role="radio"
            :aria-checked="selectedSlot === 'knob'"
            class="h-[22px] rounded-[4px] px-2 text-[11px] transition-colors"
            :class="
              selectedSlot === 'knob'
                ? 'bg-[var(--ui-paper)] font-medium text-[var(--ui-brand)] shadow-[var(--ui-shadow-thumb)]'
                : 'text-[var(--ui-muted)] hover:text-[var(--ui-ink)]'
            "
            @click="selectedSlot = 'knob'"
          >
            旋钮
          </button>
        </div>
      </div>

      <!-- Selected Key Inspector -->
      <div v-if="selectedSlot !== 'knob'" class="mt-3.5 space-y-3.5">
        <!-- Compact 28px Mode Segmented Control -->
        <div class="seg-track h-7 grid-cols-2" role="radiogroup" aria-label="按键触发模式">
          <span
            class="seg-thumb"
            :style="{
              width: 'calc(50% - 2px)',
              transform: `translateX(${isPTTKey(selectedSlot) ? '100%' : '0%'})`,
            }"
          />
          <button
            type="button"
            role="radio"
            :aria-checked="!isPTTKey(selectedSlot)"
            data-testid="keymap-mode-tap-hold"
            class="relative z-10 flex items-center justify-center rounded-[4px] text-[12px] transition-colors"
            :class="!isPTTKey(selectedSlot) ? 'font-medium text-[var(--ui-ink)]' : 'text-[var(--ui-muted)]'"
            @click="updateKeyField(selectedSlot, 'mode', 'tap_hold')"
          >
            短按 / 长按
          </button>
          <button
            type="button"
            role="radio"
            :aria-checked="isPTTKey(selectedSlot)"
            data-testid="keymap-mode-ptt"
            class="relative z-10 flex items-center justify-center rounded-[4px] text-[12px] transition-colors"
            :class="isPTTKey(selectedSlot) ? 'font-medium text-[var(--ui-brand)]' : 'text-[var(--ui-muted)]'"
            @click="updateKeyField(selectedSlot, 'mode', 'push_to_talk')"
          >
            按住说话 (PTT)
          </button>
        </div>

        <!-- Contextual Doubao PTT Inspector (Instant Auto-Save, Zero Nested Box) -->
        <div v-if="isPTTKey(selectedSlot)" class="space-y-3" data-testid="ptt-config-card">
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
                class="ui-input w-full font-mono"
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

          <!-- Hairline-Divided Native macOS Toggle Rows -->
          <div class="divide-y divide-[var(--ui-line-subtle)] border-y border-[var(--ui-line-subtle)]">
            <label class="flex cursor-pointer items-center justify-between gap-3 py-2 text-[12px]">
              <span class="text-[var(--ui-ink)]">自动定位聊天输入框</span>
              <MacSwitch
                test-id="ptt-auto-focus-toggle"
                aria-label="自动定位聊天输入框"
                :model-value="pttForm.autoFocusInput"
                @update:model-value="onAutoFocusToggle"
              />
            </label>

            <div class="flex items-center justify-between gap-2 py-2 text-[12px]">
              <label for="ptt-auto-send-input" class="cursor-pointer text-[var(--ui-ink)]">
                松开后自动回车发送
              </label>
              <div class="flex items-center gap-2">
                <div v-if="pttForm.autoSendOnRelease" class="w-[74px]">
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

            <div class="py-2">
              <label class="flex cursor-pointer items-center justify-between gap-3 text-[12px]">
                <span class="text-[var(--ui-ink)]">按下时自动切到豆包输入法</span>
                <MacSwitch
                  test-id="ptt-switch-ime-toggle"
                  aria-label="按下时自动切到豆包输入法"
                  :model-value="pttForm.switchInputSource"
                  @update:model-value="onSwitchImeToggle"
                />
              </label>

              <input
                v-if="pttForm.switchInputSource"
                v-model="pttForm.inputSourceId"
                type="text"
                class="ui-input mt-2 w-full font-mono text-[11px]"
                placeholder="com.bytedance.inputmethod.doubaoime"
                @blur="commitPTT"
                @keydown.enter.prevent="commitPTT"
              />
            </div>
          </div>

          <div class="flex h-4 items-center justify-between text-[11px]">
            <span class="text-[var(--ui-muted)]">修改即时生效</span>
            <span
              class="transition-opacity duration-200"
              :style="{ color: 'var(--ui-done)', opacity: savedWhisper ? 1 : 0 }"
              data-testid="inspector-saved-whisper"
            >
              ✓ 已保存
            </span>
          </div>
        </div>

        <!-- Tap / Hold Inspector -->
        <div v-else class="space-y-3">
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

          <div class="flex h-4 items-center justify-end text-[11px]">
            <span
              class="transition-opacity duration-200"
              :style="{ color: 'var(--ui-done)', opacity: savedWhisper ? 1 : 0 }"
            >
              ✓ 已保存
            </span>
          </div>
        </div>
      </div>

      <!-- Knob Inspector -->
      <div v-else class="mt-3.5 space-y-3">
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

        <div class="flex h-4 items-center justify-end text-[11px]">
          <span
            class="transition-opacity duration-200"
            :style="{ color: 'var(--ui-done)', opacity: savedWhisper ? 1 : 0 }"
          >
            ✓ 已保存
          </span>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
/* ============================================================================
   Real Vertical CNC-Aluminum Ulanzi AU05 Silhouette + Hairline Callout Stage
   ============================================================================ */

.au05-stage {
  position: relative;
  width: 100%;
  max-width: 470px;
}

/* Continuous vertical machined aluminum body positioned behind left 108px column */
.au05-bar-bg {
  position: absolute;
  top: 0;
  bottom: 0;
  left: 0;
  width: 108px;
  border-radius: var(--ui-radius-panel);
  border: 1px solid var(--hw-alu-border);
  background: linear-gradient(
    180deg,
    var(--hw-alu-top) 0%,
    var(--hw-alu-mid) 45%,
    var(--hw-alu-bot) 100%
  );
  box-shadow: var(--hw-alu-shadow);
  pointer-events: none;
}

.au05-top-head {
  padding: 11px 14px 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
}

.au05-engraving {
  font-family: var(--ui-mono);
  font-size: 8.5px;
  font-weight: 600;
  letter-spacing: 0.14em;
  color: var(--hw-engrave);
  line-height: 1;
}

.au05-led {
  width: 5px;
  height: 5px;
  border-radius: 9999px;
  transition: background-color 0.2s var(--motion-ease), opacity 0.2s var(--motion-ease);
}

/* 6 Vertical Pill-Shaped Microphone Grille Slots (||||||) */
.au05-grille {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
}

.au05-grille-slot {
  width: 4px;
  height: 18px;
  border-radius: 999px;
  background: var(--hw-grille-slot);
  box-shadow: inset 0 1px 2px rgba(0, 0, 0, 0.7), 0 1px 0 var(--hw-grille-edge);
}

/* Subtle Recessed Vertical Keywell Hugging Keys 1–3 */
.au05-keywell {
  position: absolute;
  left: 23px;
  right: 23px;
  top: 171px;
  height: 188px;
  border-radius: 7px;
  background: var(--hw-keywell-bg);
  box-shadow: inset 0 1px 2px rgba(0, 0, 0, 0.32);
}

.au05-rows {
  position: relative;
  z-index: 1;
  display: flex;
  flex-direction: column;
}

.au05-row {
  display: flex;
  align-items: center;
  min-width: 0;
}

.au05-hw-col {
  width: 108px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
}

/* Flush Circular Machined Aluminum Rotary Knob */
.au05-knob {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 86px;
  height: 86px;
  border-radius: 9999px;
  border: 1.5px solid var(--hw-knob-ring);
  background: var(--hw-knob-face);
  box-shadow: var(--hw-knob-shadow);
  cursor: pointer;
  user-select: none;
  transition: transform 0.1s var(--motion-ease), border-color 0.18s var(--motion-ease);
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
  transform: scale(0.96);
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
}

.au05-tick-n {
  top: 6px;
  left: 50%;
  width: 1.5px;
  height: 7px;
  transform: translateX(-50%);
  background: var(--ui-brand);
}

.au05-tick-s {
  bottom: 6px;
  left: 50%;
  width: 1.5px;
  height: 6px;
  transform: translateX(-50%);
}

.au05-tick-e {
  right: 6px;
  top: 50%;
  width: 6px;
  height: 1.5px;
  transform: translateY(-50%);
}

.au05-tick-w {
  left: 6px;
  top: 50%;
  width: 6px;
  height: 1.5px;
  transform: translateY(-50%);
}

.au05-knob-center {
  width: 14px;
  height: 14px;
  border-radius: 9999px;
  border: 1px solid color-mix(in srgb, var(--hw-knob-tick) 35%, transparent);
  background: color-mix(in srgb, var(--hw-alu-top) 60%, transparent);
}

/* Unified Key Row Button (Physical Keycap + Leader + Callout) */
.au05-key-row-btn {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  align-items: center;
  padding: 0;
  border: 0;
  background: transparent;
  text-align: left;
  cursor: pointer;
  user-select: none;
  touch-action: none;
}

.au05-key-row-btn:focus-visible {
  outline: none;
}

.au05-key-row-btn:focus-visible .au05-callout {
  outline: 2px solid var(--ui-focus);
  outline-offset: 1px;
}

/* Sculpted Square Ivory/Cream Mechanical Keycap */
.au05-keycap {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 58px;
  height: 58px;
  border-radius: var(--ui-radius-sm);
  border: 1px solid var(--hw-keycap-border);
  background: var(--hw-keycap-bg);
  box-shadow: var(--hw-keycap-shadow);
  padding: 5px;
  color: var(--hw-keycap-ink);
  transition: transform 0.1s var(--motion-ease),
    box-shadow 0.1s var(--motion-ease),
    border-color 0.16s var(--motion-ease);
}

.au05-keycap-dish {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  height: 100%;
  border-radius: 10px;
  background: var(--hw-keycap-dish);
  box-shadow: inset 0 1px 2px rgba(0, 0, 0, 0.06);
}

.au05-keycap.is-pressed {
  transform: translateY(1.5px);
  box-shadow: var(--hw-keycap-pressed);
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
  width: 24px;
  flex-shrink: 0;
}

.au05-leader-line {
  flex: 1 1 auto;
  height: 1px;
  background: var(--ui-line);
  transition: background-color 0.16s var(--motion-ease);
}

.au05-leader-dot {
  width: 4px;
  height: 4px;
  border-radius: 9999px;
  background: var(--ui-line);
  margin-left: -1px;
  transition: background-color 0.16s var(--motion-ease);
}

.au05-leader.is-active .au05-leader-line,
.au05-leader.is-active .au05-leader-dot,
.au05-key-row-btn:hover .au05-leader-line,
.au05-key-row-btn:hover .au05-leader-dot {
  background: var(--ui-brand);
}

/* Right-Side Flat Weave Callout Selector */
.au05-callout {
  display: block;
  flex: 1 1 auto;
  min-width: 0;
  border-radius: var(--ui-radius-card);
  border: 1px solid var(--ui-line);
  background: var(--ui-paper);
  padding: 7px 10px;
  cursor: pointer;
  transition: border-color 0.16s var(--motion-ease),
    background-color 0.16s var(--motion-ease);
}

.au05-key-row-btn:hover .au05-callout,
.au05-callout:hover {
  background: var(--ui-surface-subtle);
  border-color: color-mix(in srgb, var(--ui-brand) 42%, var(--ui-line));
}

.callout-selected {
  background: var(--hw-key-selected-bg);
  border-color: var(--hw-key-selected-border);
}

.callout-tone-success {
  background: var(--ui-card-done);
  border-color: color-mix(in srgb, var(--ui-done) 55%, var(--ui-line));
}

.callout-tone-warning {
  background: var(--ui-card-waiting);
  border-color: color-mix(in srgb, var(--ui-waiting) 52%, var(--ui-line));
}

.callout-tone-danger {
  background: var(--ui-card-blocked);
  border-color: color-mix(in srgb, var(--ui-blocked) 52%, var(--ui-line));
}

.au05-slot-tag {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 17px;
  padding: 0 5px;
  border-radius: var(--ui-radius-xs);
  background: var(--hw-chip-bg);
  color: var(--hw-chip-ink);
  font-family: var(--ui-mono);
  font-size: 10px;
  font-weight: 600;
  line-height: 1;
}

/* Compact 24px Integrated Knob Micro Controls */
.au05-knob-controls {
  display: inline-flex;
  align-items: center;
  height: 22px;
  border-radius: var(--ui-radius-xs);
  border: 1px solid var(--ui-line);
  background: var(--ui-paper);
  overflow: hidden;
}

.au05-knob-ctrl {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  padding: 0 7px;
  border: 0;
  background: transparent;
  color: var(--ui-muted);
  font-size: 10.5px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  transition: background-color 0.14s var(--motion-ease), color 0.14s var(--motion-ease);
}

.au05-knob-ctrl + .au05-knob-ctrl {
  border-left: 1px solid var(--ui-line);
}

.au05-knob-ctrl:hover {
  background: var(--ui-hover);
  color: var(--ui-ink);
}

.au05-knob-ctrl.is-accent {
  color: var(--ui-brand);
}
</style>
