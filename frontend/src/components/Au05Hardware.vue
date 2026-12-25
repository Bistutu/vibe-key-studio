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
const ledShouldBreathe = computed(
  () =>
    props.pttActive ||
    props.activeStatus === "running" ||
    props.activeStatus === "waiting_approval"
);

function isKeyPressed(idx: number): boolean {
  return (
    props.virtualPressedKey === idx ||
    props.pressedControls.includes(idx) ||
    (props.pttActive && props.layer?.keys[idx]?.mode === "push_to_talk")
  );
}

function isKnobPressed(): boolean {
  return props.virtualKnobPressed || props.pressedControls.includes(3);
}

function onChassisClick() {
  if (props.mode === "overview") {
    emit("openDevice");
  }
}

function onKnobWheel(ev: WheelEvent) {
  if (props.mode !== "studio") return;
  if (wheelCooldown.value) return;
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

      <!-- Lower Vertical Stack: Recessed Keywell (R=11px) -> 3 Sculpted Square Keycaps (R=8px -> Dish R=4px) -->
      <div class="au05-keywell">
        <template v-for="idx in ([0, 1, 2] as const)" :key="idx">
          <button
            v-if="mode === 'studio'"
            type="button"
            :data-testid="`deck-key-${idx + 1}`"
            :aria-label="`预览 Key ${idx + 1}: ${previews?.[idx]?.label ?? ''}`"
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
              <svg v-if="idx === 0" width="16" height="16" viewBox="0 0 20 20" fill="none" aria-hidden="true">
                <rect x="7.5" y="3" width="5" height="9" rx="2.5" stroke="currentColor" stroke-width="1.5" />
                <path d="M5 9.8a5 5 0 0010 0M10 14.8V17.5M7.5 17.5h5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
              </svg>
              <svg v-else-if="idx === 1" width="16" height="16" viewBox="0 0 20 20" fill="none" aria-hidden="true">
                <path d="M5 10.6l3.3 3.3 6.7-7.1" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" />
              </svg>
              <svg v-else width="15" height="15" viewBox="0 0 20 20" fill="none" aria-hidden="true">
                <path d="M6 6l8 8M14 6l-8 8" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" />
              </svg>
            </span>
          </button>

          <div v-else class="au05-keycap is-static" aria-hidden="true">
            <span class="au05-keycap-dish">
              <svg v-if="idx === 0" width="16" height="16" viewBox="0 0 20 20" fill="none">
                <rect x="7.5" y="3" width="5" height="9" rx="2.5" stroke="currentColor" stroke-width="1.5" />
                <path d="M5 9.8a5 5 0 0010 0M10 14.8V17.5M7.5 17.5h5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
              </svg>
              <svg v-else-if="idx === 1" width="16" height="16" viewBox="0 0 20 20" fill="none">
                <path d="M5 10.6l3.3 3.3 6.7-7.1" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" />
              </svg>
              <svg v-else width="15" height="15" viewBox="0 0 20 20" fill="none">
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
.au05-root {
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.au05-root.is-overview {
  cursor: pointer;
  border-radius: var(--r-chassis);
  transition: transform var(--dur-base) var(--ease-meso);
}

.au05-root.is-overview:hover {
  transform: translate3d(0, -2px, 0) scale(1.015);
}

.au05-root.is-overview:active {
  transform: scale(0.985);
}

.au05-chassis {
  width: 84px;
  height: 280px;
  padding: 9px 0 10px;
  border-radius: var(--r-chassis);
  background: linear-gradient(178deg, var(--hw-alu-top) 0%, var(--hw-alu-mid) 46%, var(--hw-alu-bot) 100%);
  box-shadow: var(--hw-alu-shadow);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: space-between;
}

.is-overview .au05-chassis {
  width: 72px;
  height: 214px;
  padding: 7px 0 8px;
  border-radius: 15px;
}

.is-overview .au05-head {
  gap: 5px;
  padding: 0 9px;
}

.is-overview .au05-brand-engrave {
  font-size: 6.5px;
  letter-spacing: 0.12em;
}

.is-overview .au05-led {
  width: 4.5px;
  height: 4.5px;
}

.is-overview .au05-grille {
  gap: 3.5px;
}

.is-overview .au05-grille-slot {
  width: 2.5px;
  height: 10px;
}

/* Head: Engraving + LED + 6 Vertical Mic Slots */
.au05-head {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 7px;
  padding: 0 12px;
}

.au05-head-top {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.au05-brand-engrave {
  font-family: var(--ui-mono);
  font-size: 7.5px;
  font-weight: 700;
  letter-spacing: 0.14em;
  color: var(--hw-engrave);
}

.au05-led {
  width: 5.5px;
  height: 5.5px;
  border-radius: 999px;
  flex-shrink: 0;
  transition: background-color var(--dur-fast) var(--ease-meso);
}

.au05-grille {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
}

.au05-grille-slot {
  width: 3px;
  height: 14px;
  border-radius: 999px;
  background: var(--hw-grille-slot);
  box-shadow: 0 0.5px 0 var(--hw-grille-edge);
}

/* Rotary Knob */
.au05-knob-zone {
  position: relative;
  width: 72px;
  height: 72px;
  display: flex;
  align-items: center;
  justify-content: center;
}

.is-overview .au05-knob-zone {
  width: 54px;
  height: 54px;
}

.au05-knob-arc {
  position: absolute;
  inset: -4px;
  width: 80px;
  height: 80px;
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
  width: 66px;
  height: 66px;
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
  width: 50px;
  height: 50px;
}

.is-overview .au05-knob-rotor {
  width: 40px;
  height: 40px;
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
  width: 56px;
  height: 56px;
  border-radius: 999px;
  transition: transform var(--dur-base) var(--ease-out-quint);
  pointer-events: none;
}

.au05-tick {
  position: absolute;
  background: var(--hw-knob-tick);
  border-radius: 999px;
  opacity: 0.72;
}

.au05-tick-n { width: 2px; height: 6px; top: 3px; left: 50%; transform: translateX(-50%); opacity: 1; }
.au05-tick-s { width: 1.5px; height: 4px; bottom: 3px; left: 50%; transform: translateX(-50%); }
.au05-tick-e { height: 1.5px; width: 4px; right: 3px; top: 50%; transform: translateY(-50%); }
.au05-tick-w { height: 1.5px; width: 4px; left: 3px; top: 50%; transform: translateY(-50%); }

/* Recessed Keywell (11px = 8px keycap + 3px pad) -> Keycap (8px = 4px dish + 4px wall) */
.au05-keywell {
  width: 54px;
  padding: 3px;
  border-radius: 11px;
  background: var(--hw-keywell-bg);
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  box-shadow: inset 0 1px 2px rgba(0, 0, 0, 0.35);
}

.is-overview .au05-keywell {
  width: 42px;
  padding: 2.5px;
  border-radius: 9px;
  gap: 3px;
}

.au05-keycap {
  position: relative;
  width: 48px;
  height: 46px;
  padding: 4px;
  border-radius: 8px;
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
  width: 37px;
  height: 34px;
  padding: 3px;
  border-radius: 6.5px;
}

.is-overview .au05-keycap-dish {
  border-radius: 3.5px;
}

.is-overview .au05-keycap-dish svg {
  width: 13px;
  height: 13px;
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
  border-radius: 4px;
  background: var(--hw-keycap-dish);
  display: flex;
  align-items: center;
  justify-content: center;
}

.au05-keycap-ripple {
  position: absolute;
  inset: -4px;
  border-radius: 10px;
  border: 1.5px solid var(--p-accent);
  pointer-events: none;
}

.au05-ptt-halo {
  position: absolute;
  inset: -5px;
  border-radius: 11px;
  border: 1.5px solid var(--p-green);
  pointer-events: none;
}
</style>
