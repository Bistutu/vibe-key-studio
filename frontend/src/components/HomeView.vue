<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from "vue";
import {
  describeKnobRotaryMode,
  describeLayerSwitchHint,
  formatCompactDeviceBadge,
  formatLayerShortName,
  getTimeGreeting,
  resolveUsageStats,
} from "../lib/studioHelpers";
import { getStatusMeta, type StudioState, type TargetSummary } from "../types/studio";
import Au05Hardware from "./Au05Hardware.vue";

const props = defineProps<{
  state: StudioState;
  activeTarget: TargetSummary | null;
}>();

const emit = defineEmits<{
  openDevice: [];
  openApps: [];
  openStats: [];
  cycleLayer: [];
  selectAutoMode: [];
  selectLockedTarget: [targetId: string];
}>();

const activeLayerConfig = computed(
  () => props.state.layers[props.state.activeLayer] ?? props.state.layers[0] ?? null
);

const activeLayerName = computed(() =>
  formatLayerShortName(activeLayerConfig.value, props.state.activeLayer)
);

const activeModeTooltip = computed(() => {
  const rotary = describeKnobRotaryMode(activeLayerConfig.value);
  const hint = describeLayerSwitchHint(activeLayerConfig.value).label;
  return `当前旋钮模式：${rotary} · 点击切换（${hint}）`;
});

const greeting = computed(() => getTimeGreeting());

const usageStats = computed(() => resolveUsageStats(props.state.usageStats));

const maxHourCount = computed(() => Math.max(...usageStats.value.hourlyActivity, 1));

const isAutoFollow = computed(() => props.state.routingMode === "auto_follow");

const enabledTargets = computed(() => {
  const enabled = props.state.targets.filter((t) => t.enabled !== false);
  return enabled.length > 0 ? enabled : props.state.targets;
});

const visibleTargets = computed(() => enabledTargets.value.slice(0, 3));
const overflowTargets = computed(() => enabledTargets.value.slice(3));

const activeOverflowTarget = computed<TargetSummary | null>(() => {
  if (isAutoFollow.value) return null;
  return overflowTargets.value.find((t) => t.id === props.state.activeTargetId) ?? null;
});

const moreOpen = ref(false);
const moreBtnRef = ref<HTMLButtonElement | null>(null);
const moreMenuRef = ref<HTMLDivElement | null>(null);
const moreMenuStyle = ref<Record<string, string>>({});

const batteryPercent = computed(() => {
  if (!props.state.device.connected) return 0;
  if (!props.state.device.bodyOnline && props.state.device.transportMode !== "virtual") return 0;
  return Math.max(0, Math.min(100, props.state.device.batteryLevel));
});

const batteryVoltageText = computed(() => {
  const mv = props.state.device.batteryVoltageMv;
  if (!mv || mv <= 0) return "";
  return `${(mv / 1000).toFixed(2)}V`;
});

const batteryLabel = computed(() => {
  const d = props.state.device;
  if (!d.connected) return "未连接";
  if (d.transportMode === "virtual") return d.batteryLevel >= 0 ? `${d.batteryLevel}%` : "模拟";
  if (!d.bodyOnline) return d.batteryLevel >= 0 ? `${d.batteryLevel}%` : "休眠中";
  return d.batteryLevel >= 0 ? `${d.batteryLevel}%` : "在线";
});

const batterySubtitle = computed(() => {
  const d = props.state.device;
  if (!d.connected) return "";
  if (d.transportMode === "virtual") {
    return d.batteryLevel >= 0 ? batteryVoltageText.value || "模拟" : batteryVoltageText.value;
  }
  if (!d.bodyOnline) return d.batteryLevel >= 0 ? "休眠中" : "";
  if (d.charging) return "充电中";
  return batteryVoltageText.value || (d.batteryLevel >= 0 ? "在线" : "");
});

const ringCircumference = 2 * Math.PI * 22;
const ringOffset = computed(() => {
  const pct = batteryPercent.value / 100;
  return ringCircumference * (1 - pct);
});

const deviceBadge = computed(() => formatCompactDeviceBadge(props.state.device));

// 判断指定目标应用在首页水平胶囊栏中是否处于锁定激活态
function isTargetLocked(targetId: string): boolean {
  return !isAutoFollow.value && props.state.activeTargetId === targetId;
}

// 计算更多应用浮层菜单位于「···」胶囊上方的固定视口坐标
function updateMoreMenuPosition() {
  // Step 1: 读取触发胶囊矩形并限定菜单宽度与视口左右安全边距
  const btn = moreBtnRef.value;
  if (!btn) return;
  const rect = btn.getBoundingClientRect();
  const width = Math.max(176, Math.round(rect.width));
  const clampedLeft = Math.max(
    8,
    Math.min(Math.round(rect.right - width), window.innerWidth - width - 8)
  );

  // Step 2: 锚定在胶囊正上方 6px 处并限定最大高度避免顶边裁切
  const bottom = Math.max(8, Math.round(window.innerHeight - rect.top + 6));
  const maxHeight = Math.max(120, Math.round(rect.top - 16));
  moreMenuStyle.value = {
    position: "fixed",
    left: `${clampedLeft}px`,
    bottom: `${bottom}px`,
    width: `${width}px`,
    maxHeight: `${maxHeight}px`,
  };
}

// 关闭更多应用浮层菜单并按需恢复焦点
function closeMoreMenu(restoreFocus = false) {
  if (!moreOpen.value) return;
  moreOpen.value = false;
  if (restoreFocus) {
    moreBtnRef.value?.focus();
  }
}

// 切换更多应用浮层菜单的展开与收起状态
async function toggleMoreMenu() {
  // Step 1: 已展开时直接收起
  if (moreOpen.value) {
    closeMoreMenu(false);
    return;
  }

  // Step 2: 展开并在下一帧校准浮层上方锚点坐标
  updateMoreMenuPosition();
  moreOpen.value = true;
  await nextTick();
  updateMoreMenuPosition();
}

// 选中顶部「自动」胶囊并关闭已展开的浮层菜单
function onSelectAutoMode() {
  closeMoreMenu(false);
  emit("selectAutoMode");
}

// 选中固定前三位应用胶囊（原地高亮，绝不重排胶囊顺序）
function onSelectFixedTarget(targetId: string) {
  closeMoreMenu(false);
  emit("selectLockedTarget", targetId);
}

// 从浮层菜单中选中溢出 AI 应用并立即收起浮层
function onSelectOverflowTarget(targetId: string) {
  closeMoreMenu(false);
  emit("selectLockedTarget", targetId);
}

// 点击浮层底部的「管理应用」入口并跳转到应用管理页
function onOpenManageApps() {
  closeMoreMenu(false);
  emit("openApps");
}

// 捕获阶段拦截 Escape 键以关闭首页浮层菜单
function onDocumentKeydown(ev: KeyboardEvent) {
  if (!moreOpen.value) return;
  if (ev.key === "Escape") {
    ev.preventDefault();
    ev.stopPropagation();
    closeMoreMenu(true);
  }
}

// 点击浮层菜单与触发按钮外部区域时自动关闭浮层
function onDocumentPointerDown(ev: PointerEvent) {
  if (!moreOpen.value) return;
  const target = ev.target as Node | null;
  if (!target) return;
  if (moreBtnRef.value?.contains(target) || moreMenuRef.value?.contains(target)) return;
  closeMoreMenu(false);
}

// 窗口尺寸变化时自动关闭浮层避免位置偏移
function onWindowResize() {
  closeMoreMenu(false);
}

onMounted(() => {
  document.addEventListener("keydown", onDocumentKeydown, true);
  document.addEventListener("pointerdown", onDocumentPointerDown, true);
  window.addEventListener("resize", onWindowResize);
});

onUnmounted(() => {
  document.removeEventListener("keydown", onDocumentKeydown, true);
  document.removeEventListener("pointerdown", onDocumentPointerDown, true);
  window.removeEventListener("resize", onWindowResize);
});
</script>

<template>
  <div class="h-full overflow-y-auto overscroll-contain px-6 py-2" data-testid="home-view">
    <div class="meso-home-container flex min-h-full flex-col items-center justify-center">
      <!-- Time-Aware Greeting (Dead-Center Proportional Scale) -->
      <div
        class="flex items-center gap-2 font-semibold tracking-[-0.02em] text-[var(--p-text)]"
        style="font-size: clamp(19px, 3.4cqh, 24px);"
      >
        <svg
          v-if="greeting.period === 'morning'"
          width="19"
          height="19"
          viewBox="0 0 24 24"
          fill="none"
          aria-hidden="true"
          style="color: var(--p-gold);"
        >
          <circle cx="12" cy="12" r="4.5" fill="currentColor" />
          <path
            d="M12 2.5v2.5M12 19v2.5M4.9 4.9l1.8 1.8M17.3 17.3l1.8 1.8M2.5 12H5M19 12h2.5M4.9 19.1l1.8-1.8M17.3 6.7l1.8-1.8"
            stroke="currentColor"
            stroke-width="1.8"
            stroke-linecap="round"
          />
        </svg>
        <svg
          v-else-if="greeting.period === 'afternoon'"
          width="19"
          height="19"
          viewBox="0 0 24 24"
          fill="none"
          aria-hidden="true"
          style="color: var(--p-text-3);"
        >
          <circle cx="15" cy="9" r="4" fill="var(--p-accent)" />
          <path
            d="M7 18h9a3.5 3.5 0 00.6-6.95A4.8 4.8 0 007.2 12a3 3 0 00-.2 6z"
            fill="currentColor"
          />
        </svg>
        <svg
          v-else
          width="18"
          height="18"
          viewBox="0 0 24 24"
          fill="none"
          aria-hidden="true"
          style="color: var(--p-gold);"
        >
          <path
            d="M19.2 14.4A7.6 7.6 0 019.6 4.8a7.8 7.8 0 109.6 9.6z"
            fill="currentColor"
          />
        </svg>
        <span data-testid="home-greeting">{{ greeting.label }}</span>
      </div>

      <!-- Dead-Center Vertical CNC AU05 Hero + Concise Status + CTA Pill -->
      <div class="flex flex-col items-center" style="margin-top: clamp(6px, 1.4cqh, 14px);">
        <Au05Hardware
          mode="overview"
          :layer="activeLayerConfig ?? undefined"
          :active-status="activeTarget?.status ?? 'idle'"
          :ptt-active="state.pttActive"
          @open-device="emit('openDevice')"
        />

        <div
          class="flex items-center gap-2 text-[13px] text-[var(--p-text-2)] tabular-nums"
          style="margin-top: clamp(5px, 1.1cqh, 9px);"
          :title="batteryVoltageText ? `电池电压 ${batteryVoltageText}` : undefined"
        >
          <span class="text-[14px] font-semibold text-[var(--p-text)]">AU05 Vibe Key</span>
          <span class="opacity-40">·</span>
          <span class="inline-flex items-center gap-1">
            <svg width="14" height="10" viewBox="0 0 16 10" fill="none" aria-hidden="true">
              <rect x="0.75" y="1" width="12.5" height="8" rx="2" stroke="currentColor" stroke-width="1.2" />
              <rect
                x="2.25"
                y="2.5"
                :width="Math.max(1.5, Math.round((batteryPercent / 100) * 9.5))"
                height="5"
                rx="0.9"
                :fill="state.device.connected ? 'var(--p-green)' : 'var(--p-text-3)'"
              />
              <path d="M14.5 3.6v2.8" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
            </svg>
            <span>{{ deviceBadge }}</span>
          </span>
        </div>

        <div class="mt-1.5 flex items-center justify-center gap-2">
          <button
            type="button"
            data-testid="home-mode-pill"
            :title="activeModeTooltip"
            class="home-mode-pill ui-pressable inline-flex h-[28px] items-center gap-1.5 rounded-full px-3 text-[13px] font-medium cursor-pointer"
            @click="emit('cycleLayer')"
          >
            <svg width="11" height="11" viewBox="0 0 16 16" fill="none" class="shrink-0 opacity-85" aria-hidden="true">
              <path
                d="M2.5 5.4L8 2.8l5.5 2.6L8 8 2.5 5.4zM2.5 8.5L8 11.1l5.5-2.6M2.5 11.4L8 14l5.5-2.6"
                stroke="currentColor"
                stroke-width="1.35"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
            <span>{{ activeLayerName }}</span>
          </button>

          <button
            type="button"
            data-testid="home-open-device-btn"
            class="home-cta-pill ui-pressable inline-flex h-[28px] items-center gap-1 rounded-full px-3 text-[13px] font-medium text-[var(--p-text)] cursor-pointer"
            @click="emit('openDevice')"
          >
            <span>按键配置</span>
            <svg
              class="home-cta-chevron text-[var(--p-text-2)]"
              width="11"
              height="11"
              viewBox="0 0 14 14"
              fill="none"
              aria-hidden="true"
            >
              <path d="M5.2 3l4 4-4 4" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
          </button>
        </div>
      </div>

      <!-- Spatially-Stable Centered Horizontal Target Pill Bar -->
      <nav
        aria-label="目标应用"
        data-testid="home-target-rail"
        class="flex max-w-full items-center justify-center gap-1.5"
        style="margin-top: clamp(9px, 1.8cqh, 16px);"
      >
        <button
          type="button"
          data-testid="home-target-auto"
          :aria-pressed="isAutoFollow"
          class="home-target-pill ui-pressable inline-flex h-[30px] shrink-0 items-center gap-1.5 rounded-full px-3 text-[13px] font-medium cursor-pointer"
          :class="isAutoFollow ? 'is-active' : ''"
          @click="onSelectAutoMode"
        >
          <svg width="11" height="11" viewBox="0 0 16 16" fill="none" class="shrink-0" aria-hidden="true">
            <path
              d="M8 2.2l1.2 3.3 3.3 1.2-3.3 1.2L8 11.2 6.8 7.9 3.5 6.7l3.3-1.2L8 2.2z"
              stroke="currentColor"
              stroke-width="1.4"
              stroke-linejoin="round"
            />
          </svg>
          <span>自动</span>
        </button>

        <button
          v-for="target in visibleTargets"
          :key="target.id"
          type="button"
          :data-testid="`home-target-${target.id}`"
          :aria-pressed="isTargetLocked(target.id)"
          class="home-target-pill ui-pressable inline-flex h-[30px] min-w-0 max-w-[144px] items-center gap-1.5 rounded-full px-3 text-[13px] font-medium cursor-pointer"
          :class="isTargetLocked(target.id) ? 'is-active' : ''"
          @click="onSelectFixedTarget(target.id)"
        >
          <span
            class="h-1.5 w-1.5 shrink-0 rounded-full"
            :class="getStatusMeta(target.status).dotClass"
          />
          <span class="truncate">{{ target.name }}</span>
        </button>

        <button
          v-if="overflowTargets.length > 0"
          ref="moreBtnRef"
          type="button"
          data-testid="home-target-more"
          aria-haspopup="menu"
          :aria-expanded="moreOpen"
          :title="activeOverflowTarget ? activeOverflowTarget.name : '更多 AI 应用'"
          :aria-label="activeOverflowTarget ? `已锁定 ${activeOverflowTarget.name}，点击切换其他应用` : '更多 AI 应用'"
          class="home-target-pill ui-pressable inline-flex h-[30px] min-w-0 max-w-[148px] shrink-0 items-center justify-center gap-1.5 rounded-full text-[13px] font-medium cursor-pointer"
          :class="[
            activeOverflowTarget ? 'is-active is-selected px-3' : 'px-2.5',
            moreOpen && !activeOverflowTarget ? 'is-open' : '',
          ]"
          @click.stop="toggleMoreMenu"
        >
          <template v-if="activeOverflowTarget">
            <span
              class="h-1.5 w-1.5 shrink-0 rounded-full"
              :class="getStatusMeta(activeOverflowTarget.status).dotClass"
            />
            <span class="truncate">{{ activeOverflowTarget.name }}</span>
            <svg width="10" height="10" viewBox="0 0 12 12" fill="none" class="shrink-0 opacity-80" aria-hidden="true">
              <path d="M3 4.6L6 7.6L9 4.6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
          </template>
          <span v-else>···</span>
        </button>
      </nav>

      <!-- Bottom Apple Bento Grid (100% Above the Fold Across 780x550 -> 1080x760) -->
      <div
        class="grid w-full grid-cols-12"
        style="margin-top: clamp(10px, 2.0cqh, 18px); gap: clamp(8px, 1.6cqh, 13px);"
      >
        <!-- Bento Left: Today's Taps & Voice + 24h Histogram -->
        <button
          type="button"
          class="meso-bento-interactive col-span-12 flex flex-col justify-between px-4 py-2.5 text-left sm:col-span-8"
          data-testid="home-stats-card"
          @click="emit('openStats')"
        >
          <div class="flex items-start justify-between gap-2">
            <div>
              <div class="text-[13px] font-medium text-[var(--p-text-2)]">今日点按</div>
              <div class="mt-1 flex items-baseline gap-2">
                <span
                  data-testid="home-today-taps"
                  class="text-[23px] font-semibold leading-none tracking-[-0.025em] text-[var(--p-text)] tabular-nums"
                >
                  {{ usageStats.todayTaps }}
                </span>
              </div>
            </div>
            <span
              class="inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-[12px] font-medium tabular-nums"
              style="background: var(--p-purple-soft); color: var(--p-purple);"
            >
              语音 {{ usageStats.todayVoice }}
            </span>
          </div>

          <!-- 24-Slot Hourly Activity Bar Chart -->
          <div class="mt-2">
            <div class="flex items-end gap-[3px]" style="height: clamp(32px, 6.8cqh, 58px);">
              <div
                v-for="(val, hour) in usageStats.hourlyActivity"
                :key="hour"
                class="flex flex-1 h-full flex-col items-center justify-end"
                :title="`${String(hour).padStart(2, '0')}:00 · ${val} 次`"
              >
                <div
                  class="w-full rounded-[2px]"
                  :style="{
                    height: val > 0 ? `${Math.max(16, Math.round((val / maxHourCount) * 100))}%` : '3px',
                    backgroundColor:
                      val > 0
                        ? hour % 3 === 0
                          ? 'var(--p-voice-bar)'
                          : 'var(--p-accent)'
                        : 'var(--p-field-hover)',
                    opacity: val > 0 ? 0.92 : 0.7,
                  }"
                />
              </div>
            </div>
            <div class="mt-1 flex items-center justify-between text-[11px] text-[var(--p-text-3)] tabular-nums">
              <span>0</span>
              <span>12</span>
              <span>24</span>
            </div>
          </div>
        </button>

        <!-- Bento Right: Circular Battery Ring -->
        <button
          type="button"
          class="meso-bento-interactive col-span-12 flex flex-col items-center justify-between px-4 py-2.5 text-center sm:col-span-4"
          data-testid="home-battery-card"
          :title="batteryVoltageText ? `实测电池电压 ${batteryVoltageText}` : undefined"
          @click="emit('openDevice')"
        >
          <div class="w-full text-left text-[13px] font-medium text-[var(--p-text-2)]">
            AU05 电池
          </div>

          <div
            class="relative my-0.5 flex items-center justify-center"
            style="width: clamp(44px, 8.8cqh, 64px); height: clamp(44px, 8.8cqh, 64px);"
          >
            <svg width="100%" height="100%" viewBox="0 0 54 54" class="-rotate-90" aria-hidden="true">
              <circle
                cx="27"
                cy="27"
                r="22"
                fill="none"
                stroke="var(--p-field-hover)"
                stroke-width="4.5"
              />
              <circle
                cx="27"
                cy="27"
                r="22"
                fill="none"
                :stroke="state.device.connected ? 'var(--p-green)' : 'var(--p-text-3)'"
                stroke-width="4.5"
                stroke-linecap="round"
                :stroke-dasharray="ringCircumference"
                :stroke-dashoffset="ringOffset"
              />
            </svg>
            <svg
              class="absolute text-[var(--p-text)]"
              width="12"
              height="20"
              viewBox="0 0 14 24"
              fill="none"
              aria-hidden="true"
            >
              <rect x="2" y="1" width="10" height="22" rx="3" stroke="currentColor" stroke-width="1.3" />
              <circle cx="7" cy="8.5" r="2.6" stroke="currentColor" stroke-width="1.2" />
              <rect x="4.8" y="13" width="4.4" height="1.8" rx="0.6" fill="currentColor" />
              <rect x="4.8" y="16" width="4.4" height="1.8" rx="0.6" fill="currentColor" />
              <rect x="4.8" y="19" width="4.4" height="1.8" rx="0.6" fill="currentColor" />
            </svg>
          </div>

          <div>
            <div
              data-testid="home-battery-percent"
              class="text-[14.5px] font-semibold leading-tight text-[var(--p-text)] tabular-nums"
            >
              {{ batteryLabel }}
            </div>
            <div
              v-if="batterySubtitle"
              class="text-[11.5px] text-[var(--p-text-3)] tabular-nums"
            >
              {{ batterySubtitle }}
            </div>
          </div>
        </button>
      </div>
    </div>

    <!-- Floating Concentric Meso Popover Above Overflow Pill (10px = 6px + 4px) -->
    <Teleport to="body">
      <Transition name="popover-fade">
        <div
          v-if="moreOpen"
          ref="moreMenuRef"
          role="menu"
          aria-label="更多 AI 应用"
          data-side="top"
          data-testid="home-target-more-menu"
          class="home-more-menu"
          :style="moreMenuStyle"
        >
          <button
            v-for="target in overflowTargets"
            :key="target.id"
            type="button"
            role="menuitemradio"
            :aria-checked="isTargetLocked(target.id)"
            :data-testid="`home-target-${target.id}`"
            class="home-more-item"
            :class="isTargetLocked(target.id) ? 'is-selected' : ''"
            @click="onSelectOverflowTarget(target.id)"
          >
            <span class="flex min-w-0 items-center gap-2">
              <span
                class="h-1.5 w-1.5 shrink-0 rounded-full"
                :class="getStatusMeta(target.status).dotClass"
              />
              <span class="truncate">{{ target.name }}</span>
            </span>
            <svg
              v-if="isTargetLocked(target.id)"
              width="12"
              height="12"
              viewBox="0 0 12 12"
              fill="none"
              class="shrink-0"
              style="color: var(--p-accent);"
              aria-hidden="true"
            >
              <path
                d="M2.5 6.3L4.9 8.7L9.5 3.6"
                stroke="currentColor"
                stroke-width="1.6"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </button>

          <div class="my-1 border-t border-[var(--p-line-subtle)]" />

          <button
            type="button"
            role="menuitem"
            data-testid="home-target-manage-apps"
            class="home-more-item home-more-manage"
            @click="onOpenManageApps"
          >
            <span>管理应用</span>
            <svg width="11" height="11" viewBox="0 0 14 14" fill="none" class="shrink-0 opacity-75" aria-hidden="true">
              <path
                d="M5.2 3l4 4-4 4"
                stroke="currentColor"
                stroke-width="1.5"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </button>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<style scoped>
.home-cta-pill {
  background: var(--p-field);
  box-shadow: var(--p-ring);
}

.home-cta-pill:hover {
  background: var(--p-field-hover);
}

.home-mode-pill {
  background: var(--p-accent-soft);
  color: var(--p-accent);
  box-shadow: var(--p-accent-pill-ring);
}

.home-mode-pill:hover {
  opacity: 0.9;
}

.home-cta-chevron {
  transition: transform var(--dur-fast) var(--ease-meso);
}

.home-cta-pill:hover .home-cta-chevron {
  transform: translate3d(2px, 0, 0);
}

.home-target-pill {
  background: var(--p-field);
  color: var(--p-text-2);
}

.home-target-pill:hover,
.home-target-pill.is-open {
  background: var(--p-field-hover);
  color: var(--p-text);
}

.home-target-pill.is-active {
  background: var(--p-accent-soft);
  color: var(--p-accent);
  box-shadow: var(--p-accent-pill-ring);
}

/* Concentric Floating Popover: 10px outer = 6px inner item + 4px padding */
.home-more-menu {
  z-index: 80;
  background: var(--p-elevated);
  border-radius: 10px;
  box-shadow: var(--p-menu-shadow);
  padding: 4px;
  overflow-y: auto;
  overscroll-behavior: contain;
  transform-origin: bottom center;
}

.home-more-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  height: 28px;
  padding: 0 8px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--p-text);
  font-size: 13px;
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  transition:
    transform var(--dur-micro) var(--ease-out-quart),
    background-color var(--dur-instant) var(--ease-out-quart),
    color var(--dur-instant) var(--ease-out-quart);
}

.home-more-item:hover {
  background: var(--p-hover);
}

.home-more-item:active {
  transform: scale(0.985);
}

.home-more-item.is-selected {
  color: var(--p-accent);
}

.home-more-manage {
  color: var(--p-text-2);
}

.home-more-manage:hover {
  color: var(--p-text);
}
</style>
