<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { studioBridge } from "./lib/bridge";
import { formatSidebarBattery, shouldApplyRevision } from "./lib/studioHelpers";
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
  () => state.value?.reducedMotion ?? false,
  (reduced) => {
    if (typeof document !== "undefined") {
      document.documentElement.dataset.reducedMotion = reduced ? "true" : "false";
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

const sidebarBatteryLabel = computed(() =>
  state.value?.device ? formatSidebarBattery(state.value.device) : "—"
);

const navItems: { id: TabID; label: string; testId: string }[] = [
  { id: "deck", label: "Deck 总览", testId: "tab-deck" },
  { id: "targets", label: "AI 目标", testId: "tab-targets" },
  { id: "integrations", label: "状态与权限", testId: "tab-integrations" },
  { id: "hardware", label: "AU05 硬件", testId: "tab-hardware" },
];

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
  <div class="flex h-screen w-screen flex-col overflow-hidden bg-[var(--ui-paper)] text-[var(--ui-ink)]">
    <!-- Native Compact macOS Titlebar (38px, pl-[76px] clears traffic lights) -->
    <header
      class="macos-drag flex h-[38px] shrink-0 items-center justify-between gap-2 border-b border-[var(--ui-line)] bg-[var(--ui-sidebar)] pl-[76px] pr-3.5"
      data-testid="top-status-bar"
    >
      <div class="macos-no-drag flex min-w-0 items-center gap-2">
        <div class="flex min-w-0 items-center gap-1.5">
          <span
            v-if="activeTarget"
            class="h-2 w-2 shrink-0 rounded-full"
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

      <div v-if="state" class="macos-no-drag flex shrink-0 items-center gap-2">
        <button
          type="button"
          data-testid="transport-quick-toggle"
          class="ui-btn-compact"
          @click="toggleQuickTransport"
        >
          <span
            class="h-1.5 w-1.5 rounded-full"
            :class="state.device.connected ? 'status-dot-done' : 'status-dot-todo'"
          />
          {{
            state.device.transportMode === "virtual"
              ? "模拟模式"
              : state.device.connected
                ? "AU05 实机"
                : "未连接"
          }}
        </button>
      </div>
    </header>

    <!-- Compact Accessibility Permission Strip -->
    <div
      v-if="state && !state.permissions.accessibility"
      data-testid="accessibility-banner"
      class="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-[var(--ui-warn-border)] bg-[var(--ui-card-waiting)] px-4 py-1.5 text-[11px] text-[var(--ui-waiting)]"
    >
      <div class="flex min-w-0 items-center gap-2 font-medium">
        <span class="h-1.5 w-1.5 shrink-0 rounded-full status-dot-waiting" />
        <span class="truncate">需要「辅助功能」权限才能控制 AI 助手或触发豆包右 Option 语音</span>
      </div>
      <div class="flex shrink-0 items-center gap-1.5">
        <button
          type="button"
          data-testid="banner-request-accessibility"
          class="inline-flex h-6 items-center rounded-[4px] bg-[var(--ui-brand)] px-2 text-[11px] font-medium text-[var(--ui-on-brand)] hover:bg-[var(--ui-brand-strong)] transition-colors"
          @click="runUpdate(() => studioBridge.requestAccessibility(), '已请求辅助功能授权')"
        >
          立即授权
        </button>
        <button
          type="button"
          data-testid="banner-open-settings"
          class="inline-flex h-6 items-center rounded-[4px] border border-[var(--ui-warn-border)] bg-[var(--ui-paper)] px-2 text-[11px] font-medium text-[var(--ui-waiting)] hover:bg-[var(--ui-hover)] transition-colors"
          @click="handleOpenSystemSettings('accessibility')"
        >
          打开系统设置
        </button>
      </div>
    </div>

    <!-- Main Edge-to-Edge Split: Compact 184px Sidebar + Pure Paper Workspace -->
    <div class="flex min-h-0 flex-1">
      <aside class="flex w-[184px] shrink-0 flex-col justify-between border-r border-[var(--ui-line)] bg-[var(--ui-sidebar)] p-2">
        <nav class="space-y-0.5" aria-label="主导航">
          <button
            v-for="item in navItems"
            :key="item.id"
            type="button"
            :data-testid="item.testId"
            :aria-current="activeTab === item.id ? 'page' : undefined"
            class="flex h-7 w-full items-center gap-2 rounded-[6px] px-2.5 text-left text-[12px] transition-colors"
            :class="
              activeTab === item.id
                ? 'bg-[var(--ui-selection)] font-medium text-[var(--ui-brand)]'
                : 'text-[var(--ui-ink-secondary)] hover:bg-[var(--ui-hover)] hover:text-[var(--ui-ink)]'
            "
            @click="activeTab = item.id"
          >
            <!-- Crisp 13px monochrome nav glyphs -->
            <svg
              v-if="item.id === 'deck'"
              class="h-3.5 w-3.5 shrink-0 opacity-80"
              viewBox="0 0 16 16"
              fill="none"
              aria-hidden="true"
            >
              <rect x="1.75" y="3" width="12.5" height="10" rx="2" stroke="currentColor" stroke-width="1.3" />
              <path d="M4.25 6H7.25M4.25 8.25H7.25M4.25 10.5H7.25" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
              <circle cx="11.25" cy="8.25" r="1.75" stroke="currentColor" stroke-width="1.3" />
            </svg>
            <svg
              v-else-if="item.id === 'targets'"
              class="h-3.5 w-3.5 shrink-0 opacity-80"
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
              class="h-3.5 w-3.5 shrink-0 opacity-80"
              viewBox="0 0 16 16"
              fill="none"
              aria-hidden="true"
            >
              <path d="M8 2L13 4.2V7.8C13 11 10.8 13.4 8 14.2C5.2 13.4 3 11 3 7.8V4.2L8 2Z" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round" />
              <path d="M5.8 8.1L7.3 9.6L10.3 6.5" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
            <svg
              v-else
              class="h-3.5 w-3.5 shrink-0 opacity-80"
              viewBox="0 0 16 16"
              fill="none"
              aria-hidden="true"
            >
              <circle cx="8" cy="8" r="5.25" stroke="currentColor" stroke-width="1.3" />
              <path d="M8 5.25V8L10 9.25" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
            <span class="truncate">{{ item.label }}</span>
          </button>
        </nav>

        <!-- Sidebar Footer: Compact Theme Control + Tabular-Nums Status -->
        <div class="space-y-2.5 border-t border-[var(--ui-line)] pt-2.5">
          <div class="seg-track h-7 grid-cols-3" role="radiogroup" aria-label="界面主题">
            <span
              class="seg-thumb"
              :style="{
                width: 'calc(33.333% - 1.5px)',
                transform: `translateX(${themeIndex * 100}%)`,
              }"
            />
            <button
              v-for="opt in themeOptions"
              :key="opt.id"
              type="button"
              role="radio"
              :aria-checked="themeMode === opt.id"
              :data-testid="opt.testId"
              class="relative z-10 flex items-center justify-center rounded-[4px] text-[11px] transition-colors"
              :class="
                themeMode === opt.id
                  ? 'font-medium text-[var(--ui-ink)]'
                  : 'text-[var(--ui-muted)] hover:text-[var(--ui-ink)]'
              "
              @click="selectTheme(opt.id)"
            >
              {{ opt.label }}
            </button>
          </div>

          <div v-if="state" class="space-y-1 px-1 text-[11px] text-[var(--ui-muted)] tabular-nums">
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
            <div class="pt-0.5 font-mono text-[10px] opacity-75" data-testid="sidebar-version">
              v{{ state.appVersion.replace(/^v/, "") }}
            </div>
          </div>
        </div>
      </aside>

      <!-- Edge-to-Edge Paper Workspace -->
      <main class="min-w-0 flex-1 overflow-y-auto overscroll-contain bg-[var(--ui-paper)]">
        <div
          v-if="!state"
          class="flex h-full flex-col items-center justify-center gap-2.5 px-6 text-center"
        >
          <template v-if="loadError">
            <p class="text-[12.5px] font-medium text-[var(--ui-ink)]">无法连接到 Vibe Key 后台服务</p>
            <p class="max-w-sm text-[11px] text-[var(--ui-muted)]">{{ loadError }}</p>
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
            @request-accessibility="() => runUpdate(() => studioBridge.requestAccessibility(), '已请求辅助功能授权')"
            @enable-virtual-mode="() => runUpdate(() => studioBridge.setTransportMode('virtual'), '已开启虚拟模拟器模式')"
            @dismiss-onboarding="() => runUpdate(() => studioBridge.dismissOnboarding())"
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

    <!-- Quiet Weave Toast -->
    <Transition name="toast-pop">
      <div
        v-if="toast"
        role="status"
        aria-live="polite"
        data-testid="studio-toast"
        class="pointer-events-none fixed bottom-3.5 right-3.5 z-50 rounded-[8px] border border-[var(--ui-line)] bg-[var(--ui-paper)] px-3 py-1.5 text-[11.5px] font-medium text-[var(--ui-ink)]"
        style="box-shadow: var(--ui-shadow-menu);"
      >
        {{ toast }}
      </div>
    </Transition>
  </div>
</template>
