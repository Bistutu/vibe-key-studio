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
  <div class="flex h-full flex-col overflow-hidden bg-[var(--ui-canvas)]">
    <!-- Compact 40px Toolbar -->
    <section class="flex h-10 shrink-0 items-center justify-between gap-2 border-b border-[var(--ui-divider)] bg-[var(--ui-surface)] px-3.5">
      <div class="flex min-w-0 items-center gap-2">
        <input
          v-model="search"
          type="search"
          aria-label="搜索应用或 ID"
          placeholder="搜索应用或 ID..."
          class="ui-input w-[164px] min-[820px]:w-[196px]"
        />

        <div
          class="seg-track h-[26px]"
          role="tablist"
          aria-label="目标筛选"
          :style="{ '--seg-count': 3, '--seg-index': filterIndex }"
        >
          <span class="seg-thumb" />
          <button
            type="button"
            role="tab"
            :aria-selected="filterMode === 'all'"
            class="seg-btn px-2 text-[11px] tabular-nums"
            :class="filterMode === 'all' ? 'is-active' : ''"
            @click="filterMode = 'all'"
          >
            全部 {{ state.targets.length }}
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="filterMode === 'running'"
            class="seg-btn px-2 text-[11px] tabular-nums"
            :class="filterMode === 'running' ? 'is-active' : ''"
            @click="filterMode = 'running'"
          >
            运行中 {{ state.targets.filter((t) => t.running).length }}
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="filterMode === 'custom'"
            class="seg-btn px-2 text-[11px] tabular-nums"
            :class="filterMode === 'custom' ? 'is-active' : ''"
            @click="filterMode = 'custom'"
          >
            自定义 {{ state.targets.filter((t) => t.kind === 'custom').length }}
          </button>
        </div>
      </div>

      <button
        type="button"
        data-testid="add-custom-app-btn"
        class="ui-btn-primary shrink-0"
        @click="openCreateModal"
      >
        + 自定义应用
      </button>
    </section>

    <!-- Compact 2-Column Sequoia Card Grid (Zero Overflow at 760x520 & 860x580) -->
    <section
      class="min-h-0 flex-1 overflow-y-auto overscroll-contain p-3.5"
    >
      <div
        class="grid grid-cols-1 gap-2.5 min-[540px]:grid-cols-2"
        data-testid="targets-grid"
      >
        <article
          v-for="target in filteredTargets"
          :key="target.id"
          :data-testid="`target-card-${target.id}`"
          class="ui-surface-card flex flex-col justify-between p-3"
          :class="state.activeTargetId === target.id ? 'is-selected' : ''"
        >
          <div>
            <div class="flex items-start justify-between gap-2">
              <div class="flex min-w-0 items-center gap-2">
                <span
                  class="flex h-[22px] w-[22px] shrink-0 items-center justify-center rounded-[5px] text-[9.5px] font-semibold text-white"
                  :style="{ backgroundColor: target.accentColor }"
                >
                  {{ target.name.slice(0, 2).toUpperCase() }}
                </span>
                <div class="min-w-0">
                  <div class="flex items-center gap-1.5">
                    <h3 class="truncate text-[12px] font-semibold text-[var(--ui-ink)]">
                      {{ target.name }}
                    </h3>
                    <span
                      v-if="target.kind === 'custom'"
                      class="shrink-0 rounded-[4px] bg-[var(--ui-selection)] px-1 py-0.5 text-[9.5px] font-medium text-[var(--ui-brand)]"
                    >
                      自定义
                    </span>
                  </div>
                  <div
                    class="truncate font-mono text-[10px] text-[var(--ui-muted)]"
                    :title="target.bundleIds[0] || target.processNames[0] || target.id"
                  >
                    {{ target.bundleIds[0] || target.processNames[0] || target.id }}
                  </div>
                </div>
              </div>

              <span class="shrink-0" :class="getStatusMeta(target.status).badgeClass">
                <span class="h-1.5 w-1.5 rounded-full" :class="getStatusMeta(target.status).dotClass" />
                {{ getStatusMeta(target.status).label }}
              </span>
            </div>

            <p
              class="mt-2 truncate text-[11px] text-[var(--ui-muted)] text-pretty"
              :title="target.statusDetail || (target.running ? '运行中，等待按键触发' : '未运行')"
            >
              {{ target.statusDetail || (target.running ? "运行中，等待按键触发" : "未运行") }}
            </p>
          </div>

          <div class="mt-2.5 flex flex-wrap items-center gap-1.5 border-t border-[var(--ui-divider-subtle)] pt-2">
            <button
              type="button"
              :data-testid="`target-lock-${target.id}`"
              class="ui-pressable inline-flex h-[22px] items-center rounded-[6px] px-2 text-[11px] font-medium cursor-pointer"
              :class="
                state.activeTargetId === target.id && state.routingMode === 'locked'
                  ? 'bg-[var(--ui-brand)] text-[var(--ui-on-brand)]'
                  : 'ui-btn-compact'
              "
              @click="emit('lockTarget', target.id)"
            >
              {{ state.activeTargetId === target.id && state.routingMode === "locked" ? "已锁定" : "锁定目标" }}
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

            <div v-if="target.kind === 'custom'" class="ml-auto flex items-center gap-0.5">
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
      </div>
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
