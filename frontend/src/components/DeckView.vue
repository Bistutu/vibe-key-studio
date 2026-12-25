<script setup lang="ts">
import { computed, ref } from "vue";
import type {
  ControlIndex,
  GestureKind,
  LayerConfig,
  PTTConfig,
  StudioState,
} from "../types/studio";
import { shouldShowReadinessStrip } from "../lib/studioHelpers";
import VibeKeyDeck from "./VibeKeyDeck.vue";

const props = defineProps<{
  state: StudioState;
}>();

const emit = defineEmits<{
  selectLayer: [index: number];
  updateLayer: [layer: LayerConfig];
  resetLayer: [layerIndex: number];
  triggerControl: [control: ControlIndex, gesture: GestureKind];
  keyHold: [control: ControlIndex, down: boolean];
  updatePtt: [ptt: PTTConfig];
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
    <!-- Calm 3-Step Readiness Strip (auto-hides once ready or dismissed) -->
    <section
      v-if="showReadiness"
      data-testid="onboarding-card"
      class="studio-card flex flex-wrap items-center justify-between gap-3 rounded-2xl px-4 py-3"
    >
      <div class="flex flex-wrap items-center gap-2 text-xs">
        <span class="font-semibold text-[var(--text-primary)]">快速就绪</span>

        <button
          type="button"
          class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-medium transition"
          :class="
            state.permissions.accessibility
              ? 'border-emerald-500/35 bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
              : 'border-amber-500/40 bg-amber-500/12 text-amber-700 dark:text-amber-300 hover:bg-amber-500/20'
          "
          @click="!state.permissions.accessibility && emit('requestAccessibility')"
        >
          <span>{{ state.permissions.accessibility ? "✓" : "1." }}</span>
          <span>授权辅助功能</span>
        </button>

        <button
          type="button"
          class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-medium transition"
          :class="
            state.device.connected || state.device.transportMode === 'virtual'
              ? 'border-emerald-500/35 bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
              : 'border-[var(--border-strong)] bg-[var(--bg-elevated)] text-[var(--text-primary)] hover:border-[var(--accent-border)]'
          "
          @click="!(state.device.connected || state.device.transportMode === 'virtual') && emit('enableVirtualMode')"
        >
          <span>{{ state.device.connected || state.device.transportMode === 'virtual' ? "✓" : "2." }}</span>
          <span>连接 AU05 或开启模拟</span>
        </button>

        <span class="inline-flex items-center gap-1.5 rounded-full border border-[var(--border-subtle)] bg-[var(--bg-elevated)]/70 px-2.5 py-1 text-[11px] text-[var(--text-secondary)]">
          <span>3.</span>
          <span>按住 Key 1 试说豆包语音</span>
        </span>
      </div>

      <button
        type="button"
        data-testid="onboarding-dismiss-btn"
        class="shrink-0 whitespace-nowrap text-[11px] font-medium text-[var(--text-muted)] hover:text-[var(--text-primary)] transition"
        @click="emit('dismissOnboarding')"
      >
        不再提示
      </button>
    </section>

    <!-- Sliding Segmented Layer Switcher -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div
        class="seg-track grid-cols-3 rounded-xl"
        data-testid="layer-switcher"
      >
        <span
          class="seg-thumb rounded-lg"
          :style="{
            width: `calc(${100 / Math.max(1, state.layers.length)}% - 2px)`,
            transform: `translateX(${state.activeLayer * 100}%)`,
          }"
        />
        <button
          v-for="layer in state.layers"
          :key="layer.index"
          type="button"
          :data-testid="`layer-tab-${layer.index}`"
          class="relative z-10 rounded-lg px-3 py-1.5 text-xs font-medium whitespace-nowrap transition-colors"
          :class="
            state.activeLayer === layer.index
              ? 'text-[var(--text-primary)] font-semibold'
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
      :key-previews="state.keyPreviews"
      :active-target="activeTarget"
      :targets="state.targets"
      @trigger="(c, g) => emit('triggerControl', c, g)"
      @key-hold="(c, down) => emit('keyHold', c, down)"
      @update-layer="(l) => emit('updateLayer', l)"
      @reset-layer="(idx) => emit('resetLayer', idx)"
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

      <TransitionGroup
        v-else
        name="activity-slide"
        tag="div"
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
      </TransitionGroup>
    </section>
  </div>
</template>
