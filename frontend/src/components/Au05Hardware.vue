<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import {
  getStatusMeta,
  type AgentStatus,
  type KeyPreview,
  type LayerConfig,
} from "../types/studio";

export type SelectedSlot = "key0" | "key1" | "key2" | "knob";

const props = withDefaults(
  defineProps<{
    mode?: "overview" | "studio";
    layer?: LayerConfig;
    previews?: KeyPreview[];
    activeStatus?: AgentStatus;
    pttActive?: boolean;
    selectedSlot?: SelectedSlot;
    pressedControls?: number[];
    knobAngle?: number;
    knobFlash?: "cw" | "ccw" | null;
    virtualPressedKey?: number | null;
    virtualKnobPressed?: boolean;
    rippleSeq?: Record<number, number>;
  }>(),
  {
    mode: "overview",
    activeStatus: "idle",
    pttActive: false,
    selectedSlot: "key0",
    pressedControls: () => [],
    knobAngle: 0,
    knobFlash: null,
    virtualPressedKey: null,
    virtualKnobPressed: false,
    rippleSeq: () => ({ 0: 0, 1: 0, 2: 0 }),
  }
);

const emit = defineEmits<{
  openDevice: [];
  selectSlot: [slot: SelectedSlot];
  previewKeyDown: [idx: 0 | 1 | 2];
  previewKeyUp: [idx: 0 | 1 | 2];
  previewKeyClick: [idx: 0 | 1 | 2];
  previewKnobPress: [];
  previewKnobRotate: [dir: "cw" | "ccw"];
}>();

const wheelCooldown = ref(false);
let wheelTimer: ReturnType<typeof setTimeout> | null = null;

const statusMeta = computed(() => getStatusMeta(props.activeStatus));
const isK3ModeSwitch = computed(() => {
  const k3Short = props.layer?.keys?.[2]?.short;
  if (!k3Short) return true;
  return k3Short === "next_layer" || k3Short === "prev_layer";
});
const ledShouldBreathe = computed(
  () =>
    props.pttActive ||
    props.activeStatus === "running" ||
    props.activeStatus === "waiting_approval"
);

// 判断指定键位当前是否处于按下高亮态（含虚拟预览、硬件按下或 PTT 录音中）
function isKeyPressed(idx: number): boolean {
  return (
    props.virtualPressedKey === idx ||
    props.pressedControls.includes(idx) ||
    (props.pttActive && props.layer?.keys[idx]?.mode === "push_to_talk")
  );
}

// 判断旋钮当前是否处于按下态
function isKnobPressed(): boolean {
  return props.virtualKnobPressed || props.pressedControls.includes(3);
}

// 在首页概览模式下点击设备整体以跳转至按键配置页
function onChassisClick() {
  if (props.mode === "overview") {
    emit("openDevice");
  }
}

// 处理工作台模式下旋钮滚轮预览事件并节流防抖
function onKnobWheel(ev: WheelEvent) {
  // Step 1: 仅工作台模式响应滚轮，冷却期内跳过重复触发
  if (props.mode !== "studio") return;
  if (wheelCooldown.value) return;

  // Step 2: 发射纯界面旋转预览事件并启动 150ms 冷却计时
  const dir: "cw" | "ccw" = ev.deltaY >= 0 ? "cw" : "ccw";
  emit("previewKnobRotate", dir);
  wheelCooldown.value = true;
  if (wheelTimer) clearTimeout(wheelTimer);
  wheelTimer = setTimeout(() => {
    wheelCooldown.value = false;
  }, 150);
}

onUnmounted(() => {
  if (wheelTimer) clearTimeout(wheelTimer);
});
</script>

<template>
  <div
    class="au05-root select-none"
    :class="mode === 'overview' ? 'is-overview' : 'is-studio'"
    :role="mode === 'overview' ? 'button' : undefined"
    :tabindex="mode === 'overview' ? 0 : undefined"
    :aria-label="mode === 'overview' ? '打开 AU05 Vibe Key 按键配置' : 'Ulanzi AU05 硬件虚拟预览'"
    :data-testid="mode === 'overview' ? 'home-au05-hero' : 'vibe-key-deck'"
    @click="onChassisClick"
    @keydown.enter.prevent="onChassisClick"
    @keydown.space.prevent="onChassisClick"
  >
    <div class="au05-chassis">
      <!-- Top Machined Head: VIBE KEY Engraving + Status LED + 6 Vertical Mic Slots -->
      <div class="au05-head">
        <div class="au05-head-top">
          <span class="au05-brand-engrave">VIBE KEY</span>
          <span
            data-testid="deck-led-bar"
            class="au05-led"
            :class="ledShouldBreathe ? 'animate-led-breathe' : ''"
            :style="{
              backgroundColor: pttActive ? 'var(--p-green)' : statusMeta.glowColor,
            }"
          />
        </div>
        <div class="au05-grille" aria-hidden="true">
          <span v-for="n in 6" :key="n" class="au05-grille-slot" />
        </div>
      </div>

      <!-- Upper-Middle: Flush Machined Brushed-Aluminum Rotary Knob -->
      <div class="au05-knob-zone">
        <svg
          v-if="mode === 'studio'"
          class="au05-knob-arc"
          :class="{
            'is-active': knobFlash !== null,
            'is-ccw': knobFlash === 'ccw',
          }"
          viewBox="0 0 84 84"
          fill="none"
          aria-hidden="true"
        >
          <path
            d="M 15 24 A 34 34 0 0 1 69 24"
            stroke="var(--p-accent)"
            stroke-width="2"
            stroke-linecap="round"
          />
        </svg>

        <button
          v-if="mode === 'studio'"
          type="button"
          data-testid="deck-knob-press"
          aria-label="预览旋钮（点击按下或滚轮旋转）"
          class="au05-knob"
          :class="{
            'is-selected': selectedSlot === 'knob',
            'is-pressed': isKnobPressed(),
          }"
          @click.stop="emit('previewKnobPress')"
          @wheel.prevent.stop="onKnobWheel"
        >
          <span class="au05-knob-rotor" :style="{ transform: `rotate(${knobAngle}deg)` }">
            <span class="au05-tick au05-tick-n" />
            <span class="au05-tick au05-tick-e" />
            <span class="au05-tick au05-tick-s" />
            <span class="au05-tick au05-tick-w" />
          </span>
        </button>

        <div v-else class="au05-knob is-static" aria-hidden="true">
          <span class="au05-knob-rotor">
            <span class="au05-tick au05-tick-n" />
            <span class="au05-tick au05-tick-e" />
            <span class="au05-tick au05-tick-s" />
            <span class="au05-tick au05-tick-w" />
          </span>
        </div>
      </div>

      <!-- Lower Vertical Stack: Recessed Keywell -> 3 Sculpted Square Keycaps (Exact Concentric Radii) -->
      <div class="au05-keywell">
        <template v-for="idx in ([0, 1, 2] as const)" :key="idx">
          <button
            v-if="mode === 'studio'"
            type="button"
            :data-testid="`deck-key-${idx + 1}`"
            :aria-label="`预览 Key ${idx + 1}: ${previews?.[idx]?.label ?? ''}${previews?.[idx]?.sublabel ? ' · ' + previews[idx].sublabel : ''}`"
            class="au05-keycap"
            :class="{
              'is-selected': selectedSlot === `key${idx}`,
              'is-pressed': isKeyPressed(idx),
              'is-ptt-live': pttActive && layer?.keys[idx]?.mode === 'push_to_talk',
            }"
            @pointerdown.stop="emit('previewKeyDown', idx)"
            @pointerup.stop="emit('previewKeyUp', idx)"
            @pointerleave="emit('previewKeyUp', idx)"
            @pointercancel="emit('previewKeyUp', idx)"
            @click.stop="emit('previewKeyClick', idx)"
          >
            <span
              v-if="pttActive && layer?.keys[idx]?.mode === 'push_to_talk'"
              class="au05-ptt-halo animate-ptt-halo"
              aria-hidden="true"
            />
            <span
              v-if="(rippleSeq[idx] ?? 0) > 0"
              :key="`${idx}-${rippleSeq[idx]}`"
              class="au05-keycap-ripple animate-keycap-ripple"
              aria-hidden="true"
            />
            <span class="au05-keycap-dish">
              <svg v-if="idx === 0" class="au05-key-icon" viewBox="0 0 20 20" fill="none" aria-hidden="true">
                <rect x="7.5" y="3" width="5" height="9" rx="2.5" stroke="currentColor" stroke-width="1.5" />
                <path d="M5 9.8a5 5 0 0010 0M10 14.8V17.5M7.5 17.5h5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
              </svg>
              <svg v-else-if="idx === 1" class="au05-key-icon" viewBox="0 0 20 20" fill="none" aria-hidden="true">
                <path d="M5 10.6l3.3 3.3 6.7-7.1" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" />
              </svg>
              <svg v-else-if="isK3ModeSwitch" class="au05-key-icon" viewBox="0 0 20 20" fill="none" aria-hidden="true">
                <path d="M4.2 7.2L10 4.2l5.8 3L10 10.2l-5.8-3zM4.2 10.7L10 13.7l5.8-3M4.2 13.8L10 16.8l5.8-3" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
              </svg>
              <svg v-else class="au05-key-icon" viewBox="0 0 20 20" fill="none" aria-hidden="true">
                <path d="M6 6l8 8M14 6l-8 8" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" />
              </svg>
            </span>
          </button>

          <div v-else class="au05-keycap is-static" aria-hidden="true">
            <span class="au05-keycap-dish">
              <svg v-if="idx === 0" class="au05-key-icon" viewBox="0 0 20 20" fill="none">
                <rect x="7.5" y="3" width="5" height="9" rx="2.5" stroke="currentColor" stroke-width="1.5" />
                <path d="M5 9.8a5 5 0 0010 0M10 14.8V17.5M7.5 17.5h5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
              </svg>
              <svg v-else-if="idx === 1" class="au05-key-icon" viewBox="0 0 20 20" fill="none">
                <path d="M5 10.6l3.3 3.3 6.7-7.1" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" />
              </svg>
              <svg v-else-if="isK3ModeSwitch" class="au05-key-icon" viewBox="0 0 20 20" fill="none">
                <path d="M4.2 7.2L10 4.2l5.8 3L10 10.2l-5.8-3zM4.2 10.7L10 13.7l5.8-3M4.2 13.8L10 16.8l5.8-3" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
              </svg>
              <svg v-else class="au05-key-icon" viewBox="0 0 20 20" fill="none">
                <path d="M6 6l8 8M14 6l-8 8" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" />
              </svg>
            </span>
          </div>
        </template>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* Crisp proportional sizing driven by container-query unit --au05-u (no blurry raster scaling) */
.au05-root {
  --au05-u: var(--au05-scale, 1px);
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.au05-root.is-overview {
  --au05-u: var(--au05-scale, clamp(0.78px, 0.168cqh, 1.18px));
  cursor: pointer;
  border-radius: calc(15 * var(--au05-u));
  transition: transform var(--dur-base) var(--ease-meso);
}

.au05-root.is-studio {
  --au05-u: var(--au05-scale, clamp(0.90px, 0.175cqh, 1.18px));
}

.au05-root.is-overview:hover {
  transform: translate3d(0, -2px, 0) scale(1.015);
}

.au05-root.is-overview:active {
  transform: scale(0.985);
}

/* Studio Mode Chassis (Base 84 x 280) */
.au05-chassis {
  width: calc(84 * var(--au05-u));
  height: calc(280 * var(--au05-u));
  padding: calc(9 * var(--au05-u)) 0 calc(10 * var(--au05-u));
  border-radius: calc(17 * var(--au05-u));
  background: linear-gradient(178deg, var(--hw-alu-top) 0%, var(--hw-alu-mid) 46%, var(--hw-alu-bot) 100%);
  box-shadow: var(--hw-alu-shadow);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: space-between;
}

/* Overview Hero Chassis (Base 72 x 214 at 880x620 -> 63x187 at 780x550 -> 89x265 at 1080x760) */
.is-overview .au05-chassis {
  width: calc(72 * var(--au05-u));
  height: calc(214 * var(--au05-u));
  padding: calc(7 * var(--au05-u)) 0 calc(8 * var(--au05-u));
  border-radius: calc(15 * var(--au05-u));
}

/* Head: Engraving + LED + 6 Vertical Mic Slots */
.au05-head {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: calc(6.5 * var(--au05-u));
  padding: 0 calc(11 * var(--au05-u));
}

.is-overview .au05-head {
  gap: calc(5 * var(--au05-u));
  padding: 0 calc(9 * var(--au05-u));
}

.au05-head-top {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.au05-brand-engrave {
  font-family: var(--ui-mono);
  font-size: calc(7.5 * var(--au05-u));
  font-weight: 700;
  letter-spacing: 0.13em;
  color: var(--hw-engrave);
  line-height: 1;
}

.is-overview .au05-brand-engrave {
  font-size: calc(6.5 * var(--au05-u));
  letter-spacing: 0.12em;
}

.au05-led {
  width: calc(5.5 * var(--au05-u));
  height: calc(5.5 * var(--au05-u));
  border-radius: 999px;
  flex-shrink: 0;
  transition: background-color var(--dur-fast) var(--ease-meso);
}

.is-overview .au05-led {
  width: calc(4.5 * var(--au05-u));
  height: calc(4.5 * var(--au05-u));
}

.au05-grille {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: calc(4.5 * var(--au05-u));
}

.is-overview .au05-grille {
  gap: calc(3.5 * var(--au05-u));
}

.au05-grille-slot {
  width: calc(2.8 * var(--au05-u));
  height: calc(13 * var(--au05-u));
  border-radius: 999px;
  background: var(--hw-grille-slot);
  box-shadow: 0 0.5px 0 var(--hw-grille-edge);
}

.is-overview .au05-grille-slot {
  width: calc(2.4 * var(--au05-u));
  height: calc(10 * var(--au05-u));
}

/* Rotary Knob */
.au05-knob-zone {
  position: relative;
  width: calc(70 * var(--au05-u));
  height: calc(70 * var(--au05-u));
  display: flex;
  align-items: center;
  justify-content: center;
}

.is-overview .au05-knob-zone {
  width: calc(54 * var(--au05-u));
  height: calc(54 * var(--au05-u));
}

.au05-knob-arc {
  position: absolute;
  inset: calc(-4 * var(--au05-u));
  width: calc(78 * var(--au05-u));
  height: calc(78 * var(--au05-u));
  opacity: 0;
  pointer-events: none;
  transition: opacity var(--dur-fast) var(--ease-meso);
}

.au05-knob-arc.is-active {
  opacity: 0.92;
}

.au05-knob-arc.is-ccw {
  transform: scaleX(-1);
}

.au05-knob {
  position: relative;
  width: calc(64 * var(--au05-u));
  height: calc(64 * var(--au05-u));
  border-radius: 999px;
  border: 1px solid var(--hw-knob-ring);
  background: var(--hw-knob-face);
  box-shadow: var(--hw-knob-shadow);
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  padding: 0;
  transition: transform var(--dur-micro) var(--ease-out-quart);
}

.is-overview .au05-knob {
  width: calc(50 * var(--au05-u));
  height: calc(50 * var(--au05-u));
}

.au05-knob.is-static {
  cursor: inherit;
}

.au05-knob.is-selected {
  box-shadow: var(--p-ring-accent), var(--hw-knob-shadow);
}

.au05-knob.is-pressed,
.au05-knob:not(.is-static):active {
  transform: scale(0.955);
}

.au05-knob-rotor {
  position: relative;
  width: calc(52 * var(--au05-u));
  height: calc(52 * var(--au05-u));
  border-radius: 999px;
  transition: transform var(--dur-base) var(--ease-out-quint);
  pointer-events: none;
}

.is-overview .au05-knob-rotor {
  width: calc(40 * var(--au05-u));
  height: calc(40 * var(--au05-u));
}

.au05-tick {
  position: absolute;
  background: var(--hw-knob-tick);
  border-radius: 999px;
  opacity: 0.72;
}

.au05-tick-n { width: 2px; height: calc(5.5 * var(--au05-u)); top: calc(3 * var(--au05-u)); left: 50%; transform: translateX(-50%); opacity: 1; }
.au05-tick-s { width: 1.5px; height: calc(3.8 * var(--au05-u)); bottom: calc(3 * var(--au05-u)); left: 50%; transform: translateX(-50%); }
.au05-tick-e { height: 1.5px; width: calc(3.8 * var(--au05-u)); right: calc(3 * var(--au05-u)); top: 50%; transform: translateY(-50%); }
.au05-tick-w { height: 1.5px; width: calc(3.8 * var(--au05-u)); left: calc(3 * var(--au05-u)); top: 50%; transform: translateY(-50%); }

/* Recessed Keywell -> Sculpted Keycap -> Concave Dish (Exact Concentric Ratios) */
.au05-keywell {
  width: calc(54 * var(--au05-u));
  padding: calc(3 * var(--au05-u));
  border-radius: calc(11 * var(--au05-u));
  background: var(--hw-keywell-bg);
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: calc(4 * var(--au05-u));
  box-shadow: inset 0 1px 2px rgba(0, 0, 0, 0.35);
}

.is-overview .au05-keywell {
  width: calc(42 * var(--au05-u));
  padding: calc(2.5 * var(--au05-u));
  border-radius: calc(9 * var(--au05-u));
  gap: calc(3 * var(--au05-u));
}

.au05-keycap {
  position: relative;
  width: calc(48 * var(--au05-u));
  height: calc(46 * var(--au05-u));
  padding: calc(4 * var(--au05-u));
  border-radius: calc(8 * var(--au05-u));
  border: 0.5px solid var(--hw-keycap-border);
  background: var(--hw-keycap-bg);
  box-shadow: var(--hw-keycap-shadow);
  color: var(--hw-keycap-ink);
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  overflow: visible;
  transition: transform 110ms var(--ease-out-quart);
}

.is-overview .au05-keycap {
  width: calc(37 * var(--au05-u));
  height: calc(34 * var(--au05-u));
  padding: calc(3 * var(--au05-u));
  border-radius: calc(6.5 * var(--au05-u));
}

.au05-keycap.is-static {
  cursor: inherit;
}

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

.au05-keycap.is-selected {
  box-shadow: var(--p-ring-accent), var(--hw-keycap-shadow);
}

.au05-keycap.is-pressed,
.au05-keycap:not(.is-static):active {
  transform: translate3d(0, 2px, 0) scale(0.965);
}

.au05-keycap.is-pressed::after,
.au05-keycap:not(.is-static):active::after {
  opacity: 1;
}

.au05-keycap.is-ptt-live {
  color: var(--p-green);
}

.au05-keycap-dish {
  width: 100%;
  height: 100%;
  border-radius: calc(4 * var(--au05-u));
  background: var(--hw-keycap-dish);
  display: flex;
  align-items: center;
  justify-content: center;
}

.is-overview .au05-keycap-dish {
  border-radius: calc(3.5 * var(--au05-u));
}

.au05-key-icon {
  width: calc(15.5 * var(--au05-u));
  height: calc(15.5 * var(--au05-u));
}

.is-overview .au05-key-icon {
  width: calc(13 * var(--au05-u));
  height: calc(13 * var(--au05-u));
}

.au05-keycap-ripple {
  position: absolute;
  inset: -4px;
  border-radius: calc(10 * var(--au05-u));
  border: 1.5px solid var(--p-accent);
  pointer-events: none;
}

.au05-ptt-halo {
  position: absolute;
  inset: -5px;
  border-radius: calc(11 * var(--au05-u));
  border: 1.5px solid var(--p-green);
  pointer-events: none;
}
</style>
