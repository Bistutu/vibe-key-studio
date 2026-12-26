<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import type { StudioState } from "../types/studio";

const props = withDefaults(
  defineProps<{
    state: StudioState;
    active: boolean;
    variant?: "modal" | "inline";
  }>(),
  {
    variant: "modal",
  }
);

const emit = defineEmits<{
  requestAccessibility: [];
  openSystemSettings: [pane: "accessibility" | "input_monitoring"];
  refreshState: [];
  close: [];
}>();

const reinstallOpen = ref(false);
const recheckSpinning = ref(false);

const isAuthorized = computed(() => props.state.permissions.accessibility);
const isInputMonitoringReady = computed(
  () => props.state.device.interface2Seized || props.state.permissions.inputMonitoring
);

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

// 单击合并触发系统辅助功能授权弹窗并打开隐私设置面板
function onOpenAccessibility() {
  emit("requestAccessibility");
  emit("openSystemSettings", "accessibility");
}

// 展开或收起覆盖安装后重添签名指引
function toggleReinstallTip() {
  reinstallOpen.value = !reinstallOpen.value;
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
  <div class="space-y-3" data-testid="permission-guide-panel">
    <!-- 2 Clean Meso Grouped Permission Rows (Zero Duplicated Cards) -->
    <div class="meso-group">
      <!-- Row 1: Accessibility (Required) -->
      <div class="meso-row">
        <div class="min-w-0">
          <div class="flex items-center gap-1.5">
            <span class="meso-row-title">辅助功能</span>
            <span
              v-if="!isAuthorized"
              class="rounded-full px-1.5 py-0.5 text-[10px] font-medium"
              style="background: var(--p-gold-soft); color: var(--p-gold);"
            >
              必需
            </span>
          </div>
          <div class="meso-row-sub">发送快捷键与豆包语音</div>
        </div>

        <span
          v-if="isAuthorized"
          data-testid="permission-guide-ready"
          class="inline-flex shrink-0 items-center gap-1 text-[12px] font-medium"
          style="color: var(--p-green);"
        >
          <svg width="13" height="13" viewBox="0 0 14 14" fill="none" aria-hidden="true">
            <path d="M2.8 7.3L5.6 10.1L11.2 4.1" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
          <span>已就绪</span>
        </span>
        <button
          v-else
          type="button"
          data-testid="guide-open-ax-btn"
          class="ui-btn-primary shrink-0"
          @click="onOpenAccessibility"
        >
          前往开启
        </button>
      </div>

      <!-- Row 2: Input Monitoring (Optional · Suppress WorkBuddy Popup) -->
      <div class="meso-row">
        <div class="min-w-0">
          <div class="flex items-center gap-1.5">
            <span class="meso-row-title">输入监控</span>
            <span
              v-if="!isInputMonitoringReady"
              class="rounded-full px-1.5 py-0.5 text-[10px] font-medium"
              style="background: var(--p-field); color: var(--p-text-2);"
            >
              可选
            </span>
          </div>
          <div class="meso-row-sub">直连 AU05 · 防 WorkBuddy 弹窗</div>
        </div>

        <span
          v-if="state.device.interface2Seized"
          class="inline-flex shrink-0 items-center gap-1 text-[12px] font-medium"
          style="color: var(--p-green);"
        >
          <svg width="13" height="13" viewBox="0 0 14 14" fill="none" aria-hidden="true">
            <path d="M2.8 7.3L5.6 10.1L11.2 4.1" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
          <span>已拦截</span>
        </span>
        <span
          v-else-if="state.permissions.inputMonitoring"
          class="inline-flex shrink-0 items-center gap-1 text-[12px] font-medium"
          style="color: var(--p-green);"
        >
          <svg width="13" height="13" viewBox="0 0 14 14" fill="none" aria-hidden="true">
            <path d="M2.8 7.3L5.6 10.1L11.2 4.1" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
          <span>已就绪</span>
        </span>
        <button
          v-else
          type="button"
          data-testid="guide-open-im-btn"
          class="ui-btn-secondary shrink-0"
          @click="emit('openSystemSettings', 'input_monitoring')"
        >
          前往开启
        </button>
      </div>
    </div>

    <!-- 1 Quiet Collapsible Disclosure (Closed by Default) -->
    <div>
      <div class="flex items-center justify-between gap-2 px-0.5">
        <button
          type="button"
          data-testid="guide-reinstall-toggle"
          :aria-expanded="reinstallOpen"
          class="inline-flex items-center gap-1 py-1 text-[11.5px] font-medium text-[var(--p-text-2)] hover:text-[var(--p-text)] cursor-pointer"
          @click="toggleReinstallTip"
        >
          <span>覆盖安装后已勾选但仍无效？</span>
          <svg
            width="11"
            height="11"
            viewBox="0 0 14 14"
            fill="none"
            aria-hidden="true"
            class="guide-disclosure-chevron"
            :class="reinstallOpen ? 'is-open' : ''"
          >
            <path d="M5.2 3l4 4-4 4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
        </button>

        <!-- Quiet Inline Auto-Check Status (Only when embedded in Settings › Permissions) -->
        <div
          v-if="variant === 'inline' && !isAuthorized"
          class="flex items-center gap-1.5 text-[11px] text-[var(--p-text-2)]"
        >
          <span class="h-1.5 w-1.5 rounded-full animate-led-breathe" style="background: var(--p-gold);" />
          <span>自动检测中</span>
          <button
            type="button"
            data-testid="guide-recheck-btn"
            title="重新检测"
            aria-label="重新检测权限"
            class="meso-icon-btn h-6 w-6"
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
          </button>
        </div>
      </div>

      <!-- Always-Visible 3-Step Visual Stepper (Zero Empty White Box at Any Frame!) -->
      <div
        v-if="reinstallOpen"
        data-testid="guide-reinstall-stepper"
        class="mt-2 rounded-[10px] p-3"
        style="background: var(--p-card);"
      >
        <div class="grid grid-cols-3 gap-2">
          <!-- Step 1: Select stale entry -->
          <div class="tcc-step-card tcc-step-1 flex flex-col items-center justify-between rounded-[8px] px-2 py-2.5 text-center">
            <div class="flex h-8 w-full items-center justify-center">
              <div
                class="flex items-center gap-1.5 rounded-[5px] px-2 py-1 text-[10px] font-medium"
                style="background: var(--p-accent-soft); color: var(--p-accent);"
              >
                <span class="h-1.5 w-1.5 rounded-full" style="background: var(--p-accent);" />
                <span>Vibe Key</span>
              </div>
            </div>
            <div class="mt-2 flex items-center gap-1 text-[11px] font-medium text-[var(--p-text)]">
              <span class="text-[var(--p-text-3)]">①</span>
              <span>选中旧项</span>
            </div>
          </div>

          <!-- Step 2: Click minus to delete -->
          <div class="tcc-step-card tcc-step-2 flex flex-col items-center justify-between rounded-[8px] px-2 py-2.5 text-center">
            <div class="flex h-8 w-full items-center justify-center">
              <span
                class="inline-flex h-6 w-6 items-center justify-center rounded-[6px] font-mono text-[13px] font-semibold text-[var(--p-text)]"
                style="background: var(--p-field); box-shadow: var(--p-ring);"
              >
                −
              </span>
            </div>
            <div class="mt-2 flex items-center gap-1 text-[11px] font-medium text-[var(--p-text)]">
              <span class="text-[var(--p-text-3)]">②</span>
              <span>点「−」删除</span>
            </div>
          </div>

          <!-- Step 3: Click plus and enable -->
          <div class="tcc-step-card tcc-step-3 flex flex-col items-center justify-between rounded-[8px] px-2 py-2.5 text-center">
            <div class="flex h-8 w-full items-center justify-center gap-1.5">
              <span
                class="inline-flex h-5 w-5 items-center justify-center rounded-[5px] font-mono text-[12px] font-semibold text-[var(--p-text)]"
                style="background: var(--p-field); box-shadow: var(--p-ring);"
              >
                +
              </span>
              <span
                class="inline-flex h-[13px] w-[22px] items-center rounded-full px-[2px]"
                style="background: var(--p-accent);"
              >
                <span class="ml-auto h-[9px] w-[9px] rounded-full bg-white" />
              </span>
            </div>
            <div class="mt-2 flex items-center gap-1 text-[11px] font-medium text-[var(--p-text)]">
              <span class="text-[var(--p-text-3)]">③</span>
              <span>点「+」重添</span>
            </div>
          </div>
        </div>

        <p class="mt-2.5 text-center text-[11px] text-[var(--p-text-3)]">
          macOS 更新签名后需删旧重添才能重新生效
        </p>
      </div>
    </div>

    <!-- Quiet Modal Footer -->
    <div
      v-if="variant === 'modal'"
      class="flex items-center justify-between gap-3 pt-1"
    >
      <div
        v-if="isAuthorized"
        class="flex items-center gap-1.5 text-[12px] font-medium"
        style="color: var(--p-green);"
      >
        <svg width="13" height="13" viewBox="0 0 14 14" fill="none" aria-hidden="true">
          <path d="M2.8 7.3L5.6 10.1L11.2 4.1" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
        <span>辅助功能已就绪</span>
      </div>

      <div
        v-else
        class="flex items-center gap-1.5 text-[11.5px] text-[var(--p-text-2)]"
      >
        <span class="h-1.5 w-1.5 rounded-full animate-led-breathe" style="background: var(--p-gold);" />
        <span>自动检测中</span>
        <button
          type="button"
          data-testid="guide-recheck-btn"
          title="重新检测"
          aria-label="重新检测权限"
          class="meso-icon-btn h-6 w-6"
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
        </button>
      </div>

      <button
        type="button"
        data-testid="permission-guide-close"
        :class="isAuthorized ? 'ui-btn-primary' : 'ui-btn-secondary'"
        @click="emit('close')"
      >
        {{ isAuthorized ? "完成" : "稍后" }}
      </button>
    </div>
  </div>
</template>

<style scoped>
/* 100% GPU-Composited Disclosure Chevron & Always-Visible 3-Step Highlight */

.guide-disclosure-chevron {
  transition: transform var(--dur-fast) var(--ease-meso);
}

.guide-disclosure-chevron.is-open {
  transform: rotate(90deg);
}

@keyframes tcc-step-pulse {
  0%, 5% {
    opacity: 0.62;
    transform: translate3d(0, 0, 0) scale(1);
  }
  10%, 30% {
    opacity: 1;
    transform: translate3d(0, -1px, 0) scale(1.015);
  }
  36%, 100% {
    opacity: 0.62;
    transform: translate3d(0, 0, 0) scale(1);
  }
}

.tcc-step-card {
  background: var(--p-canvas);
  box-shadow: var(--p-ring);
  opacity: 0.62;
  animation: tcc-step-pulse 3.6s var(--ease-meso) infinite;
}

.tcc-step-1 {
  animation-delay: 0s;
}

.tcc-step-2 {
  animation-delay: 1.2s;
}

.tcc-step-3 {
  animation-delay: 2.4s;
}

.tcc-recheck-icon {
  transition: transform 220ms var(--ease-meso);
}

.tcc-recheck-icon.is-spinning {
  transform: rotate(180deg);
}

@media (prefers-reduced-motion: reduce) {
  .tcc-step-card {
    animation: none;
    opacity: 1;
    transform: none;
  }
}

:global(:root[data-reduced-motion="true"]) .tcc-step-card {
  animation: none;
  opacity: 1;
  transform: none;
}
</style>
