<script setup lang="ts">
import { computed, ref } from "vue";
import { BUILTIN_KEYMAP_PRESETS } from "../lib/mockData";
import {
  buildSmartScenarios,
  describeKnobRotaryMode,
  describeLayerSwitchHint,
  formatLayerShortName,
} from "../lib/studioHelpers";
import {
  ACTION_BY_ID,
  type ActionID,
  type KeymapPresetInfo,
  type LayerConfig,
  type StudioState,
  type TargetSummary,
} from "../types/studio";

type PresetFilter = "all" | "builtin" | "custom";

const props = defineProps<{
  state: StudioState;
  activeTarget: TargetSummary | null;
}>();

const emit = defineEmits<{
  selectLayer: [layerIndex: number];
  applyPreset: [presetId: string];
  openSavePreset: [editing: KeymapPresetInfo | null];
  openImportPreset: [];
  exportPreset: [presetId: string, title: string];
  deletePreset: [presetId: string];
  openDevice: [];
}>();

const presetFilter = ref<PresetFilter>("all");

const filterTabs: { id: PresetFilter; label: string }[] = [
  { id: "all", label: "全部" },
  { id: "builtin", label: "内置" },
  { id: "custom", label: "我的" },
];

const filterIndex = computed(() =>
  Math.max(0, filterTabs.findIndex((t) => t.id === presetFilter.value))
);

const compactActionLabels: Partial<Record<ActionID, string>> = {
  push_to_talk: "语音",
  smart_confirm: "发送",
  smart_cancel: "取消",
  focus: "切应用",
  next_layer: "切模式",
  prev_layer: "上一模式",
};

const allPresets = computed<KeymapPresetInfo[]>(() =>
  props.state.keymapPresets && props.state.keymapPresets.length > 0
    ? props.state.keymapPresets
    : BUILTIN_KEYMAP_PRESETS
);

const customPresets = computed<KeymapPresetInfo[]>(() =>
  allPresets.value.filter((p) => p.builtin === false)
);

const builtinPresets = computed<KeymapPresetInfo[]>(() =>
  allPresets.value.filter((p) => p.builtin !== false)
);

const showCustomGroup = computed(
  () =>
    (presetFilter.value === "all" && customPresets.value.length > 0) ||
    presetFilter.value === "custom"
);

const showBuiltinGroup = computed(
  () => presetFilter.value === "all" || presetFilter.value === "builtin"
);

const activePresetId = computed(() => props.state.keymapPreset || "classic_three_layer");

const activeLayerConfig = computed<LayerConfig | null>(
  () => props.state.layers[props.state.activeLayer] ?? props.state.layers[0] ?? null
);

const switchHintText = computed(() => describeLayerSwitchHint(activeLayerConfig.value).label);

const smartScenarios = computed(() => buildSmartScenarios(activeLayerConfig.value));

// 将动作标识转换为极简中文短词用于模式单行摘要
function conciseActionLabel(actionId: ActionID): string {
  return compactActionLabels[actionId] ?? ACTION_BY_ID[actionId]?.shortLabel ?? actionId;
}

// 按旋钮旋转功能与物理按键顺序生成简洁单行模式摘要（旋转 · K1 · K2 · K3）
function summarizeLayer(layer: LayerConfig): string {
  // Step 1: 先展示当前层旋钮旋转用途，便于一眼区分滚屏 / 上下会话 / 切应用
  const parts: string[] = [`旋转 ${describeKnobRotaryMode(layer)}`];

  // Step 2: 依次拼接 K1~K3 极简动作语义，并在 K2 启用双击取消时显式标注
  for (let i = 0; i < layer.keys.length; i++) {
    const slot = layer.keys[i];
    if (slot.mode === "push_to_talk") {
      parts.push(`K${i + 1} 语音`);
      continue;
    }
    const shortLabel = conciseActionLabel(slot.short);
    if (slot.double && slot.double !== "none" && slot.double === "smart_cancel") {
      parts.push(`K${i + 1} ${shortLabel}/双击取消`);
    } else {
      parts.push(`K${i + 1} ${shortLabel}`);
    }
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
      <!-- Section 1: Curated Built-In + Custom Keymap Presets -->
      <section class="space-y-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <div class="meso-section-title mb-0">键位方案</div>
            <span
              v-if="activePresetId === 'custom'"
              data-testid="recipes-custom-badge"
              class="status-pill status-pill-todo"
            >
              未保存自定义
            </span>
          </div>

          <div class="flex items-center gap-1.5">
            <div
              class="seg-track h-[28px] w-[144px]"
              style="--seg-count: 3;"
              :style="{ '--seg-index': filterIndex }"
              role="tablist"
              aria-label="筛选键位方案"
            >
              <span class="seg-thumb" aria-hidden="true" />
              <button
                v-for="tab in filterTabs"
                :key="tab.id"
                type="button"
                role="tab"
                :aria-selected="presetFilter === tab.id"
                :data-testid="`preset-filter-${tab.id}`"
                class="seg-btn text-[12.5px]"
                :class="presetFilter === tab.id ? 'is-active' : ''"
                @click="presetFilter = tab.id"
              >
                {{ tab.label }}
              </button>
            </div>

            <button
              type="button"
              data-testid="preset-save-current-btn"
              class="ui-btn-compact"
              @click="emit('openSavePreset', null)"
            >
              保存当前
            </button>
            <button
              type="button"
              data-testid="preset-import-btn"
              class="ui-btn-ghost"
              @click="emit('openImportPreset')"
            >
              导入
            </button>
          </div>
        </div>

        <!-- My Saved Custom Presets (Shown First When Present) -->
        <div v-if="showCustomGroup" class="space-y-1.5" data-testid="recipes-custom-presets-group">
          <div class="px-0.5 text-[12px] font-medium text-[var(--p-text-3)]">我的方案</div>
          <div class="meso-group">
            <div
              v-if="customPresets.length === 0"
              data-testid="preset-custom-empty"
              class="meso-row"
            >
              <div class="min-w-0">
                <div class="meso-row-title">还没有自定义方案</div>
                <div class="meso-row-sub">
                  将当前按键与旋钮配置保存为专属方案，方便一键切换或导出分享
                </div>
              </div>
              <button
                type="button"
                class="ui-btn-compact shrink-0"
                @click="emit('openSavePreset', null)"
              >
                保存当前配置
              </button>
            </div>

            <div
              v-for="preset in customPresets"
              :key="preset.id"
              :data-testid="`preset-row-${preset.id}`"
              class="meso-row"
            >
              <div class="min-w-0">
                <div class="flex items-center gap-1.5">
                  <span class="meso-row-title truncate font-semibold">{{ preset.name }}</span>
                  <span
                    v-if="activePresetId === preset.id"
                    :data-testid="`preset-active-${preset.id}`"
                    class="status-pill status-pill-doing"
                  >
                    使用中
                  </span>
                  <span v-else class="status-pill status-pill-todo">自定义</span>
                  <span class="text-[12px] text-[var(--p-text-3)] tabular-nums">
                    {{ preset.layerCount }} 档
                  </span>
                </div>
                <div class="meso-row-sub truncate" :title="preset.description">
                  {{ preset.summary }}
                </div>
              </div>

              <div class="flex shrink-0 items-center gap-1">
                <button
                  v-if="activePresetId !== preset.id"
                  type="button"
                  :data-testid="`preset-apply-${preset.id}`"
                  class="ui-btn-compact"
                  @click="emit('applyPreset', preset.id)"
                >
                  应用
                </button>
                <span v-else class="px-1.5 text-[12px] font-medium text-[var(--p-text-3)]">
                  当前方案
                </span>
                <button
                  type="button"
                  :data-testid="`preset-export-${preset.id}`"
                  class="ui-btn-ghost"
                  @click="emit('exportPreset', preset.id, preset.name)"
                >
                  导出
                </button>
                <button
                  type="button"
                  :data-testid="`preset-edit-${preset.id}`"
                  class="ui-btn-ghost"
                  @click="emit('openSavePreset', preset)"
                >
                  重命名
                </button>
                <button
                  type="button"
                  :data-testid="`preset-delete-${preset.id}`"
                  class="ui-btn-ghost"
                  style="color: var(--p-red);"
                  @click="emit('deletePreset', preset.id)"
                >
                  删除
                </button>
              </div>
            </div>
          </div>
        </div>

        <!-- 6 Curated Built-In Presets -->
        <div v-if="showBuiltinGroup" class="space-y-1.5" data-testid="recipes-presets-group">
          <div
            v-if="showCustomGroup"
            class="px-0.5 text-[12px] font-medium text-[var(--p-text-3)]"
          >
            内置方案
          </div>
          <div class="meso-group">
            <div
              v-for="preset in builtinPresets"
              :key="preset.id"
              :data-testid="`preset-row-${preset.id}`"
              class="meso-row"
            >
              <div class="min-w-0">
                <div class="flex items-center gap-1.5">
                  <span class="meso-row-title truncate font-semibold">
                    {{ preset.name }}
                  </span>
                  <span
                    v-if="activePresetId === preset.id"
                    :data-testid="`preset-active-${preset.id}`"
                    class="status-pill status-pill-doing"
                  >
                    使用中
                  </span>
                  <span
                    v-if="preset.isDefault && activePresetId !== preset.id"
                    class="status-pill status-pill-todo"
                  >
                    默认
                  </span>
                  <span class="text-[12px] text-[var(--p-text-3)] tabular-nums">
                    {{ preset.layerCount }} 档
                  </span>
                </div>
                <div class="meso-row-sub truncate" :title="preset.description">
                  {{ preset.summary }}
                </div>
              </div>

              <div class="flex shrink-0 items-center gap-1">
                <button
                  v-if="activePresetId !== preset.id"
                  type="button"
                  :data-testid="`preset-apply-${preset.id}`"
                  class="ui-btn-compact"
                  @click="emit('applyPreset', preset.id)"
                >
                  应用
                </button>
                <span
                  v-else
                  class="px-1.5 text-[12px] font-medium text-[var(--p-text-3)]"
                >
                  当前方案
                </span>
                <button
                  type="button"
                  :data-testid="`preset-export-${preset.id}`"
                  class="ui-btn-ghost"
                  @click="emit('exportPreset', preset.id, preset.name)"
                >
                  导出
                </button>
              </div>
            </div>
          </div>
        </div>
      </section>

      <!-- Section 2: Active Preset Layer Modes (2 or 3 Layers) -->
      <section>
        <div class="mb-2 flex items-center justify-between gap-2">
          <div class="meso-section-title mb-0">当前模式档位</div>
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
            :key="layer.id ?? layer.index"
            :data-testid="`recipe-layer-${idx}`"
            class="meso-row"
          >
            <div class="min-w-0">
              <div class="flex items-center gap-2">
                <span class="meso-row-title font-semibold">
                  {{ formatLayerShortName(layer, idx) }}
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

      <!-- Section 3: Dynamic Smart Context Scenarios Reflecting Active Layer K2/K3 Bindings -->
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
