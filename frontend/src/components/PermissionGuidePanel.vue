<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import type { StudioState } from "../types/studio";

export type GuideTab = "first" | "reinstall";

const props = withDefaults(
  defineProps<{
    state: StudioState;
    active: boolean;
    defaultTab?: GuideTab;
  }>(),
  {
    defaultTab: "reinstall",
  }
);

const emit = defineEmits<{
  requestAccessibility: [];
  openSystemSettings: [pane: "accessibility" | "input_monitoring"];
  refreshState: [];
}>();

const activeTab = ref<GuideTab>(props.defaultTab);
const recheckSpinning = ref(false);

const tabIndex = computed(() => (activeTab.value === "first" ? 0 : 1));
const isAuthorized = computed(() => props.state.permissions.accessibility);

let pollTimer: ReturnType<typeof setInterval> | null = null;
let spinTimer: ReturnType<typeof setTimeout> | null = null;

// 停止权限状态自动轮询定时器
function stopPolling() {
  if (pollTimer !== null) {
    clearInterval(pollTimer);
    pollTimer = null;
  }
}

// 仅在未授权、面板可见且窗口前台可见时启停 1 秒轻量轮询
function syncPolling() {
  // Step 1: 判定当前是否满足自动检测条件
  const shouldPoll =
    props.active &&
    !props.state.permissions.accessibility &&
    typeof document !== "undefined" &&
    !document.hidden;

  // Step 2: 按条件启动或立即销毁定时器，确保授权后零空转
  if (shouldPoll && pollTimer === null) {
    pollTimer = setInterval(() => {
      if (!document.hidden) {
        emit("refreshState");
      }
    }, 1000);
  } else if (!shouldPoll) {
    stopPolling();
  }
}

// 响应页面可见性切换以同步启停权限检测
function onVisibilityChange() {
  syncPolling();
}

// 手动触发一次权限重新检测并播放图标旋转反馈
function onRecheck() {
  recheckSpinning.value = true;
  emit("refreshState");
  if (spinTimer) clearTimeout(spinTimer);
  spinTimer = setTimeout(() => {
    recheckSpinning.value = false;
  }, 260);
}

watch(
  () => [props.active, props.state.permissions.accessibility],
  () => syncPolling(),
  { immediate: true }
);

watch(
  () => props.defaultTab,
  (t) => {
    activeTab.value = t;
  }
);

onMounted(() => {
  document.addEventListener("visibilitychange", onVisibilityChange);
  syncPolling();
});

onUnmounted(() => {
  stopPolling();
  if (spinTimer) clearTimeout(spinTimer);
  document.removeEventListener("visibilitychange", onVisibilityChange);
});
</script>

<template>
  <div class="space-y-3.5" data-testid="permission-guide-panel">
    <!-- Live Status Header (Morphs cleanly from Gold Waiting -> Apple Green Ready) -->
    <div
      class="flex items-center justify-between gap-3 rounded-[10px] px-3.5 py-2.5"
      :style="
        isAuthorized
          ? { background: 'var(--p-green-soft)' }
          : { background: 'var(--p-gold-soft)' }
      "
    >
      <div class="flex min-w-0 items-center gap-2.5">
        <Transition name="icon-morph" mode="out-in">
          <span
            v-if="isAuthorized"
            key="ready"
            data-testid="permission-guide-ready"
            class="flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-white"
            style="background: var(--p-green);"
          >
            <svg width="11" height="11" viewBox="0 0 12 12" fill="none" aria-hidden="true">
              <path d="M2.4 6.2L4.9 8.7L9.6 3.5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
          </span>
          <span
            v-else
            key="waiting"
            class="relative flex h-5 w-5 shrink-0 items-center justify-center"
          >
            <span
              class="h-2.5 w-2.5 rounded-full animate-led-breathe"
              style="background: var(--p-gold);"
            />
          </span>
        </Transition>

        <div class="min-w-0">
          <div
            class="text-[12.5px] font-semibold"
            :style="{ color: isAuthorized ? 'var(--p-green)' : 'var(--p-text)' }"
          >
            {{ isAuthorized ? "辅助功能已就绪" : "等待授予「辅助功能」权限" }}
          </div>
          <div class="text-[11px] text-[var(--p-text-2)]">
            {{
              isAuthorized
                ? "快捷键发送、豆包语音输入与窗口聚焦均可正常工作"
                : "授权后将自动检测并立即生效，无需重启应用"
            }}
          </div>
        </div>
      </div>

      <span
        v-if="!isAuthorized"
        class="shrink-0 text-[10.5px] font-medium text-[var(--p-text-2)] tabular-nums"
      >
        自动检测中…
      </span>
    </div>

    <!-- 2-Tab Segmented Switch (First-Time vs Post-Reinstall Stale Signature) -->
    <div class="flex items-center justify-between gap-2">
      <div
        class="seg-track h-[28px] w-full max-w-[300px]"
        style="--seg-count: 2;"
        :style="{ '--seg-index': tabIndex }"
        role="tablist"
        aria-label="权限排查方式"
      >
        <span class="seg-thumb" aria-hidden="true" />
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'first'"
          data-testid="guide-tab-first"
          class="seg-btn"
          :class="activeTab === 'first' ? 'is-active' : ''"
          @click="activeTab = 'first'"
        >
          首次授权
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'reinstall'"
          data-testid="guide-tab-reinstall"
          class="seg-btn"
          :class="activeTab === 'reinstall' ? 'is-active' : ''"
          @click="activeTab = 'reinstall'"
        >
          重装后已勾选仍无效？
        </button>
      </div>
    </div>

    <!-- Miniature macOS Privacy & Security GPU-Animated Micro-Diagram (100% transform/opacity) -->
    <div
      class="relative overflow-hidden rounded-[10px] p-3"
      style="background: var(--p-card); box-shadow: var(--p-ring);"
    >
      <!-- Mini macOS Settings Titlebar -->
      <div class="mb-2.5 flex items-center justify-between">
        <div class="flex items-center gap-1.5">
          <span class="h-2 w-2 rounded-full opacity-45" style="background: var(--p-red);" />
          <span class="h-2 w-2 rounded-full opacity-45" style="background: var(--p-gold);" />
          <span class="h-2 w-2 rounded-full opacity-45" style="background: var(--p-green);" />
          <span class="ml-1.5 text-[10.5px] font-medium text-[var(--p-text-2)]">
            系统设置 › 隐私与安全性 › 辅助功能
          </span>
        </div>
        <span class="text-[10px] text-[var(--p-text-3)]">
          {{ activeTab === "first" ? "开启开关" : "移除旧记录再重添" }}
        </span>
      </div>

      <!-- TAB 1 DIAGRAM: First-Time Toggle ON -->
      <div
        v-if="activeTab === 'first'"
        class="relative flex h-[78px] flex-col justify-between rounded-[8px] px-3 py-2"
        style="background: var(--p-canvas); box-shadow: var(--p-ring);"
      >
        <div class="flex items-center justify-between gap-2 py-1">
          <div class="flex items-center gap-2">
            <span
              class="flex h-5 w-5 items-center justify-center rounded-[5px] text-[10px] font-semibold"
              style="background: var(--p-field); color: var(--p-text);"
            >
              V
            </span>
            <span class="text-[12px] font-medium text-[var(--p-text)]">Vibe Key Studio</span>
          </div>

          <div class="relative flex items-center gap-2">
            <span class="tcc-first-ready text-[10.5px] font-semibold" style="color: var(--p-green);">
              ✓ 已生效
            </span>
            <!-- Miniature Switch (GPU translate3d + opacity fill layer) -->
            <span class="relative inline-flex h-[16px] w-[28px] items-center rounded-full" style="background: var(--p-switch-off);">
              <span class="tcc-first-fill absolute inset-0 rounded-full" style="background: var(--p-accent);" />
              <span class="tcc-first-knob relative ml-[2px] h-[12px] w-[12px] rounded-full bg-white shadow-xs" />
            </span>
            <span class="tcc-first-cursor pointer-events-none absolute -right-1 top-3 h-2.5 w-2.5 rounded-full" style="background: var(--p-accent);" />
          </div>
        </div>

        <div class="flex items-center justify-between border-t border-[var(--p-line-subtle)] pt-1.5 text-[10px] text-[var(--p-text-3)]">
          <div class="flex items-center gap-1.5 font-mono">
            <span class="inline-flex h-4 w-4 items-center justify-center rounded-[4px]" style="background: var(--p-field);">+</span>
            <span class="inline-flex h-4 w-4 items-center justify-center rounded-[4px]" style="background: var(--p-field);">−</span>
          </div>
          <span>找到 Vibe Key Studio 并开启右侧开关</span>
        </div>
      </div>

      <!-- TAB 2 DIAGRAM: Reinstall Stale TCC Signature Fix (− then +) -->
      <div
        v-else
        class="relative flex h-[78px] flex-col justify-between rounded-[8px] px-3 py-2"
        style="background: var(--p-canvas); box-shadow: var(--p-ring);"
      >
        <div class="relative h-[32px]">
          <!-- Beat 1: Stale Signature Row Gets Selected & Removed -->
          <div class="tcc-stale-row absolute inset-0 flex items-center justify-between rounded-[6px] px-2">
            <div class="flex items-center gap-2">
              <span
                class="flex h-5 w-5 items-center justify-center rounded-[5px] text-[10px] font-semibold"
                style="background: var(--p-gold-soft); color: var(--p-gold);"
              >
                !
              </span>
              <span class="text-[11.5px] font-medium text-[var(--p-text)]">
                Vibe Key Studio
                <span class="ml-1 text-[10px] text-[var(--p-text-3)]">(旧版本签名)</span>
              </span>
            </div>
            <span class="inline-flex h-[16px] w-[28px] items-center rounded-full opacity-55" style="background: var(--p-accent);">
              <span class="ml-auto mr-[2px] h-[12px] w-[12px] rounded-full bg-white" />
            </span>
          </div>

          <!-- Beat 3: Fresh Row Enters & Activates Cleanly -->
          <div class="tcc-fresh-row absolute inset-0 flex items-center justify-between rounded-[6px] px-2">
            <div class="flex items-center gap-2">
              <span
                class="flex h-5 w-5 items-center justify-center rounded-[5px] text-[10px] font-semibold text-white"
                style="background: var(--p-green);"
              >
                ✓
              </span>
              <span class="text-[11.5px] font-medium text-[var(--p-text)]">
                Vibe Key Studio
                <span class="ml-1 text-[10px]" style="color: var(--p-green);">新签名已就绪</span>
              </span>
            </div>
            <span class="inline-flex h-[16px] w-[28px] items-center rounded-full" style="background: var(--p-accent);">
              <span class="ml-auto mr-[2px] h-[12px] w-[12px] rounded-full bg-white" />
            </span>
          </div>
        </div>

        <div class="flex items-center justify-between border-t border-[var(--p-line-subtle)] pt-1.5 text-[10px] text-[var(--p-text-3)]">
          <div class="flex items-center gap-1.5 font-mono">
            <span class="tcc-plus-btn inline-flex h-4 w-4 items-center justify-center rounded-[4px] font-bold" style="background: var(--p-field); color: var(--p-text);">+</span>
            <span class="tcc-minus-btn inline-flex h-4 w-4 items-center justify-center rounded-[4px] font-bold" style="background: var(--p-field); color: var(--p-text);">−</span>
          </div>
          <span>选中旧记录 → 点「−」删除 → 点「+」重新添加并勾选</span>
        </div>
      </div>

      <!-- Concise 3-Step Guide -->
      <ol v-if="activeTab === 'first'" class="mt-2.5 grid grid-cols-3 gap-2 text-[11px] text-[var(--p-text-2)]">
        <li><strong class="text-[var(--p-text)]">1.</strong> 点下方「打开辅助功能设置」</li>
        <li><strong class="text-[var(--p-text)]">2.</strong> 找到 Vibe Key Studio</li>
        <li><strong class="text-[var(--p-text)]">3.</strong> 打开开关后自动恢复就绪</li>
      </ol>
      <ol v-else class="mt-2.5 grid grid-cols-3 gap-2 text-[11px] text-[var(--p-text-2)]">
        <li><strong class="text-[var(--p-text)]">1.</strong> 选中列表中的旧记录</li>
        <li><strong class="text-[var(--p-text)]">2.</strong> 点左下角「−」彻底移除</li>
        <li><strong class="text-[var(--p-text)]">3.</strong> 点「+」从应用程序重新添加</li>
      </ol>
    </div>

    <!-- Input Monitoring & WorkBuddy Popup Suppression Note -->
    <div
      class="flex items-center justify-between gap-3 rounded-[10px] px-3 py-2 text-[11.5px]"
      style="background: var(--p-card);"
    >
      <div class="min-w-0">
        <span class="font-medium text-[var(--p-text)]">输入监控（AU05 直连与 WorkBuddy 防弹窗）</span>
        <span class="ml-1.5 text-[var(--p-text-2)]">
          {{
            state.device.interface2Seized
              ? "已拦截 WorkBuddy 离线快捷键"
              : state.permissions.inputMonitoring
                ? "已授权，支持直连实体 AU05"
                : "授权后可彻底拦截 WorkBuddy 离线弹窗"
          }}
        </span>
      </div>
      <span
        class="status-pill shrink-0"
        :class="
          state.device.interface2Seized || state.permissions.inputMonitoring
            ? 'status-pill-done'
            : 'status-pill-todo'
        "
      >
        {{
          state.device.interface2Seized
            ? "防弹窗已开启"
            : state.permissions.inputMonitoring
              ? "已授权"
              : "可选授权"
        }}
      </span>
    </div>

    <!-- 1-Click Action Row -->
    <div class="flex flex-wrap items-center justify-between gap-2 pt-0.5">
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          v-if="!isAuthorized"
          type="button"
          data-testid="guide-request-ax-btn"
          class="ui-btn-primary"
          @click="emit('requestAccessibility')"
        >
          立即请求授权
        </button>
        <button
          type="button"
          data-testid="guide-open-ax-btn"
          class="ui-btn-secondary"
          @click="emit('openSystemSettings', 'accessibility')"
        >
          打开辅助功能设置
        </button>
        <button
          type="button"
          data-testid="guide-open-im-btn"
          class="ui-btn-secondary"
          @click="emit('openSystemSettings', 'input_monitoring')"
        >
          打开输入监控
        </button>
      </div>

      <button
        type="button"
        data-testid="guide-recheck-btn"
        class="ui-btn-ghost"
        @click="onRecheck"
      >
        <svg
          width="12"
          height="12"
          viewBox="0 0 14 14"
          fill="none"
          aria-hidden="true"
          class="tcc-recheck-icon"
          :class="recheckSpinning ? 'is-spinning' : ''"
        >
          <path
            d="M11.5 7a4.5 4.5 0 11-1.2-3.05M11.5 2.5v2.2H9.3"
            stroke="currentColor"
            stroke-width="1.35"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </svg>
        <span>重新检测</span>
      </button>
    </div>
  </div>
</template>

<style scoped>
/* 100% GPU-Composited Keyframes (transform + opacity ONLY, <= 4.8s calm guide loops) */

@keyframes tcc-first-fill-anim {
  0%, 34% { opacity: 0; }
  46%, 88% { opacity: 1; }
  100% { opacity: 0; }
}

@keyframes tcc-first-knob-anim {
  0%, 34% { transform: translate3d(0, 0, 0); }
  46%, 88% { transform: translate3d(12px, 0, 0); }
  100% { transform: translate3d(0, 0, 0); }
}

@keyframes tcc-first-cursor-anim {
  0% { opacity: 0; transform: translate3d(10px, 8px, 0) scale(0.9); }
  22% { opacity: 0.9; transform: translate3d(-4px, -4px, 0) scale(1); }
  36% { opacity: 1; transform: translate3d(-4px, -4px, 0) scale(0.8); }
  48% { opacity: 0.75; transform: translate3d(-4px, -4px, 0) scale(1); }
  75%, 100% { opacity: 0; transform: translate3d(6px, 6px, 0) scale(0.9); }
}

@keyframes tcc-first-ready-anim {
  0%, 44% { opacity: 0; transform: translate3d(4px, 0, 0); }
  54%, 88% { opacity: 1; transform: translate3d(0, 0, 0); }
  100% { opacity: 0; transform: translate3d(0, 0, 0); }
}

@keyframes tcc-stale-row-anim {
  0% { opacity: 0; transform: translate3d(0, 0, 0); }
  4%, 38% { opacity: 1; transform: translate3d(0, 0, 0); }
  44%, 100% { opacity: 0; transform: translate3d(-10px, 0, 0); }
}

@keyframes tcc-fresh-row-anim {
  0%, 52% { opacity: 0; transform: translate3d(8px, 0, 0); }
  58%, 92% { opacity: 1; transform: translate3d(0, 0, 0); }
  96%, 100% { opacity: 0; transform: translate3d(0, 0, 0); }
}

@keyframes tcc-minus-pulse-anim {
  0%, 16% { transform: scale(1); opacity: 0.7; }
  26%, 36% { transform: scale(1.22); opacity: 1; }
  46%, 100% { transform: scale(1); opacity: 0.7; }
}

@keyframes tcc-plus-pulse-anim {
  0%, 44% { transform: scale(1); opacity: 0.7; }
  50%, 58% { transform: scale(1.22); opacity: 1; }
  66%, 100% { transform: scale(1); opacity: 0.7; }
}

/* Clean static end-state defaults (used automatically under prefers-reduced-motion: reduce) */
.tcc-first-fill {
  opacity: 1;
  animation: tcc-first-fill-anim 3.2s var(--ease-meso) infinite;
}
.tcc-first-knob {
  transform: translate3d(12px, 0, 0);
  animation: tcc-first-knob-anim 3.2s var(--ease-meso) infinite;
}
.tcc-first-cursor {
  opacity: 0;
  animation: tcc-first-cursor-anim 3.2s var(--ease-meso) infinite;
}
.tcc-first-ready {
  opacity: 1;
  animation: tcc-first-ready-anim 3.2s var(--ease-meso) infinite;
}

.tcc-stale-row {
  opacity: 0;
  animation: tcc-stale-row-anim 4.8s var(--ease-meso) infinite;
}
.tcc-fresh-row {
  opacity: 1;
  animation: tcc-fresh-row-anim 4.8s var(--ease-meso) infinite;
}
.tcc-minus-btn {
  animation: tcc-minus-pulse-anim 4.8s var(--ease-meso) infinite;
}
.tcc-plus-btn {
  animation: tcc-plus-pulse-anim 4.8s var(--ease-meso) infinite;
}

.tcc-recheck-icon {
  transition: transform 200ms var(--ease-meso);
}
.tcc-recheck-icon.is-spinning {
  transform: rotate(180deg);
}
</style>
