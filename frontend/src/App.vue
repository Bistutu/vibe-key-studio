<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import AppProfileView from "./components/AppProfileView.vue";
import CustomProfileModal from "./components/CustomProfileModal.vue";
import DeviceStudioView from "./components/DeviceStudioView.vue";
import HomeView from "./components/HomeView.vue";
import RecipesView from "./components/RecipesView.vue";
import SettingsView, { type SettingsSection } from "./components/SettingsView.vue";
import StatsView from "./components/StatsView.vue";
import { studioBridge as bridge } from "./lib/bridge";
import { formatSidebarBattery, shouldApplyRevision } from "./lib/studioHelpers";
import {
  getStatusMeta,
  type CustomProfileInput,
  type SelfCheckReport,
  type StudioState,
  type TargetSummary,
  type ThemeMode,
  type WindowStyle,
} from "./types/studio";

type AppRoute =
  | { kind: "home" }
  | { kind: "recipes" }
  | { kind: "stats" }
  | { kind: "device" }
  | { kind: "app"; appId: string }
  | { kind: "settings"; section: SettingsSection };

const state = ref<StudioState | null>(null);
const loading = ref(true);
const loadError = ref<string | null>(null);
const toast = ref<string | null>(null);
const sidebarCollapsed = ref(false);
const settingsSearch = ref("");

const routeHistory = ref<AppRoute[]>([{ kind: "home" }]);
const historyIndex = ref(0);
const currentRoute = computed<AppRoute>(() => routeHistory.value[historyIndex.value] ?? { kind: "home" });
const isSettingsMode = computed(() => currentRoute.value.kind === "settings");
const lastMainRoute = ref<AppRoute>({ kind: "home" });

const customModalOpen = ref(false);
const editingProfile = ref<TargetSummary | null>(null);
const savingProfile = ref(false);
const profileModalError = ref("");

const selfCheckReport = ref<SelfCheckReport | null>(null);
const runningSelfCheck = ref(false);
const settingsViewRef = ref<InstanceType<typeof SettingsView> | null>(null);

let toastTimer: ReturnType<typeof setTimeout> | null = null;
let unsubscribe: (() => void) | null = null;
let mediaQuery: MediaQueryList | null = null;

function routesEqual(a: AppRoute, b: AppRoute): boolean {
  if (a.kind !== b.kind) return false;
  if (a.kind === "app" && b.kind === "app") return a.appId === b.appId;
  if (a.kind === "settings" && b.kind === "settings") return a.section === b.section;
  return true;
}

function navigateTo(next: AppRoute) {
  if (routesEqual(currentRoute.value, next)) return;
  if (currentRoute.value.kind !== "settings") {
    lastMainRoute.value = currentRoute.value;
  }
  const trimmed = routeHistory.value.slice(0, historyIndex.value + 1);
  trimmed.push(next);
  if (trimmed.length > 40) trimmed.shift();
  routeHistory.value = trimmed;
  historyIndex.value = trimmed.length - 1;
}

const canGoBack = computed(() => historyIndex.value > 0);
const canGoForward = computed(() => historyIndex.value < routeHistory.value.length - 1);

function goBack() {
  if (!canGoBack.value) return;
  historyIndex.value -= 1;
}

function goForward() {
  if (!canGoForward.value) return;
  historyIndex.value += 1;
}

function exitSettings() {
  navigateTo(lastMainRoute.value.kind === "settings" ? { kind: "home" } : lastMainRoute.value);
}

function showToast(msg: string) {
  toast.value = msg;
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    toast.value = null;
  }, 2400);
}

function applyTheme(mode: ThemeMode) {
  const prefersDark = window.matchMedia?.("(prefers-color-scheme: dark)").matches ?? false;
  const resolved = mode === "system" ? (prefersDark ? "dark" : "light") : mode;
  document.documentElement.dataset.theme = resolved;
  try {
    localStorage.setItem("vibe-key-theme", mode);
  } catch {
    // ignore
  }
}

function applyWindowStyle(style?: WindowStyle) {
  const normalized: WindowStyle =
    style === "glass" || style === "translucent" ? style : "solid";
  document.documentElement.dataset.windowStyle = normalized;
  try {
    localStorage.setItem("vibe-key-window-style", normalized);
  } catch {
    // ignore
  }
}

function applyReducedMotion(enabled: boolean) {
  document.documentElement.dataset.reducedMotion = enabled ? "true" : "false";
  try {
    localStorage.setItem("vibe-key-reduced-motion", enabled ? "true" : "false");
  } catch {
    // ignore
  }
}

function commitState(next: StudioState) {
  if (state.value && !shouldApplyRevision(state.value.revision, next.revision)) {
    return;
  }
  state.value = next;
  applyTheme(next.theme);
  applyWindowStyle(next.windowStyle);
  applyReducedMotion(next.reducedMotion);
}

async function runMutation(fn: () => Promise<StudioState>, successToast?: string) {
  try {
    const next = await fn();
    commitState(next);
    if (successToast) showToast(successToast);
  } catch (err) {
    showToast(err instanceof Error ? err.message : "操作失败，请稍后重试");
  }
}

async function loadInitialState() {
  loading.value = true;
  loadError.value = null;
  try {
    const initial = await bridge.getState();
    commitState(initial);
  } catch (err) {
    loadError.value = err instanceof Error ? err.message : "无法连接到 Vibe Key Studio 服务";
  } finally {
    loading.value = false;
  }
}

onMounted(() => {
  loadInitialState();
  unsubscribe = bridge.onStateUpdated((next) => commitState(next));
  mediaQuery = window.matchMedia?.("(prefers-color-scheme: dark)") ?? null;
  mediaQuery?.addEventListener("change", onSystemThemeChange);
});

onUnmounted(() => {
  unsubscribe?.();
  mediaQuery?.removeEventListener("change", onSystemThemeChange);
  if (toastTimer) clearTimeout(toastTimer);
});

function onSystemThemeChange() {
  if (state.value?.theme === "system") {
    applyTheme("system");
  }
}

const activeTarget = computed<TargetSummary | null>(() => {
  if (!state.value) return null;
  return (
    state.value.targets.find((t) => t.id === state.value?.activeTargetId) ??
    state.value.targets[0] ??
    null
  );
});

const selectedAppTarget = computed<TargetSummary | null>(() => {
  if (!state.value || currentRoute.value.kind !== "app") return null;
  return (
    state.value.targets.find((t) => t.id === (currentRoute.value as { kind: "app"; appId: string }).appId) ??
    activeTarget.value
  );
});

const sidebarBattery = computed(() =>
  state.value ? formatSidebarBattery(state.value.device) : ""
);

interface SettingsNavItem {
  id: SettingsSection;
  label: string;
  keywords: string;
}

const settingsNavItems: SettingsNavItem[] = [
  { id: "general", label: "通用", keywords: "外观 主题 深色 浅色 窗口 玻璃 通透 素白 程序坞 浮层 动效" },
  { id: "voice", label: "语音输入", keywords: "豆包 ptt 按住说话 热键 option 聚焦 输入法" },
  { id: "device", label: "设备", keywords: "au05 硬件 蓝牙 接收器 模拟 亮度 指示灯 降噪 待机 休眠" },
  { id: "integrations", label: "AI 集成", keywords: "hook webhook 同步 状态 模拟 antigravity codex claude cursor" },
  { id: "permissions", label: "权限", keywords: "辅助功能 输入监控 自检 诊断 授权 隐私" },
  { id: "data", label: "数据", keywords: "导入 导出 备份 json 配置" },
  { id: "about", label: "关于", keywords: "版本 更新 平台 go" },
];

const filteredSettingsItems = computed(() => {
  const q = settingsSearch.value.trim().toLowerCase();
  if (!q) return settingsNavItems;
  return settingsNavItems.filter(
    (item) => item.label.toLowerCase().includes(q) || item.keywords.toLowerCase().includes(q)
  );
});

watch(filteredSettingsItems, (list) => {
  if (
    currentRoute.value.kind === "settings" &&
    list.length > 0 &&
    !list.some((item) => item.id === (currentRoute.value as { kind: "settings"; section: SettingsSection }).section)
  ) {
    navigateTo({ kind: "settings", section: list[0].id });
  }
});

const breadcrumbText = computed(() => {
  const r = currentRoute.value;
  if (r.kind === "home") return "首页";
  if (r.kind === "recipes") return "场景配方";
  if (r.kind === "stats") return "使用统计";
  if (r.kind === "device") return "设备 › AU05 Vibe Key";
  if (r.kind === "app") return `AI 应用 › ${selectedAppTarget.value?.name ?? r.appId}`;
  const label = settingsNavItems.find((s) => s.id === r.section)?.label ?? "通用";
  return `设置 › ${label}`;
});

/* ---- Handlers ---- */

function openAddCustomModal() {
  editingProfile.value = null;
  profileModalError.value = "";
  customModalOpen.value = true;
}

function openEditCustomModal(target: TargetSummary) {
  editingProfile.value = target;
  profileModalError.value = "";
  customModalOpen.value = true;
}

async function onSaveCustomProfile(profile: CustomProfileInput) {
  savingProfile.value = true;
  profileModalError.value = "";
  try {
    const next = await bridge.saveCustomProfile(profile);
    commitState(next);
    customModalOpen.value = false;
    const saved =
      next.targets.find((t) => t.id === profile.id) ??
      next.targets.find((t) => t.name === profile.name);
    if (saved) {
      navigateTo({ kind: "app", appId: saved.id });
    }
    showToast(`已保存自定义应用「${profile.name}」`);
  } catch (err) {
    profileModalError.value = err instanceof Error ? err.message : "保存自定义应用失败";
  } finally {
    savingProfile.value = false;
  }
}

async function onDeleteCustomProfile(targetId: string) {
  await runMutation(() => bridge.deleteCustomProfile(targetId), "已删除自定义应用");
  if (currentRoute.value.kind === "app" && currentRoute.value.appId === targetId) {
    navigateTo({ kind: "home" });
  }
}

async function onRunSelfCheck() {
  runningSelfCheck.value = true;
  try {
    selfCheckReport.value = await bridge.runSelfCheck();
  } catch (err) {
    showToast(err instanceof Error ? err.message : "自检运行失败");
  } finally {
    runningSelfCheck.value = false;
  }
}

async function onExportConfig() {
  try {
    const raw = await bridge.exportConfig();
    settingsViewRef.value?.setExportedJson(raw);
    try {
      await navigator.clipboard.writeText(raw);
    } catch {
      // ignore
    }
    showToast("配置已导出并复制到剪贴板");
  } catch (err) {
    showToast(err instanceof Error ? err.message : "导出失败");
  }
}

function openQuickSelfCheck() {
  navigateTo({ kind: "settings", section: "permissions" });
  onRunSelfCheck();
}
</script>

<template>
  <div class="meso-shell fixed inset-0 flex overflow-hidden select-none">
    <!-- Left Collapsible Monochrome Sidebar (Proportional 192px..232px) -->
    <aside
      v-if="!sidebarCollapsed"
      data-testid="meso-sidebar"
      class="meso-sidebar-pane flex h-full shrink-0 flex-col overflow-hidden"
    >
      <!-- Top 44px Drag Header (Clears macOS Traffic Lights X:16 Y:16) -->
      <div class="macos-drag flex h-[44px] shrink-0 items-center justify-end gap-1 px-2.5 pl-[74px]">
        <button
          v-if="!isSettingsMode"
          type="button"
          data-testid="sidebar-activity-btn"
          title="查看使用统计与活动记录"
          aria-label="查看活动记录"
          class="macos-no-drag meso-icon-btn"
          @click="navigateTo({ kind: 'stats' })"
        >
          <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path
              d="M8 2.2a3.8 3.8 0 00-3.8 3.8v2.3L3 10.4v.8h10v-.8l-1.2-2.1V6A3.8 3.8 0 008 2.2zM6.6 12.6a1.5 1.5 0 002.8 0"
              stroke="currentColor"
              stroke-width="1.3"
              stroke-linecap="round"
              stroke-linejoin="round"
            />
          </svg>
        </button>

        <button
          type="button"
          data-testid="sidebar-toggle-btn"
          title="折叠侧边栏"
          aria-label="折叠侧边栏"
          class="macos-no-drag meso-icon-btn"
          @click="sidebarCollapsed = true"
        >
          <svg width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <rect x="2" y="2.8" width="12" height="10.4" rx="2.2" stroke="currentColor" stroke-width="1.25" />
            <path d="M5.8 3.2v9.6" stroke="currentColor" stroke-width="1.25" />
          </svg>
        </button>
      </div>

      <!-- SIDEBAR MODE A: Settings Mode (Meso Settings Sidebar) -->
      <template v-if="isSettingsMode">
        <div class="px-2.5 pb-2 space-y-2">
          <button
            type="button"
            data-testid="settings-back-btn"
            class="meso-nav-item"
            @click="exitSettings"
          >
            <svg width="13" height="13" viewBox="0 0 14 14" fill="none" aria-hidden="true">
              <path d="M8.8 3L4.8 7l4 4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
            <span>返回</span>
          </button>

          <!-- Meso Pill Search Bar -->
          <div class="relative">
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
              v-model="settingsSearch"
              data-testid="settings-search-input"
              type="search"
              placeholder="搜索"
              aria-label="搜索设置"
              class="ui-input ui-input-search w-full text-[12px]"
            />
          </div>
        </div>

        <nav class="min-h-0 flex-1 overflow-y-auto px-2.5 py-1 space-y-0.5" aria-label="设置分类">
          <button
            v-for="item in filteredSettingsItems"
            :key="item.id"
            type="button"
            :data-testid="`settings-tab-${item.id}`"
            class="meso-nav-item"
            :class="currentRoute.kind === 'settings' && currentRoute.section === item.id ? 'is-active' : ''"
            @click="navigateTo({ kind: 'settings', section: item.id })"
          >
            <!-- Crisp Meso Two-Slider Settings Glyph -->
            <svg v-if="item.id === 'general'" width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <path d="M2.5 5h3.3M9.8 5h3.7M2.5 11h7.3M13.2 11h.3" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
              <circle cx="7.8" cy="5" r="1.9" stroke="currentColor" stroke-width="1.3" />
              <circle cx="11.5" cy="11" r="1.9" stroke="currentColor" stroke-width="1.3" />
            </svg>
            <svg v-else-if="item.id === 'voice'" width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <rect x="6" y="2.2" width="4" height="7" rx="2" stroke="currentColor" stroke-width="1.3" />
              <path d="M4 7.8a4 4 0 008 0M8 11.8v2M6 13.8h4" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
            </svg>
            <svg v-else-if="item.id === 'device'" width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <rect x="4.5" y="1.8" width="7" height="12.4" rx="2" stroke="currentColor" stroke-width="1.3" />
              <circle cx="8" cy="6" r="1.6" stroke="currentColor" stroke-width="1.2" />
              <path d="M6.6 10h2.8M6.6 12h2.8" stroke="currentColor" stroke-width="1.2" stroke-linecap="round" />
            </svg>
            <svg v-else-if="item.id === 'integrations'" width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <path d="M5.5 10.5L10.5 5.5M6.2 4.5l1.5-1.5a2.5 2.5 0 013.5 3.5L9.7 8M9.8 11.5l-1.5 1.5a2.5 2.5 0 01-3.5-3.5L6.3 8" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
            </svg>
            <svg v-else-if="item.id === 'permissions'" width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <path d="M8 2.2l4.8 1.8v3.7c0 3-2 5.2-4.8 6.1-2.8-.9-4.8-3.1-4.8-6.1V4L8 2.2z" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round" />
            </svg>
            <svg v-else-if="item.id === 'data'" width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <ellipse cx="8" cy="4.2" rx="4.8" ry="1.8" stroke="currentColor" stroke-width="1.3" />
              <path d="M3.2 4.2v7.6c0 1 2.1 1.8 4.8 1.8s4.8-.8 4.8-1.8V4.2M3.2 8c0 1 2.1 1.8 4.8 1.8s4.8-.8 4.8-1.8" stroke="currentColor" stroke-width="1.3" />
            </svg>
            <svg v-else width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <circle cx="8" cy="8" r="5.5" stroke="currentColor" stroke-width="1.3" />
              <path d="M8 7.2v3.6M8 5.1h.01" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
            </svg>
            <span class="truncate">{{ item.label }}</span>
          </button>
        </nav>
      </template>

      <!-- SIDEBAR MODE B: Main Workspace Sidebar (Meso Home Sidebar) -->
      <template v-else>
        <div class="min-h-0 flex-1 overflow-y-auto overscroll-contain px-2.5 pb-2 space-y-4">
          <!-- Primary Navigation -->
          <nav class="space-y-0.5" aria-label="主导航">
            <button
              type="button"
              data-testid="nav-home"
              class="meso-nav-item"
              :class="currentRoute.kind === 'home' ? 'is-active' : ''"
              @click="navigateTo({ kind: 'home' })"
            >
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <path
                  d="M2.6 7.3L8 2.8l5.4 4.5M4.2 6.5v6.2a.8.8 0 00.8.8h6a.8.8 0 00.8-.8V6.5"
                  stroke="currentColor"
                  stroke-width="1.3"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </svg>
              <span>首页</span>
            </button>

            <button
              type="button"
              data-testid="nav-recipes"
              class="meso-nav-item"
              :class="currentRoute.kind === 'recipes' ? 'is-active' : ''"
              @click="navigateTo({ kind: 'recipes' })"
            >
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <path
                  d="M2.5 5.2L8 2.5l5.5 2.7L8 8 2.5 5.2zM2.5 8.3L8 11l5.5-2.7M2.5 11.2L8 13.8l5.5-2.6"
                  stroke="currentColor"
                  stroke-width="1.25"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </svg>
              <span>场景配方</span>
            </button>

            <button
              type="button"
              data-testid="nav-stats"
              class="meso-nav-item"
              :class="currentRoute.kind === 'stats' ? 'is-active' : ''"
              @click="navigateTo({ kind: 'stats' })"
            >
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <path
                  d="M3 13V9.5M6.3 13V6M9.7 13V7.8M13 13V3.5"
                  stroke="currentColor"
                  stroke-width="1.45"
                  stroke-linecap="round"
                />
              </svg>
              <span>使用统计</span>
            </button>
          </nav>

          <!-- Devices Section -->
          <section>
            <div class="mb-1 px-2 text-[11px] font-medium text-[var(--p-text-3)]">设备</div>
            <button
              type="button"
              data-testid="nav-device"
              class="meso-nav-item justify-between"
              :class="currentRoute.kind === 'device' ? 'is-active' : ''"
              @click="navigateTo({ kind: 'device' })"
            >
              <span class="flex min-w-0 items-center gap-2">
                <svg width="13" height="15" viewBox="0 0 14 16" fill="none" class="shrink-0" aria-hidden="true">
                  <rect x="3" y="1" width="8" height="14" rx="2.2" stroke="currentColor" stroke-width="1.25" />
                  <circle cx="7" cy="5.5" r="1.6" stroke="currentColor" stroke-width="1.15" />
                  <path d="M5.4 9.5h3.2M5.4 11.6h3.2" stroke="currentColor" stroke-width="1.15" stroke-linecap="round" />
                </svg>
                <span class="truncate">AU05 Vibe Key</span>
              </span>
              <span
                data-testid="sidebar-battery"
                class="shrink-0 text-[11px] text-[var(--p-text-3)] tabular-nums"
              >
                {{ sidebarBattery }}
              </span>
            </button>
          </section>

          <!-- AI Apps Section (Zero-Surprise In-App Navigation ONLY!) -->
          <section v-if="state">
            <div class="mb-1 flex items-center justify-between px-2">
              <span class="text-[11px] font-medium text-[var(--p-text-3)]">AI 应用</span>
              <button
                type="button"
                data-testid="add-custom-app-btn"
                title="添加自定义 AI 应用"
                aria-label="添加自定义 AI 应用"
                class="ui-pressable flex h-4 w-4 items-center justify-center rounded-[4px] text-[var(--p-text-3)] hover:bg-[var(--p-hover)] hover:text-[var(--p-text)]"
                @click="openAddCustomModal"
              >
                <svg width="11" height="11" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                  <path d="M6 2.2v7.6M2.2 6h7.6" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" />
                </svg>
              </button>
            </div>

            <div class="space-y-0.5">
              <button
                v-for="target in state.targets"
                :key="target.id"
                type="button"
                :data-testid="`sidebar-app-${target.id}`"
                class="meso-nav-item justify-between"
                :class="[
                  currentRoute.kind === 'app' && currentRoute.appId === target.id ? 'is-active' : '',
                  target.enabled === false ? 'opacity-45' : '',
                ]"
                @click="navigateTo({ kind: 'app', appId: target.id })"
              >
                <span class="flex min-w-0 items-center gap-2">
                  <span
                    class="h-[7px] w-[7px] shrink-0 rounded-full"
                    :class="getStatusMeta(target.status).dotClass"
                  />
                  <span class="truncate">{{ target.name }}</span>
                </span>
                <span
                  v-if="target.enabled === false"
                  :data-testid="`sidebar-app-disabled-${target.id}`"
                  class="shrink-0 text-[10px] text-[var(--p-text-3)]"
                >
                  已停用
                </span>
                <svg
                  v-else-if="state.routingMode === 'locked' && state.activeTargetId === target.id"
                  width="11"
                  height="11"
                  viewBox="0 0 12 12"
                  fill="none"
                  class="shrink-0 text-[var(--p-text-3)]"
                  aria-label="已锁定"
                >
                  <rect x="2.5" y="5.5" width="7" height="5" rx="1.2" stroke="currentColor" stroke-width="1.2" />
                  <path d="M4.2 5.5V4a1.8 1.8 0 013.6 0v1.5" stroke="currentColor" stroke-width="1.2" />
                </svg>
              </button>
            </div>
          </section>
        </div>

        <!-- Pinned Meso Brand Footer (Comfortable Bottom Padding) -->
        <div
          class="flex min-h-[50px] shrink-0 items-center justify-between px-3 pt-2 pb-2.5"
          style="border-top: 1px solid var(--p-line-subtle);"
        >
          <div class="flex min-w-0 items-center gap-2">
            <span
              class="flex h-6 w-6 shrink-0 items-center justify-center rounded-[6px]"
              style="background: var(--p-field);"
            >
              <svg width="11" height="16" viewBox="0 0 14 20" fill="none" aria-hidden="true">
                <rect x="2" y="1" width="10" height="18" rx="3" stroke="var(--p-text)" stroke-width="1.4" />
                <circle cx="7" cy="6.8" r="2.2" stroke="var(--p-text)" stroke-width="1.3" />
                <rect x="4.8" y="11" width="4.4" height="1.5" rx="0.5" fill="var(--p-text)" />
                <rect x="4.8" y="13.6" width="4.4" height="1.5" rx="0.5" fill="var(--p-text)" />
                <rect x="4.8" y="16.2" width="4.4" height="1.5" rx="0.5" fill="var(--p-text)" />
              </svg>
            </span>
            <div class="min-w-0 leading-tight">
              <div class="truncate text-[12.5px] font-semibold text-[var(--p-text)]">Vibe Key</div>
              <div
                data-testid="sidebar-version"
                class="font-mono text-[10px] text-[var(--p-text-3)] tabular-nums"
              >
                v{{ state?.appVersion ?? "0.3.0" }}
              </div>
            </div>
          </div>

          <div class="flex shrink-0 items-center gap-0.5">
            <button
              type="button"
              data-testid="open-settings-btn"
              title="设置"
              aria-label="打开设置"
              class="meso-icon-btn"
              @click="navigateTo({ kind: 'settings', section: 'general' })"
            >
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <path d="M2.5 5h3.3M9.8 5h3.7M2.5 11h7.3M13.2 11h.3" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
                <circle cx="7.8" cy="5" r="1.9" stroke="currentColor" stroke-width="1.3" />
                <circle cx="11.5" cy="11" r="1.9" stroke="currentColor" stroke-width="1.3" />
              </svg>
            </button>
            <button
              type="button"
              data-testid="open-selfcheck-btn"
              title="权限与系统自检"
              aria-label="打开系统自检"
              class="meso-icon-btn"
              @click="openQuickSelfCheck"
            >
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <circle cx="8" cy="8" r="5.6" stroke="currentColor" stroke-width="1.25" />
                <path
                  d="M6.4 6.2a1.7 1.7 0 013.2.7c0 1.1-1.6 1.4-1.6 2.4M8 11.4h.01"
                  stroke="currentColor"
                  stroke-width="1.35"
                  stroke-linecap="round"
                />
              </svg>
            </button>
          </div>
        </div>
      </template>
    </aside>

    <!-- Right Floating Rounded Main Sheet (14px radius, 8px inset frame margin) -->
    <section
      class="meso-sheet my-2 mr-2 flex min-w-0 flex-1 flex-col overflow-hidden"
      :class="sidebarCollapsed ? 'ml-2' : 'ml-0'"
      data-testid="meso-main-sheet"
    >
      <!-- Quiet 44px Sheet Header (Native Drag Region + Back/Forward + Breadcrumb) -->
      <header
        class="macos-drag flex h-[44px] shrink-0 items-center justify-between gap-3 px-4"
        :class="sidebarCollapsed ? 'pl-[76px]' : ''"
        style="border-bottom: 1px solid var(--p-line-subtle);"
      >
        <div class="macos-no-drag flex min-w-0 items-center gap-1.5">
          <button
            v-if="sidebarCollapsed"
            type="button"
            data-testid="sidebar-expand-btn"
            title="展开侧边栏"
            aria-label="展开侧边栏"
            class="meso-icon-btn mr-0.5"
            @click="sidebarCollapsed = false"
          >
            <svg width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <rect x="2" y="2.8" width="12" height="10.4" rx="2.2" stroke="currentColor" stroke-width="1.25" />
              <path d="M5.8 3.2v9.6" stroke="currentColor" stroke-width="1.25" />
            </svg>
          </button>

          <button
            type="button"
            data-testid="nav-back"
            aria-label="后退"
            :disabled="!canGoBack"
            class="meso-icon-btn"
            @click="goBack"
          >
            <svg width="13" height="13" viewBox="0 0 14 14" fill="none" aria-hidden="true">
              <path d="M8.8 3L4.8 7l4 4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
          </button>

          <button
            type="button"
            data-testid="nav-forward"
            aria-label="前进"
            :disabled="!canGoForward"
            class="meso-icon-btn"
            @click="goForward"
          >
            <svg width="13" height="13" viewBox="0 0 14 14" fill="none" aria-hidden="true">
              <path d="M5.2 3l4 4-4 4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
          </button>

          <span class="ml-1 flex min-w-0 items-center gap-1.5 text-[var(--p-text-2)]">
            <svg v-if="currentRoute.kind === 'settings'" width="13" height="13" viewBox="0 0 16 16" fill="none" class="shrink-0" aria-hidden="true">
              <path d="M2.5 5h3.3M9.8 5h3.7M2.5 11h7.3M13.2 11h.3" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
              <circle cx="7.8" cy="5" r="1.9" stroke="currentColor" stroke-width="1.3" />
              <circle cx="11.5" cy="11" r="1.9" stroke="currentColor" stroke-width="1.3" />
            </svg>
            <svg v-else-if="currentRoute.kind === 'device'" width="12" height="14" viewBox="0 0 14 16" fill="none" class="shrink-0" aria-hidden="true">
              <rect x="3" y="1" width="8" height="14" rx="2.2" stroke="currentColor" stroke-width="1.25" />
              <circle cx="7" cy="5.5" r="1.6" stroke="currentColor" stroke-width="1.15" />
              <path d="M5.4 9.5h3.2M5.4 11.6h3.2" stroke="currentColor" stroke-width="1.15" stroke-linecap="round" />
            </svg>
            <span
              data-testid="sheet-breadcrumb"
              class="truncate text-[13px] font-medium text-[var(--p-text)]"
            >
              {{ breadcrumbText }}
            </span>
          </span>
        </div>

        <!-- Subtle Right Contextual Pills -->
        <div class="macos-no-drag flex shrink-0 items-center gap-2">
          <span
            v-if="state?.pttActive"
            data-testid="topbar-ptt-badge"
            class="status-pill status-pill-done"
          >
            <span class="h-1.5 w-1.5 rounded-full status-dot-done" />
            正在录音
          </span>

          <button
            v-if="state && !state.permissions.accessibility"
            type="button"
            data-testid="topbar-accessibility-pill"
            class="ui-pressable status-pill status-pill-waiting cursor-pointer"
            @click="navigateTo({ kind: 'settings', section: 'permissions' })"
          >
            <span class="h-1.5 w-1.5 rounded-full status-dot-waiting" />
            辅助功能未授权
          </button>
        </div>
      </header>

      <!-- Main Sheet Content (CSS Container Query Size Context) -->
      <main class="meso-sheet-viewport min-h-0 flex-1 overflow-hidden">
        <!-- Loading -->
        <div v-if="loading && !state" class="flex h-full items-center justify-center text-[12.5px] text-[var(--p-text-2)]">
          正在连接 Vibe Key Studio...
        </div>

        <!-- Error -->
        <div v-else-if="loadError && !state" class="flex h-full flex-col items-center justify-center gap-3 px-6 text-center">
          <div class="text-[13.5px] font-medium text-[var(--p-text)]">{{ loadError }}</div>
          <button type="button" data-testid="retry-load-btn" class="ui-btn-primary" @click="loadInitialState">
            重新连接
          </button>
        </div>

        <!-- Active View -->
        <Transition v-else-if="state" name="view-fade" mode="out-in">
          <HomeView
            v-if="currentRoute.kind === 'home'"
            key="home"
            :state="state"
            :active-target="activeTarget"
            @open-device="navigateTo({ kind: 'device' })"
            @open-app="navigateTo({ kind: 'app', appId: $event })"
            @open-stats="navigateTo({ kind: 'stats' })"
            @select-target="runMutation(() => bridge.setLockedTarget($event))"
            @toggle-auto-follow="
              runMutation(() => bridge.setRoutingMode($event ? 'auto_follow' : 'locked'))
            "
          />

          <DeviceStudioView
            v-else-if="currentRoute.kind === 'device'"
            key="device"
            :state="state"
            :active-target="activeTarget"
            @select-layer="runMutation(() => bridge.setActiveLayer($event))"
            @reset-layer="runMutation(() => bridge.resetLayer($event), '已恢复当前层默认键位')"
            @update-layer="runMutation(() => bridge.updateLayer($event))"
            @update-ptt="runMutation(() => bridge.updatePTTConfig($event))"
            @trigger-control="(c, g) => runMutation(() => bridge.triggerControl(c, g))"
            @simulate-key-hold="(c, d) => runMutation(() => bridge.simulateKeyHold(c, d))"
          />

          <RecipesView
            v-else-if="currentRoute.kind === 'recipes'"
            key="recipes"
            :state="state"
            :active-target="activeTarget"
            @select-layer="runMutation(() => bridge.setActiveLayer($event), '已切换功能层')"
            @open-device="navigateTo({ kind: 'device' })"
          />

          <StatsView
            v-else-if="currentRoute.kind === 'stats'"
            key="stats"
            :state="state"
            @clear-activities="runMutation(() => bridge.clearActivities(), '已清空活动记录')"
          />

          <AppProfileView
            v-else-if="currentRoute.kind === 'app' && selectedAppTarget"
            :key="`app-${selectedAppTarget.id}`"
            :state="state"
            :target="selectedAppTarget"
            @set-target-enabled="
              (tid, en) =>
                runMutation(
                  () => bridge.setTargetEnabled(tid, en),
                  en ? '已开启此应用生效' : '已停用此应用'
                )
            "
            @lock-target="runMutation(() => bridge.setLockedTarget($event), '已锁定 AU05 到此应用')"
            @unlock-target="runMutation(() => bridge.setRoutingMode('auto_follow'), '已恢复自动跟随')"
            @focus-window="runMutation(() => bridge.setActiveTarget($event, false))"
            @execute-action="(tid, aid) => runMutation(() => bridge.executeAction(tid, aid))"
            @set-action-shortcut="
              (tid, aid, keys) =>
                runMutation(
                  () => bridge.setTargetActionShortcut(tid, aid, keys),
                  keys.length > 0 ? '快捷键已保存' : '已恢复默认快捷键'
                )
            "
            @reset-shortcuts="
              (tid) => runMutation(() => bridge.resetTargetShortcuts(tid), '已恢复该应用默认键位')
            "
            @install-hook="runMutation(() => bridge.installHook($event), '已安装实时状态 Hook')"
            @uninstall-hook="runMutation(() => bridge.uninstallHook($event), '已卸载状态 Hook')"
            @edit-custom="openEditCustomModal"
            @delete-custom="onDeleteCustomProfile"
          />

          <SettingsView
            v-else-if="currentRoute.kind === 'settings'"
            ref="settingsViewRef"
            :key="`settings-${currentRoute.section}`"
            :section="currentRoute.section"
            :state="state"
            :self-check-report="selfCheckReport"
            :running-self-check="runningSelfCheck"
            @set-theme="runMutation(() => bridge.setTheme($event))"
            @set-window-style="runMutation(() => bridge.setWindowStyle($event))"
            @set-hide-dock-on-close="runMutation(() => bridge.setHideDockOnClose($event))"
            @set-show-hud="runMutation(() => bridge.setShowHud($event))"
            @set-reduced-motion="runMutation(() => bridge.setReducedMotion($event))"
            @set-auto-follow="
              runMutation(() => bridge.setRoutingMode($event ? 'auto_follow' : 'locked'))
            "
            @update-ptt="runMutation(() => bridge.updatePTTConfig($event))"
            @set-transport-mode="runMutation(() => bridge.setTransportMode($event), '已切换设备连接模式')"
            @update-hardware-settings="
              runMutation(() => bridge.updateHardwareSettings($event), '硬件参数已保存')
            "
            @reconnect-device="runMutation(() => bridge.reconnectDevice(), '已尝试重新连接 AU05')"
            @safe-disconnect="runMutation(() => bridge.safeDisconnect(), '已安全断开设备')"
            @set-target-enabled="
              (tid, en) =>
                runMutation(
                  () => bridge.setTargetEnabled(tid, en),
                  en ? '已开启此应用生效' : '已停用此应用'
                )
            "
            @install-hook="runMutation(() => bridge.installHook($event), 'Hook 已安装')"
            @uninstall-hook="runMutation(() => bridge.uninstallHook($event), 'Hook 已移除')"
            @simulate-status="
              (tid, st, d) => runMutation(() => bridge.simulateStatus(tid, st, d), '已推送模拟状态')
            "
            @request-accessibility="runMutation(() => bridge.requestAccessibility())"
            @open-system-settings="bridge.openSystemSettings($event)"
            @run-self-check="onRunSelfCheck"
            @export-config="onExportConfig"
            @import-config="runMutation(() => bridge.importConfig($event), '配置已导入并生效')"
          />
        </Transition>
      </main>
    </section>

    <!-- Custom AI App Modal -->
    <CustomProfileModal
      :open="customModalOpen"
      :editing="editingProfile"
      :saving="savingProfile"
      :error-message="profileModalError"
      @close="customModalOpen = false"
      @save="onSaveCustomProfile"
    />

    <!-- Bottom-Right Quiet Native Toast -->
    <Transition name="toast-pop">
      <div
        v-if="toast"
        role="status"
        aria-live="polite"
        data-testid="studio-toast"
        class="pointer-events-none fixed right-5 bottom-5 z-50 rounded-[10px] px-3.5 py-2 text-[12px] font-medium"
        style="
          transform-origin: bottom right;
          background: var(--p-elevated);
          color: var(--p-text);
          box-shadow: var(--p-menu-shadow);
        "
      >
        {{ toast }}
      </div>
    </Transition>
  </div>
</template>
