<script setup lang="ts">
import { computed, ref } from "vue";
import type {
  ControlIndex,
  GestureKind,
  LayerConfig,
  PTTConfig,
  StudioState,
} from "../types/studio";
import VibeKeyDeck from "./VibeKeyDeck.vue";

const props = defineProps<{
  state: StudioState;
}>();

const emit = defineEmits<{
  selectLayer: [index: number];
  updateLayer: [layer: LayerConfig];
  triggerControl: [control: ControlIndex, gesture: GestureKind];
  keyHold: [control: ControlIndex, down: boolean];
  updatePtt: [ptt: PTTConfig];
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

const shortLayerTitles = ["Layer 1 助手", "Layer 2 切换", "Layer 3 工作区"];

const visibleActivities = computed(() =>
  historyExpanded.value ? props.state.activities.slice(0, 15) : props.state.activities.slice(0, 2)
);

function formatTime(iso: string): string {
  try {
    return new Date(iso).toLocaleTimeString("zh-CN", {
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
      hour12: false,
    });
  } catch {
    return iso;
  }
}
</script>

<template>
  <div class="space-y-4">
    <!-- Compact Single-Row Segmented Layer Switcher -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div
        class="inline-flex rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-1"
        data-testid="layer-switcher"
      >
        <button
          v-for="layer in state.layers"
          :key="layer.index"
          type="button"
          :data-testid="`layer-tab-${layer.index}`"
          class="rounded-lg px-3 py-1.5 text-xs font-medium whitespace-nowrap transition"
          :class="
            state.activeLayer === layer.index
              ? 'bg-[var(--bg-surface)] text-[var(--text-primary)] shadow-sm'
              : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
          "
          @click="emit('selectLayer', layer.index)"
        >
          {{ shortLayerTitles[layer.index] ?? layer.name }}
        </button>
      </div>

      <span class="truncate text-xs text-[var(--text-muted)]">
        {{ activeLayer.subtitle }}
      </span>
    </div>

    <!-- Clean 2-Column Hardware Deck + Contextual Inspector -->
    <VibeKeyDeck
      :layer="activeLayer"
      :device="state.device"
      :ptt="state.ptt"
      :ptt-active="state.pttActive"
      :active-target="activeTarget"
      :targets="state.targets"
      @trigger="(c, g) => emit('triggerControl', c, g)"
      @key-hold="(c, down) => emit('keyHold', c, down)"
      @update-layer="(l) => emit('updateLayer', l)"
      @update-ptt="(p) => emit('updatePtt', p)"
    />

    <!-- Compact Collapsible Recent Activity Footer Bar -->
    <section
      class="studio-card rounded-2xl px-4 py-3"
      data-testid="activity-feed"
    >
      <div class="flex items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <span class="text-xs font-semibold text-[var(--text-primary)]">最近动作</span>
          <span class="rounded-full bg-[var(--bg-elevated)] px-2 py-0.5 font-mono text-[10px] text-[var(--text-muted)]">
            {{ state.activities.length }}
          </span>
        </div>
        <button
          v-if="state.activities.length > 2"
          type="button"
          data-testid="activity-expand-btn"
          class="text-[11px] font-medium text-[var(--accent-text)] hover:underline"
          @click="historyExpanded = !historyExpanded"
        >
          {{ historyExpanded ? "收起历史" : `展开全部 (${Math.min(state.activities.length, 15)})` }}
        </button>
      </div>

      <div v-if="state.activities.length === 0" class="py-2 text-xs text-[var(--text-muted)]">
        点击或按住上方 AU05 按键即可测试动作分发。
      </div>

      <div
        v-else
        class="mt-2 divide-y divide-[var(--border-subtle)]"
        :class="historyExpanded ? 'max-h-56 overflow-y-auto pr-1' : ''"
      >
        <div
          v-for="item in visibleActivities"
          :key="item.id"
          class="flex items-center justify-between gap-2 py-1.5 text-xs"
          data-testid="activity-item"
        >
          <div class="flex min-w-0 items-center gap-2">
            <span class="shrink-0 font-mono text-[10px] text-[var(--text-muted)]">{{ formatTime(item.timestamp) }}</span>
            <span class="shrink-0 rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--text-secondary)]">
              {{ item.control }} · {{ item.gesture }}
            </span>
            <span class="shrink-0 font-medium text-[var(--accent-text)]">{{ item.targetName }}</span>
            <span class="truncate text-[var(--text-primary)]">{{ item.actionLabel }}</span>
            <span class="hidden truncate text-[var(--text-muted)] md:inline">— {{ item.message }}</span>
          </div>
          <span
            class="shrink-0 rounded-full px-2 py-0.5 text-[10px] font-medium"
            :class="
              item.ok
                ? 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
                : 'bg-rose-500/12 text-rose-600 dark:text-rose-300'
            "
          >
            {{ item.ok ? "成功" : "提示" }}
          </span>
        </div>
      </div>
    </section>
  </div>
</template>
