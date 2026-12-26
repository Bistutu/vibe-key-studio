<script setup lang="ts">
import { computed } from "vue";
import { describeLayerSwitchHint } from "../lib/studioHelpers";
import {
  ACTION_BY_ID,
  type ActionID,
  type LayerConfig,
  type StudioState,
  type TargetSummary,
} from "../types/studio";

const props = defineProps<{
  state: StudioState;
  activeTarget: TargetSummary | null;
}>();

const emit = defineEmits<{
  selectLayer: [layerIndex: number];
  openDevice: [];
}>();

const layerShortNames = ["助手", "切换", "工作区"];

const compactActionLabels: Partial<Record<ActionID, string>> = {
  push_to_talk: "语音",
  smart_confirm: "确认",
  smart_cancel: "停止",
  focus: "切应用",
};

const smartScenarios: { label: string; dotClass: string; mapping: string }[] = [
  { label: "等待确认", dotClass: "status-dot-waiting", mapping: "K2 批准 · K3 拒绝" },
  { label: "运行中", dotClass: "status-dot-doing", mapping: "K2 发送 · K3 停止" },
  { label: "空闲", dotClass: "status-dot-todo", mapping: "K2 发送 · K3 新建" },
];

const activeLayerConfig = computed<LayerConfig | null>(
  () => props.state.layers[props.state.activeLayer] ?? props.state.layers[0] ?? null
);

const switchHintText = computed(() => describeLayerSwitchHint(activeLayerConfig.value).label);

// 将动作标识转换为极简中文短词用于模式单行摘要
function conciseActionLabel(actionId: ActionID): string {
  return compactActionLabels[actionId] ?? ACTION_BY_ID[actionId]?.shortLabel ?? actionId;
}

// 按物理自上而下顺序生成单行模式摘要（旋钮 · K1 · K2 · K3）
function summarizeLayer(layer: LayerConfig): string {
  // Step 1: 拼接旋钮主动作与 K1~K3 按键的极简中文摘要
  const parts: string[] = [`旋钮 ${conciseActionLabel(layer.knob.press)}`];
  for (let i = 0; i < layer.keys.length; i++) {
    const slot = layer.keys[i];
    const label =
      slot.mode === "push_to_talk" ? "语音" : conciseActionLabel(slot.short);
    parts.push(`K${i + 1} ${label}`);
  }
  return parts.join(" · ");
}

// 切换到指定模式并进入按键与旋钮编辑页
function editLayer(idx: number) {
  emit("selectLayer", idx);
  emit("openDevice");
}
</script>

<template>
  <div class="h-full overflow-y-auto overscroll-contain px-6 py-5" data-testid="recipes-view">
    <div class="meso-content-container space-y-6">
      <!-- Section 1: Single 3-Row Meso Group for Key Modes -->
      <section>
        <div class="mb-2 flex items-center justify-between gap-2">
          <div class="meso-section-title mb-0">按键模式</div>
          <span
            data-testid="recipes-switch-hint"
            class="text-[12px] text-[var(--p-text-3)]"
          >
            {{ switchHintText }}
          </span>
        </div>

        <div class="meso-group">
          <div
            v-for="(layer, idx) in state.layers"
            :key="layer.index"
            :data-testid="`recipe-layer-${idx}`"
            class="meso-row"
          >
            <div class="min-w-0">
              <div class="flex items-center gap-2">
                <span class="meso-row-title font-semibold">
                  {{ layerShortNames[idx] ?? layer.name }}
                </span>
                <span
                  v-if="state.activeLayer === idx"
                  class="status-pill status-pill-doing"
                >
                  使用中
                </span>
              </div>
              <div class="meso-row-sub truncate">
                {{ summarizeLayer(layer) }}
              </div>
            </div>

            <div class="flex shrink-0 items-center gap-1.5">
              <button
                v-if="state.activeLayer !== idx"
                type="button"
                :data-testid="`recipe-activate-${idx}`"
                class="ui-btn-secondary"
                @click="emit('selectLayer', idx)"
              >
                启用
              </button>
              <button
                type="button"
                :data-testid="`recipe-edit-${idx}`"
                class="ui-btn-ghost"
                @click="editLayer(idx)"
              >
                <span>编辑</span>
                <svg width="11" height="11" viewBox="0 0 14 14" fill="none" aria-hidden="true">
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
          </div>
        </div>
      </section>

      <!-- Section 2: Compact 3-Row Smart Context Scenarios (Zero Raw Enums) -->
      <section>
        <div class="meso-section-title">智能场景</div>
        <div class="meso-group" data-testid="recipes-smart-scenarios">
          <div
            v-for="item in smartScenarios"
            :key="item.label"
            class="meso-row-compact"
          >
            <div class="flex items-center gap-2">
              <span class="h-1.5 w-1.5 shrink-0 rounded-full" :class="item.dotClass" />
              <span class="meso-row-title">{{ item.label }}</span>
            </div>
            <span class="text-[13px] text-[var(--p-text-2)]">
              {{ item.mapping }}
            </span>
          </div>
        </div>
      </section>
    </div>
  </div>
</template>
