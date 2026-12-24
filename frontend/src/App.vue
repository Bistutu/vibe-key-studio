<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { studioBridge } from "./lib/bridge";
import {
  STATUS_META,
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
const toast = ref<string>("");
const systemPrefersDark = ref<boolean>(
  typeof window !== "undefined" ? window.matchMedia("(prefers-color-scheme: dark)").matches : true
);

let toastTimer: ReturnType<typeof setTimeout> | null = null;
let unsubscribe: (() => void) | null = null;
let mediaQuery: MediaQueryList | null = null;

function notify(msg: string) {
  toast.value = msg;
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    toast.value = "";
  }, 2400);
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

const activeTarget = computed(() => {
  if (!state.value) return null;
  return (
    state.value.targets.find((t) => t.id === state.value?.activeTargetId) ??
    state.value.targets[0] ??
    null
  );
});

const sidebarBatteryLabel = computed(() => {
  const dev = state.value?.device;
  if (!dev) return "—";
  if (!dev.connected) return "未连接";
  if (dev.transportMode === "virtual") {
    return dev.batteryLevel >= 0 ? `模拟 ${dev.batteryLevel}%` : "模拟模式";
  }
  if (!dev.bodyOnline) return "休眠中";
  return dev.batteryLevel >= 0 ? `${dev.batteryLevel}%` : "在线";
});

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

async function runUpdate(fn: () => Promise<StudioState>, successMsg?: string) {
  try {
    state.value = await fn();
    if (successMsg) notify(successMsg);
  } catch (err) {
    notify(err instanceof Error ? err.message : String(err));
  }
}

function toggleRoutingMode() {
  if (!state.value) return;
  const next = state.value.routingMode === "auto_follow" ? "locked" : "auto_follow";
  runUpdate(
    () => studioBridge.setRoutingMode(next),
    next === "auto_follow" ? "已切换为自动跟随前景 AI 应用" : "已锁定当前目标应用"
  );
}

function toggleQuickTransport() {
  if (!state.value) return;
  const next: TransportMode = state.value.device.transportMode === "virtual" ? "auto" : "virtual";
  runUpdate(
    () => studioBridge.setTransportMode(next),
    next === "virtual" ? "已切换至虚拟模拟器模式" : "已切换至 Auto 实机模式"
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
    state.value = next;
  });
  state.value = await studioBridge.getState();
});

onUnmounted(() => {
  unsubscribe?.();
  mediaQuery?.removeEventListener("change", onMediaChange);
  if (toastTimer) clearTimeout(toastTimer);
});
</script>

<template>
  <div class="flex h-screen w-screen flex-col overflow-hidden bg-[var(--bg-app)] text-[var(--text-primary)]">
    <!-- Minimalist Top Status Bar (pl-20 clears macOS traffic lights cleanly) -->
    <header
      class="macos-drag flex h-12 shrink-0 items-center justify-between gap-3 border-b border-[var(--border-subtle)] bg-[var(--bg-topbar)] pl-20 pr-4 backdrop-blur-md"
      data-testid="top-status-bar"
    >
      <div class="macos-no-drag flex min-w-0 items-center gap-2.5">
        <div class="flex min-w-0 items-center gap-2">
          <span
            v-if="activeTarget"
            class="h-2.5 w-2.5 shrink-0 rounded-full"
            :style="{ backgroundColor: activeTarget.accentColor }"
          />
          <span class="truncate text-sm font-semibold" data-testid="active-target-name">
            {{ activeTarget?.name ?? "Vibe Key Studio" }}
          </span>
        </div>

        <span
          v-if="activeTarget"
          data-testid="active-status-pill"
          class="inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium"
          :class="STATUS_META[activeTarget.status].badgeClass"
        >
          <span class="h-1.5 w-1.5 rounded-full" :class="STATUS_META[activeTarget.status].dotClass" />
          {{ STATUS_META[activeTarget.status].label }}
        </span>

        <button
          v-if="state"
          type="button"
          data-testid="routing-mode-toggle"
          class="studio-btn-secondary shrink-0 whitespace-nowrap rounded-full px-2.5 py-0.5 text-[11px] font-medium transition"
          @click="toggleRoutingMode"
        >
          {{ state.routingMode === "auto_follow" ? "自动跟随" : "已锁定" }}
        </button>

        <span
          v-if="state?.pttActive"
          data-testid="topbar-ptt-badge"
          class="inline-flex shrink-0 items-center gap-1 rounded-full border border-emerald-500/50 bg-emerald-500/18 px-2 py-0.5 text-[11px] font-semibold text-emerald-700 dark:text-emerald-200 animate-pulse"
        >
          <span class="h-1.5 w-1.5 rounded-full bg-emerald-500" />
          录音中
        </span>
      </div>

      <div v-if="state" class="macos-no-drag flex shrink-0 items-center gap-2">
        <button
          type="button"
          data-testid="transport-quick-toggle"
          class="studio-btn-secondary inline-flex items-center gap-1.5 whitespace-nowrap rounded-full px-2.5 py-0.5 text-[11px] font-medium transition"
          @click="toggleQuickTransport"
        >
          <span
            class="h-2 w-2 rounded-full"
            :class="state.device.connected ? 'bg-emerald-500' : 'bg-zinc-400'"
          />
          {{ state.device.transportMode === "virtual" ? "模拟模式" : state.device.connected ? "AU05 实机" : "未连接" }}
        </button>

        <span
          class="hidden rounded-full border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-2 py-0.5 font-mono text-[10px] text-[var(--text-muted)] md:inline"
          data-testid="bridge-mode"
        >
          {{ studioBridge.mode }}
        </span>
      </div>
    </header>

    <!-- Unmissable Compact Accessibility Permission Banner -->
    <div
      v-if="state && !state.permissions.accessibility"
      data-testid="accessibility-banner"
      class="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b px-4 py-2 text-xs"
      style="background: var(--banner-bg); border-color: var(--banner-border); color: var(--banner-text);"
    >
      <div class="flex min-w-0 items-center gap-2 font-medium">
        <span class="h-2 w-2 shrink-0 rounded-full bg-amber-500" />
        <span class="truncate">需要「辅助功能」权限才能控制 Antigravity / 发送豆包右 Option</span>
      </div>
      <div class="flex shrink-0 items-center gap-2">
        <button
          type="button"
          data-testid="banner-request-accessibility"
          class="whitespace-nowrap rounded-lg bg-amber-500 px-2.5 py-1 text-[11px] font-semibold text-zinc-950 hover:bg-amber-400 transition"
          @click="runUpdate(() => studioBridge.requestAccessibility(), '已请求辅助功能授权')"
        >
          立即授权
        </button>
        <button
          type="button"
          data-testid="banner-open-settings"
          class="whitespace-nowrap rounded-lg border border-amber-500/40 px-2.5 py-1 text-[11px] font-medium hover:bg-amber-500/15 transition"
          @click="studioBridge.openSystemSettings('accessibility')"
        >
          打开系统设置
        </button>
      </div>
    </div>

    <!-- Main Split: Compact Sidebar + Scrollable Content -->
    <div class="flex min-h-0 flex-1">
      <aside class="flex w-48 shrink-0 flex-col justify-between border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-2.5">
        <nav class="space-y-1" aria-label="主导航">
          <button
            v-for="item in navItems"
            :key="item.id"
            type="button"
            :data-testid="item.testId"
            class="flex w-full items-center rounded-xl px-3 py-2 text-left text-xs font-medium transition"
            :class="
              activeTab === item.id
                ? 'bg-[var(--accent-soft)] text-[var(--accent-text)] font-semibold ring-1 ring-[var(--accent-border)]'
                : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            "
            @click="activeTab = item.id"
          >
            {{ item.label }}
          </button>
        </nav>

        <!-- Sidebar Footer: 3-Way Theme Toggle + Compact Status -->
        <div class="space-y-2.5 border-t border-[var(--border-subtle)] pt-3">
          <div class="grid grid-cols-3 gap-0.5 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-0.5">
            <button
              v-for="opt in themeOptions"
              :key="opt.id"
              type="button"
              :data-testid="opt.testId"
              class="rounded-md py-1 text-[10px] font-medium transition"
              :class="
                themeMode === opt.id
                  ? 'bg-[var(--bg-surface)] text-[var(--text-primary)] shadow-sm'
                  : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
              "
              @click="selectTheme(opt.id)"
            >
              {{ opt.label }}
            </button>
          </div>

          <div v-if="state" class="space-y-1 px-1 text-[11px] text-[var(--text-muted)]">
            <div class="flex items-center justify-between">
              <span>AU05</span>
              <span class="font-mono text-[var(--text-secondary)]" data-testid="sidebar-battery">
                {{ sidebarBatteryLabel }}
              </span>
            </div>
            <div class="flex items-center justify-between">
              <span>权限</span>
              <span :class="state.permissions.accessibility ? 'text-emerald-600 dark:text-emerald-400' : 'text-amber-600 dark:text-amber-400'">
                {{ state.permissions.accessibility ? "已就绪" : "待授权" }}
              </span>
            </div>
            <div class="pt-0.5 font-mono text-[10px] text-[var(--text-muted)]" data-testid="sidebar-version">
              v{{ state.appVersion }}
            </div>
          </div>
        </div>
      </aside>

      <!-- Main Viewport -->
      <main class="min-w-0 flex-1 overflow-y-auto p-5">
        <div v-if="!state" class="flex h-full items-center justify-center text-sm text-[var(--text-muted)]">
          正在加载 Vibe Key Studio...
        </div>

        <DeckView
          v-else-if="activeTab === 'deck'"
          :state="state"
          @select-layer="(idx: number) => runUpdate(() => studioBridge.setActiveLayer(idx))"
          @update-layer="(layer: LayerConfig) => runUpdate(() => studioBridge.updateLayer(layer), '键位映射已保存')"
          @trigger-control="(c: ControlIndex, g: GestureKind) => runUpdate(() => studioBridge.triggerControl(c, g))"
          @key-hold="(c: ControlIndex, down: boolean) => runUpdate(() => studioBridge.simulateKeyHold(c, down))"
          @update-ptt="(ptt: PTTConfig) => runUpdate(() => studioBridge.updatePTTConfig(ptt), 'PTT 配置已保存')"
        />

        <TargetsView
          v-else-if="activeTab === 'targets'"
          :state="state"
          @lock-target="(id: string) => runUpdate(() => studioBridge.setActiveTarget(id, true), '已锁定当前控制目标')"
          @focus-target="(id: string) => runUpdate(() => studioBridge.setActiveTarget(id, false), '已聚焦目标应用')"
          @test-action="(id: string, act: ActionID) => runUpdate(() => studioBridge.executeAction(id, act), '已发送测试动作')"
          @save-profile="(p: CustomProfileInput) => runUpdate(() => studioBridge.saveCustomProfile(p), `已保存 ${p.name}`)"
          @delete-profile="(id: string) => runUpdate(() => studioBridge.deleteCustomProfile(id), '已删除自定义应用')"
        />

        <IntegrationsView
          v-else-if="activeTab === 'integrations'"
          :state="state"
          @install-hook="(id: string) => runUpdate(() => studioBridge.installHook(id), 'Hook 配置已更新')"
          @simulate-status="(id: string, s: AgentStatus, d?: string) => runUpdate(() => studioBridge.simulateStatus(id, s, d), `已推送模拟状态: ${STATUS_META[s].label}`)"
          @request-accessibility="() => runUpdate(() => studioBridge.requestAccessibility(), '已请求辅助功能授权')"
          @open-system-settings="(pane) => studioBridge.openSystemSettings(pane)"
        />

        <HardwareView
          v-else-if="activeTab === 'hardware'"
          :state="state"
          @set-transport-mode="(m: TransportMode) => runUpdate(() => studioBridge.setTransportMode(m), '传输模式已切换')"
          @update-settings="(s: HardwareSettings) => runUpdate(() => studioBridge.updateHardwareSettings(s), '硬件参数已应用')"
          @reconnect="() => runUpdate(() => studioBridge.reconnectDevice(), '已重新连接 AU05')"
          @safe-disconnect="() => runUpdate(() => studioBridge.safeDisconnect(), '已安全断开并归还离线预设')"
        />
      </main>
    </div>

    <!-- Subtle Floating Toast -->
    <div
      v-if="toast"
      data-testid="studio-toast"
      class="studio-card pointer-events-none fixed bottom-4 right-4 z-50 rounded-xl px-3.5 py-2 text-xs font-medium text-[var(--text-primary)]"
    >
      {{ toast }}
    </div>
  </div>
</template>
