<script setup lang="ts">
import { computed, ref } from "vue";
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
  type LayerConfig,
  type PTTConfig,
  type TargetSummary,
} from "../types/studio";

const props = defineProps<{
  layer: LayerConfig;
  device: DeviceInfo;
  ptt: PTTConfig;
  pttActive: boolean;
  activeTarget: TargetSummary | null;
  targets: TargetSummary[];
}>();

const emit = defineEmits<{
  trigger: [control: ControlIndex, gesture: GestureKind];
  keyHold: [control: ControlIndex, down: boolean];
  updateLayer: [layer: LayerConfig];
}>();

type SelectedSlot = 0 | 1 | 2 | "knob";

const selectedSlot = ref<SelectedSlot>(0);
const localPressed = ref<Set<ControlIndex>>(new Set());
const activePTTHoldIdx = ref<0 | 1 | 2 | null>(null);
const knobAngle = ref(0);
let holdTimer: ReturnType<typeof setTimeout> | null = null;
let holdFired = false;

const ledGlow = computed(() => {
  if (!props.device.connected || props.device.settings.ledMode === "always_off") {
    return "#27272a";
  }
  if (props.pttActive) {
    return "#10b981";
  }
  const status: AgentStatus = props.activeTarget?.status ?? "idle";
  return STATUS_META[status].glowColor;
});

const isPressed = (idx: ControlIndex) =>
  localPressed.value.has(idx) || props.device.pressedControls.includes(idx);

const isPTTKey = (idx: 0 | 1 | 2) => props.layer.keys[idx]?.mode === "push_to_talk";

const pttTriggerLabel = computed(() => {
  const keys = props.ptt?.triggerKeys ?? ["right_opt"];
  const map: Record<string, string> = {
    right_opt: "右 Option",
    left_opt: "左 Option",
    right_cmd: "右 Cmd",
    left_cmd: "左 Cmd",
    fn: "Fn / Globe",
  };
  return keys.map((k) => map[k] ?? k.toUpperCase()).join(" + ");
});

function onKeyPointerDown(idx: 0 | 1 | 2, ev: PointerEvent) {
  selectedSlot.value = idx;
  if (isPTTKey(idx)) {
    const target = ev.currentTarget as HTMLElement | null;
    try {
      target?.setPointerCapture(ev.pointerId);
    } catch {
      // ignore synthetic pointer events without active pointerId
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
  <div class="grid grid-cols-1 gap-5 xl:grid-cols-12">
    <!-- Left: Interactive 3D-styled Ulanzi AU05 Vibe Key Hardware Deck -->
    <section
      class="xl:col-span-7 rounded-2xl border border-white/10 bg-gradient-to-b from-zinc-900/95 to-zinc-950/95 p-6 shadow-2xl shadow-black/50"
      data-testid="vibe-key-deck"
    >
      <div class="mb-5 flex flex-wrap items-center justify-between gap-3">
        <div>
          <div class="flex items-center gap-2">
            <h2 class="text-sm font-semibold tracking-wide text-zinc-100">AU05 Vibe Key 实机镜像</h2>
            <span
              class="rounded-full border px-2 py-0.5 text-[11px] font-medium"
              :class="
                device.connected
                  ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300'
                  : 'border-zinc-700 bg-zinc-800 text-zinc-400'
              "
            >
              {{ device.connected ? (device.transportMode === 'virtual' ? '虚拟模拟器' : '2.4G HID 在线') : '已断开' }}
            </span>
          </div>
          <p class="mt-0.5 text-xs text-zinc-400">
            PTT 键支持按住说话、松开上屏 · 普通键点击短按/长按 · 旋钮支持滚轮旋转与按压
          </p>
        </div>

        <!-- Telemetry Pill -->
        <div class="flex items-center gap-2 rounded-full border border-white/10 bg-black/40 px-3 py-1 text-xs text-zinc-300">
          <span
            class="h-2 w-2 rounded-full transition-colors"
            :style="{ backgroundColor: ledGlow, boxShadow: `0 0 10px ${ledGlow}` }"
          />
          <span class="font-mono">{{ device.batteryLevel }}%</span>
          <span class="text-zinc-600">·</span>
          <span class="font-mono text-zinc-400">{{ device.firmwareVersion }}</span>
        </div>
      </div>

      <!-- Physical AU05 Chassis -->
      <div
        class="relative mx-auto max-w-[540px] rounded-[28px] border border-white/12 bg-gradient-to-br from-[#1b1f2a] via-[#13161f] to-[#0c0e14] p-5 shadow-[inset_0_1px_0_rgba(255,255,255,0.12),0_24px_48px_rgba(0,0,0,0.65)]"
      >
        <!-- Top Status LED Strip -->
        <div class="mb-4 flex items-center justify-between px-1">
          <div class="flex items-center gap-2">
            <div
              class="h-1.5 w-16 rounded-full transition-all duration-300"
              :style="{
                backgroundColor: ledGlow,
                boxShadow: device.connected ? `0 0 14px ${ledGlow}` : 'none',
                opacity: device.settings.ledMode === 'always_off' ? 0.2 : Math.max(0.35, device.settings.ledBrightness / 100),
              }"
              data-testid="deck-led-bar"
            />
            <span class="text-[10px] font-mono uppercase tracking-widest text-zinc-500">ULANZI AU05</span>
          </div>
          <span class="text-[10px] font-mono text-zinc-500">
            MIC NR: L{{ device.settings.micNoiseReduction }} · {{ layer.name.split(':')[0] }}
          </span>
        </div>

        <!-- 3 Mechanical Keys (Left Column) + Rotary Encoder Knob (Right) -->
        <div class="grid grid-cols-12 items-center gap-5">
          <!-- 3 Low-Profile Gateron Mechanical Keys -->
          <div class="col-span-7 flex flex-col gap-3">
            <div
              v-for="idx in keyIndices"
              :key="idx"
              class="group relative flex items-center gap-2"
            >
              <button
                type="button"
                :data-testid="`deck-key-${idx + 1}`"
                class="relative flex w-full items-center justify-between rounded-2xl border px-4 py-3.5 text-left transition-all duration-100 select-none focus:outline-none touch-none"
                :class="[
                  isPTTKey(idx) && (pttActive || activePTTHoldIdx === idx)
                    ? 'translate-y-0.5 scale-[0.985] border-emerald-400/80 bg-emerald-500/20 shadow-[0_0_24px_rgba(16,185,129,0.28)]'
                    : isPressed(idx)
                      ? 'translate-y-0.5 scale-[0.985] border-indigo-400/70 bg-indigo-500/20 shadow-inner'
                      : selectedSlot === idx
                        ? 'border-indigo-400/50 bg-gradient-to-b from-zinc-800/90 to-zinc-900/95 shadow-[0_6px_0_#07080c,0_10px_20px_rgba(0,0,0,0.45)]'
                        : 'border-white/10 bg-gradient-to-b from-zinc-800/75 to-zinc-900/90 shadow-[0_6px_0_#07080c,0_10px_18px_rgba(0,0,0,0.4)] hover:border-white/20',
                ]"
                @pointerdown="onKeyPointerDown(idx, $event)"
                @pointerup="onKeyPointerUp(idx, $event)"
                @pointercancel="onKeyPointerCancel(idx)"
                @mouseleave="!isPTTKey(idx) && cancelHold(idx)"
                @keydown.enter.prevent="!isPTTKey(idx) && emit('trigger', idx, 'short_press')"
                @keydown.space.prevent="!isPTTKey(idx) && emit('trigger', idx, 'short_press')"
              >
                <div class="min-w-0">
                  <div class="flex items-center gap-2">
                    <span class="rounded bg-white/8 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-zinc-400">
                      K{{ idx + 1 }}
                    </span>
                    <span class="truncate text-sm font-semibold text-zinc-100">
                      {{ isPTTKey(idx) ? (layer.keys[idx].label || '按住说话') : actionLabel(layer.keys[idx].short) }}
                    </span>
                    <span
                      v-if="isPTTKey(idx)"
                      :data-testid="`deck-key-${idx + 1}-ptt-badge`"
                      class="shrink-0 rounded-full border px-2 py-0.5 text-[10px] font-semibold"
                      :class="
                        pttActive || activePTTHoldIdx === idx
                          ? 'border-emerald-400/60 bg-emerald-500/25 text-emerald-200 animate-pulse'
                          : 'border-indigo-400/40 bg-indigo-500/15 text-indigo-200'
                      "
                    >
                      {{ pttActive || activePTTHoldIdx === idx ? '录音中...' : '按住说话 · PTT' }}
                    </span>
                  </div>

                  <div v-if="isPTTKey(idx)" class="mt-1 truncate text-[11px] text-zinc-400">
                    触发键: <span class="font-mono text-zinc-200">{{ pttTriggerLabel }}</span>
                    <span v-if="ptt.autoFocusInput" class="ml-1.5 text-emerald-300/90">· 自动聚焦输入框</span>
                  </div>
                  <div v-else class="mt-1 truncate text-[11px] text-zinc-400">
                    长按: <span class="text-zinc-300">{{ actionLabel(layer.keys[idx].long) }}</span>
                    <span v-if="layer.keys[idx].targetOverride" class="ml-1.5 text-indigo-300">
                      ({{ layer.keys[idx].targetOverride }})
                    </span>
                  </div>
                </div>
                <span
                  class="ml-2 h-2 w-2 shrink-0 rounded-full transition-colors"
                  :class="
                    isPTTKey(idx) && (pttActive || activePTTHoldIdx === idx)
                      ? 'bg-emerald-400'
                      : selectedSlot === idx
                        ? 'bg-indigo-400'
                        : 'bg-zinc-600 group-hover:bg-zinc-400'
                  "
                />
              </button>

              <!-- Quick Long-Press Trigger Chip (only shown for tap_hold keys) -->
              <button
                v-if="!isPTTKey(idx)"
                type="button"
                :data-testid="`deck-key-${idx + 1}-long`"
                title="触发长按动作"
                class="shrink-0 rounded-xl border border-white/8 bg-zinc-900/80 px-2 py-2.5 text-[10px] font-medium text-zinc-400 hover:border-indigo-400/40 hover:text-indigo-200 transition"
                @click="triggerQuickLong(idx)"
              >
                长按
              </button>
            </div>
          </div>

          <!-- Knurled Metal Rotary Encoder Knob -->
          <div class="col-span-5 flex flex-col items-center justify-center">
            <div
              class="relative flex flex-col items-center"
              @wheel.prevent="onKnobWheel"
            >
              <!-- Outer Bezel -->
              <div
                class="relative flex h-36 w-36 items-center justify-center rounded-full border-2 p-2 transition-all"
                :class="
                  selectedSlot === 'knob'
                    ? 'border-indigo-400/60 bg-zinc-950/90 shadow-[0_0_28px_rgba(99,102,241,0.18)]'
                    : 'border-white/10 bg-zinc-950/80'
                "
              >
                <!-- Rotating Dial Surface -->
                <button
                  type="button"
                  data-testid="deck-knob-press"
                  class="relative flex h-28 w-28 flex-col items-center justify-center rounded-full border border-white/15 bg-gradient-to-br from-zinc-700 via-zinc-800 to-zinc-950 shadow-[inset_0_2px_4px_rgba(255,255,255,0.16),0_10px_24px_rgba(0,0,0,0.75)] transition-transform duration-100 select-none focus:outline-none"
                  :class="isPressed(3) ? 'scale-95 border-indigo-400/70' : 'hover:border-white/25'"
                  @mousedown="startHold(3)"
                  @mouseup="endHold(3)"
                  @mouseleave="cancelHold(3)"
                  @keydown.enter.prevent="emit('trigger', 3, 'short_press')"
                >
                  <!-- Position Marker -->
                  <div
                    class="pointer-events-none absolute inset-2 rounded-full transition-transform duration-150"
                    :style="{ transform: `rotate(${knobAngle}deg)` }"
                  >
                    <span class="absolute left-1/2 top-1 h-2.5 w-1 -translate-x-1/2 rounded-full bg-indigo-400 shadow-[0_0_8px_#818cf8]" />
                  </div>
                  <span class="text-[10px] font-mono uppercase tracking-widest text-zinc-400">KNOB</span>
                  <span class="mt-0.5 text-xs font-semibold text-zinc-100">
                    {{ actionLabel(layer.knob.press) }}
                  </span>
                  <span class="mt-0.5 text-[10px] text-zinc-400">
                    长按: {{ actionLabel(layer.knob.longPress) }}
                  </span>
                </button>
              </div>

              <!-- Knob Controls Row: CCW / Long Press / CW -->
              <div class="mt-4 flex items-center gap-1.5">
                <button
                  type="button"
                  data-testid="deck-knob-ccw"
                  class="rounded-lg border border-white/10 bg-zinc-900 px-2.5 py-1.5 text-xs font-medium text-zinc-200 hover:border-indigo-400/40 hover:bg-zinc-800 transition"
                  @click="rotateKnob('ccw')"
                >
                  ↺ {{ actionLabel(layer.knob.ccw) }}
                </button>
                <button
                  type="button"
                  data-testid="deck-knob-long"
                  class="rounded-lg border border-white/10 bg-zinc-900 px-2 py-1.5 text-[11px] font-medium text-indigo-300 hover:border-indigo-400/40 hover:bg-zinc-800 transition"
                  @click="triggerQuickLong(3)"
                >
                  切层
                </button>
                <button
                  type="button"
                  data-testid="deck-knob-cw"
                  class="rounded-lg border border-white/10 bg-zinc-900 px-2.5 py-1.5 text-xs font-medium text-zinc-200 hover:border-indigo-400/40 hover:bg-zinc-800 transition"
                  @click="rotateKnob('cw')"
                >
                  {{ actionLabel(layer.knob.cw) }} ↻
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- Right: Inline Visual Keymap Editor -->
    <section
      class="xl:col-span-5 rounded-2xl border border-white/10 bg-zinc-900/60 p-5"
      data-testid="keymap-editor"
    >
      <div class="mb-4 flex items-center justify-between border-b border-white/8 pb-3">
        <div>
          <h3 class="text-sm font-semibold text-zinc-100">
            {{ selectedSlot === 'knob' ? '旋钮映射编辑 (Rotary Knob)' : `按键映射编辑 (Key ${selectedSlot + 1})` }}
          </h3>
          <p class="mt-0.5 text-xs text-zinc-400">修改立即生效并持久化到当前功能层</p>
        </div>
        <div class="flex gap-1">
          <button
            v-for="idx in keyIndices"
            :key="idx"
            type="button"
            class="rounded-md px-2 py-1 text-xs font-mono transition"
            :class="
              selectedSlot === idx
                ? 'bg-indigo-500 text-white'
                : 'bg-zinc-800/80 text-zinc-400 hover:text-zinc-200'
            "
            @click="selectedSlot = idx"
          >
            K{{ idx + 1 }}
          </button>
          <button
            type="button"
            class="rounded-md px-2 py-1 text-xs font-mono transition"
            :class="
              selectedSlot === 'knob'
                ? 'bg-indigo-500 text-white'
                : 'bg-zinc-800/80 text-zinc-400 hover:text-zinc-200'
            "
            @click="selectedSlot = 'knob'"
          >
            旋钮
          </button>
        </div>
      </div>

      <!-- Key Slot Form -->
      <div v-if="selectedSlot !== 'knob'" class="space-y-3.5">
        <!-- Key Mode Toggle: Tap/Hold vs Push-to-Talk -->
        <div>
          <label class="block text-xs font-medium text-zinc-400">按键模式</label>
          <div class="mt-1.5 grid grid-cols-2 gap-1.5 rounded-xl border border-white/10 bg-zinc-950/90 p-1">
            <button
              type="button"
              data-testid="keymap-mode-tap-hold"
              class="rounded-lg px-3 py-1.5 text-xs font-medium transition"
              :class="
                !isPTTKey(selectedSlot)
                  ? 'bg-indigo-500 text-white'
                  : 'text-zinc-400 hover:text-zinc-200'
              "
              @click="updateKeyField(selectedSlot, 'mode', 'tap_hold')"
            >
              短按 / 长按
            </button>
            <button
              type="button"
              data-testid="keymap-mode-ptt"
              class="rounded-lg px-3 py-1.5 text-xs font-medium transition"
              :class="
                isPTTKey(selectedSlot)
                  ? 'bg-emerald-500/90 text-white'
                  : 'text-zinc-400 hover:text-zinc-200'
              "
              @click="updateKeyField(selectedSlot, 'mode', 'push_to_talk')"
            >
              按住说话 (PTT)
            </button>
          </div>
        </div>

        <div>
          <label class="block text-xs font-medium text-zinc-400">按键标签</label>
          <input
            type="text"
            :value="layer.keys[selectedSlot].label"
            class="mt-1 w-full rounded-xl border border-white/10 bg-zinc-950/90 px-3 py-2 text-sm text-zinc-100 focus:border-indigo-400 focus:outline-none"
            @input="updateKeyField(selectedSlot, 'label', ($event.target as HTMLInputElement).value)"
          />
        </div>

        <div
          v-if="isPTTKey(selectedSlot)"
          class="rounded-xl border border-emerald-500/25 bg-emerald-500/8 p-3 text-xs text-emerald-200/90 space-y-1"
        >
          <div class="font-semibold text-emerald-200">按住说话模式已启用（豆包语音输入法）</div>
          <p class="text-[11px] leading-relaxed text-zinc-300">
            按下立即自动聚焦聊天输入框并持续按住 <span class="font-mono text-emerald-300">{{ pttTriggerLabel }}</span>，松开立即释放上屏。请在下方「语音输入法 PTT 配置」卡片调整触发键与自动化选项。
          </p>
        </div>

        <template v-else>
          <div>
            <label class="block text-xs font-medium text-zinc-400">短按动作 (Short Press)</label>
            <select
              data-testid="keymap-short-select"
              :value="layer.keys[selectedSlot].short"
              class="mt-1 w-full rounded-xl border border-white/10 bg-zinc-950/90 px-3 py-2 text-sm text-zinc-100 focus:border-indigo-400 focus:outline-none"
              @change="updateKeyField(selectedSlot, 'short', ($event.target as HTMLSelectElement).value)"
            >
              <option v-for="act in ACTION_CATALOG" :key="act.id" :value="act.id">
                [{{ act.category }}] {{ act.label }}
              </option>
            </select>
            <p class="mt-1 text-[11px] text-zinc-500">
              {{ ACTION_BY_ID[layer.keys[selectedSlot].short]?.description }}
            </p>
          </div>

          <div>
            <label class="block text-xs font-medium text-zinc-400">长按动作 (Long Press ≥ 450ms)</label>
            <select
              data-testid="keymap-long-select"
              :value="layer.keys[selectedSlot].long"
              class="mt-1 w-full rounded-xl border border-white/10 bg-zinc-950/90 px-3 py-2 text-sm text-zinc-100 focus:border-indigo-400 focus:outline-none"
              @change="updateKeyField(selectedSlot, 'long', ($event.target as HTMLSelectElement).value)"
            >
              <option v-for="act in ACTION_CATALOG" :key="act.id" :value="act.id">
                [{{ act.category }}] {{ act.label }}
              </option>
            </select>
            <p class="mt-1 text-[11px] text-zinc-500">
              {{ ACTION_BY_ID[layer.keys[selectedSlot].long]?.description }}
            </p>
          </div>
        </template>

        <div>
          <label class="block text-xs font-medium text-zinc-400">指定目标应用 (可选，留空跟随活跃目标)</label>
          <select
            :value="layer.keys[selectedSlot].targetOverride ?? ''"
            class="mt-1 w-full rounded-xl border border-white/10 bg-zinc-950/90 px-3 py-2 text-sm text-zinc-100 focus:border-indigo-400 focus:outline-none"
            @change="updateKeyField(selectedSlot, 'targetOverride', ($event.target as HTMLSelectElement).value)"
          >
            <option value="">跟随当前活跃目标</option>
            <option v-for="target in targets" :key="target.id" :value="target.id">
              始终指向 {{ target.name }}
            </option>
          </select>
        </div>
      </div>

      <!-- Knob Form -->
      <div v-else class="space-y-3.5">
        <div>
          <label class="block text-xs font-medium text-zinc-400">顺时针旋转 (CW)</label>
          <select
            data-testid="keymap-knob-cw-select"
            :value="layer.knob.cw"
            class="mt-1 w-full rounded-xl border border-white/10 bg-zinc-950/90 px-3 py-2 text-sm text-zinc-100 focus:border-indigo-400 focus:outline-none"
            @change="updateKnobField('cw', ($event.target as HTMLSelectElement).value)"
          >
            <option v-for="act in ACTION_CATALOG" :key="act.id" :value="act.id">
              [{{ act.category }}] {{ act.label }}
            </option>
          </select>
        </div>
        <div>
          <label class="block text-xs font-medium text-zinc-400">逆时针旋转 (CCW)</label>
          <select
            data-testid="keymap-knob-ccw-select"
            :value="layer.knob.ccw"
            class="mt-1 w-full rounded-xl border border-white/10 bg-zinc-950/90 px-3 py-2 text-sm text-zinc-100 focus:border-indigo-400 focus:outline-none"
            @change="updateKnobField('ccw', ($event.target as HTMLSelectElement).value)"
          >
            <option v-for="act in ACTION_CATALOG" :key="act.id" :value="act.id">
              [{{ act.category }}] {{ act.label }}
            </option>
          </select>
        </div>
        <div>
          <label class="block text-xs font-medium text-zinc-400">旋钮短按 (Press)</label>
          <select
            :value="layer.knob.press"
            class="mt-1 w-full rounded-xl border border-white/10 bg-zinc-950/90 px-3 py-2 text-sm text-zinc-100 focus:border-indigo-400 focus:outline-none"
            @change="updateKnobField('press', ($event.target as HTMLSelectElement).value)"
          >
            <option v-for="act in ACTION_CATALOG" :key="act.id" :value="act.id">
              [{{ act.category }}] {{ act.label }}
            </option>
          </select>
        </div>
        <div>
          <label class="block text-xs font-medium text-zinc-400">旋钮长按 (Long Press)</label>
          <select
            :value="layer.knob.longPress"
            class="mt-1 w-full rounded-xl border border-white/10 bg-zinc-950/90 px-3 py-2 text-sm text-zinc-100 focus:border-indigo-400 focus:outline-none"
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
