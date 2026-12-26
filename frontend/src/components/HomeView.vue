<script setup lang="ts">
import { computed } from "vue";
import {
  formatCompactDeviceBadge,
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
  openStats: [];
  selectAutoMode: [];
  selectLockedTarget: [targetId: string];
}>();

const greeting = computed(() => getTimeGreeting());

const usageStats = computed(() => resolveUsageStats(props.state.usageStats));

const maxHourCount = computed(() => Math.max(...usageStats.value.hourlyActivity, 1));

const enabledTargets = computed(() => {
  const enabled = props.state.targets.filter((t) => t.enabled !== false);
  return enabled.length > 0 ? enabled : props.state.targets;
});

const isAutoFollow = computed(() => props.state.routingMode === "auto_follow");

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

// 判断指定目标应用在首页左侧目标轨道中是否处于锁定激活态
function isTargetLocked(targetId: string): boolean {
  return !isAutoFollow.value && props.state.activeTargetId === targetId;
}
</script>

<template>
  <div class="h-full overflow-y-auto overscroll-contain px-6 py-2.5" data-testid="home-view">
    <div class="meso-home-container flex min-h-full flex-col items-center justify-center">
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

      <!-- Balanced Hero Stage: Left Compact Target Rail + Optically Centered AU05 Hero -->
      <div
        class="grid w-full items-center"
        style="
          margin-top: clamp(10px, 2.0cqh, 20px);
          grid-template-columns: clamp(148px, 24cqw, 164px) minmax(0, 1fr) clamp(148px, 24cqw, 164px);
        "
      >
        <!-- Left Target Rail (Auto + Enabled AI Apps, Zero External OS Window Launch) -->
        <nav
          aria-label="目标应用"
          data-testid="home-target-rail"
          class="w-full overflow-y-auto overscroll-contain rounded-[12px] p-1.5"
          style="background: var(--p-card); max-height: clamp(210px, 40cqh, 286px);"
        >
          <button
            type="button"
            data-testid="home-target-auto"
            :aria-pressed="isAutoFollow"
            class="ui-pressable flex h-[28px] w-full items-center justify-between gap-2 rounded-[6px] px-2 text-left text-[12px] font-medium cursor-pointer"
            :class="isAutoFollow ? 'text-[var(--p-text)]' : 'text-[var(--p-text-2)] hover:bg-[var(--p-hover)] hover:text-[var(--p-text)]'"
            :style="
              isAutoFollow
                ? { background: 'var(--p-elevated)', boxShadow: 'var(--p-ring)' }
                : undefined
            "
            @click="emit('selectAutoMode')"
          >
            <span class="flex min-w-0 items-center gap-2">
              <svg
                width="12"
                height="12"
                viewBox="0 0 16 16"
                fill="none"
                class="shrink-0"
                :style="{ color: isAutoFollow ? 'var(--p-accent)' : 'var(--p-text-3)' }"
                aria-hidden="true"
              >
                <path
                  d="M8 2.2l1.2 3.3 3.3 1.2-3.3 1.2L8 11.2 6.8 7.9 3.5 6.7l3.3-1.2L8 2.2z"
                  stroke="currentColor"
                  stroke-width="1.3"
                  stroke-linejoin="round"
                />
              </svg>
              <span class="truncate">自动</span>
            </span>
            <svg
              v-if="isAutoFollow"
              width="12"
              height="12"
              viewBox="0 0 14 14"
              fill="none"
              class="shrink-0"
              style="color: var(--p-accent);"
              aria-hidden="true"
            >
              <path
                d="M3 7.4L5.7 10.1L11 4.3"
                stroke="currentColor"
                stroke-width="1.75"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </button>

          <div class="my-1 border-t border-[var(--p-line-subtle)]" />

          <div class="space-y-0.5">
            <button
              v-for="target in enabledTargets"
              :key="target.id"
              type="button"
              :data-testid="`home-target-${target.id}`"
              :aria-pressed="isTargetLocked(target.id)"
              class="ui-pressable flex h-[28px] w-full items-center justify-between gap-2 rounded-[6px] px-2 text-left text-[12px] font-medium cursor-pointer"
              :class="
                isTargetLocked(target.id)
                  ? 'text-[var(--p-text)]'
                  : 'text-[var(--p-text-2)] hover:bg-[var(--p-hover)] hover:text-[var(--p-text)]'
              "
              :style="
                isTargetLocked(target.id)
                  ? { background: 'var(--p-elevated)', boxShadow: 'var(--p-ring)' }
                  : undefined
              "
              @click="emit('selectLockedTarget', target.id)"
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
                viewBox="0 0 14 14"
                fill="none"
                class="shrink-0"
                style="color: var(--p-accent);"
                aria-hidden="true"
              >
                <path
                  d="M3 7.4L5.7 10.1L11 4.3"
                  stroke="currentColor"
                  stroke-width="1.75"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </svg>
            </button>
          </div>
        </nav>

        <!-- Center Column: Optically Centered Vertical CNC AU05 Hardware + CTA Pill -->
        <div class="flex flex-col items-center">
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

        <!-- Right Optical Balance Spacer -->
        <div aria-hidden="true" />
      </div>

      <!-- Bottom Apple Bento Grid (100% Above the Fold Across 780x550 -> 1080x760) -->
      <div
        class="grid w-full grid-cols-12"
        style="margin-top: clamp(14px, 2.6cqh, 24px); gap: clamp(8px, 1.6cqh, 13px);"
      >
        <!-- Bento Left: Today's Taps & Voice + 24h Histogram -->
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
                  class="text-[21px] font-semibold leading-none tracking-[-0.025em] text-[var(--p-text)] tabular-nums"
                >
                  {{ usageStats.todayTaps }}
                </span>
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
            <div class="flex items-end gap-[3px]" style="height: clamp(36px, 7.6cqh, 62px);">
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

        <!-- Bento Right: Circular Battery Ring -->
        <button
          type="button"
          class="meso-bento-interactive col-span-12 flex flex-col items-center justify-between px-4 py-3 text-center sm:col-span-4"
          data-testid="home-battery-card"
          :title="batteryVoltageText ? `实测电池电压 ${batteryVoltageText}` : undefined"
          @click="emit('openDevice')"
        >
          <div class="w-full text-left text-[11.5px] font-medium text-[var(--p-text-2)]">
            AU05 电池
          </div>

          <div
            class="relative my-1 flex items-center justify-center"
            style="width: clamp(48px, 9.5cqh, 68px); height: clamp(48px, 9.5cqh, 68px);"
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
            <div
              v-if="batterySubtitle"
              class="text-[10px] text-[var(--p-text-3)] tabular-nums"
            >
              {{ batterySubtitle }}
            </div>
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
