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
}>();

const enabledTargetOptions = computed<MacSelectOption[]>(() => {
  const list = props.state.targets.filter((t) => t.enabled !== false);
  const pool = list.length > 0 ? list : props.state.targets;
  return pool.map((t) => ({ value: t.id, label: t.name }));
});

const greeting = computed(() => getTimeGreeting());

const usageStats = computed(() => {
  if (props.state.usageStats && Array.isArray(props.state.usageStats.hourlyActivity) && props.state.usageStats.hourlyActivity.length === 24) {
    return props.state.usageStats;
  }
  return computeUsageStatsClient(props.state.activities);
});

const maxHourCount = computed(() => {
  const max = Math.max(...usageStats.value.hourlyActivity, 1);
  return max;
});

const batteryPercent = computed(() => {
  if (!props.state.device.connected) return 0;
  if (!props.state.device.bodyOnline && props.state.device.transportMode !== "virtual") return 0;
  return Math.max(0, Math.min(100, props.state.device.batteryLevel));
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
  if (d.transportMode === "virtual") return "虚拟模拟模式";
  if (!d.bodyOnline) return "按任意键唤醒";
  return d.charging ? "充电中" : "无线在线";
});

const ringCircumference = 2 * Math.PI * 22;
const ringOffset = computed(() => {
  const pct = batteryPercent.value / 100;
  return ringCircumference * (1 - pct);
});

const activeStatusMeta = computed(() => getStatusMeta(props.activeTarget?.status));
const activeStatusSubtitle = computed(() => formatCleanStatusDetail(props.activeTarget));
const isAutoFollow = computed(() => props.state.routingMode === "auto_follow");
const deviceBadge = computed(() => formatCompactDeviceBadge(props.state.device));
</script>

<template>
  <div class="h-full overflow-y-auto overscroll-contain px-6 py-2.5" data-testid="home-view">
    <div class="meso-home-container flex min-h-full flex-col items-center justify-center">
      <!-- Time-Aware Greeting (Proportional Scale) -->
      <div
        class="flex items-center gap-2 font-semibold tracking-[-0.02em] text-[var(--p-text)]"
        style="font-size: clamp(16.5px, 3.2cqh, 22px);"
      >
        <svg
          v-if="greeting.period === 'morning'"
          width="20"
          height="20"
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
          width="20"
          height="20"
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
          width="19"
          height="19"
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

      <!-- Centered Hero Vertical CNC AU05 Hardware (Proportionally Scales Across 780x550 -> 1080x760) -->
      <div class="flex flex-col items-center" style="margin-top: clamp(8px, 1.8cqh, 16px);">
        <Au05Hardware
          mode="overview"
          :active-status="activeTarget?.status ?? 'idle'"
          :ptt-active="state.pttActive"
          @open-device="emit('openDevice')"
        />

        <button
          type="button"
          class="ui-pressable flex flex-col items-center rounded-[10px] px-3 py-0.5 hover:bg-[var(--p-hover)]"
          style="margin-top: clamp(6px, 1.4cqh, 12px);"
          data-testid="home-open-device-btn"
          @click="emit('openDevice')"
        >
          <span class="text-[13px] font-semibold tracking-[-0.01em] text-[var(--p-text)]">
            AU05 Vibe Key
          </span>
          <span class="mt-0.5 flex items-center gap-1.5 text-[11px] text-[var(--p-text-2)] tabular-nums">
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
        </button>
      </div>

      <!-- Apple Bento Grid (100% Above the Fold & Vertically Centered Across 780x550 -> 1080x760) -->
      <div
        class="grid w-full grid-cols-12"
        style="margin-top: clamp(10px, 2.3cqh, 20px); gap: clamp(9px, 1.8cqh, 14px);"
      >
        <!-- Bento Row 1: Active AI App + Auto-Follow Switch -->
        <div class="meso-bento col-span-12 flex items-center justify-between gap-4 px-3.5 py-2.5">
          <button
            v-if="activeTarget"
            type="button"
            class="ui-pressable flex min-w-0 items-center gap-3 rounded-[8px] py-0.5 pr-2 text-left hover:opacity-85"
            @click="emit('openApp', activeTarget.id)"
          >
            <span
              class="flex h-8 w-8 shrink-0 items-center justify-center rounded-[8px] text-[13px] font-semibold text-white"
              :style="{ backgroundColor: activeTarget.accentColor }"
            >
              {{ activeTarget.name.slice(0, 1).toUpperCase() }}
            </span>
            <div class="min-w-0">
              <div class="flex items-center gap-2">
                <span
                  data-testid="active-target-name"
                  class="truncate text-[13.5px] font-semibold text-[var(--p-text)]"
                >
                  {{ activeTarget.name }}
                </span>
                <span data-testid="active-status-pill" :class="activeStatusMeta.badgeClass">
                  <span class="h-1.5 w-1.5 rounded-full" :class="activeStatusMeta.dotClass" />
                  {{ activeStatusMeta.label }}
                </span>
              </div>
              <p class="mt-0.5 truncate text-[11.5px] text-[var(--p-text-2)]">
                {{ activeStatusSubtitle }}
              </p>
            </div>
          </button>

          <div class="flex shrink-0 items-center gap-2.5">
            <MacSelect
              v-if="enabledTargetOptions.length > 0"
              size="xs"
              test-id="home-target-select"
              aria-label="选择当前控制目标"
              :model-value="activeTarget?.id ?? state.activeTargetId"
              :options="enabledTargetOptions"
              class="max-w-[126px]"
              @update:model-value="emit('selectTarget', String($event))"
            />

            <div class="flex shrink-0 items-center gap-2">
              <div class="text-right">
                <div class="text-[11.5px] font-medium text-[var(--p-text)] leading-tight">自动跟随</div>
                <div class="text-[10px] text-[var(--p-text-2)] leading-tight">
                  {{ isAutoFollow ? "跟随前景" : "已锁定" }}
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

        <!-- Bento Row 2 Left: Today's Taps & Voice + 24h Histogram (Meso Signature Card) -->
        <button
          type="button"
          class="meso-bento-interactive col-span-12 flex flex-col justify-between px-4 py-3 text-left sm:col-span-8"
          data-testid="home-stats-card"
          @click="emit('openStats')"
        >
          <div class="flex items-start justify-between gap-2">
            <div>
              <div class="text-[11.5px] font-medium text-[var(--p-text-2)]">今日点按</div>
              <div class="mt-1 flex items-baseline gap-2">
                <span
                  data-testid="home-today-taps"
                  class="text-[22px] font-semibold leading-none tracking-[-0.025em] text-[var(--p-text)] tabular-nums"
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
          <div class="mt-2.5">
            <div class="flex items-end gap-[3px]" style="height: clamp(36px, 7.6cqh, 60px);">
              <div
                v-for="(val, hour) in usageStats.hourlyActivity"
                :key="hour"
                class="flex flex-1 flex-col items-center justify-end h-full"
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

        <!-- Bento Row 2 Right: Circular Battery Ring (Meso Signature Card) -->
        <button
          type="button"
          class="meso-bento-interactive col-span-12 flex flex-col items-center justify-between px-4 py-3 text-center sm:col-span-4"
          data-testid="home-battery-card"
          @click="emit('openDevice')"
        >
          <div class="w-full text-left text-[11.5px] font-medium text-[var(--p-text-2)]">
            AU05 电池
          </div>

          <div
            class="relative my-1 flex items-center justify-center"
            style="width: clamp(50px, 9.6cqh, 66px); height: clamp(50px, 9.6cqh, 66px);"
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
            <!-- Miniature vertical AU05 glyph inside ring -->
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
              class="text-[14px] font-semibold leading-tight text-[var(--p-text)] tabular-nums"
            >
              {{ batteryLabel }}
            </div>
            <div class="text-[10.5px] text-[var(--p-text-3)]">{{ batterySubtitle }}</div>
          </div>
        </button>
      </div>
    </div>
  </div>
</template>
