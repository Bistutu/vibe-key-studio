<script setup lang="ts">
import { computed, ref } from "vue";
import type {
  ControlIndex,
  GestureKind,
  LayerConfig,
  PTTConfig,
  StudioState,
} from "../types/studio";
import { formatHumanActivity } from "../lib/studioHelpers";
import VibeKeyDeck from "./VibeKeyDeck.vue";

const props = defineProps<{
  state: StudioState;
  onUpdateLayer: (layer: LayerConfig) => Promise<void>;
  onUpdatePtt: (ptt: PTTConfig) => Promise<void>;
}>();

const emit = defineEmits<{
  selectLayer: [index: number];
  resetLayer: [layerIndex: number];
  triggerControl: [control: ControlIndex, gesture: GestureKind];
  keyHold: [control: ControlIndex, down: boolean];
  clearActivities: [];
}>();

const historyExpanded = ref(false);
const virtualPttVisual = ref(false);

const activeLayer = computed(
  () => props.state.layers[props.state.activeLayer] ?? props.state.layers[0]
);

const activeTarget = computed(
  () =>
    props.state.targets.find((t) => t.id === props.state.activeTargetId) ??
    props.state.targets[0] ??
    null
);

const shortLayerTitles = ["Layer 1 助手", "Layer 2 切换", "Layer 3 工作区"];

const formattedActivities = computed(() =>
  props.state.activities.slice(0, 15).map((entry) => ({
    entry,
    human: formatHumanActivity(entry),
  }))
);

const latestActivity = computed(() => formattedActivities.value[0] ?? null);
const anyPttVisual = computed(() => props.state.pttActive || virtualPttVisual.value);
</script>

<template>
  <!-- Single-Viewport Jewel DeckView: ZERO Vertical Scroll at 860x580 AND 760x520 -->
  <div class="relative flex h-full flex-col overflow-hidden">
    <!-- Single Merged 40px Sub-Bar (Layer Switcher + L1/PTT Pill + Reset Layer) -->
    <div class="flex h-10 shrink-0 items-center justify-between gap-2 border-b border-[var(--ui-divider)] bg-[var(--ui-surface)] px-3.5">
      <div
        class="seg-track h-[26px]"
        role="tablist"
        aria-label="键位层"
        data-testid="layer-switcher"
        :style="{
          '--seg-count': Math.max(1, state.layers.length),
          '--seg-index': state.activeLayer,
        }"
      >
        <span class="seg-thumb" />
        <button
          v-for="layer in state.layers"
          :key="layer.index"
          type="button"
          role="tab"
          :aria-selected="state.activeLayer === layer.index"
          :data-testid="`layer-tab-${layer.index}`"
          class="seg-btn px-2.5 text-[11.5px]"
          :class="state.activeLayer === layer.index ? 'is-active' : ''"
          @click="emit('selectLayer', layer.index)"
        >
          {{ shortLayerTitles[layer.index] ?? layer.name }}
        </button>
      </div>

      <div class="flex shrink-0 items-center gap-1.5">
        <span
          data-testid="ptt-active-badge"
          class="status-pill tabular-nums"
          :class="anyPttVisual ? 'status-pill-done' : 'status-pill-todo'"
        >
          <span
            class="h-1.5 w-1.5 rounded-full"
            :class="anyPttVisual ? 'status-dot-done' : 'status-dot-todo'"
          />
          {{ anyPttVisual ? "录音中" : `L${state.activeLayer + 1}` }}
        </span>

        <button
          type="button"
          data-testid="reset-layer-btn"
          title="恢复本层默认键位"
          class="ui-btn-ghost"
          @click="emit('resetLayer', activeLayer.index)"
        >
          恢复默认层
        </button>
      </div>
    </div>

    <!-- Center Stage + Right Sequoia Inspector (Fills 100% Remaining Height, Zero Chasm) -->
    <div class="min-h-0 flex-1 overflow-hidden">
      <VibeKeyDeck
        :layer="activeLayer"
        :device="state.device"
        :ptt="state.ptt"
        :ptt-active="state.pttActive"
        :key-previews="state.keyPreviews"
        :active-target="activeTarget"
        :targets="state.targets"
        :on-update-layer="props.onUpdateLayer"
        :on-update-ptt="props.onUpdatePtt"
        @trigger="(c, g) => emit('triggerControl', c, g)"
        @key-hold="(c, down) => emit('keyHold', c, down)"
        @virtual-ptt-change="(v) => (virtualPttVisual = v)"
      />
    </div>

    <!-- Ultra-Compact Single-Line 32px Activity Footer + Floating Upward Overlay Sheet -->
    <section
      class="relative flex h-8 shrink-0 items-center justify-between gap-2 border-t border-[var(--ui-divider)] bg-[var(--ui-surface)] px-3.5"
      data-testid="activity-feed"
    >
      <!-- Upward Floating Activity Sheet (Zero Layout Push!) -->
      <Transition name="sheet-up">
        <div
          v-if="historyExpanded && formattedActivities.length > 0"
          class="absolute bottom-8 left-0 right-0 z-30 max-h-[210px] overflow-y-auto overscroll-contain border-t border-[var(--ui-divider)] bg-[var(--ui-elevated)] p-2"
          style="box-shadow: var(--ui-shadow-dialog);"
        >
          <div class="divide-y divide-[var(--ui-divider-subtle)]">
            <div
              v-for="{ entry, human } in formattedActivities"
              :key="entry.id"
              :title="human.rawDetail"
              class="flex items-center justify-between gap-2.5 rounded-[6px] px-2 py-1.5 text-[11.5px]"
              data-testid="activity-item"
            >
              <div class="flex min-w-0 items-center gap-1.5">
                <span class="shrink-0 text-[10.5px] text-[var(--ui-muted)] tabular-nums">{{ human.time }}</span>
                <span class="text-[var(--ui-divider)]">·</span>
                <span class="shrink-0 font-medium text-[var(--ui-brand)]">{{ human.target }}</span>
                <span class="text-[var(--ui-divider)]">·</span>
                <span class="truncate text-[var(--ui-ink)]">{{ human.summary }}</span>
              </div>
              <div class="flex shrink-0 items-center gap-1.5">
                <span
                  v-if="human.controlTag"
                  class="rounded-[4px] bg-[var(--ui-control)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--ui-muted)]"
                >
                  {{ human.controlTag }}
                </span>
                <span
                  class="status-pill"
                  :class="entry.ok ? 'status-pill-done' : 'status-pill-blocked'"
                >
                  {{ entry.ok ? "成功" : "提示" }}
                </span>
              </div>
            </div>
          </div>
        </div>
      </Transition>

      <!-- Single-Line Inline Footer Content -->
      <div class="flex min-w-0 flex-1 items-center gap-2 text-[11px]">
        <span class="shrink-0 font-medium text-[var(--ui-ink)]">最近活动</span>
        <span class="shrink-0 rounded-[4px] bg-[var(--ui-control)] px-1.5 py-0.5 text-[10px] text-[var(--ui-muted)] tabular-nums">
          {{ state.activities.length }}
        </span>

        <div
          v-if="latestActivity && !historyExpanded"
          :title="latestActivity.human.rawDetail"
          data-testid="activity-item"
          class="flex min-w-0 items-center gap-1.5 text-[11px]"
        >
          <span class="shrink-0 text-[10.5px] text-[var(--ui-muted)] tabular-nums">{{ latestActivity.human.time }}</span>
          <span class="text-[var(--ui-divider)]">·</span>
          <span class="shrink-0 font-medium text-[var(--ui-brand)]">{{ latestActivity.human.target }}</span>
          <span class="text-[var(--ui-divider)]">·</span>
          <span class="truncate text-[var(--ui-ink-secondary)]">{{ latestActivity.human.summary }}</span>
        </div>
        <span v-else-if="!latestActivity" class="truncate text-[10.5px] text-[var(--ui-muted)]">
          暂无执行记录
        </span>
      </div>

      <div class="flex shrink-0 items-center gap-1">
        <button
          v-if="state.activities.length > 0"
          type="button"
          data-testid="activity-clear-btn"
          class="ui-btn-ghost"
          @click="historyExpanded = false; emit('clearActivities')"
        >
          清空
        </button>
        <button
          v-if="state.activities.length > 0"
          type="button"
          data-testid="activity-expand-btn"
          class="ui-btn-ghost text-[var(--ui-brand)] tabular-nums"
          @click="historyExpanded = !historyExpanded"
        >
          {{ historyExpanded ? "收起" : `展开 (${Math.min(state.activities.length, 15)})` }}
        </button>
      </div>
    </section>
  </div>
</template>
