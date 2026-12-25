<script setup lang="ts">
import { computed, ref } from "vue";
import type {
  ControlIndex,
  GestureKind,
  LayerConfig,
  PTTConfig,
  StudioState,
} from "../types/studio";
import { formatHumanActivity, shouldShowReadinessStrip } from "../lib/studioHelpers";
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
  requestAccessibility: [];
  enableVirtualMode: [];
  dismissOnboarding: [];
}>();

const historyExpanded = ref(false);

const activeLayer = computed(
  () => props.state.layers[props.state.activeLayer] ?? props.state.layers[0]
);

const activeTarget = computed(
  () =>
    props.state.targets.find((t) => t.id === props.state.activeTargetId) ??
    props.state.targets[0] ??
    null
);

const showReadiness = computed(() => shouldShowReadinessStrip(props.state));

const shortLayerTitles = ["Layer 1 助手", "Layer 2 切换", "Layer 3 工作区"];

const visibleActivities = computed(() => {
  const slice = historyExpanded.value
    ? props.state.activities.slice(0, 15)
    : props.state.activities.slice(0, 3);
  return slice.map((entry) => ({
    entry,
    human: formatHumanActivity(entry),
  }));
});
</script>

<template>
  <div class="flex min-h-full flex-col">
    <!-- Optional Calm Readiness Bar (flat hairline strip, auto-hides when ready) -->
    <section
      v-if="showReadiness"
      data-testid="onboarding-card"
      class="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--ui-line)] bg-[var(--ui-surface-subtle)] px-5 py-2"
    >
      <div class="flex flex-wrap items-center gap-2 text-[11px]">
        <span class="font-medium text-[var(--ui-ink)]">快速就绪</span>

        <button
          type="button"
          class="inline-flex h-6 items-center gap-1 rounded-[4px] px-2 text-[11px] font-medium transition-colors"
          :class="
            state.permissions.accessibility
              ? 'status-pill-done'
              : 'status-pill-waiting hover:opacity-90 cursor-pointer'
          "
          @click="!state.permissions.accessibility && emit('requestAccessibility')"
        >
          <span>{{ state.permissions.accessibility ? "✓" : "1." }}</span>
          <span>授权辅助功能</span>
        </button>

        <button
          type="button"
          class="inline-flex h-6 items-center gap-1 rounded-[4px] px-2 text-[11px] font-medium transition-colors"
          :class="
            state.device.connected || state.device.transportMode === 'virtual'
              ? 'status-pill-done'
              : 'border border-[var(--ui-line)] bg-[var(--ui-paper)] text-[var(--ui-ink)] hover:bg-[var(--ui-hover)] cursor-pointer'
          "
          @click="!(state.device.connected || state.device.transportMode === 'virtual') && emit('enableVirtualMode')"
        >
          <span>{{ state.device.connected || state.device.transportMode === 'virtual' ? "✓" : "2." }}</span>
          <span>连接 AU05 或开启模拟</span>
        </button>

        <span class="inline-flex h-6 items-center gap-1 rounded-[4px] bg-[var(--ui-control)] px-2 text-[11px] text-[var(--ui-muted)]">
          <span>3.</span>
          <span>按住 Key 1 试说豆包语音</span>
        </span>
      </div>

      <button
        type="button"
        data-testid="onboarding-dismiss-btn"
        class="ui-btn-ghost"
        @click="emit('dismissOnboarding')"
      >
        不再提示
      </button>
    </section>

    <!-- Layer Switcher Bar (Hairline Bottom Divider) -->
    <div class="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--ui-line)] px-5 py-2.5">
      <div
        class="seg-track h-7"
        role="tablist"
        aria-label="键位层"
        data-testid="layer-switcher"
        :style="{ gridTemplateColumns: `repeat(${Math.max(1, state.layers.length)}, minmax(0, 1fr))` }"
      >
        <span
          class="seg-thumb"
          :style="{
            width: `calc(${100 / Math.max(1, state.layers.length)}% - 1.5px)`,
            transform: `translateX(${state.activeLayer * 100}%)`,
          }"
        />
        <button
          v-for="layer in state.layers"
          :key="layer.index"
          type="button"
          role="tab"
          :aria-selected="state.activeLayer === layer.index"
          :data-testid="`layer-tab-${layer.index}`"
          class="relative z-10 flex items-center justify-center rounded-[4px] px-3 text-[12px] whitespace-nowrap transition-colors"
          :class="
            state.activeLayer === layer.index
              ? 'font-medium text-[var(--ui-ink)]'
              : 'text-[var(--ui-muted)] hover:text-[var(--ui-ink)]'
          "
          @click="emit('selectLayer', layer.index)"
        >
          {{ shortLayerTitles[layer.index] ?? layer.name }}
        </button>
      </div>

      <span class="truncate text-[11px] text-[var(--ui-muted)]">
        {{ activeLayer.subtitle }}
      </span>
    </div>

    <!-- Edge-to-Edge 2-Column Hardware Deck + Contextual Inspector -->
    <div class="flex flex-1 flex-col">
      <VibeKeyDeck
        class="flex-1"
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
        @reset-layer="(idx) => emit('resetLayer', idx)"
      />
    </div>

    <!-- Clean Human-Readable Activity Footer (Hairline Divided, Zero Nested Cards) -->
    <section
      class="border-t border-[var(--ui-line)] bg-[var(--ui-surface-subtle)] px-5 py-3"
      data-testid="activity-feed"
    >
      <div class="flex items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <span class="text-[12px] font-medium text-[var(--ui-ink)]">最近活动</span>
          <span class="rounded-[4px] bg-[var(--ui-control)] px-1.5 py-0.5 text-[10px] text-[var(--ui-muted)] tabular-nums">
            {{ state.activities.length }}
          </span>
        </div>
        <div class="flex items-center gap-1">
          <button
            v-if="state.activities.length > 0"
            type="button"
            data-testid="activity-clear-btn"
            class="ui-btn-ghost"
            @click="emit('clearActivities')"
          >
            清空
          </button>
          <button
            v-if="state.activities.length > 3"
            type="button"
            data-testid="activity-expand-btn"
            class="ui-btn-ghost text-[var(--ui-brand)]"
            @click="historyExpanded = !historyExpanded"
          >
            {{ historyExpanded ? "收起" : `查看全部 (${Math.min(state.activities.length, 15)})` }}
          </button>
        </div>
      </div>

      <div v-if="state.activities.length === 0" class="pt-2 text-[11px] text-[var(--ui-muted)]">
        点击或按住上方 AU05 按键，即可在此查看实时执行记录。
      </div>

      <TransitionGroup
        v-else
        name="activity-slide"
        tag="div"
        class="mt-1.5 divide-y divide-[var(--ui-line-subtle)]"
        :class="historyExpanded ? 'max-h-48 overflow-y-auto pr-1' : ''"
      >
        <div
          v-for="{ entry, human } in visibleActivities"
          :key="entry.id"
          :title="human.rawDetail"
          class="flex items-center justify-between gap-3 py-1.5 text-[11.5px]"
          data-testid="activity-item"
        >
          <div class="flex min-w-0 items-center gap-2">
            <span class="shrink-0 text-[11px] text-[var(--ui-muted)] tabular-nums">{{ human.time }}</span>
            <span class="text-[var(--ui-line)]">·</span>
            <span class="shrink-0 font-medium text-[var(--ui-brand)]">{{ human.target }}</span>
            <span class="text-[var(--ui-line)]">·</span>
            <span class="truncate text-[var(--ui-ink)]">{{ human.summary }}</span>
          </div>

          <div class="flex shrink-0 items-center gap-1.5">
            <span
              v-if="human.controlTag"
              class="rounded-[4px] bg-[var(--ui-control)] px-1.5 py-0.5 text-[10px] text-[var(--ui-muted)]"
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
      </TransitionGroup>
    </section>
  </div>
</template>
