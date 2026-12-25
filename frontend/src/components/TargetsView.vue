<script setup lang="ts">
import { computed, ref } from "vue";
import {
  STATUS_META,
  type ActionID,
  type CustomProfileInput,
  type StudioState,
  type TargetSummary,
} from "../types/studio";
import CustomProfileModal from "./CustomProfileModal.vue";

const props = defineProps<{
  state: StudioState;
}>();

const emit = defineEmits<{
  lockTarget: [targetId: string];
  focusTarget: [targetId: string];
  testAction: [targetId: string, actionId: ActionID];
  saveProfile: [profile: CustomProfileInput];
  deleteProfile: [targetId: string];
}>();

const search = ref("");
const filterMode = ref<"all" | "running" | "custom">("all");
const filterIndex = computed(() => (filterMode.value === "all" ? 0 : filterMode.value === "running" ? 1 : 2));
const modalOpen = ref(false);
const editingTarget = ref<TargetSummary | null>(null);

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
  modalOpen.value = true;
}

function openEditModal(target: TargetSummary) {
  editingTarget.value = target;
  modalOpen.value = true;
}

function handleSave(profile: CustomProfileInput) {
  emit("saveProfile", profile);
  modalOpen.value = false;
  editingTarget.value = null;
}
</script>

<template>
  <div class="space-y-4">
    <!-- Compact Toolbar -->
    <section class="flex flex-wrap items-center justify-between gap-2.5">
      <div class="flex flex-wrap items-center gap-2">
        <input
          v-model="search"
          type="search"
          placeholder="搜索应用或 Bundle ID..."
          class="studio-input w-52 rounded-xl px-3 py-1.5 text-xs placeholder:text-[var(--text-muted)]"
        />
        <div class="seg-track grid-cols-3 rounded-xl text-xs">
          <span
            class="seg-thumb rounded-lg"
            :style="{
              width: 'calc(33.333% - 2px)',
              transform: `translateX(${filterIndex * 100}%)`,
            }"
          />
          <button
            type="button"
            class="relative z-10 whitespace-nowrap rounded-lg px-2.5 py-1 transition-colors"
            :class="filterMode === 'all' ? 'text-[var(--text-primary)] font-semibold' : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'"
            @click="filterMode = 'all'"
          >
            全部 {{ state.targets.length }}
          </button>
          <button
            type="button"
            class="relative z-10 whitespace-nowrap rounded-lg px-2.5 py-1 transition-colors"
            :class="filterMode === 'running' ? 'text-[var(--text-primary)] font-semibold' : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'"
            @click="filterMode = 'running'"
          >
            运行中 {{ state.targets.filter((t) => t.running).length }}
          </button>
          <button
            type="button"
            class="relative z-10 whitespace-nowrap rounded-lg px-2.5 py-1 transition-colors"
            :class="filterMode === 'custom' ? 'text-[var(--text-primary)] font-semibold' : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'"
            @click="filterMode = 'custom'"
          >
            自定义 {{ state.targets.filter((t) => t.kind === 'custom').length }}
          </button>
        </div>
      </div>

      <button
        type="button"
        data-testid="add-custom-app-btn"
        class="whitespace-nowrap rounded-xl bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-white hover:bg-[var(--accent-hover)] transition"
        @click="openCreateModal"
      >
        + 添加自定义应用
      </button>
    </section>

    <!-- Responsive Clean Grid -->
    <section class="grid grid-cols-1 gap-3.5 md:grid-cols-2 xl:grid-cols-3" data-testid="targets-grid">
      <article
        v-for="target in filteredTargets"
        :key="target.id"
        :data-testid="`target-card-${target.id}`"
        class="studio-card flex flex-col justify-between rounded-2xl p-4 transition-all"
        :class="
          state.activeTargetId === target.id
            ? '!border-[var(--accent-border)] ring-1 ring-[var(--accent-border)]'
            : ''
        "
      >
        <div>
          <div class="flex items-start justify-between gap-2">
            <div class="flex min-w-0 items-center gap-2.5">
              <span
                class="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl text-xs font-bold text-white"
                :style="{ backgroundColor: target.accentColor }"
              >
                {{ target.name.slice(0, 2).toUpperCase() }}
              </span>
              <div class="min-w-0">
                <div class="flex items-center gap-1.5">
                  <h3 class="truncate text-sm font-semibold text-[var(--text-primary)]">{{ target.name }}</h3>
                  <span
                    v-if="target.kind === 'custom'"
                    class="shrink-0 rounded bg-[var(--accent-soft)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--accent-text)]"
                  >
                    自定义
                  </span>
                </div>
                <div class="truncate font-mono text-[10px] text-[var(--text-muted)]">
                  {{ target.bundleIds[0] || target.processNames[0] || target.id }}
                </div>
              </div>
            </div>

            <span
              class="inline-flex shrink-0 items-center gap-1 rounded-full border px-2 py-0.5 text-[10px] font-medium"
              :class="STATUS_META[target.status].badgeClass"
            >
              <span class="h-1.5 w-1.5 rounded-full" :class="STATUS_META[target.status].dotClass" />
              {{ STATUS_META[target.status].label }}
            </span>
          </div>

          <p class="mt-2.5 line-clamp-2 min-h-[2rem] text-xs text-[var(--text-secondary)]">
            {{ target.statusDetail || (target.running ? "运行中，等待按键触发" : "未运行") }}
          </p>
        </div>

        <div class="mt-3 flex flex-wrap items-center gap-1.5 border-t border-[var(--border-subtle)] pt-3">
          <button
            type="button"
            :data-testid="`target-lock-${target.id}`"
            class="rounded-lg px-2.5 py-1 text-[11px] font-medium transition"
            :class="
              state.activeTargetId === target.id && state.routingMode === 'locked'
                ? 'bg-[var(--accent)] text-white'
                : 'studio-btn-secondary'
            "
            @click="emit('lockTarget', target.id)"
          >
            {{ state.activeTargetId === target.id && state.routingMode === "locked" ? "已锁定" : "设为锁定目标" }}
          </button>
          <button
            type="button"
            class="studio-btn-secondary rounded-lg px-2.5 py-1 text-[11px] font-medium transition"
            @click="emit('focusTarget', target.id)"
          >
            聚焦
          </button>
          <button
            type="button"
            class="studio-btn-secondary rounded-lg px-2.5 py-1 text-[11px] font-medium transition"
            @click="emit('testAction', target.id, 'voice_toggle')"
          >
            测试
          </button>

          <div v-if="target.kind === 'custom'" class="ml-auto flex items-center gap-1">
            <button
              type="button"
              class="rounded-lg px-2 py-1 text-[11px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
              @click="openEditModal(target)"
            >
              编辑
            </button>
            <button
              type="button"
              :data-testid="`target-delete-${target.id}`"
              class="rounded-lg px-2 py-1 text-[11px] text-rose-500 hover:bg-rose-500/10"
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
      @close="modalOpen = false"
      @save="handleSave"
    />
  </div>
</template>
