<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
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

type LibraryTab = "builtin" | "custom";

interface PresetCardVisual {
  shortName: string;
  tagline: string;
}

const PRESET_CARD_VISUALS: Record<string, PresetCardVisual> = {
  classic_three_layer: { shortName: "经典默认", tagline: "三层标准布局" },
  k3_mode_switch: { shortName: "K3 切模式", tagline: "K3 切滚屏 · 会话 · 应用" },
  k3_dual_mode: { shortName: "K3 双模", tagline: "K3 滚屏 ⇄ 上下会话" },
  vibe_coding_review: { shortName: "代码审查", tagline: "批准 · 拒绝 · Diff" },
  voice_dictation_first: { shortName: "语音优先", tagline: "豆包语音 · 轻快对话" },
  multi_agent_commander: { shortName: "多 AI 指挥", tagline: "旋钮直切 AI 应用" },
};

const COMPACT_ACTION_LABELS: Partial<Record<ActionID, string>> = {
  push_to_talk: "语音",
  smart_confirm: "发送",
  smart_cancel: "取消",
  focus: "切应用",
  next_layer: "切模式",
  prev_layer: "上一模式",
  toggle_diff: "Diff",
  toggle_sidebar: "侧边栏",
  toggle_terminal: "终端",
  command_palette: "命令",
  quick_switcher: "快切",
  next_session: "下会话",
  prev_session: "上会话",
};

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

const libraryTab = ref<LibraryTab>("builtin");
const headerMenuOpen = ref(false);
const cardMenuPreset = ref<KeymapPresetInfo | null>(null);
const popoverStyle = ref<Record<string, string>>({});
const popoverSide = ref<"top" | "bottom">("bottom");
const popoverRef = ref<HTMLDivElement | null>(null);

const allPresets = computed<KeymapPresetInfo[]>(() =>
  props.state.keymapPresets && props.state.keymapPresets.length > 0
    ? props.state.keymapPresets
    : BUILTIN_KEYMAP_PRESETS
);

const builtinPresets = computed<KeymapPresetInfo[]>(() =>
  allPresets.value.filter((p) => p.builtin !== false)
);

const customPresets = computed<KeymapPresetInfo[]>(() =>
  allPresets.value.filter((p) => p.builtin === false)
);

const activePresetId = computed(() => props.state.keymapPreset || "classic_three_layer");

const activePresetTitle = computed(() => {
  if (activePresetId.value === "custom") return "自定义键位";
  const matched = allPresets.value.find((p) => p.id === activePresetId.value);
  if (!matched) return "当前方案";
  return presetShortName(matched);
});

const activeLayerConfig = computed<LayerConfig | null>(
  () => props.state.layers[props.state.activeLayer] ?? props.state.layers[0] ?? null
);

const switchHintText = computed(() => describeLayerSwitchHint(activeLayerConfig.value).label);

const smartScenarios = computed(() => buildSmartScenarios(activeLayerConfig.value));

const activeKeyChips = computed<{ tag: string; value: string }[]>(() => {
  const layer = activeLayerConfig.value;
  if (!layer) return [];
  const chips: { tag: string; value: string }[] = [
    { tag: "旋钮", value: describeKnobRotaryMode(layer) },
  ];
  for (let i = 0; i < layer.keys.length; i++) {
    const slot = layer.keys[i];
    if (slot.mode === "push_to_talk") {
      chips.push({ tag: `K${i + 1}`, value: "语音" });
      continue;
    }
    const shortText = conciseActionLabel(slot.short);
    if (slot.double === "smart_cancel") {
      chips.push({ tag: `K${i + 1}`, value: `${shortText} / 取消` });
    } else {
      chips.push({ tag: `K${i + 1}`, value: shortText });
    }
  }
  return chips;
});

// 将动作标识转换为 2-4 字极简中文短词用于视觉键位胶囊
function conciseActionLabel(actionId: ActionID): string {
  return COMPACT_ACTION_LABELS[actionId] ?? ACTION_BY_ID[actionId]?.shortLabel ?? actionId;
}

// 返回卡片展示用的精简方案名（内置限制 4-5 字，自定义保留原名）
function presetShortName(preset: KeymapPresetInfo): string {
  return PRESET_CARD_VISUALS[preset.id]?.shortName ?? preset.name;
}

// 返回卡片展示用的单行极简副标题（<= 11 字，避免长句堆砌）
function presetTagline(preset: KeymapPresetInfo): string {
  if (preset.id in PRESET_CARD_VISUALS) {
    return PRESET_CARD_VISUALS[preset.id].tagline;
  }
  const desc = (preset.description || "").trim();
  if (desc) return desc;
  return `${preset.layerCount} 档自定义`;
}

// 计算弹出菜单贴合触发按钮的视口固定坐标并自动规避底部裁切
function anchorPopover(triggerEl: HTMLElement, menuWidth = 148) {
  // Step 1: 读取触发器矩形并判断向下或向上展开方向
  const rect = triggerEl.getBoundingClientRect();
  const left = Math.max(8, Math.min(Math.round(rect.right - menuWidth), window.innerWidth - menuWidth - 8));
  const spaceBelow = window.innerHeight - rect.bottom - 10;
  const openAbove = spaceBelow < 128 && rect.top > spaceBelow;
  popoverSide.value = openAbove ? "top" : "bottom";

  // Step 2: 写入固定定位样式
  if (openAbove) {
    popoverStyle.value = {
      position: "fixed",
      left: `${left}px`,
      bottom: `${Math.max(8, Math.round(window.innerHeight - rect.top + 6))}px`,
      width: `${menuWidth}px`,
    };
  } else {
    popoverStyle.value = {
      position: "fixed",
      left: `${left}px`,
      top: `${Math.round(rect.bottom + 6)}px`,
      width: `${menuWidth}px`,
    };
  }
}

// 关闭所有已展开的顶部或卡片弹出菜单
function closePopovers() {
  headerMenuOpen.value = false;
  cardMenuPreset.value = null;
}

// 切换顶部「···」更多操作菜单（导入 JSON / 导出当前方案）
function toggleHeaderMenu(ev: MouseEvent) {
  // Step 1: 已打开时直接收起，否则锚定按钮下方并展开菜单
  const trigger = ev.currentTarget as HTMLElement | null;
  if (headerMenuOpen.value) {
    closePopovers();
    return;
  }
  cardMenuPreset.value = null;
  if (trigger) anchorPopover(trigger, 148);
  headerMenuOpen.value = true;
}

// 切换单张方案卡片右上角「···」菜单（导出 / 重命名 / 删除）
function toggleCardMenu(preset: KeymapPresetInfo, ev: MouseEvent) {
  // Step 1: 再次点击同一卡片则收起，否则锚定触发按钮并打开该卡片操作菜单
  const trigger = ev.currentTarget as HTMLElement | null;
  if (cardMenuPreset.value?.id === preset.id) {
    closePopovers();
    return;
  }
  headerMenuOpen.value = false;
  if (trigger) anchorPopover(trigger, 136);
  cardMenuPreset.value = preset;
}

// 点击方案卡片后应用该预设（已激活时保持静默不重复提交）
function onSelectPresetCard(preset: KeymapPresetInfo) {
  closePopovers();
  if (activePresetId.value === preset.id) return;
  emit("applyPreset", preset.id);
}

// 从顶部更多菜单打开导入 JSON 弹窗
function onHeaderImport() {
  closePopovers();
  emit("openImportPreset");
}

// 从顶部更多菜单导出当前实时键位配置
function onHeaderExportCurrent() {
  closePopovers();
  emit("exportPreset", "current", activePresetTitle.value);
}

// 从卡片菜单导出指定方案 JSON
function onCardExport() {
  const target = cardMenuPreset.value;
  closePopovers();
  if (target) emit("exportPreset", target.id, target.name);
}

// 从卡片菜单打开自定义方案重命名弹窗
function onCardRename() {
  const target = cardMenuPreset.value;
  closePopovers();
  if (target) emit("openSavePreset", target);
}

// 从卡片菜单删除自定义方案
function onCardDelete() {
  const target = cardMenuPreset.value;
  closePopovers();
  if (target) emit("deletePreset", target.id);
}

// 捕获 Escape 键收起方案页弹出菜单
function onDocumentKeydown(ev: KeyboardEvent) {
  if (!headerMenuOpen.value && !cardMenuPreset.value) return;
  if (ev.key === "Escape") {
    ev.preventDefault();
    ev.stopPropagation();
    closePopovers();
  }
}

// 点击弹出菜单外部时自动收起浮层
function onDocumentPointerDown(ev: PointerEvent) {
  if (!headerMenuOpen.value && !cardMenuPreset.value) return;
  const target = ev.target as Node | null;
  if (!target || popoverRef.value?.contains(target)) return;
  closePopovers();
}

onMounted(() => {
  document.addEventListener("keydown", onDocumentKeydown, true);
  document.addEventListener("pointerdown", onDocumentPointerDown, true);
  window.addEventListener("resize", closePopovers);
});

onUnmounted(() => {
  document.removeEventListener("keydown", onDocumentKeydown, true);
  document.removeEventListener("pointerdown", onDocumentPointerDown, true);
  window.removeEventListener("resize", closePopovers);
});
</script>

<template>
  <div class="h-full overflow-y-auto overscroll-contain px-6 py-4" data-testid="recipes-view">
    <div class="meso-content-container space-y-4">
      <!-- Block 1: Compact Active Preset Hero Summary (~130px, Zero Wall-of-Text) -->
      <section
        class="rounded-[12px] px-4 py-3"
        style="background: var(--p-card);"
        data-testid="recipes-active-card"
      >
        <div class="flex items-center justify-between gap-2">
          <div class="flex min-w-0 items-center gap-2">
            <span
              data-testid="recipes-active-title"
              class="truncate text-[15px] font-semibold tracking-[-0.015em] text-[var(--p-text)]"
            >
              {{ activePresetTitle }}
            </span>
            <span
              v-if="activePresetId === 'custom'"
              data-testid="recipes-custom-badge"
              class="status-pill status-pill-todo"
            >
              未保存
            </span>
            <span
              data-testid="recipes-switch-hint"
              class="status-pill status-pill-todo"
            >
              {{ switchHintText }}
            </span>
          </div>

          <div class="flex shrink-0 items-center gap-1">
            <button
              type="button"
              data-testid="preset-save-current-btn"
              class="ui-btn-compact"
              @click="emit('openSavePreset', null)"
            >
              保存
            </button>
            <button
              type="button"
              data-testid="preset-more-btn"
              aria-label="更多方案操作"
              aria-haspopup="menu"
              :aria-expanded="headerMenuOpen"
              class="meso-icon-btn"
              @click.stop="toggleHeaderMenu"
            >
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <circle cx="3.5" cy="8" r="1.2" fill="currentColor" />
                <circle cx="8" cy="8" r="1.2" fill="currentColor" />
                <circle cx="12.5" cy="8" r="1.2" fill="currentColor" />
              </svg>
            </button>
          </div>
        </div>

        <!-- Inline Mode Switch Pills + Edit Link -->
        <div class="mt-2.5 flex items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              v-for="(layer, idx) in state.layers"
              :key="layer.id ?? layer.index"
              type="button"
              :data-testid="`recipe-layer-${idx}`"
              :aria-pressed="state.activeLayer === idx"
              class="recipe-mode-pill ui-pressable inline-flex h-[26px] items-center rounded-full px-2.5 text-[12.5px] font-medium cursor-pointer"
              :class="state.activeLayer === idx ? 'is-active' : ''"
              @click="emit('selectLayer', idx)"
            >
              {{ formatLayerShortName(layer, idx) }}
            </button>
          </div>

          <button
            type="button"
            data-testid="recipe-edit-active"
            class="ui-btn-ghost shrink-0"
            @click="emit('openDevice')"
          >
            <span>编辑键位</span>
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

        <!-- 4-Chip Visual Key Strip (Zero Prose) -->
        <div
          class="mt-2.5 grid grid-cols-4 gap-1.5"
          data-testid="recipes-key-strip"
        >
          <div
            v-for="chip in activeKeyChips"
            :key="chip.tag"
            class="flex items-center justify-center gap-1.5 rounded-[8px] px-2 py-1.5 text-[12px]"
            style="background: var(--p-canvas); box-shadow: var(--p-ring);"
          >
            <span class="font-mono text-[11px] font-semibold text-[var(--p-text-3)]">
              {{ chip.tag }}
            </span>
            <span class="truncate font-medium text-[var(--p-text)]">
              {{ chip.value }}
            </span>
          </div>
        </div>
      </section>

      <!-- Block 2: Airy 2-Column Meso Bento Preset Library -->
      <section>
        <div class="mb-2.5 flex items-center justify-between gap-2">
          <div class="meso-section-title mb-0">方案库</div>

          <div
            class="seg-track h-[28px] w-[156px]"
            style="--seg-count: 2;"
            :style="{ '--seg-index': libraryTab === 'builtin' ? 0 : 1 }"
            role="tablist"
            aria-label="方案分类"
          >
            <span class="seg-thumb" aria-hidden="true" />
            <button
              type="button"
              role="tab"
              :aria-selected="libraryTab === 'builtin'"
              data-testid="preset-filter-builtin"
              class="seg-btn text-[12.5px] tabular-nums"
              :class="libraryTab === 'builtin' ? 'is-active' : ''"
              @click="libraryTab = 'builtin'"
            >
              内置 ({{ builtinPresets.length }})
            </button>
            <button
              type="button"
              role="tab"
              :aria-selected="libraryTab === 'custom'"
              data-testid="preset-filter-custom"
              class="seg-btn text-[12.5px] tabular-nums"
              :class="libraryTab === 'custom' ? 'is-active' : ''"
              @click="libraryTab = 'custom'"
            >
              我的 ({{ customPresets.length }})
            </button>
          </div>
        </div>

        <!-- Built-In 2x3 Bento Grid -->
        <div
          v-if="libraryTab === 'builtin'"
          class="grid grid-cols-2 gap-2.5"
          data-testid="recipes-presets-group"
        >
          <div
            v-for="preset in builtinPresets"
            :key="preset.id"
            role="button"
            tabindex="0"
            :data-testid="`preset-card-${preset.id}`"
            :aria-pressed="activePresetId === preset.id"
            class="preset-bento-card ui-pressable flex flex-col justify-between rounded-[12px] px-3.5 py-2.5 text-left cursor-pointer"
            :class="activePresetId === preset.id ? 'is-active' : ''"
            @click="onSelectPresetCard(preset)"
            @keydown.enter.prevent="onSelectPresetCard(preset)"
            @keydown.space.prevent="onSelectPresetCard(preset)"
          >
            <div class="flex items-center justify-between gap-2">
              <div class="flex min-w-0 items-center gap-2">
                <!-- Category Line Icon (15px) -->
                <span class="preset-card-icon flex h-4 w-4 shrink-0 items-center justify-center">
                  <svg v-if="preset.category === 'classic'" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <rect x="2.2" y="2.2" width="4.6" height="4.6" rx="1.1" stroke="currentColor" stroke-width="1.3" />
                    <rect x="9.2" y="2.2" width="4.6" height="4.6" rx="1.1" stroke="currentColor" stroke-width="1.3" />
                    <rect x="2.2" y="9.2" width="11.6" height="4.6" rx="1.1" stroke="currentColor" stroke-width="1.3" />
                  </svg>
                  <svg v-else-if="preset.id === 'k3_mode_switch'" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <path d="M2.5 5.3L8 2.6l5.5 2.7L8 8 2.5 5.3zM2.5 8.4L8 11.1l5.5-2.7M2.5 11.3L8 14l5.5-2.7" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                  <svg v-else-if="preset.id === 'k3_dual_mode'" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <path d="M3 5.5h10M10.5 3L13 5.5 10.5 8M13 10.5H3M5.5 8L3 10.5 5.5 13" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                  <svg v-else-if="preset.category === 'review'" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <path d="M3.2 8.4l3 3 6.6-6.8" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                  <svg v-else-if="preset.category === 'voice'" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <rect x="6" y="2.2" width="4" height="7" rx="2" stroke="currentColor" stroke-width="1.3" />
                    <path d="M4 7.8a4 4 0 008 0M8 11.8v2M6 13.8h4" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
                  </svg>
                  <svg v-else width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <circle cx="8" cy="8" r="5.5" stroke="currentColor" stroke-width="1.3" />
                    <path d="M8 5v3l2 1.5" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                </span>
                <span class="truncate text-[13.5px] font-semibold text-[var(--p-text)]">
                  {{ presetShortName(preset) }}
                </span>
              </div>

              <div class="flex shrink-0 items-center gap-0.5">
                <span
                  v-if="activePresetId === preset.id"
                  :data-testid="`preset-active-${preset.id}`"
                  class="flex h-5 w-5 items-center justify-center"
                  style="color: var(--p-accent);"
                  aria-label="当前使用中"
                >
                  <svg width="13" height="13" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                    <path d="M2.4 6.2L4.9 8.7L9.6 3.5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                </span>
                <button
                  type="button"
                  :data-testid="`preset-menu-${preset.id}`"
                  :aria-label="`${presetShortName(preset)} 更多操作`"
                  class="preset-card-more meso-icon-btn !h-5 !w-5"
                  @click.stop="toggleCardMenu(preset, $event)"
                >
                  <svg width="12" height="12" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <circle cx="3.5" cy="8" r="1.2" fill="currentColor" />
                    <circle cx="8" cy="8" r="1.2" fill="currentColor" />
                    <circle cx="12.5" cy="8" r="1.2" fill="currentColor" />
                  </svg>
                </button>
              </div>
            </div>

            <div class="mt-1.5 truncate text-[12px] text-[var(--p-text-2)]">
              {{ presetTagline(preset) }}
            </div>
          </div>
        </div>

        <!-- My Custom Presets Bento Grid -->
        <div
          v-else
          class="grid grid-cols-2 gap-2.5"
          data-testid="recipes-custom-presets-group"
        >
          <div
            v-for="preset in customPresets"
            :key="preset.id"
            role="button"
            tabindex="0"
            :data-testid="`preset-card-${preset.id}`"
            :aria-pressed="activePresetId === preset.id"
            class="preset-bento-card ui-pressable flex flex-col justify-between rounded-[12px] px-3.5 py-2.5 text-left cursor-pointer"
            :class="activePresetId === preset.id ? 'is-active' : ''"
            @click="onSelectPresetCard(preset)"
            @keydown.enter.prevent="onSelectPresetCard(preset)"
            @keydown.space.prevent="onSelectPresetCard(preset)"
          >
            <div class="flex items-center justify-between gap-2">
              <div class="flex min-w-0 items-center gap-2">
                <span class="preset-card-icon flex h-4 w-4 shrink-0 items-center justify-center">
                  <svg width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <path d="M8 2.3l1.6 3.5 3.8.5-2.8 2.6.7 3.8L8 10.9l-3.3 1.8.7-3.8-2.8-2.6 3.8-.5L8 2.3z" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round" />
                  </svg>
                </span>
                <span class="truncate text-[13.5px] font-semibold text-[var(--p-text)]">
                  {{ preset.name }}
                </span>
              </div>

              <div class="flex shrink-0 items-center gap-0.5">
                <span
                  v-if="activePresetId === preset.id"
                  :data-testid="`preset-active-${preset.id}`"
                  class="flex h-5 w-5 items-center justify-center"
                  style="color: var(--p-accent);"
                  aria-label="当前使用中"
                >
                  <svg width="13" height="13" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                    <path d="M2.4 6.2L4.9 8.7L9.6 3.5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                </span>
                <button
                  type="button"
                  :data-testid="`preset-menu-${preset.id}`"
                  :aria-label="`${preset.name} 更多操作`"
                  class="preset-card-more meso-icon-btn !h-5 !w-5"
                  @click.stop="toggleCardMenu(preset, $event)"
                >
                  <svg width="12" height="12" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <circle cx="3.5" cy="8" r="1.2" fill="currentColor" />
                    <circle cx="8" cy="8" r="1.2" fill="currentColor" />
                    <circle cx="12.5" cy="8" r="1.2" fill="currentColor" />
                  </svg>
                </button>
              </div>
            </div>

            <div class="mt-1.5 truncate text-[12px] text-[var(--p-text-2)]">
              {{ presetTagline(preset) }}
            </div>
          </div>

          <!-- Dashed Save Current Card -->
          <button
            type="button"
            data-testid="preset-save-card"
            class="preset-dashed-card ui-pressable flex min-h-[64px] items-center justify-center gap-1.5 rounded-[12px] px-3.5 py-2.5 text-[13px] font-medium text-[var(--p-text-2)] cursor-pointer"
            @click="emit('openSavePreset', null)"
          >
            <svg width="13" height="13" viewBox="0 0 14 14" fill="none" aria-hidden="true">
              <path d="M7 2.8v8.4M2.8 7h8.4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
            </svg>
            <span>保存当前</span>
          </button>

          <!-- Dashed Import Card When Empty -->
          <button
            v-if="customPresets.length === 0"
            type="button"
            data-testid="preset-import-card"
            class="preset-dashed-card ui-pressable flex min-h-[64px] items-center justify-center gap-1.5 rounded-[12px] px-3.5 py-2.5 text-[13px] font-medium text-[var(--p-text-2)] cursor-pointer"
            @click="emit('openImportPreset')"
          >
            <span>导入 JSON</span>
          </button>
        </div>
      </section>

      <!-- Block 3: Compact Single-Row 3-Column Smart Scenarios Strip -->
      <section>
        <div
          class="meso-group grid grid-cols-3 divide-x divide-[var(--p-line-subtle)]"
          data-testid="recipes-smart-scenarios"
        >
          <div
            v-for="item in smartScenarios"
            :key="item.label"
            class="flex flex-col justify-center px-3 py-2"
          >
            <div class="flex items-center gap-1.5">
              <span class="h-1.5 w-1.5 shrink-0 rounded-full" :class="item.dotClass" />
              <span class="text-[11.5px] font-medium text-[var(--p-text-3)]">
                {{ item.label }}
              </span>
            </div>
            <div class="mt-0.5 truncate text-[12.5px] font-medium text-[var(--p-text)]">
              {{ item.mapping }}
            </div>
          </div>
        </div>
      </section>
    </div>

    <!-- Concentric Floating Meso Popover (Header More & Card Actions) -->
    <Teleport to="body">
      <Transition name="popover-fade">
        <div
          v-if="headerMenuOpen || cardMenuPreset"
          ref="popoverRef"
          role="menu"
          :data-side="popoverSide"
          data-testid="preset-action-popover"
          class="meso-popover-menu"
          :style="popoverStyle"
        >
          <template v-if="headerMenuOpen">
            <button
              type="button"
              role="menuitem"
              data-testid="preset-import-btn"
              class="meso-popover-item"
              @click="onHeaderImport"
            >
              <span>导入 JSON</span>
            </button>
            <button
              type="button"
              role="menuitem"
              data-testid="preset-export-current-btn"
              class="meso-popover-item"
              @click="onHeaderExportCurrent"
            >
              <span>导出当前方案</span>
            </button>
          </template>

          <template v-else-if="cardMenuPreset">
            <button
              type="button"
              role="menuitem"
              :data-testid="`preset-export-${cardMenuPreset.id}`"
              class="meso-popover-item"
              @click="onCardExport"
            >
              <span>导出 JSON</span>
            </button>
            <template v-if="cardMenuPreset.builtin === false">
              <button
                type="button"
                role="menuitem"
                :data-testid="`preset-edit-${cardMenuPreset.id}`"
                class="meso-popover-item"
                @click="onCardRename"
              >
                <span>重命名</span>
              </button>
              <div class="my-1 border-t border-[var(--p-line-subtle)]" />
              <button
                type="button"
                role="menuitem"
                :data-testid="`preset-delete-${cardMenuPreset.id}`"
                class="meso-popover-item"
                style="color: var(--p-red);"
                @click="onCardDelete"
              >
                <span>删除</span>
              </button>
            </template>
          </template>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<style scoped>
.recipe-mode-pill {
  background: var(--p-field);
  color: var(--p-text-2);
}

.recipe-mode-pill:hover {
  background: var(--p-field-hover);
  color: var(--p-text);
}

.recipe-mode-pill.is-active {
  background: var(--p-accent-soft);
  color: var(--p-accent);
  box-shadow: var(--p-accent-pill-ring);
}

.preset-bento-card {
  background: var(--p-card);
  box-shadow: var(--p-ring);
}

.preset-bento-card:hover {
  background: var(--p-field-hover);
}

.preset-bento-card.is-active {
  background: var(--p-accent-soft);
  box-shadow: var(--p-accent-pill-ring);
}

.preset-card-icon {
  color: var(--p-text-2);
}

.preset-bento-card.is-active .preset-card-icon {
  color: var(--p-accent);
}

.preset-dashed-card {
  background: transparent;
  border: 1px dashed var(--p-line);
}

.preset-dashed-card:hover {
  background: var(--p-hover);
  color: var(--p-text);
}
</style>
