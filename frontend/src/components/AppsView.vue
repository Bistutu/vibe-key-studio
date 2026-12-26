<script setup lang="ts">
import { computed, ref } from "vue";
import { formatCleanStatusDetail } from "../lib/studioHelpers";
import { getStatusMeta, type StudioState, type TargetSummary } from "../types/studio";
import MacSwitch from "./ui/MacSwitch.vue";

const props = defineProps<{
  state: StudioState;
}>();

const emit = defineEmits<{
  openApp: [targetId: string];
  setTargetEnabled: [targetId: string, enabled: boolean];
  openAddCustom: [];
}>();

type AppFilter = "all" | "enabled" | "running";

const searchQuery = ref("");
const filter = ref<AppFilter>("all");

const filterTabs: { id: AppFilter; label: string }[] = [
  { id: "all", label: "全部" },
  { id: "enabled", label: "已启用" },
  { id: "running", label: "运行中" },
];

const filterIndex = computed(() =>
  Math.max(0, filterTabs.findIndex((t) => t.id === filter.value))
);

const hookByTargetId = computed(() => {
  const map = new Map<string, boolean>();
  for (const h of props.state.hooks) {
    map.set(h.targetId, h.installed);
  }
  return map;
});

const filteredTargets = computed(() => {
  const q = searchQuery.value.trim().toLowerCase();
  return props.state.targets.filter((t) => {
    if (filter.value === "enabled" && t.enabled === false) return false;
    if (filter.value === "running" && !t.running) return false;
    if (!q) return true;
    return (
      t.name.toLowerCase().includes(q) ||
      t.id.toLowerCase().includes(q) ||
      t.bundleIds.some((b) => b.toLowerCase().includes(q)) ||
      t.processNames.some((p) => p.toLowerCase().includes(q))
    );
  });
});

const enabledCount = computed(
  () => props.state.targets.filter((t) => t.enabled !== false).length
);

// 生成应用列表中每行展示的简洁中文副标题（优先 Hook 同步与自定义快捷键计数）
function subtitleFor(target: TargetSummary): string {
  // Step 1: 收集 Hook 同步状态与自定义快捷键数量标签
  const parts: string[] = [];
  if (hookByTargetId.value.get(target.id)) {
    parts.push("Hook 已同步");
  }
  const overrides = target.overriddenActions?.length ?? 0;
  if (overrides > 0) {
    parts.push(`已自定义 ${overrides} 项快捷键`);
  }
  if (parts.length > 0) {
    return parts.join(" · ");
  }

  // Step 2: 无扩展标签时回退为清洗后的运行状态或 Bundle ID
  return formatCleanStatusDetail(target, {
    runningFallback: target.bundleIds[0] || "当前正在运行",
    offlineFallback: target.bundleIds[0] || "未检测到运行实例",
  });
}

// 重置应用搜索框与筛选标签为默认状态
function resetFilters() {
  searchQuery.value = "";
  filter.value = "all";
}
</script>

<template>
  <div class="h-full overflow-y-auto overscroll-contain px-6 py-5" data-testid="apps-view">
    <div class="meso-content-container space-y-4">
      <!-- Top Meso Search + Filter + Add Custom Bar -->
      <div class="flex flex-wrap items-center justify-between gap-2.5">
        <div class="flex min-w-0 flex-1 items-center gap-2">
          <div class="relative min-w-[140px] max-w-[220px] flex-1">
            <svg
              class="pointer-events-none absolute left-2.5 top-1/2 z-10 -translate-y-1/2 text-[var(--p-text-2)]"
              width="13"
              height="13"
              viewBox="0 0 14 14"
              fill="none"
              aria-hidden="true"
            >
              <circle cx="6" cy="6" r="4" stroke="currentColor" stroke-width="1.35" />
              <path d="M9.2 9.2L12 12" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" />
            </svg>
            <input
              v-model="searchQuery"
              data-testid="apps-search-input"
              type="search"
              placeholder="搜索 AI 应用…"
              aria-label="搜索 AI 应用"
              class="ui-input ui-input-search w-full text-[12px]"
            />
          </div>

          <div
            class="seg-track h-[28px] w-[174px] shrink-0"
            style="--seg-count: 3;"
            :style="{ '--seg-index': filterIndex }"
            role="tablist"
            aria-label="筛选 AI 应用"
          >
            <span class="seg-thumb" aria-hidden="true" />
            <button
              v-for="tab in filterTabs"
              :key="tab.id"
              type="button"
              role="tab"
              :aria-selected="filter === tab.id"
              :data-testid="`apps-filter-${tab.id}`"
              class="seg-btn"
              :class="filter === tab.id ? 'is-active' : ''"
              @click="filter = tab.id"
            >
              {{ tab.label }}
            </button>
          </div>
        </div>

        <button
          type="button"
          data-testid="add-custom-app-btn"
          class="ui-btn-primary shrink-0"
          @click="emit('openAddCustom')"
        >
          <svg width="11" height="11" viewBox="0 0 12 12" fill="none" aria-hidden="true">
            <path d="M6 2.2v7.6M2.2 6h7.6" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
          </svg>
          <span>添加自定义</span>
        </button>
      </div>

      <!-- Summary Row -->
      <div class="flex items-center justify-between px-0.5 text-[11.5px] text-[var(--p-text-2)]">
        <span>点击任意应用查看或录制快捷键，不会意外拉起外部窗口</span>
        <span class="tabular-nums text-[var(--p-text-3)]">
          已生效 {{ enabledCount }} / {{ state.targets.length }}
        </span>
      </div>

      <!-- Borderless Meso Grouped App Rows -->
      <div v-if="filteredTargets.length > 0" class="meso-group" data-testid="apps-list">
        <div
          v-for="target in filteredTargets"
          :key="target.id"
          :data-testid="`app-row-${target.id}`"
          role="button"
          tabindex="0"
          class="meso-row cursor-pointer hover:bg-[var(--p-hover)]"
          :class="target.enabled === false ? 'opacity-60' : ''"
          @click="emit('openApp', target.id)"
          @keydown.enter.prevent="emit('openApp', target.id)"
          @keydown.space.prevent="emit('openApp', target.id)"
        >
          <div class="flex min-w-0 items-center gap-3">
            <span
              class="flex h-7 w-7 shrink-0 items-center justify-center rounded-[7px] text-[12px] font-semibold text-white"
              :style="{ backgroundColor: target.accentColor }"
            >
              {{ target.name.slice(0, 1).toUpperCase() }}
            </span>

            <div class="min-w-0">
              <div class="flex items-center gap-2">
                <span class="truncate text-[13px] font-medium text-[var(--p-text)]">
                  {{ target.name }}
                </span>
                <span :class="getStatusMeta(target.status).badgeClass">
                  <span class="h-1.5 w-1.5 rounded-full" :class="getStatusMeta(target.status).dotClass" />
                  {{ getStatusMeta(target.status).label }}
                </span>
                <span
                  v-if="state.routingMode === 'locked' && state.activeTargetId === target.id"
                  class="rounded-full px-1.5 py-0.5 text-[10px] font-medium"
                  style="background: var(--p-accent-soft); color: var(--p-accent);"
                >
                  已锁定
                </span>
                <span
                  v-if="target.kind === 'custom'"
                  class="rounded-full px-1.5 py-0.5 text-[10px] font-medium"
                  style="background: var(--p-field); color: var(--p-text-2);"
                >
                  自定义
                </span>
              </div>
              <div class="mt-0.5 truncate text-[11.5px] text-[var(--p-text-2)]">
                {{ subtitleFor(target) }}
              </div>
            </div>
          </div>

          <div class="flex shrink-0 items-center gap-3" @click.stop>
            <MacSwitch
              :test-id="`app-row-enabled-${target.id}`"
              :aria-label="`在 ${target.name} 中生效`"
              :model-value="target.enabled !== false"
              @update:model-value="emit('setTargetEnabled', target.id, $event)"
            />
            <button
              type="button"
              :aria-label="`配置 ${target.name}`"
              class="meso-icon-btn text-[var(--p-text-3)]"
              @click="emit('openApp', target.id)"
            >
              <svg width="12" height="12" viewBox="0 0 14 14" fill="none" aria-hidden="true">
                <path d="M5.2 3l4 4-4 4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
              </svg>
            </button>
          </div>
        </div>
      </div>

      <!-- Empty Filter State -->
      <div
        v-else
        class="meso-group flex flex-col items-center justify-center px-4 py-10 text-center"
      >
        <div class="text-[12.5px] font-medium text-[var(--p-text-2)]">没有匹配的 AI 应用</div>
        <button type="button" class="ui-btn-secondary mt-3" @click="resetFilters">
          重置筛选
        </button>
      </div>
    </div>
  </div>
</template>
