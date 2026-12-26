<script setup lang="ts">
import { computed, ref } from "vue";
import { resolveLayerPreviews } from "../lib/studioHelpers";
import {
  ACTION_BY_ID,
  getStatusMeta,
  type AgentStatus,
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

const layerShortNames = ["助手层", "切换层", "工作区层"];
const previewStatus = ref<AgentStatus>("waiting_approval");

const previewStatuses: { id: AgentStatus; label: string }[] = [
  { id: "waiting_approval", label: "等待确认" },
  { id: "running", label: "运行中" },
  { id: "idle", label: "空闲" },
];

const smartFlowPreviews = computed(() => {
  const layer0 = props.state.layers[0];
  if (!layer0) return [];
  return resolveLayerPreviews(layer0, previewStatus.value, props.state.ptt, false);
});
</script>

<template>
  <div class="h-full overflow-y-auto overscroll-contain px-6 py-5" data-testid="recipes-view">
    <div class="meso-content-container space-y-6">
      <!-- Section 1: 3-Layer Keymap Recipes -->
      <section>
        <div class="meso-section-title">按键层配方</div>
        <div class="space-y-2.5">
          <div
            v-for="(layer, idx) in state.layers"
            :key="layer.index"
            :data-testid="`recipe-layer-${idx}`"
            class="meso-group px-4 py-3.5"
          >
            <div class="flex items-center justify-between gap-3">
              <div class="min-w-0">
                <div class="flex items-center gap-2">
                  <span class="text-[13px] font-semibold text-[var(--p-text)]">
                    Layer {{ idx + 1 }} · {{ layerShortNames[idx] ?? layer.name }}
                  </span>
                  <span
                    v-if="state.activeLayer === idx"
                    class="status-pill status-pill-doing"
                  >
                    使用中
                  </span>
                </div>
                <p class="mt-0.5 text-[11.5px] text-[var(--p-text-2)]">
                  {{ layer.subtitle }}
                </p>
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
                  class="ui-btn-ghost"
                  @click="emit('selectLayer', idx); emit('openDevice')"
                >
                  编辑键位
                </button>
              </div>
            </div>

            <!-- Compact 4-Slot Binding Strip -->
            <div class="mt-3 grid grid-cols-2 gap-2 sm:grid-cols-4">
              <div
                v-for="(slot, kIdx) in layer.keys"
                :key="kIdx"
                class="rounded-[8px] px-2.5 py-2"
                style="background: var(--p-canvas); box-shadow: var(--p-ring);"
              >
                <div class="font-mono text-[10px] font-semibold text-[var(--p-text-3)]">
                  Key {{ kIdx + 1 }}
                </div>
                <div class="mt-0.5 truncate text-[12px] font-medium text-[var(--p-text)]">
                  {{
                    slot.mode === "push_to_talk"
                      ? "按住说话"
                      : ACTION_BY_ID[slot.short]?.shortLabel ?? slot.short
                  }}
                </div>
                <div class="truncate text-[10.5px] text-[var(--p-text-2)]">
                  {{
                    slot.mode === "push_to_talk"
                      ? "豆包语音输入"
                      : `长按 · ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`
                  }}<template v-if="slot.mode !== 'push_to_talk' && slot.double && slot.double !== 'none'"> · 按两次 {{ ACTION_BY_ID[slot.double]?.shortLabel ?? slot.double }}</template>
                </div>
              </div>

              <div
                class="rounded-[8px] px-2.5 py-2"
                style="background: var(--p-canvas); box-shadow: var(--p-ring);"
              >
                <div class="font-mono text-[10px] font-semibold text-[var(--p-text-3)]">
                  旋钮
                </div>
                <div class="mt-0.5 truncate text-[12px] font-medium text-[var(--p-text)]">
                  {{ ACTION_BY_ID[layer.knob.press]?.shortLabel ?? layer.knob.press }}
                </div>
                <div class="truncate text-[10.5px] text-[var(--p-text-2)]">
                  {{ ACTION_BY_ID[layer.knob.ccw]?.shortLabel }} / {{ ACTION_BY_ID[layer.knob.cw]?.shortLabel }}<template v-if="layer.knob.doublePress && layer.knob.doublePress !== 'none'"> · 按两次 {{ ACTION_BY_ID[layer.knob.doublePress]?.shortLabel }}</template>
                </div>
              </div>
            </div>
          </div>
        </div>
      </section>

      <!-- Section 2: Smart Context Flow -->
      <section>
        <div class="flex items-center justify-between mb-2">
          <div class="meso-section-title mb-0">上下文智能语义</div>
          <div class="flex items-center gap-1">
            <button
              v-for="st in previewStatuses"
              :key="st.id"
              type="button"
              :data-testid="`recipe-preview-${st.id}`"
              class="ui-btn-compact"
              :style="
                previewStatus === st.id
                  ? { background: 'var(--p-accent-soft)', color: 'var(--p-accent)' }
                  : undefined
              "
              @click="previewStatus = st.id"
            >
              {{ st.label }}
            </button>
          </div>
        </div>

        <div class="meso-group">
          <div class="meso-row">
            <div>
              <div class="meso-row-title">当前预览场景</div>
              <div class="meso-row-sub">
                Layer 1 随 {{ activeTarget?.name ?? "AI 应用" }} 状态自动切换
              </div>
            </div>
            <span :class="getStatusMeta(previewStatus).badgeClass">
              <span class="h-1.5 w-1.5 rounded-full" :class="getStatusMeta(previewStatus).dotClass" />
              {{ getStatusMeta(previewStatus).shortLabel }}
            </span>
          </div>

          <div
            v-for="(item, idx) in smartFlowPreviews"
            :key="idx"
            class="meso-row-compact"
          >
            <div class="flex items-center gap-2.5">
              <span
                class="inline-flex h-6 w-8 items-center justify-center rounded-[6px] font-mono text-[11px] font-semibold"
                style="background: var(--p-canvas); color: var(--p-text-2); box-shadow: var(--p-ring);"
              >
                K{{ idx + 1 }}
              </span>
              <div>
                <div class="text-[12.5px] font-medium text-[var(--p-text)]">{{ item.label }}</div>
                <div class="text-[11px] text-[var(--p-text-2)]">{{ item.sublabel }}</div>
              </div>
            </div>
            <span class="font-mono text-[11px] text-[var(--p-text-3)]">
              {{ item.actionId }}
            </span>
          </div>
        </div>
      </section>
    </div>
  </div>
</template>
