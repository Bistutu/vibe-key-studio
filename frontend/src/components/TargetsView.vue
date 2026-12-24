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
  <div class="space-y-5">
    <!-- Toolbar -->
    <section class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex flex-wrap items-center gap-2">
        <input
          v-model="search"
          type="search"
          placeholder="搜索 AI 应用或 Bundle ID..."
          class="w-64 rounded-xl border border-white/10 bg-zinc-900/80 px-3 py-2 text-xs text-zinc-100 placeholder:text-zinc-500 focus:border-indigo-400 focus:outline-none"
        />
        <div class="flex rounded-xl border border-white/10 bg-zinc-900/70 p-0.5 text-xs">
          <button
            type="button"
            class="rounded-lg px-2.5 py-1 transition"
            :class="filterMode === 'all' ? 'bg-white/10 text-zinc-100' : 'text-zinc-400 hover:text-zinc-200'"
            @click="filterMode = 'all'"
          >
            全部 ({{ state.targets.length }})
          </button>
          <button
            type="button"
            class="rounded-lg px-2.5 py-1 transition"
            :class="filterMode === 'running' ? 'bg-white/10 text-zinc-100' : 'text-zinc-400 hover:text-zinc-200'"
            @click="filterMode = 'running'"
          >
            运行中 ({{ state.targets.filter((t) => t.running).length }})
          </button>
          <button
            type="button"
            class="rounded-lg px-2.5 py-1 transition"
            :class="filterMode === 'custom' ? 'bg-white/10 text-zinc-100' : 'text-zinc-400 hover:text-zinc-200'"
            @click="filterMode = 'custom'"
          >
            自定义 ({{ state.targets.filter((t) => t.kind === 'custom').length }})
          </button>
        </div>
      </div>

      <button
        type="button"
        data-testid="add-custom-app-btn"
        class="rounded-xl bg-indigo-500 px-3.5 py-2 text-xs font-semibold text-white shadow-lg shadow-indigo-500/20 hover:bg-indigo-400 transition"
        @click="openCreateModal"
      >
        + 添加自定义应用
      </button>
    </section>

    <!-- Target Cards Grid -->
    <section class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3" data-testid="targets-grid">
      <article
        v-for="target in filteredTargets"
        :key="target.id"
        :data-testid="`target-card-${target.id}`"
        class="flex flex-col justify-between rounded-2xl border p-4 transition-all"
        :class="
          state.activeTargetId === target.id
            ? 'border-indigo-400/60 bg-indigo-500/8 shadow-[0_0_24px_rgba(99,102,241,0.12)]'
            : 'border-white/8 bg-zinc-900/55 hover:border-white/15'
        "
      >
        <div>
          <!-- Card Header -->
          <div class="flex items-start justify-between gap-2">
            <div class="flex items-center gap-2.5 min-w-0">
              <span
                class="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl text-xs font-bold text-white shadow-inner"
                :style="{ backgroundColor: target.accentColor }"
              >
                {{ target.name.slice(0, 2).toUpperCase() }}
              </span>
              <div class="min-w-0">
                <div class="flex items-center gap-1.5">
                  <h3 class="truncate text-sm font-semibold text-zinc-100">{{ target.name }}</h3>
                  <span
                    v-if="target.kind === 'custom'"
                    class="rounded bg-violet-500/20 px-1.5 py-0.5 text-[10px] font-medium text-violet-200"
                  >
                    自定义
                  </span>
                </div>
                <div class="truncate font-mono text-[11px] text-zinc-500">
                  {{ target.bundleIds[0] || target.processNames[0] || target.id }}
                </div>
              </div>
            </div>

            <span
              class="inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium"
              :class="STATUS_META[target.status].badgeClass"
            >
              <span class="h-1.5 w-1.5 rounded-full" :class="STATUS_META[target.status].dotClass" />
              {{ STATUS_META[target.status].label }}
            </span>
          </div>

          <!-- Status detail & badges -->
          <p class="mt-3 line-clamp-2 min-h-[2.25rem] text-xs text-zinc-400">
            {{ target.statusDetail || (target.running ? "运行中，等待按键触发" : "应用当前未运行") }}
          </p>

          <div class="mt-2 flex flex-wrap gap-1.5">
            <span
              class="rounded-md border px-1.5 py-0.5 text-[10px]"
              :class="
                target.running
                  ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300'
                  : 'border-white/8 bg-zinc-900 text-zinc-500'
              "
            >
              {{ target.running ? "已运行" : "未运行" }}
            </span>
            <span
              v-if="target.capabilities.hooks"
              class="rounded-md border border-white/8 bg-zinc-900 px-1.5 py-0.5 text-[10px] text-zinc-400"
            >
              Hooks
            </span>
            <span
              v-if="target.capabilities.localApi"
              class="rounded-md border border-white/8 bg-zinc-900 px-1.5 py-0.5 text-[10px] text-zinc-400"
            >
              Local API
            </span>
            <span
              v-if="target.capabilities.builtinDictation"
              class="rounded-md border border-white/8 bg-zinc-900 px-1.5 py-0.5 text-[10px] text-zinc-400"
            >
              原生语音
            </span>
          </div>
        </div>

        <!-- Actions Footer -->
        <div class="mt-4 flex flex-wrap items-center gap-1.5 border-t border-white/8 pt-3">
          <button
            type="button"
            :data-testid="`target-lock-${target.id}`"
            class="rounded-lg px-2.5 py-1.5 text-[11px] font-medium transition"
            :class="
              state.activeTargetId === target.id && state.routingMode === 'locked'
                ? 'bg-indigo-500 text-white'
                : 'border border-white/10 bg-zinc-900 text-zinc-200 hover:border-indigo-400/50'
            "
            @click="emit('lockTarget', target.id)"
          >
            {{ state.activeTargetId === target.id && state.routingMode === "locked" ? "已锁定" : "设为锁定目标" }}
          </button>
          <button
            type="button"
            class="rounded-lg border border-white/10 bg-zinc-900 px-2.5 py-1.5 text-[11px] font-medium text-zinc-200 hover:bg-zinc-800 transition"
            @click="emit('focusTarget', target.id)"
          >
            立即聚焦
          </button>
          <button
            type="button"
            class="rounded-lg border border-white/10 bg-zinc-900 px-2.5 py-1.5 text-[11px] font-medium text-zinc-300 hover:bg-zinc-800 transition"
            @click="emit('testAction', target.id, 'voice_toggle')"
          >
            测试动作
          </button>

          <div v-if="target.kind === 'custom'" class="ml-auto flex items-center gap-1">
            <button
              type="button"
              class="rounded-lg px-2 py-1 text-[11px] text-zinc-400 hover:bg-white/5 hover:text-zinc-100"
              @click="openEditModal(target)"
            >
              编辑
            </button>
            <button
              type="button"
              :data-testid="`target-delete-${target.id}`"
              class="rounded-lg px-2 py-1 text-[11px] text-rose-400 hover:bg-rose-500/10"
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
