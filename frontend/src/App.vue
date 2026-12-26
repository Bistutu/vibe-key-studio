<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, shallowRef, watch } from "vue";
import AppProfileView from "./components/AppProfileView.vue";
import AppsView from "./components/AppsView.vue";
import CustomProfileModal from "./components/CustomProfileModal.vue";
import DeviceStudioView from "./components/DeviceStudioView.vue";
import HomeView from "./components/HomeView.vue";
import PermissionGuideModal from "./components/PermissionGuideModal.vue";
import PresetTransferModal, { type PresetModalMode } from "./components/PresetTransferModal.vue";
import RecipesView from "./components/RecipesView.vue";
import SettingsView, { type SettingsSection } from "./components/SettingsView.vue";
import StatsView from "./components/StatsView.vue";
import { studioBridge as bridge } from "./lib/bridge";
import {
  describeLayerSwitchHint,
  formatLayerShortName,
  formatSidebarBattery,
  shouldApplyRevision,
} from "./lib/studioHelpers";
import {
  type CustomProfileInput,
  type KeymapPresetInfo,
  type SaveKeymapPresetRequest,
  type SelfCheckReport,
  type StudioState,
  type TargetSummary,
  type ThemeMode,
  type WindowStyle,
} from "./types/studio";

type AppRoute =
  | { kind: "home" }
  | { kind: "device" }
  | { kind: "apps" }
  | { kind: "app"; appId: string }
  | { kind: "recipes" }
  | { kind: "stats" }
  | { kind: "settings"; section: SettingsSection };

// Pillar 5: shallowRef eliminates recursive Vue Proxy wrapping on every state broadcast
const state = shallowRef<StudioState | null>(null);
const loading = ref(true);
const loadError = ref<string | null>(null);
const toast = ref<string | null>(null);
const toastAction = ref<(() => void) | null>(null);
const toastTone = ref<"neutral" | "warn">("neutral");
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

const presetModalOpen = ref(false);
const presetModalMode = ref<PresetModalMode>("save");
const editingPreset = ref<KeymapPresetInfo | null>(null);
const presetModalBusy = ref(false);
const presetModalError = ref("");
const exportedPresetJson = ref("");
const exportedPresetTitle = ref("");
const exportedPresetFileId = ref("preset");

const permissionGuideOpen = ref(false);
const helpMenuOpen = ref(false);
const quickstartOpen = ref(false);
const helpBtnRef = ref<HTMLButtonElement | null>(null);
const helpMenuRef = ref<HTMLDivElement | null>(null);
const helpMenuStyle = ref<Record<string, string>>({});
const selfCheckReport = ref<SelfCheckReport | null>(null);
const runningSelfCheck = ref(false);
const settingsViewRef = ref<InstanceType<typeof SettingsView> | null>(null);

const quickstartRows = computed<{ gesture: string; desc: string }[]>(() => {
  const layers = state.value?.layers ?? [];
  const active = layers[state.value?.activeLayer ?? 0] ?? layers[0] ?? null;
  const switchHint = describeLayerSwitchHint(active);
  const modeNames = layers.map((layer, idx) => formatLayerShortName(layer, idx)).join(" ⇄ ");
  if (switchHint.slot === "key2") {
    return [
      { gesture: "按一次旋钮", desc: "显示 / 切回 AI 应用" },
      { gesture: "按住 K1", desc: "豆包语音按住说话" },
      { gesture: "按 K2", desc: "单击发送 / 双击取消" },
      { gesture: "按 K3", desc: `切换旋钮模式（${modeNames || "滚屏 ⇄ 会话"}）` },
    ];
  }
  return [
    { gesture: "按一次旋钮", desc: "显示 / 切回 AI 应用" },
    { gesture: "按两次旋钮", desc: "切换下一个会话" },
    { gesture: switchHint.label.replace("切模式", ""), desc: `切换 ${modeNames || "助手 / 切换 / 工作区"}` },
    { gesture: "按住 K1", desc: "豆包语音按住说话" },
  ];
});

// 循环切换到下一个旋钮模式/功能层
function cycleActiveLayer() {
  const len = state.value?.layers.length ?? 0;
  if (len <= 1 || !state.value) return;
  const nextIdx = (state.value.activeLayer + 1) % len;
  runMutation(() => bridge.setActiveLayer(nextIdx));
}

let toastTimer: ReturnType<typeof setTimeout> | null = null;
let unsubscribe: (() => void) | null = null;
let mediaQuery: MediaQueryList | null = null;
let activityTrackerReady = false;
let lastSeenActivityId: string | null = null;
let lastHardwareFailureToastAt = 0;

// Diff guards avoid redundant synchronous localStorage & dataset mutations on every broadcast
let lastAppliedThemeMode: ThemeMode | null = null;
let lastAppliedResolvedTheme: "light" | "dark" | null = null;
let lastAppliedWindowStyle: WindowStyle | null = null;
let lastAppliedReducedMotion: boolean | null = null;

// 比较两个应用内路由对象是否指向同一页面
function routesEqual(a: AppRoute, b: AppRoute): boolean {
  if (a.kind !== b.kind) return false;
  if (a.kind === "app" && b.kind === "app") return a.appId === b.appId;
  if (a.kind === "settings" && b.kind === "settings") return a.section === b.section;
  return true;
}

// 压栈切换到新页面并维护前进/后退历史记录
function navigateTo(next: AppRoute) {
  // Step 1: 若目标与当前页相同则直接跳过，进入设置前记住上一个主页路由
  if (routesEqual(currentRoute.value, next)) return;
  if (currentRoute.value.kind !== "settings") {
    lastMainRoute.value = currentRoute.value;
  }

  // Step 2: 截断前进分叉并追加新路由，限制历史栈上限为 40 条
  const trimmed = routeHistory.value.slice(0, historyIndex.value + 1);
  trimmed.push(next);
  if (trimmed.length > 40) trimmed.shift();
  routeHistory.value = trimmed;
  historyIndex.value = trimmed.length - 1;
}

const canGoBack = computed(() => historyIndex.value > 0);
const canGoForward = computed(() => historyIndex.value < routeHistory.value.length - 1);

// 回退到上一个历史页面
function goBack() {
  if (!canGoBack.value) return;
  historyIndex.value -= 1;
}

// 前进到下一个历史页面
function goForward() {
  if (!canGoForward.value) return;
  historyIndex.value += 1;
}

// 从设置模式返回进入前的最后一个主界面路由
function exitSettings() {
  navigateTo(lastMainRoute.value.kind === "settings" ? { kind: "home" } : lastMainRoute.value);
}

// 在右下角显示短暂轻提示，支持可选点击动作与告警色调
function showToast(
  msg: string,
  opts?: { action?: () => void; tone?: "neutral" | "warn"; durationMs?: number }
) {
  // Step 1: 写入提示文本、告警色调与可选点击回调
  toast.value = msg;
  toastAction.value = opts?.action ?? null;
  toastTone.value = opts?.tone ?? "neutral";

  // Step 2: 重置定时关闭器并在超时后清空状态
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    toast.value = null;
    toastAction.value = null;
    toastTone.value = "neutral";
  }, opts?.durationMs ?? 2400);
}

// 响应可点击 Toast 的交互动作并立即收起提示条
function onToastClick() {
  const action = toastAction.value;
  toast.value = null;
  toastAction.value = null;
  toastTone.value = "neutral";
  if (toastTimer) clearTimeout(toastTimer);
  action?.();
}

// 监听最新物理硬件失败事件，在应用可见时按 8 秒冷却弹出醒目可点击提示
function notifyHardwareFailureIfNeeded(next: StudioState) {
  // Step 1: 首次加载仅记录当前最新活动 ID，避免历史失败事件误触发提示
  const latest = next.activities[0];
  if (!activityTrackerReady) {
    activityTrackerReady = true;
    lastSeenActivityId = latest?.id ?? null;
    return;
  }
  if (!latest || latest.id === lastSeenActivityId) return;
  lastSeenActivityId = latest.id;

  // Step 2: 仅针对前台可见状态下的实体硬件失败记录执行 8 秒限频提示
  if (latest.source !== "hardware" || latest.ok) return;
  if (typeof document !== "undefined" && document.hidden) return;
  const now = Date.now();
  if (now - lastHardwareFailureToastAt < 8000) return;
  lastHardwareFailureToastAt = now;

  // Step 3: 缺失辅助功能权限时提供一键打开权限引导弹窗的快捷入口
  if (!next.permissions.accessibility) {
    showToast("未授予辅助功能权限，按键暂无法生效 · 前往开启 ›", {
      tone: "warn",
      durationMs: 4800,
      action: () => {
        permissionGuideOpen.value = true;
      },
    });
    return;
  }

  const concise = latest.message?.trim() || `${latest.targetName || "按键"}暂未生效`;
  showToast(concise, { tone: "warn", durationMs: 3600 });
}

// 差量同步浅色/深色/跟随系统主题到根节点与 localStorage
function applyTheme(mode: ThemeMode, force = false) {
  // Step 1: 解析系统偏好并跳过无变化的重复 DOM 与存储写入
  const prefersDark = window.matchMedia?.("(prefers-color-scheme: dark)").matches ?? false;
  const resolved: "light" | "dark" = mode === "system" ? (prefersDark ? "dark" : "light") : mode;
  if (!force && lastAppliedThemeMode === mode && lastAppliedResolvedTheme === resolved) {
    return;
  }

  // Step 2: 写入 data-theme 属性并持久化用于首帧防闪烁水合
  lastAppliedThemeMode = mode;
  lastAppliedResolvedTheme = resolved;
  document.documentElement.dataset.theme = resolved;
  try {
    localStorage.setItem("keymote-theme", mode);
  } catch {
    // 忽略沙盒环境存储限制
  }
}

// 差量同步素白/玻璃/通透窗口材质样式到根节点
function applyWindowStyle(style?: WindowStyle) {
  // Step 1: 规范窗口材质枚举并跳过无变化更新
  const normalized: WindowStyle =
    style === "glass" || style === "translucent" ? style : "solid";
  if (lastAppliedWindowStyle === normalized) return;

  // Step 2: 更新 data-window-style 并持久化偏好
  lastAppliedWindowStyle = normalized;
  document.documentElement.dataset.windowStyle = normalized;
  try {
    localStorage.setItem("keymote-window-style", normalized);
  } catch {
    // 忽略沙盒环境存储限制
  }
}

// 差量同步减少动效开关到根节点与本地缓存
function applyReducedMotion(enabled: boolean) {
  if (lastAppliedReducedMotion === enabled) return;
  lastAppliedReducedMotion = enabled;
  document.documentElement.dataset.reducedMotion = enabled ? "true" : "false";
  try {
    localStorage.setItem("keymote-reduced-motion", enabled ? "true" : "false");
  } catch {
    // 忽略沙盒环境存储限制
  }
}

// 按修订号单调提交新状态快照并差量刷新视觉属性与硬件失败提示
function commitState(next: StudioState) {
  // Step 1: 过滤乱序或陈旧修订号，写入最新浅层快照
  if (state.value && !shouldApplyRevision(state.value.revision, next.revision)) {
    return;
  }
  state.value = next;

  // Step 2: 差量同步视觉属性并检查最新物理硬件失败提醒
  applyTheme(next.theme);
  applyWindowStyle(next.windowStyle);
  applyReducedMotion(next.reducedMotion);
  notifyHardwareFailureIfNeeded(next);
}

// 执行后端状态变更调用并统一处理成功提示与异常文案
async function runMutation(fn: () => Promise<StudioState>, successToast?: string) {
  try {
    const next = await fn();
    commitState(next);
    if (successToast) showToast(successToast);
  } catch (err) {
    showToast(err instanceof Error ? err.message : "操作失败，请稍后重试");
  }
}

// 静默拉取最新状态快照（用于权限引导面板低频检测）
async function refreshStateQuietly() {
  try {
    const next = await bridge.getState();
    commitState(next);
  } catch {
    // 忽略瞬时轮询失败
  }
}

// 启动时初始化拉取后端状态并处理加载态与错误提示
async function loadInitialState() {
  // Step 1: 重置加载态并发起初始快照请求
  loading.value = true;
  loadError.value = null;
  try {
    const initial = await bridge.getState();
    commitState(initial);
  } catch (err) {
    loadError.value = err instanceof Error ? err.message : "无法连接到 Keymote 服务";
  } finally {
    // Step 2: 结束加载遮罩
    loading.value = false;
  }
}

onMounted(() => {
  loadInitialState();
  unsubscribe = bridge.onStateUpdated((next) => commitState(next));
  mediaQuery = window.matchMedia?.("(prefers-color-scheme: dark)") ?? null;
  mediaQuery?.addEventListener("change", onSystemThemeChange);
  document.addEventListener("keydown", onHelpDocumentKeydown, true);
  document.addEventListener("pointerdown", onHelpDocumentPointerDown, true);
  window.addEventListener("resize", onHelpWindowResize);
});

onUnmounted(() => {
  unsubscribe?.();
  mediaQuery?.removeEventListener("change", onSystemThemeChange);
  document.removeEventListener("keydown", onHelpDocumentKeydown, true);
  document.removeEventListener("pointerdown", onHelpDocumentPointerDown, true);
  window.removeEventListener("resize", onHelpWindowResize);
  if (toastTimer) clearTimeout(toastTimer);
});

// 监听系统深浅色切换事件并在“自动”模式下强制刷新主题
function onSystemThemeChange() {
  if (state.value?.theme === "system") {
    applyTheme("system", true);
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

const enabledAppsCountText = computed(() => {
  if (!state.value) return "";
  const enabled = state.value.targets.filter((t) => t.enabled !== false).length;
  return `${enabled}/${state.value.targets.length}`;
});

interface SettingsNavItem {
  id: SettingsSection;
  label: string;
  keywords: string;
}

const settingsNavItems: SettingsNavItem[] = [
  { id: "general", label: "通用", keywords: "外观 主题 深色 浅色 窗口 玻璃 通透 素白 程序坞 浮层 动效 全局 前景 跳转" },
  { id: "voice", label: "语音输入", keywords: "豆包 ptt 按住说话 热键 option 聚焦 输入法" },
  { id: "device", label: "设备", keywords: "au05 硬件 蓝牙 接收器 模拟 亮度 指示灯 降噪 待机 休眠 手势 滚轮 workbuddy" },
  { id: "integrations", label: "AI 集成", keywords: "hook webhook 同步 状态 模拟 antigravity codex workbuddy claude cursor" },
  { id: "permissions", label: "权限", keywords: "辅助功能 输入监控 自检 诊断 授权 隐私 重装" },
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
  if (r.kind === "device") return "按键与旋钮 › AU05 Vibe Key";
  if (r.kind === "apps") return "AI 应用";
  if (r.kind === "app") return `AI 应用 › ${selectedAppTarget.value?.name ?? r.appId}`;
  if (r.kind === "recipes") return "场景配方";
  if (r.kind === "stats") return "使用统计";
  const label = settingsNavItems.find((s) => s.id === r.section)?.label ?? "通用";
  return `设置 › ${label}`;
});

/* ---- Handlers ---- */

// 打开新建自定义 AI 应用弹窗
function openAddCustomModal() {
  editingProfile.value = null;
  profileModalError.value = "";
  customModalOpen.value = true;
}

// 打开编辑已有自定义 AI 应用弹窗
function openEditCustomModal(target: TargetSummary) {
  editingProfile.value = target;
  profileModalError.value = "";
  customModalOpen.value = true;
}

// 保存自定义 AI 应用配置并自动跳转到该应用详情页
async function onSaveCustomProfile(profile: CustomProfileInput) {
  // Step 1: 提交配置到后端并刷新状态快照
  savingProfile.value = true;
  profileModalError.value = "";
  try {
    const next = await bridge.saveCustomProfile(profile);
    commitState(next);
    customModalOpen.value = false;

    // Step 2: 定位保存后的应用并导航至其详情页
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

// 删除自定义 AI 应用配置并在当前页失效时返回应用列表
async function onDeleteCustomProfile(targetId: string) {
  await runMutation(() => bridge.deleteCustomProfile(targetId), "已删除自定义应用");
  if (currentRoute.value.kind === "app" && currentRoute.value.appId === targetId) {
    navigateTo({ kind: "apps" });
  }
}

// 打开保存/重命名自定义键位方案弹窗
function openSavePresetModal(editing: KeymapPresetInfo | null = null) {
  editingPreset.value = editing;
  presetModalMode.value = "save";
  presetModalError.value = "";
  presetModalOpen.value = true;
}

// 打开导入外部键位方案弹窗
function openImportPresetModal() {
  editingPreset.value = null;
  presetModalMode.value = "import";
  presetModalError.value = "";
  presetModalOpen.value = true;
}

// 拉取指定键位方案的 JSON 文本并打开导出分享弹窗
async function onExportPreset(presetId: string, title: string) {
  // Step 1: 向后端请求格式化方案 JSON 并展示导出弹窗
  try {
    const raw = await bridge.exportKeymapPreset(presetId);
    exportedPresetJson.value = raw;
    exportedPresetTitle.value = title;
    exportedPresetFileId.value = presetId;
    presetModalMode.value = "export";
    presetModalError.value = "";
    presetModalOpen.value = true;
  } catch (err) {
    showToast(err instanceof Error ? err.message : "导出键位方案失败");
  }
}

// 保存或更新用户自定义键位方案并关闭弹窗
async function onSaveCustomPreset(req: SaveKeymapPresetRequest) {
  // Step 1: 提交保存请求、更新快照并反馈结果提示
  presetModalBusy.value = true;
  presetModalError.value = "";
  try {
    const next = await bridge.saveCustomKeymapPreset(req);
    commitState(next);
    presetModalOpen.value = false;
    showToast(`已保存键位方案「${req.name}」`);
  } catch (err) {
    presetModalError.value = err instanceof Error ? err.message : "保存键位方案失败";
  } finally {
    presetModalBusy.value = false;
  }
}

// 解析并导入外部键位方案 JSON，按需立即启用
async function onImportCustomPreset(rawJson: string, applyNow: boolean) {
  // Step 1: 提交 JSON 导入请求并处理错误回显或成功提示
  presetModalBusy.value = true;
  presetModalError.value = "";
  try {
    const next = await bridge.importKeymapPreset(rawJson, applyNow);
    commitState(next);
    presetModalOpen.value = false;
    showToast(applyNow ? "键位方案已导入并启用" : "键位方案已导入");
  } catch (err) {
    presetModalError.value = err instanceof Error ? err.message : "导入键位方案失败";
  } finally {
    presetModalBusy.value = false;
  }
}

// 删除用户自定义键位方案
async function onDeleteCustomPreset(presetId: string) {
  await runMutation(() => bridge.deleteCustomKeymapPreset(presetId), "已删除自定义方案");
}

// 触发后端系统一键自检并更新诊断报告
async function onRunSelfCheck() {
  // Step 1: 标记自检中并等待后端返回延迟与健康检查结果
  runningSelfCheck.value = true;
  try {
    selfCheckReport.value = await bridge.runSelfCheck();
  } catch (err) {
    showToast(err instanceof Error ? err.message : "自检运行失败");
  } finally {
    // Step 2: 恢复按钮状态
    runningSelfCheck.value = false;
  }
}

// 导出便携 JSON 配置包并尝试同步复制到剪贴板
async function onExportConfig() {
  // Step 1: 拉取配置 JSON 并回填到数据页文本框
  try {
    const raw = await bridge.exportConfig();
    settingsViewRef.value?.setExportedJson(raw);

    // Step 2: 尝试写入剪贴板并提示导出成功
    try {
      await navigator.clipboard.writeText(raw);
    } catch {
      // 无头环境下忽略剪贴板权限错误
    }
    showToast("配置已导出并复制到剪贴板");
  } catch (err) {
    showToast(err instanceof Error ? err.message : "导出失败");
  }
}

// 计算左下角帮助浮层菜单位于「?」按钮上方的固定坐标
function updateHelpMenuPosition() {
  // Step 1: 读取触发按钮位置并限定浮层宽度与左右边距
  const btn = helpBtnRef.value;
  if (!btn) return;
  const rect = btn.getBoundingClientRect();
  const width = 180;
  const left = Math.max(8, Math.min(Math.round(rect.right - width), window.innerWidth - width - 8));
  const bottom = Math.max(8, Math.round(window.innerHeight - rect.top + 6));

  // Step 2: 写入固定定位样式使菜单紧贴按钮正上方展开
  helpMenuStyle.value = {
    position: "fixed",
    left: `${left}px`,
    bottom: `${bottom}px`,
    width: `${width}px`,
  };
}

// 关闭帮助浮层菜单并按需将焦点交回触发按钮
function closeHelpMenu(restoreFocus = false) {
  if (!helpMenuOpen.value) return;
  helpMenuOpen.value = false;
  if (restoreFocus) {
    helpBtnRef.value?.focus();
  }
}

// 切换左下角帮助浮层菜单的展开与收起状态
async function toggleHelpMenu() {
  // Step 1: 已展开时直接收起
  if (helpMenuOpen.value) {
    closeHelpMenu(false);
    return;
  }

  // Step 2: 展开并在下一帧二次校准浮层位置
  updateHelpMenuPosition();
  helpMenuOpen.value = true;
  await nextTick();
  updateHelpMenuPosition();
}

// 从帮助菜单打开极简快速上手弹窗
function openQuickstartModal() {
  closeHelpMenu(false);
  quickstartOpen.value = true;
}

// 从帮助菜单直接打开系统权限引导弹窗
function openHelpPermissionGuide() {
  closeHelpMenu(false);
  permissionGuideOpen.value = true;
}

// 从帮助菜单跳转到「设置 › 关于」页面
function openHelpAbout() {
  closeHelpMenu(false);
  navigateTo({ kind: "settings", section: "about" });
}

// 捕获阶段拦截 Escape 键以关闭帮助浮层或快速上手弹窗
function onHelpDocumentKeydown(ev: KeyboardEvent) {
  // Step 1: 优先关闭帮助浮层，其次关闭快速上手弹窗
  if (ev.key !== "Escape") return;
  if (helpMenuOpen.value) {
    ev.preventDefault();
    ev.stopPropagation();
    closeHelpMenu(true);
    return;
  }
  if (quickstartOpen.value) {
    ev.preventDefault();
    ev.stopPropagation();
    quickstartOpen.value = false;
  }
}

// 点击帮助按钮与浮层菜单外部时自动收起帮助浮层
function onHelpDocumentPointerDown(ev: PointerEvent) {
  if (!helpMenuOpen.value) return;
  const target = ev.target as Node | null;
  if (!target) return;
  if (helpBtnRef.value?.contains(target) || helpMenuRef.value?.contains(target)) return;
  closeHelpMenu(false);
}

// 窗口尺寸变化时自动关闭帮助浮层
function onHelpWindowResize() {
  closeHelpMenu(false);
}
</script>

<template>
  <div class="meso-shell fixed inset-0 flex overflow-hidden select-none">
    <!-- Left Collapsible Monochrome Sidebar (Airy 5-Item Meso IA) -->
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

      <!-- SIDEBAR MODE A: Settings Mode -->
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
              class="ui-input ui-input-search w-full text-[13px]"
            />
          </div>
        </div>

        <nav class="min-h-0 flex-1 overflow-y-auto px-2.5 py-1 space-y-0.5" aria-label="设置分类">
          <button
            v-for="item in filteredSettingsItems"
            :key="item.id"
            type="button"
            :data-testid="`settings-tab-${item.id}`"
            class="meso-nav-item justify-between"
            :class="currentRoute.kind === 'settings' && currentRoute.section === item.id ? 'is-active' : ''"
            @click="navigateTo({ kind: 'settings', section: item.id })"
          >
            <span class="flex min-w-0 items-center gap-2">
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
            </span>
            <span
              v-if="item.id === 'permissions' && state && !state.permissions.accessibility"
              class="h-1.5 w-1.5 shrink-0 rounded-full"
              style="background: var(--p-red);"
            />
          </button>
        </nav>
      </template>

      <!-- SIDEBAR MODE B: Airy 5-Item Main Workspace Sidebar -->
      <template v-else>
        <div class="flex min-h-0 flex-1 flex-col overflow-y-auto overscroll-contain px-2.5 pb-2">
          <!-- 5 Clean Primary Navigation Items -->
          <nav class="space-y-1 pt-0.5" aria-label="主导航">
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
                <span class="truncate">按键与旋钮</span>
              </span>
              <span
                data-testid="sidebar-battery"
                class="shrink-0 text-[12.5px] text-[var(--p-text-3)] tabular-nums"
              >
                {{ sidebarBattery }}
              </span>
            </button>

            <button
              type="button"
              data-testid="nav-apps"
              class="meso-nav-item justify-between"
              :class="currentRoute.kind === 'apps' || currentRoute.kind === 'app' ? 'is-active' : ''"
              @click="navigateTo({ kind: 'apps' })"
            >
              <span class="flex min-w-0 items-center gap-2">
                <svg width="14" height="14" viewBox="0 0 16 16" fill="none" class="shrink-0" aria-hidden="true">
                  <rect x="2.2" y="2.2" width="4.8" height="4.8" rx="1.2" stroke="currentColor" stroke-width="1.25" />
                  <rect x="9" y="2.2" width="4.8" height="4.8" rx="1.2" stroke="currentColor" stroke-width="1.25" />
                  <rect x="2.2" y="9" width="4.8" height="4.8" rx="1.2" stroke="currentColor" stroke-width="1.25" />
                  <rect x="9" y="9" width="4.8" height="4.8" rx="1.2" stroke="currentColor" stroke-width="1.25" />
                </svg>
                <span class="truncate">AI 应用</span>
              </span>
              <span
                v-if="enabledAppsCountText"
                data-testid="sidebar-apps-count"
                class="shrink-0 text-[12.5px] text-[var(--p-text-3)] tabular-nums"
              >
                {{ enabledAppsCountText }}
              </span>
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
        </div>

        <!-- Pinned Meso Brand Footer -->
        <div
          class="flex min-h-[50px] shrink-0 items-center justify-between px-3 pt-2 pb-2.5"
          style="border-top: 1px solid var(--p-line-subtle);"
        >
          <div class="flex min-w-0 items-center gap-2">
            <span class="flex h-6 w-6 shrink-0 items-center justify-center rounded-[6px] overflow-hidden">
              <svg width="24" height="24" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                <defs>
                  <linearGradient id="vk-brand-bg" x1="2" y1="1" x2="22" y2="23" gradientUnits="userSpaceOnUse">
                    <stop offset="0%" stop-color="#FFE066" />
                    <stop offset="100%" stop-color="#FFAE34" />
                  </linearGradient>
                </defs>
                <rect width="24" height="24" rx="6" fill="url(#vk-brand-bg)" />
                <circle cx="12" cy="12" r="8.6" fill="#E39A24" fill-opacity="0.34" />
                <circle cx="12" cy="12" r="7.5" fill="#FFFDF7" />
                <circle cx="12" cy="6.6" r="0.85" fill="#FF8C1A" />
                <rect x="7.4" y="10.9" width="1.25" height="3.2" rx="0.625" fill="#222933" />
                <rect x="9.45" y="9.8" width="1.25" height="5.4" rx="0.625" fill="#222933" />
                <rect x="11.35" y="8.6" width="1.3" height="7.8" rx="0.65" fill="#FF7A00" />
                <rect x="13.3" y="9.8" width="1.25" height="5.4" rx="0.625" fill="#222933" />
                <rect x="15.35" y="10.9" width="1.25" height="3.2" rx="0.625" fill="#222933" />
              </svg>
            </span>
            <div class="min-w-0 leading-tight">
              <div class="truncate text-[14px] font-semibold text-[var(--p-text)]">Keymote</div>
              <div
                data-testid="sidebar-version"
                class="font-mono text-[11px] text-[var(--p-text-3)] tabular-nums"
              >
                v{{ state?.appVersion ?? "0.5.3" }}
              </div>
            </div>
          </div>

          <div class="flex shrink-0 items-center gap-0.5">
            <button
              type="button"
              data-testid="open-settings-btn"
              title="设置"
              aria-label="打开设置"
              class="meso-icon-btn relative"
              @click="navigateTo({ kind: 'settings', section: 'general' })"
            >
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <path d="M2.5 5h3.3M9.8 5h3.7M2.5 11h7.3M13.2 11h.3" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
                <circle cx="7.8" cy="5" r="1.9" stroke="currentColor" stroke-width="1.3" />
                <circle cx="11.5" cy="11" r="1.9" stroke="currentColor" stroke-width="1.3" />
              </svg>
              <span
                v-if="state && !state.permissions.accessibility"
                class="pointer-events-none absolute top-0.5 right-0.5 flex"
                style="transform: scale(0.85);"
              >
                <span class="amber-beacon" aria-hidden="true" />
              </span>
            </button>
            <button
              ref="helpBtnRef"
              type="button"
              data-testid="open-selfcheck-btn"
              title="帮助"
              aria-label="帮助"
              aria-haspopup="menu"
              :aria-expanded="helpMenuOpen"
              class="meso-icon-btn"
              @click.stop="toggleHelpMenu"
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
              class="truncate text-[14px] font-medium text-[var(--p-text)]"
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
            class="status-pill status-pill-done h-[24px] px-2.5 text-[13px]"
          >
            <span class="h-1.5 w-1.5 rounded-full status-dot-done" />
            正在录音
          </span>

          <button
            v-if="state && !state.permissions.accessibility"
            type="button"
            data-testid="topbar-accessibility-pill"
            class="ui-pressable status-pill status-pill-blocked h-[24px] px-2.5 text-[13px] cursor-pointer"
            style="box-shadow: 0 0 0 0.5px rgba(220, 68, 55, 0.28);"
            @click="permissionGuideOpen = true"
          >
            <span class="amber-beacon" aria-hidden="true" />
            <span>辅助功能未授权</span>
            <svg width="10" height="10" viewBox="0 0 14 14" fill="none" class="opacity-70" aria-hidden="true">
              <path d="M5.2 3l4 4-4 4" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
          </button>
        </div>
      </header>

      <!-- Main Sheet Content (CSS Container Query Size Context) -->
      <main class="meso-sheet-viewport min-h-0 flex-1 overflow-hidden">
        <!-- Loading -->
        <div v-if="loading && !state" class="flex h-full items-center justify-center text-[13.5px] text-[var(--p-text-2)]">
          正在连接 Keymote...
        </div>

        <!-- Error -->
        <div v-else-if="loadError && !state" class="flex h-full flex-col items-center justify-center gap-3 px-6 text-center">
          <div class="text-[14.5px] font-medium text-[var(--p-text)]">{{ loadError }}</div>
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
            @open-apps="navigateTo({ kind: 'apps' })"
            @open-stats="navigateTo({ kind: 'stats' })"
            @cycle-layer="cycleActiveLayer"
            @select-auto-mode="runMutation(() => bridge.setRoutingMode('auto_follow'))"
            @select-locked-target="runMutation(() => bridge.setLockedTarget($event))"
          />

          <DeviceStudioView
            v-else-if="currentRoute.kind === 'device'"
            key="device"
            :state="state"
            :active-target="activeTarget"
            @select-layer="runMutation(() => bridge.setActiveLayer($event))"
            @apply-preset="runMutation(() => bridge.applyKeymapPreset($event), '已切换键位预设方案')"
            @open-save-preset="openSavePresetModal(null)"
            @reset-layer="runMutation(() => bridge.resetLayer($event), '已恢复当前层默认键位')"
            @update-layer="runMutation(() => bridge.updateLayer($event))"
            @update-ptt="runMutation(() => bridge.updatePTTConfig($event))"
            @trigger-control="(c, g) => runMutation(() => bridge.triggerControl(c, g))"
            @simulate-key-hold="(c, d) => runMutation(() => bridge.simulateKeyHold(c, d))"
          />

          <AppsView
            v-else-if="currentRoute.kind === 'apps'"
            key="apps"
            :state="state"
            @open-app="navigateTo({ kind: 'app', appId: $event })"
            @set-target-enabled="
              (tid, en) =>
                runMutation(
                  () => bridge.setTargetEnabled(tid, en),
                  en ? '已开启此应用生效' : '已停用此应用'
                )
            "
            @open-add-custom="openAddCustomModal"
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

          <RecipesView
            v-else-if="currentRoute.kind === 'recipes'"
            key="recipes"
            :state="state"
            :active-target="activeTarget"
            @select-layer="runMutation(() => bridge.setActiveLayer($event), '已切换功能层')"
            @apply-preset="runMutation(() => bridge.applyKeymapPreset($event), '已切换键位预设方案')"
            @open-save-preset="openSavePresetModal($event)"
            @open-import-preset="openImportPresetModal"
            @export-preset="(id, title) => onExportPreset(id, title)"
            @delete-preset="onDeleteCustomPreset"
            @open-device="navigateTo({ kind: 'device' })"
          />

          <StatsView
            v-else-if="currentRoute.kind === 'stats'"
            key="stats"
            :state="state"
            @clear-activities="runMutation(() => bridge.clearActivities(), '已清空活动记录')"
            @reset-stats="runMutation(() => bridge.resetUsageStats(), '已重置使用统计')"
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
            @set-auto-jump-on-key="runMutation(() => bridge.setAutoJumpOnKey($event))"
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
            @refresh-state="refreshStateQuietly"
            @run-self-check="onRunSelfCheck"
            @export-config="onExportConfig"
            @import-config="runMutation(() => bridge.importConfig($event), '配置已导入并生效')"
          />
        </Transition>
      </main>
    </section>

    <!-- Interactive Animated macOS Accessibility Permission Guide Modal -->
    <PermissionGuideModal
      v-if="state"
      :open="permissionGuideOpen"
      :state="state"
      @close="permissionGuideOpen = false"
      @request-accessibility="runMutation(() => bridge.requestAccessibility())"
      @open-system-settings="bridge.openSystemSettings($event)"
      @refresh-state="refreshStateQuietly"
    />

    <!-- Custom AI App Modal -->
    <CustomProfileModal
      :open="customModalOpen"
      :editing="editingProfile"
      :saving="savingProfile"
      :error-message="profileModalError"
      @close="customModalOpen = false"
      @save="onSaveCustomProfile"
    />

    <!-- Keymap Preset Save / Export / Import Sheet -->
    <PresetTransferModal
      :open="presetModalOpen"
      :mode="presetModalMode"
      :editing-preset="editingPreset"
      :layer-count="state?.layers.length ?? 3"
      :export-json="exportedPresetJson"
      :export-title="exportedPresetTitle"
      :export-file-id="exportedPresetFileId"
      :busy="presetModalBusy"
      :error-message="presetModalError"
      @close="presetModalOpen = false"
      @save="onSaveCustomPreset"
      @import="onImportCustomPreset"
    />

    <!-- Bottom-Left Concentric Meso Help Popover (10px = 6px + 4px) -->
    <Teleport to="body">
      <Transition name="popover-fade">
        <div
          v-if="helpMenuOpen"
          ref="helpMenuRef"
          role="menu"
          aria-label="帮助"
          data-side="top"
          data-testid="help-menu-popover"
          class="meso-popover-menu"
          :style="helpMenuStyle"
        >
          <button
            type="button"
            role="menuitem"
            data-testid="help-quickstart-btn"
            class="meso-popover-item"
            @click="openQuickstartModal"
          >
            <span>快速上手</span>
          </button>

          <button
            type="button"
            role="menuitem"
            data-testid="help-permissions-btn"
            class="meso-popover-item"
            @click="openHelpPermissionGuide"
          >
            <span>权限引导</span>
            <span
              v-if="state && !state.permissions.accessibility"
              class="h-1.5 w-1.5 shrink-0 rounded-full"
              style="background: var(--p-red);"
            />
          </button>

          <div class="my-1 border-t border-[var(--p-line-subtle)]" />

          <a
            href="https://github.com/Bistutu/keymote"
            target="_blank"
            rel="noopener noreferrer"
            role="menuitem"
            data-testid="help-github-link"
            class="meso-popover-item"
            @click="closeHelpMenu(false)"
          >
            <span>GitHub 仓库</span>
            <svg width="11" height="11" viewBox="0 0 14 14" fill="none" class="shrink-0 opacity-60" aria-hidden="true">
              <path
                d="M5 3h6v6M11 3L4 10"
                stroke="currentColor"
                stroke-width="1.4"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </a>

          <button
            type="button"
            role="menuitem"
            data-testid="help-about-btn"
            class="meso-popover-item"
            @click="openHelpAbout"
          >
            <span>关于 Keymote</span>
          </button>
        </div>
      </Transition>
    </Teleport>

    <!-- Minimalist 380px Quickstart Gestures Modal -->
    <Teleport to="body">
      <Transition name="modal-fade">
        <div
          v-if="quickstartOpen"
          class="fixed inset-0 z-50 flex items-center justify-center p-4"
          style="background: var(--p-scrim);"
          data-testid="quickstart-modal"
          @click.self="quickstartOpen = false"
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-labelledby="quickstart-modal-title"
            class="modal-panel w-full max-w-[380px] rounded-[14px] bg-[var(--p-elevated)] p-5"
            style="box-shadow: var(--p-dialog-shadow);"
          >
            <div class="mb-4">
              <h3
                id="quickstart-modal-title"
                class="text-[16px] font-semibold tracking-[-0.015em] text-[var(--p-text)]"
              >
                快速上手
              </h3>
              <p class="mt-1 text-[12.5px] text-[var(--p-text-2)]">
                AU05 默认核心手势
              </p>
            </div>

            <div class="meso-group">
              <div
                v-for="row in quickstartRows"
                :key="row.gesture"
                class="meso-row-compact"
              >
                <span class="meso-row-title">{{ row.gesture }}</span>
                <span class="text-[13px] text-[var(--p-text-2)]">{{ row.desc }}</span>
              </div>
            </div>

            <div class="mt-4 flex justify-end">
              <button
                type="button"
                data-testid="quickstart-close-btn"
                class="ui-btn-primary"
                @click="quickstartOpen = false"
              >
                知道了
              </button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>

    <!-- Bottom-Right Quiet Native Toast (Clickable when action is attached) -->
    <Transition name="toast-pop">
      <button
        v-if="toast && toastAction"
        type="button"
        role="status"
        aria-live="polite"
        data-testid="studio-toast"
        class="ui-pressable pointer-events-auto fixed right-5 bottom-5 z-50 flex items-center gap-2 rounded-[10px] px-3.5 py-2 text-[13px] font-medium cursor-pointer"
        style="
          transform-origin: bottom right;
          background: var(--p-elevated);
          color: var(--p-text);
          box-shadow: var(--p-menu-shadow);
        "
        @click="onToastClick"
      >
        <span
          v-if="toastTone === 'warn'"
          class="h-1.5 w-1.5 shrink-0 rounded-full"
          style="background: var(--p-red);"
        />
        <span>{{ toast }}</span>
      </button>
      <div
        v-else-if="toast"
        role="status"
        aria-live="polite"
        data-testid="studio-toast"
        class="pointer-events-none fixed right-5 bottom-5 z-50 flex items-center gap-2 rounded-[10px] px-3.5 py-2 text-[13px] font-medium"
        style="
          transform-origin: bottom right;
          background: var(--p-elevated);
          color: var(--p-text);
          box-shadow: var(--p-menu-shadow);
        "
      >
        <span
          v-if="toastTone === 'warn'"
          class="h-1.5 w-1.5 shrink-0 rounded-full"
          style="background: var(--p-red);"
        />
        <span>{{ toast }}</span>
      </div>
    </Transition>
  </div>
</template>
