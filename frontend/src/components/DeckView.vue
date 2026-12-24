<script setup lang="ts">
import { computed } from "vue";
import {
  STATUS_META,
  type ControlIndex,
  type GestureKind,
  type LayerConfig,
  type StudioState,
} from "../types/studio";
import VibeKeyDeck from "./VibeKeyDeck.vue";

const props = defineProps<{
  state: StudioState;
}>();

const emit = defineEmits<{
  selectLayer: [index: number];
  updateLayer: [layer: LayerConfig];
  triggerControl: [control: ControlIndex, gesture: GestureKind];
}>();

const activeLayer = computed(
  () => props.state.layers[props.state.activeLayer] ?? props.state.layers[0]
);

const activeTarget = computed(
  () => props.state.targets.find((t) => t.id === props.state.activeTargetId) ?? props.state.targets[0] ?? null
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
  <div class="space-y-5">
    <!-- 3-Layer Switcher Bar -->
    <section class="grid grid-cols-1 gap-3 md:grid-cols-3" data-testid="layer-switcher">
      <button
        v-for="layer in state.layers"
        :key="layer.index"
        type="button"
        :data-testid="`layer-tab-${layer.index}`"
        class="rounded-2xl border p-3.5 text-left transition-all"
        :class="
          state.activeLayer === layer.index
            ? 'border-indigo-400/55 bg-indigo-500/12 shadow-[0_0_24px_rgba(99,102,241,0.12)]'
            : 'border-white/8 bg-zinc-900/50 hover:border-white/15 hover:bg-zinc-900/80'
        "
        @click="emit('selectLayer', layer.index)"
      >
        <div class="flex items-center justify-between">
          <span class="text-sm font-semibold text-zinc-100">{{ layer.name }}</span>
          <span
            v-if="state.activeLayer === layer.index"
            class="rounded-full bg-indigo-500/25 px-2 py-0.5 text-[10px] font-semibold text-indigo-200"
          >
            当前层
          </span>
        </div>
        <p class="mt-1 line-clamp-1 text-xs text-zinc-400">{{ layer.subtitle }}</p>
      </button>
    </section>

    <!-- Interactive AU05 Deck + Inline Keymap Editor -->
    <VibeKeyDeck
      :layer="activeLayer"
      :device="state.device"
      :active-target="activeTarget"
      :targets="state.targets"
      @trigger="(c, g) => emit('triggerControl', c, g)"
      @update-layer="(l) => emit('updateLayer', l)"
    />

    <!-- Live Activity Feed -->
    <section
      class="rounded-2xl border border-white/10 bg-zinc-900/55 p-5"
      data-testid="activity-feed"
    >
      <div class="mb-3 flex items-center justify-between">
        <div>
          <h3 class="text-sm font-semibold text-zinc-100">实时动作日志 (Live Activity Feed)</h3>
          <p class="text-xs text-zinc-400">记录 AU05 物理按键、旋钮、模拟器与 Hook 推送的每一条事件</p>
        </div>
        <span
          v-if="activeTarget"
          class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs"
          :class="STATUS_META[activeTarget.status].badgeClass"
        >
          <span class="h-1.5 w-1.5 rounded-full" :class="STATUS_META[activeTarget.status].dotClass" />
          {{ activeTarget.name }} · {{ STATUS_META[activeTarget.status].label }}
        </span>
      </div>

      <div v-if="state.activities.length === 0" class="py-8 text-center text-xs text-zinc-500">
        暂无活动记录，点击上方 AU05 按键或旋钮即可测试。
      </div>

      <div v-else class="max-h-60 divide-y divide-white/6 overflow-y-auto pr-1">
        <div
          v-for="item in state.activities.slice(0, 15)"
          :key="item.id"
          class="flex items-center justify-between gap-3 py-2.5 text-xs"
          data-testid="activity-item"
        >
          <div class="flex min-w-0 items-center gap-2.5">
            <span class="font-mono text-[11px] text-zinc-500">{{ formatTime(item.timestamp) }}</span>
            <span
              class="shrink-0 rounded-md border border-white/10 bg-zinc-800/80 px-1.5 py-0.5 font-mono text-[10px] text-zinc-300"
            >
              {{ item.control }} · {{ item.gesture }}
            </span>
            <span class="shrink-0 font-medium text-indigo-300">{{ item.targetName }}</span>
            <span class="truncate text-zinc-200">{{ item.actionLabel }}</span>
            <span class="hidden truncate text-zinc-500 md:inline">— {{ item.message }}</span>
          </div>
          <span
            class="shrink-0 rounded-full px-2 py-0.5 text-[10px] font-medium"
            :class="item.ok ? 'bg-emerald-500/15 text-emerald-300' : 'bg-rose-500/15 text-rose-300'"
          >
            {{ item.ok ? "成功" : "提示" }}
          </span>
        </div>
      </div>
    </section>
  </div>
</template>
