<script setup lang="ts">
import { computed, reactive, ref, watch } from "vue";
import {
  ACTION_BY_ID,
  ACTION_CATALOG,
  STATUS_META,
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

const props = defineProps<{
  layer: LayerConfig;
  device: DeviceInfo;
  ptt: PTTConfig;
  pttActive: boolean;
  keyPreviews?: KeyPreview[];
  activeTarget: TargetSummary | null;
  targets: TargetSummary[];
}>();

const emit = defineEmits<{
  trigger: [control: ControlIndex, gesture: GestureKind];
  keyHold: [control: ControlIndex, down: boolean];
  updateLayer: [layer: LayerConfig];
  resetLayer: [layerIndex: number];
  updatePtt: [ptt: PTTConfig];
}>();

type SelectedSlot = 0 | 1 | 2 | "knob";

const selectedSlot = ref<SelectedSlot>(0);
const localPressed = ref<Set<ControlIndex>>(new Set());
const rippleKey = ref<Record<number, number>>({ 0: 0, 1: 0, 2: 0 });
const activePTTHoldIdx = ref<0 | 1 | 2 | null>(null);
const knobAngle = ref(0);
const knobPulseDir = ref<"cw" | "ccw" | null>(null);
let knobPulseTimer: ReturnType<typeof setTimeout> | null = null;
let holdTimer: ReturnType<typeof setTimeout> | null = null;
let holdFired = false;

// ---- Contextual Doubao PTT Form ----
const PRESET_TRIGGERS = ["right_opt", "left_opt", "right_cmd", "fn"] as const;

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

function onPresetChange(val: string) {
  triggerPreset.value = val;
  if (val !== "custom") {
    pttForm.triggerKeys = [val];
    customKeysText.value = val;
  }
}

function savePTT() {
  const keys =
    triggerPreset.value === "custom"
      ? customKeysText.value
          .split("+")
          .map((s) => s.trim().toLowerCase())
          .filter(Boolean)
      : [triggerPreset.value];
  emit("updatePtt", {
    ...pttForm,
    triggerKeys: keys.length > 0 ? keys : ["right_opt"],
  });
}

// ---- Dynamic Visual State ----
const ledGlow = computed(() => {
  if (!props.device.connected || props.device.settings.ledMode === "always_off") {
    return "#52525b";
  }
  if (props.pttActive) return "#10b981";
  const status: AgentStatus = props.activeTarget?.status ?? "idle";
  return STATUS_META[status].glowColor;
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

function toneBorderClass(tone: KeyTone, selected: boolean): string {
  switch (tone) {
    case "warning":
      return "border-amber-400/75 bg-gradient-to-b from-amber-500/20 to-zinc-900/95 shadow-[0_4px_0_#07080c,0_0_20px_rgba(251,191,36,0.18)]";
    case "danger":
      return "border-rose-400/70 bg-gradient-to-b from-rose-500/18 to-zinc-900/95 shadow-[0_4px_0_#07080c,0_0_18px_rgba(251,113,133,0.16)]";
    case "success":
      return "border-emerald-400/80 bg-emerald-500/20 shadow-[0_0_24px_rgba(16,185,129,0.28)]";
    case "accent":
      return selected
        ? "border-indigo-400/65 bg-gradient-to-b from-zinc-800/95 to-zinc-900 shadow-[0_4px_0_#07080c]"
        : "border-indigo-400/35 bg-gradient-to-b from-zinc-800/85 to-zinc-900/95 shadow-[0_4px_0_#07080c] hover:border-indigo-400/55";
    default:
      return selected
        ? "border-indigo-400/60 bg-gradient-to-b from-zinc-800/95 to-zinc-900 shadow-[0_4px_0_#07080c]"
        : "border-white/10 bg-gradient-to-b from-zinc-800/75 to-zinc-900/90 shadow-[0_4px_0_#07080c] hover:border-white/20";
  }
}

function triggerRipple(idx: 0 | 1 | 2) {
  rippleKey.value = { ...rippleKey.value, [idx]: (rippleKey.value[idx] ?? 0) + 1 };
}

function onKeyPointerDown(idx: 0 | 1 | 2, ev: PointerEvent) {
  selectedSlot.value = idx;
  triggerRipple(idx);
  if (isPTTKey(idx)) {
    const target = ev.currentTarget as HTMLElement | null;
    try {
      target?.setPointerCapture(ev.pointerId);
    } catch {
      // ignore synthetic events
    }
    localPressed.value = new Set(localPressed.value).add(idx);
    activePTTHoldIdx.value = idx;
    emit("keyHold", idx, true);
    return;
  }
  startHold(idx);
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
      activePTTHoldIdx.value = null;
      const next = new Set(localPressed.value);
      next.delete(idx);
      localPressed.value = next;
      emit("keyHold", idx, false);
    }
    return;
  }
  endHold(idx);
}

function onKeyPointerCancel(idx: 0 | 1 | 2) {
  if (isPTTKey(idx)) {
    if (activePTTHoldIdx.value === idx) {
      activePTTHoldIdx.value = null;
      const next = new Set(localPressed.value);
      next.delete(idx);
      localPressed.value = next;
      emit("keyHold", idx, false);
    }
    return;
  }
  cancelHold(idx);
}

function startHold(control: 0 | 1 | 2 | 3) {
  holdFired = false;
  localPressed.value = new Set(localPressed.value).add(control);
  selectedSlot.value = control === 3 ? "knob" : control;
  if (holdTimer) clearTimeout(holdTimer);
  holdTimer = setTimeout(() => {
    holdFired = true;
    emit("trigger", control, "long_press");
  }, 460);
}

function endHold(control: 0 | 1 | 2 | 3) {
  if (holdTimer) {
    clearTimeout(holdTimer);
    holdTimer = null;
  }
  const next = new Set(localPressed.value);
  const wasPressed = next.delete(control);
  localPressed.value = next;
  if (wasPressed && !holdFired) {
    emit("trigger", control, "short_press");
  }
}

function cancelHold(control: 0 | 1 | 2 | 3) {
  if (holdTimer) {
    clearTimeout(holdTimer);
    holdTimer = null;
  }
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
  }, 260);
  emit("trigger", dir === "cw" ? 4 : 5, dir === "cw" ? "rotate_cw" : "rotate_ccw");
}

function onKnobWheel(ev: WheelEvent) {
  if (Math.abs(ev.deltaY) < 2) return;
  rotateKnob(ev.deltaY > 0 ? "cw" : "ccw");
}

function updateKeyField(
  index: 0 | 1 | 2,
  field: "short" | "long" | "label" | "targetOverride" | "mode",
  value: string
) {
  const next: LayerConfig = JSON.parse(JSON.stringify(props.layer));
  if (field === "label") {
    next.keys[index].label = value;
  } else if (field === "targetOverride") {
    next.keys[index].targetOverride = value || undefined;
  } else if (field === "mode") {
    next.keys[index].mode = value as KeyMode;
  } else {
    next.keys[index][field] = value as ActionID;
  }
  emit("updateLayer", next);
}

function updateKnobField(field: "cw" | "ccw" | "press" | "longPress", value: string) {
  const next: LayerConfig = JSON.parse(JSON.stringify(props.layer));
  next.knob[field] = value as ActionID;
  emit("updateLayer", next);
}

const actionLabel = (id: ActionID) => ACTION_BY_ID[id]?.shortLabel ?? id;
const keyIndices: (0 | 1 | 2)[] = [0, 1, 2];
</script>

<template>
  <div class="grid grid-cols-1 gap-4 lg:grid-cols-12 items-start">
    <!-- Left: Tactile, Context-Aware AU05 Vibe Key Hardware Deck -->
    <section
      class="studio-card lg:col-span-7 rounded-2xl p-5"
      data-testid="vibe-key-deck"
    >
      <div class="mb-4 flex items-center justify-between gap-3">
        <div class="min-w-0">
          <h2 class="text-sm font-semibold text-[var(--text-primary)]">AU05 Vibe Key</h2>
          <p class="text-[11px] text-[var(--text-muted)]">
            键帽随助手状态实时变化 · 按住语音键说话 · 滚轮控制旋钮
          </p>
        </div>

        <div class="flex shrink-0 items-center gap-2 rounded-full border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2.5 py-1 text-[11px] font-medium text-[var(--text-secondary)]">
          <span
            class="h-2 w-2 rounded-full transition-colors"
            :style="{ backgroundColor: ledGlow, boxShadow: device.connected ? `0 0 8px ${ledGlow}` : 'none' }"
          />
          <span class="whitespace-nowrap">{{ deviceStatusText }}</span>
        </div>
      </div>

      <!-- Anodized AU05 Hardware Silhouette -->
      <div
        class="mx-auto rounded-[24px] border border-white/12 bg-gradient-to-br from-[#232734] via-[#171a24] to-[#0f1219] p-4 text-zinc-100 shadow-[inset_0_1px_0_rgba(255,255,255,0.12),0_16px_36px_rgba(0,0,0,0.32)]"
      >
        <div class="mb-3.5 flex items-center justify-between px-1">
          <div class="flex items-center gap-2">
            <div
              class="h-1.5 w-14 rounded-full transition-all duration-300"
              :class="ledShouldBreathe ? 'animate-led-breathe' : ''"
              :style="{
                backgroundColor: ledGlow,
                boxShadow: device.connected ? `0 0 12px ${ledGlow}` : 'none',
                opacity: device.settings.ledMode === 'always_off' ? 0.25 : Math.max(0.4, device.settings.ledBrightness / 100),
              }"
              data-testid="deck-led-bar"
            />
            <span class="font-mono text-[10px] tracking-widest text-zinc-400">ULANZI AU05</span>
          </div>
          <span
            data-testid="ptt-active-badge"
            class="inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-[10px] font-medium transition-colors"
            :class="
              pttActive
                ? 'border-emerald-400/60 bg-emerald-500/20 text-emerald-200'
                : 'border-white/10 bg-white/5 text-zinc-400'
            "
          >
            <span class="h-1.5 w-1.5 rounded-full" :class="pttActive ? 'bg-emerald-400' : 'bg-zinc-500'" />
            {{ pttActive ? "录音中 (PTT)" : `L${layer.index + 1}` }}
          </span>
        </div>

        <div class="grid grid-cols-12 items-center gap-4">
          <!-- 3 Low-Profile Mechanical Keys -->
          <div class="col-span-7 flex flex-col gap-2.5">
            <div
              v-for="idx in keyIndices"
              :key="idx"
              class="flex items-center gap-1.5"
            >
              <button
                type="button"
                :data-testid="`deck-key-${idx + 1}`"
                class="relative flex w-full min-w-0 items-center justify-between overflow-hidden rounded-xl border px-3.5 py-3 text-left transition-all duration-100 select-none focus:outline-none touch-none"
                :class="[
                  isPressed(idx)
                    ? 'translate-y-[2px] scale-[0.985] shadow-inner'
                    : '',
                  isPTTKey(idx) && (pttActive || activePTTHoldIdx === idx)
                    ? 'translate-y-[2px] scale-[0.985] border-emerald-400/80 bg-emerald-500/20 shadow-[0_0_24px_rgba(16,185,129,0.28)]'
                    : toneBorderClass(getKeyPreview(idx).tone, selectedSlot === idx),
                ]"
                @pointerdown="onKeyPointerDown(idx, $event)"
                @pointerup="onKeyPointerUp(idx, $event)"
                @pointercancel="onKeyPointerCancel(idx)"
                @mouseleave="!isPTTKey(idx) && cancelHold(idx)"
                @keydown.enter.prevent="!isPTTKey(idx) && emit('trigger', idx, 'short_press')"
                @keydown.space.prevent="!isPTTKey(idx) && emit('trigger', idx, 'short_press')"
              >
                <!-- Radial Press Ripple -->
                <span
                  v-if="rippleKey[idx] > 0"
                  :key="rippleKey[idx]"
                  class="key-ripple-ring pointer-events-none absolute inset-0 rounded-xl bg-indigo-400/20"
                />

                <div class="relative z-10 min-w-0">
                  <div class="flex items-center gap-1.5">
                    <span class="rounded bg-white/10 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-zinc-300">
                      K{{ idx + 1 }}
                    </span>
                    <span
                      :data-testid="`deck-key-${idx + 1}-label`"
                      class="truncate text-xs font-semibold text-zinc-100"
                    >
                      {{ getKeyPreview(idx).label }}
                    </span>

                    <!-- PTT Recording Waveform or Pill -->
                    <span
                      v-if="isPTTKey(idx)"
                      :data-testid="`deck-key-${idx + 1}-ptt-badge`"
                      class="inline-flex shrink-0 items-center gap-1 rounded-full border px-1.5 py-0.5 text-[9px] font-semibold"
                      :class="
                        pttActive || activePTTHoldIdx === idx
                          ? 'border-emerald-400/60 bg-emerald-500/25 text-emerald-200'
                          : 'border-indigo-400/40 bg-indigo-500/15 text-indigo-200'
                      "
                    >
                      <template v-if="pttActive || activePTTHoldIdx === idx">
                        <span class="inline-flex h-2.5 items-center gap-0.5">
                          <span class="ptt-wave-bar h-2" style="animation-delay: 0ms" />
                          <span class="ptt-wave-bar h-2.5" style="animation-delay: 150ms" />
                          <span class="ptt-wave-bar h-1.5" style="animation-delay: 300ms" />
                        </span>
                        录音中
                      </template>
                      <template v-else>按住说话 · PTT</template>
                    </span>
                  </div>

                  <div class="mt-1 truncate text-[10px] text-zinc-400">
                    {{ getKeyPreview(idx).sublabel }}
                  </div>
                </div>

                <span
                  class="relative z-10 ml-2 h-1.5 w-1.5 shrink-0 rounded-full transition-colors"
                  :class="
                    isPTTKey(idx) && (pttActive || activePTTHoldIdx === idx)
                      ? 'bg-emerald-400'
                      : getKeyPreview(idx).tone === 'warning'
                        ? 'bg-amber-400'
                        : getKeyPreview(idx).tone === 'danger'
                          ? 'bg-rose-400'
                          : selectedSlot === idx
                            ? 'bg-indigo-400'
                            : 'bg-zinc-600'
                  "
                />
              </button>

              <button
                v-if="!isPTTKey(idx)"
                type="button"
                :data-testid="`deck-key-${idx + 1}-long`"
                title="触发长按"
                class="shrink-0 whitespace-nowrap rounded-lg border border-white/10 bg-zinc-900/90 px-2 py-2 text-[10px] font-medium text-zinc-400 hover:border-indigo-400/40 hover:text-indigo-200 transition active:scale-95"
                @click="triggerQuickLong(idx)"
              >
                长按
              </button>
            </div>
          </div>

          <!-- Rotary Encoder Knob with Directional Glow -->
          <div class="col-span-5 flex flex-col items-center justify-center" @wheel.prevent="onKnobWheel">
            <div
              class="relative flex h-32 w-32 items-center justify-center rounded-full border-2 p-2 transition-all duration-200"
              :class="
                knobPulseDir
                  ? 'border-indigo-400 bg-zinc-950/90 shadow-[0_0_28px_rgba(99,102,241,0.38)]'
                  : selectedSlot === 'knob'
                    ? 'border-indigo-400/65 bg-zinc-950/90 shadow-[0_0_24px_rgba(99,102,241,0.22)]'
                    : 'border-white/10 bg-zinc-950/80'
              "
            >
              <button
                type="button"
                data-testid="deck-knob-press"
                class="relative flex h-24 w-24 flex-col items-center justify-center rounded-full border border-white/15 bg-gradient-to-br from-zinc-700 via-zinc-800 to-zinc-950 shadow-[inset_0_2px_4px_rgba(255,255,255,0.16),0_8px_20px_rgba(0,0,0,0.65)] transition-transform duration-100 select-none focus:outline-none"
                :class="isPressed(3) ? 'scale-95 border-indigo-400/70' : 'hover:border-white/25'"
                @mousedown="startHold(3)"
                @mouseup="endHold(3)"
                @mouseleave="cancelHold(3)"
                @keydown.enter.prevent="emit('trigger', 3, 'short_press')"
              >
                <div
                  class="pointer-events-none absolute inset-1.5 rounded-full"
                  :style="{
                    transform: `rotate(${knobAngle}deg)`,
                    transition: 'transform 220ms var(--ease-spring)',
                  }"
                >
                  <span class="absolute left-1/2 top-1 h-2.5 w-1 -translate-x-1/2 rounded-full bg-indigo-400 shadow-[0_0_8px_#818cf8]" />
                </div>
                <span class="font-mono text-[9px] uppercase tracking-widest text-zinc-400">KNOB</span>
                <span class="mt-0.5 text-[11px] font-semibold text-zinc-100">
                  {{ actionLabel(layer.knob.press) }}
                </span>
                <span class="text-[9px] text-zinc-400">
                  长按 {{ actionLabel(layer.knob.longPress) }}
                </span>
              </button>
            </div>

            <div class="mt-3 flex flex-wrap items-center justify-center gap-1">
              <button
                type="button"
                data-testid="deck-knob-ccw"
                class="rounded-lg border border-white/10 bg-zinc-900 px-2 py-1 text-[11px] font-medium text-zinc-200 hover:border-indigo-400/40 transition active:scale-95"
                @click="rotateKnob('ccw')"
              >
                ↺ {{ actionLabel(layer.knob.ccw) }}
              </button>
              <button
                type="button"
                data-testid="deck-knob-long"
                class="rounded-lg border border-white/10 bg-zinc-900 px-2 py-1 text-[11px] font-medium text-indigo-300 hover:border-indigo-400/40 transition active:scale-95"
                @click="triggerQuickLong(3)"
              >
                切层
              </button>
              <button
                type="button"
                data-testid="deck-knob-cw"
                class="rounded-lg border border-white/10 bg-zinc-900 px-2 py-1 text-[11px] font-medium text-zinc-200 hover:border-indigo-400/40 transition active:scale-95"
                @click="rotateKnob('cw')"
              >
                {{ actionLabel(layer.knob.cw) }} ↻
              </button>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- Right: Restrained Contextual Inspector -->
    <section
      class="studio-card lg:col-span-5 rounded-2xl p-5"
      data-testid="keymap-editor"
    >
      <div class="mb-3.5 flex items-center justify-between gap-2 border-b border-[var(--border-subtle)] pb-3">
        <div class="flex min-w-0 items-center gap-2">
          <h3 class="truncate text-sm font-semibold text-[var(--text-primary)]">
            {{ selectedSlot === 'knob' ? '旋钮设置' : `Key ${selectedSlot + 1} 设置` }}
          </h3>
          <button
            type="button"
            data-testid="reset-layer-btn"
            title="恢复本层默认键位"
            class="shrink-0 whitespace-nowrap rounded-md px-1.5 py-0.5 text-[10px] font-medium text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] transition"
            @click="emit('resetLayer', layer.index)"
          >
            恢复默认层
          </button>
        </div>

        <div class="flex shrink-0 gap-1">
          <button
            v-for="idx in keyIndices"
            :key="idx"
            type="button"
            class="rounded-md px-2 py-1 font-mono text-[11px] font-medium transition"
            :class="
              selectedSlot === idx
                ? 'bg-[var(--accent)] text-white'
                : 'bg-[var(--bg-elevated)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
            "
            @click="selectedSlot = idx"
          >
            K{{ idx + 1 }}
          </button>
          <button
            type="button"
            class="rounded-md px-2 py-1 font-mono text-[11px] font-medium transition"
            :class="
              selectedSlot === 'knob'
                ? 'bg-[var(--accent)] text-white'
                : 'bg-[var(--bg-elevated)] text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
            "
            @click="selectedSlot = 'knob'"
          >
            旋钮
          </button>
        </div>
      </div>

      <!-- Selected Key Inspector -->
      <div v-if="selectedSlot !== 'knob'" class="space-y-3">
        <!-- Sliding 2-Way Mode Control -->
        <div class="seg-track grid-cols-2 rounded-xl">
          <span
            class="seg-thumb rounded-lg"
            :style="{
              width: 'calc(50% - 3px)',
              transform: `translateX(${isPTTKey(selectedSlot) ? '100%' : '0%'})`,
            }"
          />
          <button
            type="button"
            data-testid="keymap-mode-tap-hold"
            class="relative z-10 rounded-lg px-2.5 py-1.5 text-xs font-medium transition-colors"
            :class="!isPTTKey(selectedSlot) ? 'text-[var(--text-primary)]' : 'text-[var(--text-muted)]'"
            @click="updateKeyField(selectedSlot, 'mode', 'tap_hold')"
          >
            短按 / 长按
          </button>
          <button
            type="button"
            data-testid="keymap-mode-ptt"
            class="relative z-10 rounded-lg px-2.5 py-1.5 text-xs font-medium transition-colors"
            :class="isPTTKey(selectedSlot) ? 'text-emerald-600 dark:text-emerald-300 font-semibold' : 'text-[var(--text-muted)]'"
            @click="updateKeyField(selectedSlot, 'mode', 'push_to_talk')"
          >
            按住说话 (PTT)
          </button>
        </div>

        <!-- Contextual Doubao PTT Inspector -->
        <div v-if="isPTTKey(selectedSlot)" class="space-y-3" data-testid="ptt-config-card">
          <div>
            <label class="block text-[11px] font-medium text-[var(--text-secondary)]">语音触发热键</label>
            <select
              data-testid="ptt-trigger-select"
              :value="triggerPreset"
              class="studio-input mt-1 w-full rounded-xl px-3 py-2 text-xs"
              @change="onPresetChange(($event.target as HTMLSelectElement).value)"
            >
              <option value="right_opt">右 Option（豆包默认）</option>
              <option value="left_opt">左 Option</option>
              <option value="right_cmd">右 Command</option>
              <option value="fn">Fn / Globe</option>
              <option value="custom">自定义快捷键...</option>
            </select>
          </div>

          <div v-if="triggerPreset === 'custom'">
            <label class="block text-[11px] text-[var(--text-secondary)]">自定义组合键（用 + 分隔）</label>
            <input
              v-model="customKeysText"
              data-testid="ptt-custom-keys-input"
              placeholder="ctrl+shift+space"
              class="studio-input mt-1 w-full rounded-xl px-3 py-1.5 font-mono text-xs"
            />
          </div>

          <div class="space-y-2 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)]/60 p-3">
            <label class="flex cursor-pointer items-center justify-between gap-2 text-xs">
              <span class="font-medium text-[var(--text-primary)]">自动定位聊天输入框</span>
              <input
                v-model="pttForm.autoFocusInput"
                data-testid="ptt-auto-focus-toggle"
                type="checkbox"
                class="h-4 w-4 accent-indigo-500"
              />
            </label>

            <label class="flex cursor-pointer items-center justify-between gap-2 text-xs">
              <span class="font-medium text-[var(--text-primary)]">松开后自动回车发送</span>
              <div class="flex items-center gap-1.5">
                <select
                  v-if="pttForm.autoSendOnRelease"
                  v-model.number="pttForm.autoSendDelayMs"
                  class="studio-input rounded-md px-1.5 py-0.5 font-mono text-[10px]"
                  @click.stop
                >
                  <option :value="180">180ms</option>
                  <option :value="260">260ms</option>
                  <option :value="400">400ms</option>
                </select>
                <input
                  v-model="pttForm.autoSendOnRelease"
                  data-testid="ptt-auto-send-toggle"
                  type="checkbox"
                  class="h-4 w-4 accent-indigo-500"
                />
              </div>
            </label>

            <label class="flex cursor-pointer items-center justify-between gap-2 text-xs">
              <span class="font-medium text-[var(--text-primary)]">按下时自动切到豆包</span>
              <input
                v-model="pttForm.switchInputSource"
                data-testid="ptt-switch-ime-toggle"
                type="checkbox"
                class="h-4 w-4 accent-indigo-500"
              />
            </label>

            <input
              v-if="pttForm.switchInputSource"
              v-model="pttForm.inputSourceId"
              type="text"
              class="studio-input w-full rounded-lg px-2.5 py-1 font-mono text-[11px]"
              placeholder="com.bytedance.inputmethod.doubaoime"
            />
          </div>

          <button
            type="button"
            data-testid="ptt-save-btn"
            class="w-full rounded-xl bg-[var(--accent)] px-3 py-2 text-xs font-semibold text-white hover:bg-[var(--accent-hover)] active:scale-[0.99] transition"
            @click="savePTT"
          >
            保存语音配置
          </button>
        </div>

        <!-- Tap / Hold Inspector -->
        <template v-else>
          <div>
            <label class="block text-[11px] font-medium text-[var(--text-secondary)]">短按动作</label>
            <select
              data-testid="keymap-short-select"
              :value="layer.keys[selectedSlot].short"
              class="studio-input mt-1 w-full rounded-xl px-3 py-2 text-xs"
              @change="updateKeyField(selectedSlot, 'short', ($event.target as HTMLSelectElement).value)"
            >
              <option v-for="act in ACTION_CATALOG" :key="act.id" :value="act.id">
                [{{ act.category }}] {{ act.label }}
              </option>
            </select>
          </div>

          <div>
            <label class="block text-[11px] font-medium text-[var(--text-secondary)]">长按动作</label>
            <select
              data-testid="keymap-long-select"
              :value="layer.keys[selectedSlot].long"
              class="studio-input mt-1 w-full rounded-xl px-3 py-2 text-xs"
              @change="updateKeyField(selectedSlot, 'long', ($event.target as HTMLSelectElement).value)"
            >
              <option v-for="act in ACTION_CATALOG" :key="act.id" :value="act.id">
                [{{ act.category }}] {{ act.label }}
              </option>
            </select>
          </div>

          <div>
            <label class="block text-[11px] font-medium text-[var(--text-secondary)]">指定应用</label>
            <select
              :value="layer.keys[selectedSlot].targetOverride ?? ''"
              class="studio-input mt-1 w-full rounded-xl px-3 py-2 text-xs"
              @change="updateKeyField(selectedSlot, 'targetOverride', ($event.target as HTMLSelectElement).value)"
            >
              <option value="">跟随活跃目标</option>
              <option v-for="target in targets" :key="target.id" :value="target.id">
                始终指向 {{ target.name }}
              </option>
            </select>
          </div>
        </template>
      </div>

      <!-- Knob Inspector -->
      <div v-else class="space-y-3">
        <div>
          <label class="block text-[11px] font-medium text-[var(--text-secondary)]">顺时针旋转 (CW)</label>
          <select
            data-testid="keymap-knob-cw-select"
            :value="layer.knob.cw"
            class="studio-input mt-1 w-full rounded-xl px-3 py-2 text-xs"
            @change="updateKnobField('cw', ($event.target as HTMLSelectElement).value)"
          >
            <option v-for="act in ACTION_CATALOG" :key="act.id" :value="act.id">
              [{{ act.category }}] {{ act.label }}
            </option>
          </select>
        </div>
        <div>
          <label class="block text-[11px] font-medium text-[var(--text-secondary)]">逆时针旋转 (CCW)</label>
          <select
            data-testid="keymap-knob-ccw-select"
            :value="layer.knob.ccw"
            class="studio-input mt-1 w-full rounded-xl px-3 py-2 text-xs"
            @change="updateKnobField('ccw', ($event.target as HTMLSelectElement).value)"
          >
            <option v-for="act in ACTION_CATALOG" :key="act.id" :value="act.id">
              [{{ act.category }}] {{ act.label }}
            </option>
          </select>
        </div>
        <div>
          <label class="block text-[11px] font-medium text-[var(--text-secondary)]">旋钮短按</label>
          <select
            :value="layer.knob.press"
            class="studio-input mt-1 w-full rounded-xl px-3 py-2 text-xs"
            @change="updateKnobField('press', ($event.target as HTMLSelectElement).value)"
          >
            <option v-for="act in ACTION_CATALOG" :key="act.id" :value="act.id">
              [{{ act.category }}] {{ act.label }}
            </option>
          </select>
        </div>
        <div>
          <label class="block text-[11px] font-medium text-[var(--text-secondary)]">旋钮长按</label>
          <select
            :value="layer.knob.longPress"
            class="studio-input mt-1 w-full rounded-xl px-3 py-2 text-xs"
            @change="updateKnobField('longPress', ($event.target as HTMLSelectElement).value)"
          >
            <option v-for="act in ACTION_CATALOG" :key="act.id" :value="act.id">
              [{{ act.category }}] {{ act.label }}
            </option>
          </select>
        </div>
      </div>
    </section>
  </div>
</template>
