<script setup lang="ts">
import { computed, ref } from "vue";
import {
  getStatusMeta,
  type ActionID,
  type CustomProfileInput,
  type StudioState,
  type TargetSummary,
} from "../types/studio";
import CustomProfileModal from "./CustomProfileModal.vue";

const props = defineProps<{
  state: StudioState;
  onSaveProfile: (profile: CustomProfileInput) => Promise<void>;
}>();

const emit = defineEmits<{
  lockTarget: [targetId: string];
  focusTarget: [targetId: string];
  testAction: [targetId: string, actionId: ActionID];
  deleteProfile: [targetId: string];
}>();

const search = ref("");
const filterMode = ref<"all" | "running" | "custom">("all");
const filterIndex = computed(() =>
  filterMode.value === "all" ? 0 : filterMode.value === "running" ? 1 : 2
);
const modalOpen = ref(false);
const editingTarget = ref<TargetSummary | null>(null);
const modalSaving = ref(false);
const modalError = ref("");

const filteredTargets = computed(() => {
  const q = search.value.trim().toLowerCase();
  return props.state.targets.filter((t) => {
    if (filterMode.value === "running" && !t.running) return false;
    if (filterMode.value === "custom" && t.kind !== "custom") return false;
    if (!q) return true;
    return (
      t.name.toLowerCase().includes(q) ||
      t.id.toLowerCase().includes(q) ||
      t.bundleIds.some((b) => b.toLowerCase().includes(q))
    );
  });
});

function openCreateModal() {
  editingTarget.value = null;
  modalError.value = "";
  modalOpen.value = true;
}

function openEditModal(target: TargetSummary) {
  editingTarget.value = target;
  modalError.value = "";
  modalOpen.value = true;
}

function closeModal() {
  if (modalSaving.value) return;
  modalOpen.value = false;
  modalError.value = "";
}

async function handleSave(profile: CustomProfileInput) {
  modalSaving.value = true;
  modalError.value = "";
  try {
    await props.onSaveProfile(profile);
    modalOpen.value = false;
    editingTarget.value = null;
  } catch (err) {
    modalError.value = err instanceof Error ? err.message : String(err);
  } finally {
    modalSaving.value = false;
  }
}
</script>

<template>
  <div class="flex min-h-full flex-col">
    <!-- Compact Toolbar (Hairline Bottom Divider) -->
    <section class="flex flex-wrap items-center justify-between gap-2.5 border-b border-[var(--ui-line)] px-5 py-2.5">
      <div class="flex flex-wrap items-center gap-2">
        <input
          v-model="search"
          type="search"
          placeholder="搜索应用或 Bundle ID..."
          class="ui-input w-48"
        />

        <div class="seg-track h-7 grid-cols-3" role="tablist" aria-label="目标筛选">
          <span
            class="seg-thumb"
            :style="{
              width: 'calc(33.333% - 1.5px)',
              transform: `translateX(${filterIndex * 100}%)`,
            }"
          />
          <button
            type="button"
            role="tab"
            :aria-selected="filterMode === 'all'"
            class="relative z-10 flex items-center justify-center whitespace-nowrap rounded-[4px] px-2.5 text-[11.5px] tabular-nums transition-colors"
            :class="
              filterMode === 'all'
                ? 'font-medium text-[var(--ui-ink)]'
                : 'text-[var(--ui-muted)] hover:text-[var(--ui-ink)]'
            "
            @click="filterMode = 'all'"
          >
            全部 {{ state.targets.length }}
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="filterMode === 'running'"
            class="relative z-10 flex items-center justify-center whitespace-nowrap rounded-[4px] px-2.5 text-[11.5px] tabular-nums transition-colors"
            :class="
              filterMode === 'running'
                ? 'font-medium text-[var(--ui-ink)]'
                : 'text-[var(--ui-muted)] hover:text-[var(--ui-ink)]'
            "
            @click="filterMode = 'running'"
          >
            运行中 {{ state.targets.filter((t) => t.running).length }}
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="filterMode === 'custom'"
            class="relative z-10 flex items-center justify-center whitespace-nowrap rounded-[4px] px-2.5 text-[11.5px] tabular-nums transition-colors"
            :class="
              filterMode === 'custom'
                ? 'font-medium text-[var(--ui-ink)]'
                : 'text-[var(--ui-muted)] hover:text-[var(--ui-ink)]'
            "
            @click="filterMode = 'custom'"
          >
            自定义 {{ state.targets.filter((t) => t.kind === 'custom').length }}
          </button>
        </div>
      </div>

      <button
        type="button"
        data-testid="add-custom-app-btn"
        class="ui-btn-primary"
        @click="openCreateModal"
      >
        + 添加自定义应用
      </button>
    </section>

    <!-- Flat Hairline Target Tiles on Pure Paper Canvas -->
    <section
      class="grid grid-cols-1 gap-3 p-5 md:grid-cols-2 xl:grid-cols-3"
      data-testid="targets-grid"
    >
      <article
        v-for="target in filteredTargets"
        :key="target.id"
        :data-testid="`target-card-${target.id}`"
        class="flex flex-col justify-between rounded-[8px] border p-3.5 transition-colors"
        :class="
          state.activeTargetId === target.id
            ? 'border-[var(--ui-brand)] bg-[var(--ui-surface-subtle)]'
            : 'border-[var(--ui-line)] bg-[var(--ui-paper)] hover:border-[color-mix(in_srgb,var(--ui-focus)_45%,var(--ui-line))]'
        "
      >
        <div>
          <div class="flex items-start justify-between gap-2">
            <div class="flex min-w-0 items-center gap-2">
              <span
                class="flex h-6 w-6 shrink-0 items-center justify-center rounded-[6px] text-[10px] font-semibold text-white"
                :style="{ backgroundColor: target.accentColor }"
              >
                {{ target.name.slice(0, 2).toUpperCase() }}
              </span>
              <div class="min-w-0">
                <div class="flex items-center gap-1.5">
                  <h3 class="truncate text-[12.5px] font-medium text-[var(--ui-ink)]">
                    {{ target.name }}
                  </h3>
                  <span
                    v-if="target.kind === 'custom'"
                    class="shrink-0 rounded-[4px] bg-[var(--ui-selection)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--ui-brand)]"
                  >
                    自定义
                  </span>
                </div>
                <div class="truncate font-mono text-[10.5px] text-[var(--ui-muted)]">
                  {{ target.bundleIds[0] || target.processNames[0] || target.id }}
                </div>
              </div>
            </div>

            <span class="shrink-0" :class="getStatusMeta(target.status).badgeClass">
              <span class="h-1.5 w-1.5 rounded-full" :class="getStatusMeta(target.status).dotClass" />
              {{ getStatusMeta(target.status).label }}
            </span>
          </div>

          <p class="mt-2 line-clamp-2 min-h-[30px] text-[11px] leading-[1.45] text-[var(--ui-muted)]">
            {{ target.statusDetail || (target.running ? "运行中，等待按键触发" : "未运行") }}
          </p>
        </div>

        <div class="mt-2.5 flex flex-wrap items-center gap-1.5 border-t border-[var(--ui-line-subtle)] pt-2.5">
          <button
            type="button"
            :data-testid="`target-lock-${target.id}`"
            class="inline-flex h-6 items-center rounded-[6px] px-2 text-[11px] font-medium transition-colors"
            :class="
              state.activeTargetId === target.id && state.routingMode === 'locked'
                ? 'bg-[var(--ui-brand)] text-[var(--ui-on-brand)]'
                : 'ui-btn-compact'
            "
            @click="emit('lockTarget', target.id)"
          >
            {{ state.activeTargetId === target.id && state.routingMode === "locked" ? "已锁定" : "设为锁定目标" }}
          </button>
          <button
            type="button"
            class="ui-btn-compact"
            @click="emit('focusTarget', target.id)"
          >
            聚焦
          </button>
          <button
            type="button"
            class="ui-btn-compact"
            @click="emit('testAction', target.id, 'voice_toggle')"
          >
            测试
          </button>

          <div v-if="target.kind === 'custom'" class="ml-auto flex items-center gap-1">
            <button
              type="button"
              class="ui-btn-ghost"
              @click="openEditModal(target)"
            >
              编辑
            </button>
            <button
              type="button"
              :data-testid="`target-delete-${target.id}`"
              class="ui-btn-ghost"
              style="color: var(--ui-blocked);"
              @click="emit('deleteProfile', target.id)"
            >
              删除
            </button>
          </div>
        </div>
      </article>
    </section>

    <CustomProfileModal
      :open="modalOpen"
      :editing="editingTarget"
      :saving="modalSaving"
      :error-message="modalError"
      @close="closeModal"
      @save="handleSave"
    />
  </div>
</template>
