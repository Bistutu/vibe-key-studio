<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { studioBridge } from "./lib/bridge";
import {
  formatCompactDeviceBadge,
  formatDeviceStatusPill,
  formatSidebarBattery,
  shouldApplyRevision,
} from "./lib/studioHelpers";
import {
  getStatusMeta,
  type ActionID,
  type AgentStatus,
  type ControlIndex,
  type CustomProfileInput,
  type GestureKind,
  type HardwareSettings,
  type LayerConfig,
  type PTTConfig,
  type StudioState,
  type ThemeMode,
  type TransportMode,
} from "./types/studio";
import DeckView from "./components/DeckView.vue";
import TargetsView from "./components/TargetsView.vue";
import IntegrationsView from "./components/IntegrationsView.vue";
import HardwareView from "./components/HardwareView.vue";

type TabID = "deck" | "targets" | "integrations" | "hardware";

const activeTab = ref<TabID>("deck");
const state = ref<StudioState | null>(null);
const loadError = ref<string>("");
const loading = ref<boolean>(true);
const toast = ref<string>("");
const systemPrefersDark = ref<boolean>(
  typeof window !== "undefined" ? window.matchMedia("(prefers-color-scheme: dark)").matches : false
);

let toastTimer: ReturnType<typeof setTimeout> | null = null;
let unsubscribe: (() => void) | null = null;
let mediaQuery: MediaQueryList | null = null;

function notify(msg: string) {
  toast.value = msg;
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    toast.value = "";
  }, 2200);
}

const themeMode = computed<ThemeMode>(() => state.value?.theme ?? "system");

const resolvedTheme = computed<"light" | "dark">(() => {
  if (themeMode.value === "light") return "light";
  if (themeMode.value === "dark") return "dark";
  return systemPrefersDark.value ? "dark" : "light";
});

watch(
  resolvedTheme,
  (val) => {
    if (typeof document !== "undefined") {
      document.documentElement.dataset.theme = val;
    }
  },
  { immediate: true }
);

watch(
  () => state.value?.theme,
  (mode) => {
    if (!mode) return;
    try {
      localStorage.setItem("vibe-key-theme", mode);
    } catch {
      // ignore storage errors
    }
  }
);

watch(
  () => state.value?.reducedMotion,
  (reduced) => {
    if (typeof reduced !== "boolean") return;
    if (typeof document !== "undefined") {
      document.documentElement.dataset.reducedMotion = reduced ? "true" : "false";
    }
    try {
      localStorage.setItem("vibe-key-reduced-motion", reduced ? "true" : "false");
    } catch {
      // ignore storage errors
    }
  },
  { immediate: true }
);

const activeTarget = computed(() => {
  if (!state.value) return null;
  return (
    state.value.targets.find((t) => t.id === state.value?.activeTargetId) ??
    state.value.targets[0] ??
    null
  );
});

const sortedSidebarTargets = computed(() => {
  if (!state.value) return [];
  const activeId = state.value.activeTargetId;
  return [...state.value.targets].sort((a, b) => {
    if (a.id === activeId) return -1;
    if (b.id === activeId) return 1;
    if (a.running !== b.running) return a.running ? -1 : 1;
    return 0;
  });
});

const runningTargetCount = computed(
  () => state.value?.targets.filter((t) => t.running).length ?? 0
);

const sidebarBatteryLabel = computed(() =>
  state.value?.device ? formatSidebarBattery(state.value.device) : "—"
);

const topbarDeviceBadge = computed(() =>
  state.value?.device ? formatCompactDeviceBadge(state.value.device) : "未连接"
);

const topbarDeviceTitle = computed(() =>
  state.value?.device ? formatDeviceStatusPill(state.value.device) : "未连接"
);

const navItems: { id: TabID; label: string; testId: string }[] = [
  { id: "deck", label: "Deck 总览", testId: "tab-deck" },
  { id: "targets", label: "AI 目标", testId: "tab-targets" },
  { id: "integrations", label: "状态与权限", testId: "tab-integrations" },
  { id: "hardware", label: "AU05 硬件", testId: "tab-hardware" },
];

const activeNavIndex = computed(() => {
  const idx = navItems.findIndex((item) => item.id === activeTab.value);
  return idx >= 0 ? idx : 0;
});

const themeOptions: { id: ThemeMode; label: string; testId: string }[] = [
  { id: "light", label: "浅色", testId: "theme-light" },
  { id: "dark", label: "深色", testId: "theme-dark" },
  { id: "system", label: "自动", testId: "theme-system" },
];

const themeIndex = computed(() => {
  const idx = themeOptions.findIndex((t) => t.id === themeMode.value);
  return idx >= 0 ? idx : 2;
});

function applyState(next: StudioState, force = false) {
  if (!force && state.value && !shouldApplyRevision(state.value.revision, next.revision)) {
    return;
  }
  state.value = next;
  loadError.value = "";
}

async function runUpdate(fn: () => Promise<StudioState>, successMsg?: string) {
  try {
    const next = await fn();
    applyState(next);
    if (successMsg) notify(successMsg);
  } catch (err) {
    notify(err instanceof Error ? err.message : String(err));
  }
}

async function handleSaveCustomProfile(profile: CustomProfileInput): Promise<void> {
  const next = await studioBridge.saveCustomProfile(profile);
  applyState(next);
  notify(`已保存 ${profile.name}`);
}

async function handleUpdateLayer(layer: LayerConfig): Promise<void> {
  try {
    const next = await studioBridge.updateLayer(layer);
    applyState(next);
  } catch (err) {
    notify(err instanceof Error ? err.message : String(err));
    throw err;
  }
}

async function handleUpdatePtt(ptt: PTTConfig): Promise<void> {
  try {
    const next = await studioBridge.updatePTTConfig(ptt);
    applyState(next);
  } catch (err) {
    notify(err instanceof Error ? err.message : String(err));
    throw err;
  }
}

async function handleImportConfig(raw: string): Promise<void> {
  try {
    const next = await studioBridge.importConfig(raw);
    applyState(next);
    notify("配置已成功导入");
  } catch (err) {
    notify(err instanceof Error ? err.message : String(err));
    throw err;
  }
}

async function handleOpenSystemSettings(pane: "accessibility" | "input_monitoring") {
  try {
    await studioBridge.openSystemSettings(pane);
  } catch (err) {
    notify(err instanceof Error ? err.message : String(err));
  }
}

async function loadInitialState() {
  loading.value = true;
  loadError.value = "";
  try {
    const snap = await studioBridge.getState();
    applyState(snap, state.value === null);
  } catch (err) {
    loadError.value = err instanceof Error ? err.message : String(err);
  } finally {
    loading.value = false;
  }
}

function toggleRoutingMode() {
  if (!state.value) return;
  const next = state.value.routingMode === "auto_follow" ? "locked" : "auto_follow";
  runUpdate(
    () => studioBridge.setRoutingMode(next),
    next === "auto_follow" ? "已切换为自动跟随前景应用" : "已锁定当前目标应用"
  );
}

function toggleQuickTransport() {
  if (!state.value) return;
  const next: TransportMode = state.value.device.transportMode === "virtual" ? "auto" : "virtual";
  runUpdate(
    () => studioBridge.setTransportMode(next),
    next === "virtual" ? "已开启虚拟模拟器模式" : "已切换至自动探测实机模式"
  );
}

function selectSidebarTarget(targetId: string, name: string) {
  runUpdate(
    () => studioBridge.setActiveTarget(targetId, state.value?.routingMode === "locked"),
    `当前目标：${name}`
  );
}

function selectTheme(mode: ThemeMode) {
  runUpdate(() => studioBridge.setTheme(mode));
}

function onMediaChange(ev: MediaQueryListEvent) {
  systemPrefersDark.value = ev.matches;
}

onMounted(async () => {
  if (typeof window !== "undefined") {
    mediaQuery = window.matchMedia("(prefers-color-scheme: dark)");
    systemPrefersDark.value = mediaQuery.matches;
    mediaQuery.addEventListener("change", onMediaChange);
  }
  unsubscribe = studioBridge.onStateUpdated((next) => {
    applyState(next);
  });
  await loadInitialState();
});

onUnmounted(() => {
  unsubscribe?.();
  mediaQuery?.removeEventListener("change", onMediaChange);
  if (toastTimer) clearTimeout(toastTimer);
});
</script>

<template>
  <!-- Fixed inset-0 root immunizes macOS WKWebView against rubber-band overscroll shifting header -->
  <div class="fixed inset-0 flex flex-col overflow-hidden bg-[var(--ui-canvas)] text-[var(--ui-ink)]">
    <!-- Compact Native macOS Titlebar (38px, pl-[78px] clears traffic lights, zero redundant backdrop-blur) -->
    <header
      class="macos-drag flex h-[38px] shrink-0 items-center justify-between gap-2 border-b border-[var(--ui-divider)] bg-[var(--ui-topbar)] pl-[78px] pr-3"
      data-testid="top-status-bar"
    >
      <div class="macos-no-drag flex min-w-0 items-center gap-2">
        <div class="flex min-w-0 items-center gap-1.5">
          <span
            v-if="activeTarget"
            class="h-[7px] w-[7px] shrink-0 rounded-full"
            :style="{ backgroundColor: activeTarget.accentColor }"
          />
          <span class="truncate text-[12.5px] font-medium text-[var(--ui-ink)]" data-testid="active-target-name">
            {{ activeTarget?.name ?? "Vibe Key Studio" }}
          </span>
        </div>

        <span
          v-if="activeTarget"
          data-testid="active-status-pill"
          :class="getStatusMeta(activeTarget.status).badgeClass"
        >
          <span class="h-1.5 w-1.5 rounded-full" :class="getStatusMeta(activeTarget.status).dotClass" />
          {{ getStatusMeta(activeTarget.status).label }}
        </span>

        <button
          v-if="state"
          type="button"
          data-testid="routing-mode-toggle"
          class="ui-btn-compact"
          @click="toggleRoutingMode"
        >
          {{ state.routingMode === "auto_follow" ? "自动跟随" : "已锁定" }}
        </button>

        <span
          v-if="state?.pttActive"
          data-testid="topbar-ptt-badge"
          class="status-pill status-pill-done"
        >
          <span class="h-1.5 w-1.5 rounded-full status-dot-done" />
          录音中
        </span>
      </div>

      <div v-if="state" class="macos-no-drag flex shrink-0 items-center gap-1.5">
        <button
          v-if="!state.permissions.accessibility"
          type="button"
          data-testid="topbar-accessibility-pill"
          title="点击请求「辅助功能」权限，以向 AI 助手发送快捷键与豆包右 Option"
          class="ui-pressable inline-flex h-[22px] items-center gap-1.5 rounded-[6px] border border-[var(--ui-warn-border)] bg-[var(--ui-card-waiting)] px-2 text-[11px] font-medium text-[var(--ui-waiting)] cursor-pointer"
          @click="runUpdate(() => studioBridge.requestAccessibility(), '已请求辅助功能授权')"
        >
          <span class="h-1.5 w-1.5 rounded-full status-dot-waiting" />
          <span>需授权辅助功能</span>
        </button>

        <button
          type="button"
          data-testid="transport-quick-toggle"
          :title="`${topbarDeviceTitle}（点击切换模拟器 / 自动实机）`"
          class="ui-btn-compact tabular-nums"
          @click="toggleQuickTransport"
        >
          <span
            class="h-1.5 w-1.5 rounded-full"
            :class="state.device.connected ? 'status-dot-done' : 'status-dot-todo'"
          />
          <span>{{ topbarDeviceBadge }}</span>
        </button>
      </div>
    </header>

    <!-- Main Split: Compact 160px Source-List Sidebar + Jewel Workspace -->
    <div class="flex min-h-0 flex-1 overflow-hidden">
      <aside class="flex h-full min-h-0 w-[160px] shrink-0 flex-col border-r border-[var(--ui-divider)] bg-[var(--ui-sidebar)] p-2">
        <!-- 1. Primary Navigation (GPU-Gliding Active Pill, Zero Weight Shift) -->
        <nav class="relative shrink-0" aria-label="主导航">
          <span
            class="pointer-events-none absolute left-0 right-0 top-0 h-[26px] rounded-[6px] bg-[var(--ui-selection)]"
            :style="{
              transform: `translate3d(0, ${activeNavIndex * 28}px, 0)`,
              transition: 'transform var(--dur-base) var(--ease-out-quint)',
              boxShadow: 'var(--ui-specular)',
            }"
            aria-hidden="true"
          />

          <div class="relative z-10 flex flex-col gap-[2px]">
            <button
              v-for="item in navItems"
              :key="item.id"
              type="button"
              :data-testid="item.testId"
              :aria-current="activeTab === item.id ? 'page' : undefined"
              class="ui-pressable flex h-[26px] w-full items-center gap-2 rounded-[6px] pl-2 pr-2.5 text-left text-[12px] font-medium cursor-pointer"
              :class="
                activeTab === item.id
                  ? 'text-[var(--ui-brand)]'
                  : 'text-[var(--ui-ink-secondary)] hover:bg-[var(--ui-hover)] hover:text-[var(--ui-ink)]'
              "
              @click="activeTab = item.id"
            >
              <svg
                v-if="item.id === 'deck'"
                class="h-3.5 w-3.5 shrink-0 opacity-85"
                viewBox="0 0 16 16"
                fill="none"
                aria-hidden="true"
              >
                <rect x="4.5" y="1.75" width="7" height="12.5" rx="1.75" stroke="currentColor" stroke-width="1.3" />
                <circle cx="8" cy="5.75" r="1.4" stroke="currentColor" stroke-width="1.2" />
                <path d="M6.5 9.25H9.5M6.5 11.25H9.5" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" />
              </svg>
              <svg
                v-else-if="item.id === 'targets'"
                class="h-3.5 w-3.5 shrink-0 opacity-85"
                viewBox="0 0 16 16"
                fill="none"
                aria-hidden="true"
              >
                <rect x="2" y="2" width="5" height="5" rx="1.2" stroke="currentColor" stroke-width="1.3" />
                <rect x="9" y="2" width="5" height="5" rx="1.2" stroke="currentColor" stroke-width="1.3" />
                <rect x="2" y="9" width="5" height="5" rx="1.2" stroke="currentColor" stroke-width="1.3" />
                <rect x="9" y="9" width="5" height="5" rx="1.2" stroke="currentColor" stroke-width="1.3" />
              </svg>
              <svg
                v-else-if="item.id === 'integrations'"
                class="h-3.5 w-3.5 shrink-0 opacity-85"
                viewBox="0 0 16 16"
                fill="none"
                aria-hidden="true"
              >
                <path d="M8 2L13 4.2V7.8C13 11 10.8 13.4 8 14.2C5.2 13.4 3 11 3 7.8V4.2L8 2Z" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round" />
                <path d="M5.8 8.1L7.3 9.6L10.3 6.5" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round" />
              </svg>
              <svg
                v-else
                class="h-3.5 w-3.5 shrink-0 opacity-85"
                viewBox="0 0 16 16"
                fill="none"
                aria-hidden="true"
              >
                <circle cx="8" cy="8" r="5.25" stroke="currentColor" stroke-width="1.3" />
                <path d="M8 5.25V8L10 9.25" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round" />
              </svg>
              <span class="truncate">{{ item.label }}</span>
            </button>
          </div>
        </nav>

        <!-- 2. Middle Live Section: Quick Target Switcher (Eliminates 65% Sidebar Dead Void!) -->
        <div
          v-if="state"
          class="mt-2.5 flex min-h-0 flex-1 flex-col border-t border-[var(--ui-divider-subtle)] pt-2"
          data-testid="sidebar-target-list"
        >
          <div class="mb-1 flex items-center justify-between px-1.5 text-[10.5px] font-medium text-[var(--ui-muted)]">
            <span>目标切换</span>
            <span class="tabular-nums">{{ runningTargetCount }}/{{ state.targets.length }}</span>
          </div>

          <div class="min-h-0 flex-1 space-y-[1px] overflow-y-auto pr-0.5">
            <button
              v-for="target in sortedSidebarTargets"
              :key="target.id"
              type="button"
              :title="`${target.name} · ${getStatusMeta(target.status).label}`"
              class="ui-pressable flex h-[24px] w-full items-center justify-between gap-1.5 rounded-[5px] px-1.5 text-left text-[11.5px] font-medium cursor-pointer"
              :class="
                state.activeTargetId === target.id
                  ? 'bg-[var(--ui-hover)] text-[var(--ui-ink)]'
                  : 'text-[var(--ui-muted)] hover:bg-[var(--ui-hover)] hover:text-[var(--ui-ink)]'
              "
              @click="selectSidebarTarget(target.id, target.name)"
            >
              <span class="flex min-w-0 items-center gap-1.5">
                <span
                  class="h-1.5 w-1.5 shrink-0 rounded-full"
                  :class="getStatusMeta(target.status).dotClass"
                />
                <span class="truncate">{{ target.name }}</span>
              </span>

              <svg
                v-if="state.activeTargetId === target.id && state.routingMode === 'locked'"
                class="h-2.5 w-2.5 shrink-0 text-[var(--ui-brand)]"
                viewBox="0 0 12 12"
                fill="none"
                aria-label="已锁定"
              >
                <rect x="2.5" y="5.5" width="7" height="5" rx="1.2" stroke="currentColor" stroke-width="1.2" />
                <path d="M4 5.5V4a2 2 0 1 1 4 0v1.5" stroke="currentColor" stroke-width="1.2" />
              </svg>
            </button>
          </div>
        </div>

        <!-- 3. Pinned Compact Footer (Zero Bottom Clipping) -->
        <div class="mt-1.5 shrink-0 space-y-1.5 border-t border-[var(--ui-divider-subtle)] pt-2">
          <div
            class="seg-track h-6"
            role="radiogroup"
            aria-label="界面主题"
            :style="{ '--seg-count': 3, '--seg-index': themeIndex }"
          >
            <span class="seg-thumb" />
            <button
              v-for="opt in themeOptions"
              :key="opt.id"
              type="button"
              role="radio"
              :aria-checked="themeMode === opt.id"
              :data-testid="opt.testId"
              class="seg-btn text-[10.5px]"
              :class="themeMode === opt.id ? 'is-active' : ''"
              @click="selectTheme(opt.id)"
            >
              {{ opt.label }}
            </button>
          </div>

          <div v-if="state" class="space-y-0.5 px-1 text-[10.5px] text-[var(--ui-muted)] tabular-nums">
            <div class="flex items-center justify-between">
              <span>AU05</span>
              <span class="text-[var(--ui-ink-secondary)]" data-testid="sidebar-battery">
                {{ sidebarBatteryLabel }}
              </span>
            </div>
            <div class="flex items-center justify-between">
              <span>权限</span>
              <span :style="{ color: state.permissions.accessibility ? 'var(--ui-done)' : 'var(--ui-waiting)' }">
                {{ state.permissions.accessibility ? "已就绪" : "待授权" }}
              </span>
            </div>
            <div class="font-mono text-[10px] opacity-75" data-testid="sidebar-version">
              v{{ state.appVersion.replace(/^v/, "") }}
            </div>
          </div>
        </div>
      </aside>

      <!-- Main Workspace (Deck owns zero-scroll h-full; other views own internal scroller) -->
      <main class="min-w-0 min-h-0 flex-1 overflow-hidden bg-[var(--ui-canvas)]">
        <div
          v-if="!state"
          class="flex h-full flex-col items-center justify-center gap-2.5 px-6 text-center"
        >
          <template v-if="loadError">
            <p class="text-[12.5px] font-medium text-[var(--ui-ink)]">无法连接到 Vibe Key 后台服务</p>
            <p class="max-w-sm text-[11px] text-[var(--ui-muted)] text-pretty">{{ loadError }}</p>
            <button
              type="button"
              data-testid="retry-load-btn"
              class="ui-btn-primary mt-1"
              @click="loadInitialState"
            >
              重新连接
            </button>
          </template>
          <span v-else class="text-[12px] text-[var(--ui-muted)]">
            {{ loading ? "正在加载 Vibe Key Studio..." : "等待服务就绪..." }}
          </span>
        </div>

        <Transition v-else name="view-fade" mode="out-in">
          <DeckView
            v-if="activeTab === 'deck'"
            key="deck"
            :state="state"
            :on-update-layer="handleUpdateLayer"
            :on-update-ptt="handleUpdatePtt"
            @select-layer="(idx: number) => runUpdate(() => studioBridge.setActiveLayer(idx), state?.showHud ? `切换到 Layer ${idx + 1}` : undefined)"
            @reset-layer="(idx: number) => runUpdate(() => studioBridge.resetLayer(idx), `已恢复 Layer ${idx + 1} 默认键位`)"
            @trigger-control="(c: ControlIndex, g: GestureKind) => runUpdate(() => studioBridge.triggerControl(c, g))"
            @key-hold="(c: ControlIndex, down: boolean) => runUpdate(() => studioBridge.simulateKeyHold(c, down))"
            @clear-activities="() => runUpdate(() => studioBridge.clearActivities(), '已清空活动记录')"
          />

          <TargetsView
            v-else-if="activeTab === 'targets'"
            key="targets"
            :state="state"
            :on-save-profile="handleSaveCustomProfile"
            @lock-target="(id: string) => runUpdate(() => studioBridge.setActiveTarget(id, true), '已锁定控制目标')"
            @focus-target="(id: string) => runUpdate(() => studioBridge.setActiveTarget(id, false), '已聚焦目标应用')"
            @test-action="(id: string, act: ActionID) => runUpdate(() => studioBridge.executeAction(id, act), '已发送测试动作')"
            @delete-profile="(id: string) => runUpdate(() => studioBridge.deleteCustomProfile(id), '已删除自定义应用')"
          />

          <IntegrationsView
            v-else-if="activeTab === 'integrations'"
            key="integrations"
            :state="state"
            @install-hook="(id: string) => runUpdate(() => studioBridge.installHook(id), '状态同步已安装')"
            @uninstall-hook="(id: string) => runUpdate(() => studioBridge.uninstallHook(id), '已卸载状态同步')"
            @simulate-status="(id: string, s: AgentStatus, d?: string) => runUpdate(() => studioBridge.simulateStatus(id, s, d), `已模拟状态：${getStatusMeta(s).label}`)"
            @request-accessibility="() => runUpdate(() => studioBridge.requestAccessibility(), '已请求辅助功能授权')"
            @open-system-settings="(pane) => handleOpenSystemSettings(pane)"
          />

          <HardwareView
            v-else-if="activeTab === 'hardware'"
            key="hardware"
            :state="state"
            :bridge-mode="studioBridge.mode"
            :on-import-config="handleImportConfig"
            @set-transport-mode="(m: TransportMode) => runUpdate(() => studioBridge.setTransportMode(m), '连接模式已切换')"
            @update-settings="(s: HardwareSettings) => runUpdate(() => studioBridge.updateHardwareSettings(s), '硬件参数已保存')"
            @reconnect="() => runUpdate(() => studioBridge.reconnectDevice(), '已重新连接 AU05')"
            @safe-disconnect="() => runUpdate(() => studioBridge.safeDisconnect(), '已安全断开并归还离线预设')"
            @set-reduced-motion="(v: boolean) => runUpdate(() => studioBridge.setReducedMotion(v), v ? '已开启减少动效' : '已恢复常规动效')"
            @set-show-hud="(v: boolean) => runUpdate(() => studioBridge.setShowHud(v), v ? '已开启浮层提示' : '已关闭浮层提示')"
            @notify="(msg: string) => notify(msg)"
          />
        </Transition>
      </main>
    </div>

    <!-- Bottom-Right Origin-Aware Toast -->
    <Transition name="toast-pop">
      <div
        v-if="toast"
        role="status"
        aria-live="polite"
        data-testid="studio-toast"
        class="pointer-events-none fixed bottom-10 right-3.5 z-50 rounded-[8px] bg-[var(--ui-elevated)] px-3 py-1.5 text-[11.5px] font-medium text-[var(--ui-ink)]"
        style="box-shadow: var(--ui-shadow-menu); transform-origin: bottom right;"
      >
        {{ toast }}
      </div>
    </Transition>
  </div>
</template>
