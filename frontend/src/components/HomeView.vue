<script setup lang="ts">
import { computed } from "vue";
import {
  computeUsageStatsClient,
  formatCleanStatusDetail,
  formatCompactDeviceBadge,
  getTimeGreeting,
} from "../lib/studioHelpers";
import { getStatusMeta, type StudioState, type TargetSummary } from "../types/studio";
import Au05Hardware from "./Au05Hardware.vue";
import MacSelect, { type MacSelectOption } from "./ui/MacSelect.vue";
import MacSwitch from "./ui/MacSwitch.vue";

const props = defineProps<{
  state: StudioState;
  activeTarget: TargetSummary | null;
}>();

const emit = defineEmits<{
  openDevice: [];
  openApp: [targetId: string];
  openStats: [];
  selectTarget: [targetId: string];
  toggleAutoFollow: [enabled: boolean];
  openPermissionGuide: [];
  requestAccessibility: [];
}>();

const enabledTargetOptions = computed<MacSelectOption[]>(() => {
  const list = props.state.targets.filter((t) => t.enabled !== false);
  const pool = list.length > 0 ? list : props.state.targets;
  return pool.map((t) => ({ value: t.id, label: t.name }));
});

const greeting = computed(() => getTimeGreeting());

const usageStats = computed(() => {
  if (
    props.state.usageStats &&
    Array.isArray(props.state.usageStats.hourlyActivity) &&
    props.state.usageStats.hourlyActivity.length === 24
  ) {
    return props.state.usageStats;
  }
  return computeUsageStatsClient(props.state.activities);
});

const maxHourCount = computed(() => Math.max(...usageStats.value.hourlyActivity, 1));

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
  if (!d.bodyOnline) return "休眠中";
  return d.batteryLevel >= 0 ? `${d.batteryLevel}%` : "在线";
});

const batterySubtitle = computed(() => {
  const d = props.state.device;
  if (!d.connected) return "等待接收器连接";
  if (d.transportMode === "virtual") return batteryVoltageText.value ? `模拟 · ${batteryVoltageText.value}` : "虚拟模拟模式";
  if (!d.bodyOnline) return "按任意键唤醒";
  const base = d.charging ? "充电中" : "无线在线";
  return batteryVoltageText.value ? `${base} · ${batteryVoltageText.value}` : base;
});

const ringCircumference = 2 * Math.PI * 22;
const ringOffset = computed(() => {
  const pct = batteryPercent.value / 100;
  return ringCircumference * (1 - pct);
});

const activeStatusMeta = computed(() => getStatusMeta(props.activeTarget?.status));
const activeStatusSubtitle = computed(() => formatCleanStatusDetail(props.activeTarget));
const isAutoFollow = computed(() => props.state.routingMode === "auto_follow");
const isGlobalForeground = computed(() => isAutoFollow.value && !props.state.autoJumpOnKey);
const deviceBadge = computed(() => formatCompactDeviceBadge(props.state.device));
</script>

<template>
  <div class="h-full overflow-y-auto overscroll-contain px-6 py-2.5" data-testid="home-view">
    <div class="meso-home-container flex min-h-full flex-col items-center justify-center">
      <!-- Calm Accessibility Permission Banner (Visible ONLY when unauthorized) -->
      <Transition name="preview-pill">
        <div
          v-if="!state.permissions.accessibility"
          data-testid="home-permission-banner"
          class="mb-2.5 flex w-full items-center justify-between gap-3 rounded-[12px] px-3.5 py-2.5"
          style="background: var(--p-gold-soft); box-shadow: 0 0 0 0.5px rgba(217, 154, 30, 0.28);"
        >
          <div class="flex min-w-0 items-center gap-2.5">
            <span class="h-2 w-2 shrink-0 rounded-full animate-led-breathe" style="background: var(--p-gold);" />
            <div class="min-w-0">
              <div class="text-[12px] font-semibold text-[var(--p-text)]">
                需要「辅助功能」权限以发送快捷键与豆包语音
              </div>
              <div class="truncate text-[11px] text-[var(--p-text-2)]">
                重装后若系统已勾选仍无效，需先点「−」移除旧记录再重新添加
              </div>
            </div>
          </div>
          <div class="flex shrink-0 items-center gap-1.5">
            <button
              type="button"
              data-testid="open-permission-guide-btn"
              class="ui-btn-primary h-[24px] px-2.5 text-[11.5px]"
              @click="emit('openPermissionGuide')"
            >
              查看引导并授权
            </button>
            <button
              type="button"
              data-testid="home-request-ax-btn"
              class="ui-btn-compact"
              @click="emit('requestAccessibility')"
            >
              立即请求
            </button>
          </div>
        </div>
      </Transition>

      <!-- Time-Aware Greeting (Proportional Scale) -->
      <div
        class="flex items-center gap-2 font-semibold tracking-[-0.02em] text-[var(--p-text)]"
        style="font-size: clamp(16px, 3.0cqh, 21px);"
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
          style="color: var(--p-accent);"
        >
          <circle cx="15" cy="9" r="4" fill="var(--p-gold)" />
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

      <!-- Centered Hero Vertical CNC AU05 Hardware + Unmistakable Meso CTA Pill -->
      <div class="flex flex-col items-center" style="margin-top: clamp(6px, 1.4cqh, 14px);">
        <Au05Hardware
          mode="overview"
          :active-status="activeTarget?.status ?? 'idle'"
          :ptt-active="state.pttActive"
          @open-device="emit('openDevice')"
        />

        <div
          class="flex items-center gap-2 text-[11.5px] text-[var(--p-text-2)] tabular-nums"
          style="margin-top: clamp(6px, 1.2cqh, 10px);"
          :title="batteryVoltageText ? `电池电压 ${batteryVoltageText}` : undefined"
        >
          <span class="font-semibold text-[var(--p-text)]">AU05 Vibe Key</span>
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

        <button
          type="button"
          data-testid="home-open-device-btn"
          class="home-cta-pill ui-pressable mt-1.5 inline-flex h-[26px] items-center gap-1 rounded-full px-3 text-[11.5px] font-medium text-[var(--p-text)] cursor-pointer"
          @click="emit('openDevice')"
        >
          <span>配置按键与旋钮</span>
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

      <!-- Apple Bento Grid (100% Above the Fold Across 780x550 -> 1080x760 when authorized) -->
      <div
        class="grid w-full grid-cols-12"
        style="margin-top: clamp(9px, 2.0cqh, 18px); gap: clamp(8px, 1.6cqh, 13px);"
      >
        <!-- Bento Row 1: Active AI App + Global Foreground Indicator + Target Select + Auto-Follow -->
        <div class="meso-bento col-span-12 flex items-center justify-between gap-3 px-3.5 py-2.5">
          <button
            v-if="activeTarget"
            type="button"
            class="ui-pressable flex min-w-0 items-center gap-2.5 rounded-[8px] py-0.5 pr-1 text-left hover:opacity-85"
            @click="emit('openApp', activeTarget.id)"
          >
            <span
              class="flex h-8 w-8 shrink-0 items-center justify-center rounded-[8px] text-[13px] font-semibold text-white"
              :style="{ backgroundColor: activeTarget.accentColor }"
            >
              {{ activeTarget.name.slice(0, 1).toUpperCase() }}
            </span>
            <div class="min-w-0">
              <div class="flex items-center gap-1.5">
                <span
                  data-testid="active-target-name"
                  class="truncate text-[13px] font-semibold text-[var(--p-text)]"
                >
                  {{ activeTarget.name }}
                </span>
                <span data-testid="active-status-pill" :class="activeStatusMeta.badgeClass">
                  <span class="h-1.5 w-1.5 rounded-full" :class="activeStatusMeta.dotClass" />
                  {{ activeStatusMeta.label }}
                </span>
                <span
                  v-if="isGlobalForeground"
                  data-testid="home-global-foreground-pill"
                  class="hidden rounded-full px-1.5 py-0.5 text-[10px] font-medium min-[840px]:inline-flex"
                  style="background: var(--p-accent-soft); color: var(--p-accent);"
                >
                  全局前景
                </span>
              </div>
              <p class="mt-0.5 truncate text-[11px] text-[var(--p-text-2)]">
                {{
                  isGlobalForeground
                    ? "按键直接在当前前台窗口生效 · 旋钮短按显式切到 AI 应用"
                    : activeStatusSubtitle
                }}
              </p>
            </div>
          </button>

          <div class="flex shrink-0 items-center gap-2">
            <MacSelect
              v-if="enabledTargetOptions.length > 0"
              size="xs"
              test-id="home-target-select"
              aria-label="选择旋钮跳转的默认 AI 应用"
              :model-value="activeTarget?.id ?? state.activeTargetId"
              :options="enabledTargetOptions"
              class="max-w-[120px]"
              @update:model-value="emit('selectTarget', String($event))"
            />

            <div class="flex shrink-0 items-center gap-2">
              <div class="text-right">
                <div class="text-[11.5px] font-medium text-[var(--p-text)] leading-tight">自动跟随</div>
                <div class="text-[10px] text-[var(--p-text-2)] leading-tight">
                  {{ isGlobalForeground ? "全局前景" : isAutoFollow ? "跟随前景" : "已锁定" }}
                </div>
              </div>
              <MacSwitch
                test-id="routing-mode-toggle"
                aria-label="自动跟随前景 AI 应用"
                :model-value="isAutoFollow"
                @update:model-value="emit('toggleAutoFollow', $event)"
              />
            </div>
          </div>
        </div>

        <!-- Bento Row 2 Left: Today's Taps & Voice + 24h Histogram -->
        <button
          type="button"
          class="meso-bento-interactive col-span-12 flex flex-col justify-between px-4 py-2.5 text-left sm:col-span-8"
          data-testid="home-stats-card"
          @click="emit('openStats')"
        >
          <div class="flex items-start justify-between gap-2">
            <div>
              <div class="text-[11.5px] font-medium text-[var(--p-text-2)]">今日点按</div>
              <div class="mt-1 flex items-baseline gap-2">
                <span
                  data-testid="home-today-taps"
                  class="text-[21px] font-semibold leading-none tracking-[-0.025em] text-[var(--p-text)] tabular-nums"
                >
                  {{ usageStats.todayTaps }}
                </span>
                <span class="text-[11px] text-[var(--p-text-3)]">今天到目前为止</span>
              </div>
            </div>
            <span
              class="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium tabular-nums"
              style="background: var(--p-purple-soft); color: var(--p-purple);"
            >
              语音 {{ usageStats.todayVoice }}
            </span>
          </div>

          <!-- 24-Slot Hourly Activity Bar Chart -->
          <div class="mt-2">
            <div class="flex items-end gap-[3px]" style="height: clamp(32px, 7.0cqh, 58px);">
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
                          ? 'var(--p-purple)'
                          : 'var(--p-accent)'
                        : 'var(--p-field-hover)',
                    opacity: val > 0 ? 0.92 : 0.7,
                  }"
                />
              </div>
            </div>
            <div class="mt-1 flex items-center justify-between text-[10px] text-[var(--p-text-3)] tabular-nums">
              <span>0</span>
              <span>12</span>
              <span>24</span>
            </div>
          </div>
        </button>

        <!-- Bento Row 2 Right: Circular Battery Ring -->
        <button
          type="button"
          class="meso-bento-interactive col-span-12 flex flex-col items-center justify-between px-4 py-2.5 text-center sm:col-span-4"
          data-testid="home-battery-card"
          :title="batteryVoltageText ? `实测电池电压 ${batteryVoltageText}` : undefined"
          @click="emit('openDevice')"
        >
          <div class="w-full text-left text-[11.5px] font-medium text-[var(--p-text-2)]">
            AU05 电池
          </div>

          <div
            class="relative my-0.5 flex items-center justify-center"
            style="width: clamp(46px, 9.0cqh, 64px); height: clamp(46px, 9.0cqh, 64px);"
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
              class="text-[13.5px] font-semibold leading-tight text-[var(--p-text)] tabular-nums"
            >
              {{ batteryLabel }}
            </div>
            <div class="text-[10px] text-[var(--p-text-3)] tabular-nums">{{ batterySubtitle }}</div>
          </div>
        </button>
      </div>
    </div>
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

.home-cta-chevron {
  transition: transform var(--dur-fast) var(--ease-meso);
}

.home-cta-pill:hover .home-cta-chevron {
  transform: translate3d(2px, 0, 0);
}
</style>
