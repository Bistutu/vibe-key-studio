<script setup lang="ts">
import { computed } from "vue";
import { formatHumanActivity, resolveUsageStats } from "../lib/studioHelpers";
import type { StudioState } from "../types/studio";

const props = defineProps<{
  state: StudioState;
}>();

const emit = defineEmits<{
  clearActivities: [];
  resetStats: [];
}>();

const usageStats = computed(() => resolveUsageStats(props.state.usageStats));

const maxHourCount = computed(() => Math.max(...usageStats.value.hourlyActivity, 1));

const humanActivities = computed(() =>
  props.state.activities.map((entry) => ({
    entry,
    human: formatHumanActivity(entry),
  }))
);
</script>

<template>
  <div class="h-full overflow-y-auto overscroll-contain px-6 py-5" data-testid="stats-view">
    <div class="meso-content-container space-y-6">
      <!-- Top 3 Bento Metric Cards -->
      <div class="grid grid-cols-3 gap-3">
        <div class="meso-bento px-4 py-3.5">
          <div class="text-[11.5px] font-medium text-[var(--p-text-2)]">今日点按</div>
          <div class="mt-1.5 text-[24px] font-semibold leading-none tracking-[-0.02em] text-[var(--p-text)] tabular-nums">
            {{ usageStats.todayTaps }}
          </div>
          <div class="mt-1 text-[10.5px] text-[var(--p-text-3)]">今天到目前为止</div>
        </div>

        <div class="meso-bento px-4 py-3.5">
          <div class="text-[11.5px] font-medium text-[var(--p-text-2)]">今日语音</div>
          <div
            class="mt-1.5 text-[24px] font-semibold leading-none tracking-[-0.02em] tabular-nums"
            style="color: var(--p-purple);"
          >
            {{ usageStats.todayVoice }}
          </div>
          <div class="mt-1 text-[10.5px] text-[var(--p-text-3)]">豆包按住说话与听写</div>
        </div>

        <div class="meso-bento px-4 py-3.5">
          <div class="text-[11.5px] font-medium text-[var(--p-text-2)]">累计触发</div>
          <div
            data-testid="stats-total-actions"
            class="mt-1.5 text-[24px] font-semibold leading-none tracking-[-0.02em] text-[var(--p-text)] tabular-nums"
          >
            {{ usageStats.totalActions }}
          </div>
          <div class="mt-1 text-[10.5px] text-[var(--p-text-3)]">持久累计统计（不受活动条数上限影响）</div>
        </div>
      </div>

      <!-- 24-Hour Distribution Card -->
      <section>
        <div class="mb-2 flex items-center justify-between">
          <div class="meso-section-title mb-0">今日 24 小时分布</div>
          <button
            type="button"
            data-testid="stats-reset-btn"
            class="ui-btn-ghost"
            @click="emit('resetStats')"
          >
            重置统计
          </button>
        </div>
        <div class="meso-bento px-4 py-4">
          <div class="flex h-[74px] items-end gap-1">
            <div
              v-for="(val, hour) in usageStats.hourlyActivity"
              :key="hour"
              class="flex flex-1 h-full flex-col items-center justify-end"
              :title="`${String(hour).padStart(2, '0')}:00 · ${val} 次`"
            >
              <div
                class="w-full rounded-[3px]"
                :style="{
                  height: val > 0 ? `${Math.max(12, Math.round((val / maxHourCount) * 100))}%` : '3px',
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
          <div class="mt-2 flex items-center justify-between text-[10.5px] text-[var(--p-text-3)] tabular-nums">
            <span>00:00</span>
            <span>06:00</span>
            <span>12:00</span>
            <span>18:00</span>
            <span>24:00</span>
          </div>
        </div>
      </section>

      <!-- Recent Human-Readable Activity Log -->
      <section data-testid="activity-feed">
        <div class="mb-2 flex items-center justify-between">
          <div class="meso-section-title mb-0">
            最近活动（最近 100 条）
            <span class="ml-1.5 text-[11.5px] font-normal text-[var(--p-text-3)] tabular-nums">
              {{ humanActivities.length }}
            </span>
          </div>
          <button
            v-if="humanActivities.length > 0"
            type="button"
            data-testid="activity-clear-btn"
            class="ui-btn-ghost"
            @click="emit('clearActivities')"
          >
            清空记录
          </button>
        </div>

        <div v-if="humanActivities.length > 0" class="meso-group">
          <div
            v-for="item in humanActivities"
            :key="item.entry.id"
            data-testid="activity-item"
            :title="item.human.rawDetail"
            class="meso-row-compact"
          >
            <div class="flex min-w-0 items-center gap-2.5">
              <span class="shrink-0 font-mono text-[11px] text-[var(--p-text-3)] tabular-nums">
                {{ item.human.time }}
              </span>
              <span
                v-if="item.human.controlTag"
                class="shrink-0 rounded-[5px] px-1.5 py-0.5 font-mono text-[10px] font-semibold"
                style="background: var(--p-canvas); color: var(--p-text-2); box-shadow: var(--p-ring);"
              >
                {{ item.human.controlTag }}
              </span>
              <span class="shrink-0 text-[12.5px] font-medium text-[var(--p-text)]">
                {{ item.human.target }}
              </span>
              <span class="truncate text-[12px] text-[var(--p-text-2)]">
                {{ item.human.summary }}
              </span>
            </div>
            <span
              class="h-1.5 w-1.5 shrink-0 rounded-full"
              :style="{ backgroundColor: item.entry.ok ? 'var(--p-green)' : 'var(--p-red)' }"
            />
          </div>
        </div>

        <div
          v-else
          class="meso-group flex flex-col items-center justify-center px-4 py-10 text-center"
        >
          <div class="text-[12.5px] font-medium text-[var(--p-text-2)]">暂无触发记录</div>
          <div class="mt-1 text-[11.5px] text-[var(--p-text-3)]">
            按下 AU05 实体按键或通过“实机测试”触发后，将自动记录于此
          </div>
        </div>
      </section>
    </div>
  </div>
</template>
