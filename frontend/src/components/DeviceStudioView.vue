<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from "vue";
import { BUILTIN_KEYMAP_PRESETS } from "../lib/mockData";
import {
  describeKnobRotaryMode,
  describeLayerSwitchHint,
  formatHumanActivity,
  formatLayerShortName,
  formatVirtualPreview,
  resolveLayerPreviews,
} from "../lib/studioHelpers";
import {
  ACTION_BY_ID,
  ACTION_CATALOG,
  type ActionID,
  type ControlIndex,
  type GestureKind,
  type KeyMode,
  type KeyPreview,
  type LayerConfig,
  type PTTConfig,
  type StudioState,
  type TargetSummary,
} from "../types/studio";
import Au05Hardware, { type SelectedSlot } from "./Au05Hardware.vue";
import MacSelect, { type MacSelectOption } from "./ui/MacSelect.vue";
import MacSwitch from "./ui/MacSwitch.vue";

const props = defineProps<{
  state: StudioState;
  activeTarget: TargetSummary | null;
}>();

const emit = defineEmits<{
  selectLayer: [layerIndex: number];
  applyPreset: [presetId: string];
  openSavePreset: [];
  resetLayer: [layerIndex: number];
  updateLayer: [layer: LayerConfig];
  updatePtt: [ptt: PTTConfig];
  triggerControl: [control: ControlIndex, gesture: GestureKind];
  simulateKeyHold: [control: ControlIndex, down: boolean];
}>();

const selectedSlot = ref<SelectedSlot>("knob");
const knobAngle = ref(0);
const knobFlash = ref<"cw" | "ccw" | null>(null);
const virtualPressedKey = ref<number | null>(null);
const virtualKnobPressed = ref(false);
const rippleSeq = ref<Record<number, number>>({ 0: 0, 1: 0, 2: 0 });
const previewHint = ref<string | null>(null);
const savedWhisper = ref(false);
const pttHoldDown = ref(false);

let previewTimer: ReturnType<typeof setTimeout> | null = null;
let flashTimer: ReturnType<typeof setTimeout> | null = null;
let pressTimer: ReturnType<typeof setTimeout> | null = null;
let savedTimer: ReturnType<typeof setTimeout> | null = null;

// 显示底部虚拟预览胶囊并在 2.4 秒后自动收起
function flashPreview(text: string) {
  previewHint.value = text;
  if (previewTimer) clearTimeout(previewTimer);
  previewTimer = setTimeout(() => {
    previewHint.value = null;
  }, 2400);
}

// 展示右上角“已保存”轻提示并在 1.8 秒后隐藏
function flashSaved() {
  savedWhisper.value = true;
  if (savedTimer) clearTimeout(savedTimer);
  savedTimer = setTimeout(() => {
    savedWhisper.value = false;
  }, 1800);
}

onUnmounted(() => {
  if (previewTimer) clearTimeout(previewTimer);
  if (flashTimer) clearTimeout(flashTimer);
  if (pressTimer) clearTimeout(pressTimer);
  if (savedTimer) clearTimeout(savedTimer);
  if (pttHoldDown.value && selectedKeyIndex.value !== null) {
    emit("simulateKeyHold", selectedKeyIndex.value as ControlIndex, false);
  }
});

const currentLayer = computed<LayerConfig>(
  () => props.state.layers[props.state.activeLayer] ?? props.state.layers[0]
);

const activePresetId = computed(() => props.state.keymapPreset || "classic_three_layer");

const presetSelectOptions = computed<MacSelectOption[]>(() => {
  const catalog =
    props.state.keymapPresets && props.state.keymapPresets.length > 0
      ? props.state.keymapPresets
      : BUILTIN_KEYMAP_PRESETS;
  const opts: MacSelectOption[] = [];
  for (const p of catalog) {
    if (p.builtin !== false) {
      opts.push({ value: p.id, label: p.name, group: "内置方案" });
    }
  }
  for (const p of catalog) {
    if (p.builtin === false) {
      opts.push({ value: p.id, label: p.name, group: "我的方案" });
    }
  }
  if (activePresetId.value === "custom") {
    opts.push({ value: "custom", label: "自定义（未保存）", disabled: true });
  }
  return opts;
});

const currentRotaryMode = computed(() => describeKnobRotaryMode(currentLayer.value));

// 响应顶部预设选择器切换并通知外层应用对应内置方案
function onPresetSelectChange(val: string | number) {
  const id = String(val);
  if (!id || id === "custom" || id === activePresetId.value) return;
  emit("applyPreset", id);
}

const previews = computed<KeyPreview[]>(() => {
  if (props.state.keyPreviews && props.state.keyPreviews.length === 3) {
    return props.state.keyPreviews;
  }
  return resolveLayerPreviews(
    currentLayer.value,
    props.activeTarget?.status ?? "idle",
    props.state.ptt,
    props.state.pttActive
  );
});

const slotTabs: { id: SelectedSlot; label: string }[] = [
  { id: "knob", label: "旋钮" },
  { id: "key0", label: "K1" },
  { id: "key1", label: "K2" },
  { id: "key2", label: "K3" },
];

const layerSwitchHint = computed(() => describeLayerSwitchHint(currentLayer.value));

// 点击顶部切模式提示胶囊时直接跳转到对应物理控件的配置面板
function focusLayerSwitchSlot() {
  if (layerSwitchHint.value.slot) {
    selectedSlot.value = layerSwitchHint.value.slot;
  }
}

const selectedSlotIndex = computed(() =>
  Math.max(0, slotTabs.findIndex((t) => t.id === selectedSlot.value))
);

const selectedKeyIndex = computed<0 | 1 | 2 | null>(() => {
  if (selectedSlot.value === "key0") return 0;
  if (selectedSlot.value === "key1") return 1;
  if (selectedSlot.value === "key2") return 2;
  return null;
});

const selectedKeySlot = computed(() =>
  selectedKeyIndex.value !== null ? currentLayer.value.keys[selectedKeyIndex.value] : null
);

const isSelectedPTT = computed(() => selectedKeySlot.value?.mode === "push_to_talk");

const actionSelectOptions = computed<MacSelectOption[]>(() =>
  ACTION_CATALOG.map((item) => ({
    value: item.id,
    label: item.label,
    group: item.category,
  }))
);

const normalizedSelectedKeyDouble = computed<string>(() => {
  const raw = selectedKeySlot.value?.double;
  return raw && raw !== "none" ? raw : "none";
});

const hasSelectedKeyDouble = computed(() => normalizedSelectedKeyDouble.value !== "none");

const latestRealEvent = computed(() => {
  const entry = props.state.activities.find((a) => a.source !== "hook") ?? props.state.activities[0];
  if (!entry) return null;
  return {
    entry,
    human: formatHumanActivity(entry),
  };
});

const knobDoublePressOptions = computed<MacSelectOption[]>(() => [
  { value: "none", label: "不启用" },
  ...actionSelectOptions.value,
]);

// 返回指定按键的“按两次”动作短标签，未启用或 PTT 模式时返回空字符串
function keyDoubleShortLabel(idx: 0 | 1 | 2): string {
  const slot = currentLayer.value.keys[idx];
  if (!slot || slot.mode === "push_to_talk") return "";
  if (!slot.double || slot.double === "none") return "";
  return ACTION_BY_ID[slot.double]?.shortLabel ?? slot.double;
}

// 格式化左侧键帽标注卡上简洁的双击手势提示（如“双击取消”“双击拒绝”“双击上一模式”）
function keyDoubleChipLabel(idx: 0 | 1 | 2): string {
  // Step 1: 针对智能取消与上一模式输出最直观的短语，其余动作拼接标准短标
  const slot = currentLayer.value.keys[idx];
  if (!slot || slot.mode === "push_to_talk") return "";
  if (!slot.double || slot.double === "none") return "";
  if (slot.double === "smart_cancel") {
    return props.activeTarget?.status === "waiting_approval" ? "双击拒绝" : "双击取消";
  }
  if (slot.double === "prev_layer") {
    return "双击上一模式";
  }
  return `双击 ${keyDoubleShortLabel(idx)}`;
}

const normalizedKnobDoublePress = computed<string>(() => {
  const raw = currentLayer.value.knob.doublePress;
  return raw && raw !== "none" ? raw : "none";
});

const hasKnobDoublePress = computed(() => normalizedKnobDoublePress.value !== "none");

const knobDoublePressShortLabel = computed(() => {
  const val = normalizedKnobDoublePress.value;
  if (val === "none") return "";
  return ACTION_BY_ID[val as ActionID]?.shortLabel ?? val;
});

const targetOverrideOptions = computed<MacSelectOption[]>(() => [
  { value: "", label: "跟随当前激活目标" },
  ...props.state.targets.map((t) => ({
    value: t.id,
    label: `固定发送到 ${t.name}`,
  })),
]);

const pttTriggerOptions: MacSelectOption[] = [
  { value: "right_opt", label: "右 Option（豆包默认）" },
  { value: "fn", label: "Fn / Globe" },
  { value: "right_cmd", label: "右 Command" },
  { value: "left_opt", label: "左 Option" },
  { value: "custom", label: "自定义按键..." },
];

const pttTriggerPreset = ref("right_opt");
const pttCustomKey = ref("");

// 将后端豆包 PTT 触发键列表同步到本地预设与自定义输入框
function syncPTTFields(ptt: PTTConfig) {
  // Step 1: 拼接触发键数组并判断属于内置预设还是自定义按键
  const joined = (ptt.triggerKeys ?? ["right_opt"]).join("+");
  const known = ["right_opt", "fn", "right_cmd", "left_opt"];
  if (known.includes(joined)) {
    pttTriggerPreset.value = joined;
    pttCustomKey.value = "";
  } else {
    pttTriggerPreset.value = "custom";
    pttCustomKey.value = joined;
  }
}

watch(
  () => props.state.ptt,
  (ptt) => syncPTTFields(ptt),
  { immediate: true, deep: true }
);

// 深拷贝当前功能层配置以便不可变更新
function cloneLayer(): LayerConfig {
  return JSON.parse(JSON.stringify(currentLayer.value)) as LayerConfig;
}

// 切换当前选中物理按键的“短按/长按”或“按住说话”模式
function setKeyMode(mode: KeyMode) {
  // Step 1: 拷贝当前层并更新指定键位模式与按住说话默认标签
  const idx = selectedKeyIndex.value;
  if (idx === null) return;
  const next = cloneLayer();
  next.keys[idx].mode = mode;
  if (mode === "push_to_talk") {
    next.keys[idx].label = "按住说话 (豆包)";
  }

  // Step 2: 即时提交到后端并闪现“已保存”提示
  emit("updateLayer", next);
  flashSaved();
}

// 更新当前选中物理按键的短按、双击、长按或覆盖目标字段
function updateKeyField(field: "short" | "double" | "long" | "targetOverride", value: string) {
  // Step 1: 拷贝当前层并按字段类型规范化赋值
  const idx = selectedKeyIndex.value;
  if (idx === null) return;
  const next = cloneLayer();
  if (field === "targetOverride") {
    next.keys[idx].targetOverride = value || undefined;
  } else if (field === "double") {
    next.keys[idx].double = value === "none" ? "none" : (value as ActionID);
  } else {
    next.keys[idx][field] = value as ActionID;
  }

  // Step 2: 提交层配置变更并反馈保存状态
  emit("updateLayer", next);
  flashSaved();
}

// 更新当前功能层旋钮的旋转、短按、双击或长按动作绑定
function updateKnobField(field: "cw" | "ccw" | "press" | "doublePress" | "longPress", value: string) {
  // Step 1: 拷贝当前层并写入指定旋钮动作
  const next = cloneLayer();
  if (field === "doublePress") {
    next.knob.doublePress = value === "none" ? "none" : (value as ActionID);
  } else {
    next.knob[field] = value as ActionID;
  }

  // Step 2: 立即提交层配置更新并闪现已保存状态
  emit("updateLayer", next);
  flashSaved();
}

// 提交豆包按住说话配置的增量修改并提示已保存
function emitPTTPatch(patch: Partial<PTTConfig>) {
  emit("updatePtt", { ...props.state.ptt, ...patch });
  flashSaved();
}

// 响应语音热键下拉框切换，内置预设直接生效
function onPTTPresetChange(val: string | number) {
  const preset = String(val);
  pttTriggerPreset.value = preset;
  if (preset !== "custom") {
    emitPTTPatch({ enabled: true, triggerKeys: [preset] });
  }
}

// 拆分并保存用户自定义的语音组合键
function saveCustomPTTKeys() {
  const keys = pttCustomKey.value
    .split("+")
    .map((k) => k.trim().toLowerCase())
    .filter(Boolean);
  emitPTTPatch({ enabled: true, triggerKeys: keys.length > 0 ? keys : ["right_opt"] });
}

/* ---- 100% Pure Virtual Hardware Preview Handlers (ZERO OS side effects!) ---- */

// 递增指定键位的涟漪动画序列号以触发单次按压波纹
function triggerRipple(idx: 0 | 1 | 2) {
  rippleSeq.value = {
    ...rippleSeq.value,
    [idx]: (rippleSeq.value[idx] ?? 0) + 1,
  };
}

// 处理虚拟示意图按键按下事件（仅界面预览，不发送真实按键）
function onPreviewKeyDown(idx: 0 | 1 | 2) {
  // Step 1: 选中该槽位并触发虚拟按下与涟漪动效
  selectedSlot.value = `key${idx}` as SelectedSlot;
  virtualPressedKey.value = idx;
  triggerRipple(idx);

  // Step 2: 若为按住说话模式，则提示按住豆包语音预览文案
  const slot = currentLayer.value.keys[idx];
  if (slot.mode === "push_to_talk") {
    flashPreview(
      formatVirtualPreview({
        kind: "ptt_hold",
        label: previews.value[idx]?.label || "按住说话",
        targetName: props.activeTarget?.name,
        triggerKeys: props.state.ptt.triggerKeys,
      })
    );
  }
}

// 处理虚拟示意图按键松开事件并还原按压态
function onPreviewKeyUp(idx: 0 | 1 | 2) {
  // Step 1: 释放当前虚拟按键高亮
  if (virtualPressedKey.value === idx) {
    virtualPressedKey.value = null;
  }

  // Step 2: 若处于 PTT 按住预览则切换为松开上屏提示
  const slot = currentLayer.value.keys[idx];
  if (slot.mode === "push_to_talk" && previewHint.value?.includes("按住")) {
    flashPreview(
      formatVirtualPreview({
        kind: "ptt_release",
        label: "按住说话",
        targetName: props.activeTarget?.name,
      })
    );
  }
}

// 处理虚拟示意图按键短按点击预览（零系统副作用）
function onPreviewKeyClick(idx: 0 | 1 | 2) {
  // Step 1: 选中键位并跳过已由按住处理的 PTT 键
  selectedSlot.value = `key${idx}` as SelectedSlot;
  const slot = currentLayer.value.keys[idx];
  if (slot.mode === "push_to_talk") return;

  // Step 2: 展示该键短按语义的纯界面预览提示
  flashPreview(
    formatVirtualPreview({
      kind: "key_short",
      label: previews.value[idx]?.label || ACTION_BY_ID[slot.short]?.shortLabel || slot.short,
      targetName: props.activeTarget?.name,
    })
  );
}

// 处理标注卡片上“长按”按钮的纯界面预览
function previewKeyLong(idx: 0 | 1 | 2) {
  // Step 1: 选中键位、触发波纹并显示长按动作预览文案
  selectedSlot.value = `key${idx}` as SelectedSlot;
  triggerRipple(idx);
  const slot = currentLayer.value.keys[idx];
  flashPreview(
    formatVirtualPreview({
      kind: "key_long",
      label: ACTION_BY_ID[slot.long]?.shortLabel || slot.long,
      targetName: props.activeTarget?.name,
    })
  );
}

// 处理标注卡片上“按两次”按钮的纯界面预览
function previewKeyDouble(idx: 0 | 1 | 2) {
  // Step 1: 选中键位、触发涟漪并展示按两次动作预览文案
  selectedSlot.value = `key${idx}` as SelectedSlot;
  triggerRipple(idx);
  flashPreview(
    formatVirtualPreview({
      kind: "key_double",
      label: keyDoubleShortLabel(idx),
      targetName: props.activeTarget?.name,
    })
  );
}

// 处理旋钮短按纯界面预览
function onPreviewKnobPress() {
  // Step 1: 选中旋钮并播放短促按压回弹动画
  selectedSlot.value = "knob";
  virtualKnobPressed.value = true;
  if (pressTimer) clearTimeout(pressTimer);
  pressTimer = setTimeout(() => {
    virtualKnobPressed.value = false;
  }, 170);

  // Step 2: 展示旋钮短按动作的纯界面预览文案
  const label = ACTION_BY_ID[currentLayer.value.knob.press]?.shortLabel || currentLayer.value.knob.press;
  flashPreview(formatVirtualPreview({ kind: "knob_press", label, targetName: props.activeTarget?.name }));
}

// 处理旋钮双击纯界面预览
function previewKnobDouble() {
  // Step 1: 选中旋钮并触发短暂按压反馈
  selectedSlot.value = "knob";
  virtualKnobPressed.value = true;
  if (pressTimer) clearTimeout(pressTimer);
  pressTimer = setTimeout(() => {
    virtualKnobPressed.value = false;
  }, 180);

  // Step 2: 显示当前配置的双击动作或零延迟关闭说明
  flashPreview(
    formatVirtualPreview({
      kind: "knob_double",
      label: knobDoublePressShortLabel.value,
      targetName: props.activeTarget?.name,
    })
  );
}

// 处理旋钮顺/逆时针旋转纯界面预览（仅旋转角度与提示，不滚动外部窗口）
function onPreviewKnobRotate(dir: "cw" | "ccw") {
  // Step 1: 更新旋钮角度与方向高亮弧线
  selectedSlot.value = "knob";
  knobAngle.value += dir === "cw" ? 32 : -32;
  knobFlash.value = dir;
  if (flashTimer) clearTimeout(flashTimer);
  flashTimer = setTimeout(() => {
    knobFlash.value = null;
  }, 240);

  // Step 2: 展示对应旋转方向的纯界面预览提示
  const actionId = dir === "cw" ? currentLayer.value.knob.cw : currentLayer.value.knob.ccw;
  const label = ACTION_BY_ID[actionId]?.shortLabel || actionId;
  flashPreview(
    formatVirtualPreview({
      kind: dir === "cw" ? "knob_cw" : "knob_ccw",
      label,
      targetName: props.activeTarget?.name,
    })
  );
}

/* ---- Explicit Opt-In Real-Machine Test Triggers ---- */

// 显式按住“实机测试”按钮时向后端发送 PTT 按下事件
function onRealTestPTTDown() {
  if (selectedKeyIndex.value === null) return;
  pttHoldDown.value = true;
  emit("simulateKeyHold", selectedKeyIndex.value as ControlIndex, true);
}

// 松开“实机测试”按钮时向后端发送 PTT 释放事件
function onRealTestPTTUp() {
  if (!pttHoldDown.value || selectedKeyIndex.value === null) return;
  pttHoldDown.value = false;
  emit("simulateKeyHold", selectedKeyIndex.value as ControlIndex, false);
}

const activeSlotLegend = computed(() => {
  if (selectedSlot.value === "knob") {
    const parts = [
      `顺时针 ${ACTION_BY_ID[currentLayer.value.knob.cw]?.shortLabel ?? currentLayer.value.knob.cw}`,
      `逆时针 ${ACTION_BY_ID[currentLayer.value.knob.ccw]?.shortLabel ?? currentLayer.value.knob.ccw}`,
    ];
    if (knobDoublePressShortLabel.value) {
      parts.push(`按两次 ${knobDoublePressShortLabel.value}`);
    }
    return parts.join(" · ");
  }
  const idx = (selectedKeyIndex.value ?? 0) as 0 | 1 | 2;
  const dbl = keyDoubleShortLabel(idx);
  const sub = previews.value[idx]?.sublabel || "";
  if (dbl && sub) return `按两次 ${dbl} · ${sub}`;
  if (dbl) return `按两次 ${dbl}`;
  return sub;
});
</script>

<template>
  <div class="flex h-full flex-col justify-center overflow-hidden" data-testid="device-studio-view">
    <div
      class="meso-studio-container flex min-h-0 flex-1 flex-col overflow-hidden"
      style="max-height: clamp(460px, 96cqh, 610px);"
    >
      <!-- Top Layer Switcher Sub-bar (Dynamic 2/3-Mode Segmented Control + Preset Selector) -->
      <div class="flex shrink-0 items-center justify-between gap-2 px-5 pt-2 pb-2.5">
        <div
          class="seg-track h-[30px] shrink-0"
          :class="state.layers.length <= 2 ? 'w-[148px] min-[840px]:w-[178px]' : 'w-[192px] min-[840px]:w-[238px]'"
          :style="{
            '--seg-count': Math.max(1, state.layers.length),
            '--seg-index': Math.min(state.activeLayer, Math.max(0, state.layers.length - 1)),
          }"
          role="tablist"
          aria-label="按键功能层"
          data-testid="layer-switcher"
        >
          <span class="seg-thumb" aria-hidden="true" />
          <button
            v-for="(layer, idx) in state.layers"
            :key="layer.id ?? layer.index"
            type="button"
            role="tab"
            :aria-selected="state.activeLayer === idx"
            :data-testid="`layer-tab-${idx}`"
            class="seg-btn"
            :class="state.activeLayer === idx ? 'is-active' : ''"
            @click="emit('selectLayer', idx)"
          >
            {{ formatLayerShortName(layer, idx) }}
          </button>
        </div>

        <div class="flex min-w-0 items-center gap-1">
          <div class="max-w-[132px] min-[840px]:max-w-[152px]">
            <MacSelect
              test-id="studio-preset-select"
              size="xs"
              full-width
              aria-label="键位预设方案"
              :model-value="activePresetId"
              :options="presetSelectOptions"
              @update:model-value="onPresetSelectChange"
            />
          </div>
          <span
            v-if="state.pttActive"
            data-testid="ptt-active-badge"
            class="status-pill status-pill-done tabular-nums"
          >
            <span class="h-1.5 w-1.5 rounded-full status-dot-done" />
            正在录音
          </span>
          <button
            v-else
            type="button"
            data-testid="layer-switch-hint"
            class="ui-pressable status-pill status-pill-todo"
            :class="layerSwitchHint.slot ? 'cursor-pointer hover:opacity-85' : 'cursor-default'"
            @click="focusLayerSwitchSlot"
          >
            {{ layerSwitchHint.label }}
          </button>
          <button
            type="button"
            data-testid="studio-save-preset-btn"
            class="ui-btn-ghost"
            @click="emit('openSavePreset')"
          >
            保存方案
          </button>
          <button
            type="button"
            data-testid="reset-layer-btn"
            class="ui-btn-ghost"
            @click="emit('resetLayer', state.activeLayer)"
          >
            恢复默认
          </button>
        </div>
      </div>

    <!-- Main 2-Column Studio Body -->
    <div
      class="flex min-h-0 flex-1 gap-4 overflow-hidden px-5 pb-4"
      style="--au05-scale: clamp(0.90px, 0.175cqh, 1.18px);"
    >
      <!-- Left Hardware Plinth (100% Pure Virtual Preview, Scales Proportionally) -->
      <div
        class="flex shrink-0 flex-col items-center justify-between rounded-[14px] px-3 py-3.5"
        style="width: clamp(216px, 37.5cqw, 312px); background: var(--p-card);"
      >
        <div class="flex w-full items-center justify-between text-[12px] text-[var(--p-text-2)]">
          <span class="font-medium text-[var(--p-text)]">AU05 预览</span>
          <span class="truncate tabular-nums">{{ activeTarget?.name ?? "未选目标" }}</span>
        </div>

        <div class="my-1 flex items-center" style="gap: clamp(10px, 1.8cqw, 16px);">
          <Au05Hardware
            mode="studio"
            :layer="currentLayer"
            :previews="previews"
            :active-status="activeTarget?.status ?? 'idle'"
            :ptt-active="state.pttActive"
            :selected-slot="selectedSlot"
            :pressed-controls="state.device.pressedControls"
            :knob-angle="knobAngle"
            :knob-flash="knobFlash"
            :virtual-pressed-key="virtualPressedKey"
            :virtual-knob-pressed="virtualKnobPressed"
            :ripple-seq="rippleSeq"
            @select-slot="selectedSlot = $event"
            @preview-key-down="onPreviewKeyDown"
            @preview-key-up="onPreviewKeyUp"
            @preview-key-click="onPreviewKeyClick"
            @preview-knob-press="onPreviewKnobPress"
            @preview-knob-rotate="onPreviewKnobRotate"
          />

          <!-- Clean Inline Slot Legend Strip proportionally aligned to Knob + K1/K2/K3 -->
          <div
            class="flex flex-col justify-between"
            style="
              height: calc(280 * var(--au05-scale));
              width: clamp(98px, 16.5cqw, 134px);
              padding-top: calc(48 * var(--au05-scale));
              padding-bottom: calc(10 * var(--au05-scale));
            "
          >
            <!-- Knob Callout -->
            <div
              class="ui-pressable flex flex-col gap-1 rounded-[8px] px-2 py-1.5 text-left cursor-pointer"
              :style="{
                background: selectedSlot === 'knob' ? 'var(--p-elevated)' : 'transparent',
                boxShadow: selectedSlot === 'knob' ? 'var(--p-ring-strong)' : 'none',
              }"
              @click="onPreviewKnobPress"
            >
              <div class="flex items-center justify-between">
                <span class="font-mono text-[11px] font-semibold text-[var(--p-text-3)]">旋钮</span>
                <div class="flex items-center gap-0.5">
                  <button
                    type="button"
                    data-testid="deck-knob-ccw"
                    aria-label="预览逆时针旋转"
                    class="ui-pressable flex h-4 w-4 items-center justify-center rounded-[4px] text-[11px] text-[var(--p-text-2)] hover:bg-[var(--p-field)]"
                    @click.stop="onPreviewKnobRotate('ccw')"
                  >
                    ↺
                  </button>
                  <button
                    type="button"
                    data-testid="deck-knob-cw"
                    aria-label="预览顺时针旋转"
                    class="ui-pressable flex h-4 w-4 items-center justify-center rounded-[4px] text-[11px] text-[var(--p-text-2)] hover:bg-[var(--p-field)]"
                    @click.stop="onPreviewKnobRotate('cw')"
                  >
                    ↻
                  </button>
                </div>
              </div>
              <span
                data-testid="deck-knob-mode-label"
                class="truncate whitespace-nowrap text-[12.5px] font-medium text-[var(--p-text)]"
              >
                旋转 · {{ currentRotaryMode }}
              </span>
              <button
                v-if="hasKnobDoublePress"
                type="button"
                data-testid="deck-knob-double"
                class="ui-pressable truncate text-left text-[11px] text-[var(--p-text-2)] hover:text-[var(--p-text)]"
                @click.stop="previewKnobDouble"
              >
                按两次 · {{ knobDoublePressShortLabel }}
              </button>
            </div>

            <!-- K1..K3 Callout Chips -->
            <div class="flex flex-col gap-1.5">
              <div
                v-for="idx in ([0, 1, 2] as const)"
                :key="idx"
                class="ui-pressable flex flex-col justify-center rounded-[8px] px-2 py-1 text-left cursor-pointer"
                :style="{
                  minHeight: 'calc(46 * var(--au05-scale))',
                  background: selectedSlot === `key${idx}` ? 'var(--p-elevated)' : 'transparent',
                  boxShadow: selectedSlot === `key${idx}` ? 'var(--p-ring-strong)' : 'none',
                }"
                @click="onPreviewKeyClick(idx)"
              >
                <div class="flex items-center justify-between gap-1">
                  <span class="font-mono text-[11px] font-semibold text-[var(--p-text-3)]">
                    K{{ idx + 1 }}
                  </span>
                  <span
                    v-if="currentLayer.keys[idx].mode === 'push_to_talk'"
                    :data-testid="`deck-key-${idx + 1}-ptt-badge`"
                    class="rounded-[4px] px-1 py-0.5 text-[10.5px] font-medium"
                    style="background: var(--p-accent-soft); color: var(--p-accent);"
                  >
                    PTT
                  </span>
                  <button
                    v-else
                    type="button"
                    :data-testid="`deck-key-${idx + 1}-long`"
                    class="ui-pressable rounded-[4px] px-1 text-[11px] font-medium text-[var(--p-text-2)] hover:bg-[var(--p-field)] hover:text-[var(--p-text)]"
                    @click.stop="previewKeyLong(idx)"
                  >
                    长按
                  </button>
                </div>
                <span
                  :data-testid="`deck-key-${idx + 1}-label`"
                  class="truncate text-[12.5px] font-medium text-[var(--p-text)]"
                >
                  {{ previews[idx]?.label }}
                </span>
                <button
                  v-if="keyDoubleChipLabel(idx)"
                  type="button"
                  :data-testid="`deck-key-${idx + 1}-double`"
                  class="ui-pressable truncate text-left text-[11px] text-[var(--p-text-2)] hover:text-[var(--p-text)]"
                  @click.stop="previewKeyDouble(idx)"
                >
                  {{ keyDoubleChipLabel(idx) }}
                </button>
              </div>
            </div>
          </div>
        </div>

        <!-- Reserved 28px Floating Virtual Preview Capsule + Live Trigger Feedback Bar -->
        <div class="flex w-full flex-col items-center gap-1">
          <div class="flex h-7 w-full items-center justify-center">
            <Transition name="preview-pill" mode="out-in">
              <div
                v-if="previewHint"
                key="active"
                data-testid="deck-virtual-preview"
                class="inline-flex max-w-full items-center gap-1.5 rounded-full px-2.5 py-1 text-[12px] font-medium"
                style="background: var(--p-canvas); color: var(--p-text); box-shadow: var(--p-bento-shadow);"
              >
                <span class="h-1.5 w-1.5 shrink-0 rounded-full" style="background: var(--p-accent);" />
                <span class="truncate">{{ previewHint }}</span>
              </div>
              <span v-else key="idle" class="text-[11.5px] text-[var(--p-text-3)]">
                仅预览
              </span>
            </Transition>
          </div>

          <div
            v-if="latestRealEvent"
            data-testid="studio-last-event"
            :title="latestRealEvent.human.rawDetail"
            class="flex w-full items-center justify-center gap-1.5 truncate rounded-[7px] px-2 py-1 text-[11.5px] text-[var(--p-text-2)]"
            style="background: var(--p-canvas); box-shadow: var(--p-ring);"
          >
            <span
              class="h-1.5 w-1.5 shrink-0 rounded-full"
              :style="{ backgroundColor: latestRealEvent.entry.ok ? 'var(--p-green)' : 'var(--p-red)' }"
            />
            <span class="truncate">
              最近 · {{ latestRealEvent.human.controlTag || "事件" }} → {{ latestRealEvent.human.target }} · {{ latestRealEvent.human.summary }}
            </span>
          </div>
        </div>
      </div>

      <!-- Right Meso Grouped Keymap Inspector -->
      <div
        class="flex min-w-0 flex-1 flex-col gap-3.5 overflow-y-auto overscroll-contain pr-0.5"
        data-testid="keymap-editor"
      >
        <!-- Slot Segmented Bar -->
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div
            class="seg-track h-[30px] w-full max-w-[252px]"
            style="--seg-count: 4;"
            :style="{ '--seg-index': selectedSlotIndex }"
            role="tablist"
            aria-label="选择要配置的物理按键"
          >
            <span class="seg-thumb" aria-hidden="true" />
            <button
              v-for="tab in slotTabs"
              :key="tab.id"
              type="button"
              role="tab"
              :aria-selected="selectedSlot === tab.id"
              :data-testid="`inspector-slot-${tab.id}`"
              class="seg-btn"
              :class="selectedSlot === tab.id ? 'is-active' : ''"
              @click="selectedSlot = tab.id"
            >
              {{ tab.label }}
            </button>
          </div>

          <Transition name="icon-morph" mode="out-in">
            <span
              v-if="savedWhisper"
              key="saved"
              data-testid="inspector-saved-whisper"
              class="inline-flex items-center gap-1 text-[12.5px] font-medium"
              style="color: var(--p-green);"
            >
              <svg width="12" height="12" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                <path d="M2.4 6.2L4.9 8.7L9.6 3.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
              </svg>
              已保存
            </span>
            <span v-else key="hint" class="text-[12px] text-[var(--p-text-3)] truncate">
              {{ activeSlotLegend || "修改即时生效" }}
            </span>
          </Transition>
        </div>

        <!-- Grouped Settings Card 1: Slot Bindings -->
        <Transition name="inspector-glide" mode="out-in">
          <div v-if="selectedKeySlot && selectedKeyIndex !== null" :key="`key-${selectedKeyIndex}`" class="space-y-3.5">
            <div class="meso-group">
              <div class="meso-row-compact flex-wrap">
                <div class="meso-row-title">触发方式</div>
                <div
                  class="seg-track h-[30px] w-[172px] shrink-0"
                  style="--seg-count: 2;"
                  :style="{ '--seg-index': isSelectedPTT ? 1 : 0 }"
                >
                  <span class="seg-thumb" aria-hidden="true" />
                  <button
                    type="button"
                    data-testid="keymap-mode-tap-hold"
                    class="seg-btn"
                    :class="!isSelectedPTT ? 'is-active' : ''"
                    @click="setKeyMode('tap_hold')"
                  >
                    按键动作
                  </button>
                  <button
                    type="button"
                    data-testid="keymap-mode-ptt"
                    class="seg-btn"
                    :class="isSelectedPTT ? 'is-active' : ''"
                    @click="setKeyMode('push_to_talk')"
                  >
                    按住说话
                  </button>
                </div>
              </div>

              <!-- PTT Mode Rows -->
              <template v-if="isSelectedPTT">
                <div class="meso-row-compact" data-testid="ptt-config-card">
                  <div class="meso-row-title">豆包语音热键</div>
                  <MacSelect
                    test-id="ptt-trigger-select"
                    aria-label="豆包语音热键"
                    :model-value="pttTriggerPreset"
                    :options="pttTriggerOptions"
                    @update:model-value="onPTTPresetChange"
                  />
                </div>

                <div v-if="pttTriggerPreset === 'custom'" class="meso-row-compact">
                  <div class="meso-row-title">自定义组合键</div>
                  <div class="flex items-center gap-1.5">
                    <input
                      v-model="pttCustomKey"
                      data-testid="ptt-custom-keys-input"
                      placeholder="例如: right_opt"
                      class="ui-input w-[144px] font-mono text-[12.5px]"
                      @keydown.enter.prevent="saveCustomPTTKeys"
                    />
                    <button
                      type="button"
                      data-testid="ptt-save-btn"
                      class="ui-btn-secondary"
                      @click="saveCustomPTTKeys"
                    >
                      保存
                    </button>
                  </div>
                </div>

                <div class="meso-row-compact">
                  <div class="meso-row-title">说话前自动聚焦输入框</div>
                  <MacSwitch
                    test-id="ptt-auto-focus-toggle"
                    aria-label="说话前自动聚焦输入框"
                    :model-value="state.ptt.autoFocusInput"
                    @update:model-value="emitPTTPatch({ autoFocusInput: $event })"
                  />
                </div>

                <div class="meso-row-compact">
                  <div class="meso-row-title">松开自动回车发送</div>
                  <MacSwitch
                    test-id="ptt-auto-send-toggle"
                    aria-label="松开自动回车发送"
                    :model-value="state.ptt.autoSendOnRelease"
                    @update:model-value="emitPTTPatch({ autoSendOnRelease: $event })"
                  />
                </div>

                <div class="meso-row-compact">
                  <div class="meso-row-title">自动切到豆包输入法</div>
                  <MacSwitch
                    test-id="ptt-switch-ime-toggle"
                    aria-label="自动切到豆包输入法"
                    :model-value="state.ptt.switchInputSource"
                    @update:model-value="emitPTTPatch({ switchInputSource: $event })"
                  />
                </div>
              </template>

              <!-- Tap / Hold Mode Rows -->
              <template v-else>
                <div class="meso-row-compact">
                  <div class="meso-row-title">按一次</div>
                  <MacSelect
                    test-id="keymap-short-select"
                    aria-label="按一次动作"
                    :model-value="selectedKeySlot.short"
                    :options="actionSelectOptions"
                    @update:model-value="updateKeyField('short', String($event))"
                  />
                </div>

                <div class="meso-row-compact">
                  <div class="meso-row-title">按两次</div>
                  <MacSelect
                    test-id="key-double-select"
                    aria-label="按两次动作"
                    :model-value="normalizedSelectedKeyDouble"
                    :options="knobDoublePressOptions"
                    @update:model-value="updateKeyField('double', String($event))"
                  />
                </div>

                <div class="meso-row-compact">
                  <div class="meso-row-title">长按</div>
                  <MacSelect
                    test-id="keymap-long-select"
                    aria-label="长按动作"
                    :model-value="selectedKeySlot.long"
                    :options="actionSelectOptions"
                    @update:model-value="updateKeyField('long', String($event))"
                  />
                </div>

                <div class="meso-row-compact">
                  <div class="meso-row-title">目标应用</div>
                  <MacSelect
                    test-id="keymap-target-override-select"
                    aria-label="目标应用"
                    :model-value="selectedKeySlot.targetOverride ?? ''"
                    :options="targetOverrideOptions"
                    @update:model-value="updateKeyField('targetOverride', String($event))"
                  />
                </div>
              </template>
            </div>

            <!-- Grouped Card 2: Explicit Opt-In Real-Machine Test -->
            <div class="meso-group">
              <div class="meso-row-compact flex-wrap">
                <div class="min-w-0">
                  <div class="meso-row-title">实机触发测试</div>
                  <div class="meso-row-sub">
                    目标 · {{ activeTarget?.name ?? "当前目标" }}
                  </div>
                </div>

                <div v-if="isSelectedPTT" class="shrink-0">
                  <button
                    type="button"
                    data-testid="inspector-test-ptt-hold"
                    class="ui-btn-secondary"
                    :style="
                      state.pttActive
                        ? { background: 'var(--p-green-soft)', color: 'var(--p-green)' }
                        : undefined
                    "
                    @pointerdown.prevent="onRealTestPTTDown"
                    @pointerup.prevent="onRealTestPTTUp"
                    @pointerleave="onRealTestPTTUp"
                    @pointercancel="onRealTestPTTUp"
                  >
                    {{ state.pttActive ? "松开结束说话" : "按住实机测试" }}
                  </button>
                </div>

                <div v-else class="flex shrink-0 items-center gap-1.5">
                  <button
                    type="button"
                    data-testid="inspector-test-short"
                    class="ui-btn-secondary"
                    @click="emit('triggerControl', selectedKeyIndex as ControlIndex, 'short_press')"
                  >
                    按一次
                  </button>
                  <button
                    type="button"
                    data-testid="inspector-test-double"
                    :disabled="!hasSelectedKeyDouble"
                    class="ui-btn-secondary"
                    @click="emit('triggerControl', selectedKeyIndex as ControlIndex, 'double_press')"
                  >
                    按两次
                  </button>
                  <button
                    type="button"
                    data-testid="inspector-test-long"
                    class="ui-btn-secondary"
                    @click="emit('triggerControl', selectedKeyIndex as ControlIndex, 'long_press')"
                  >
                    长按
                  </button>
                </div>
              </div>
            </div>
          </div>

          <!-- Knob Bindings -->
          <div v-else key="knob-panel" class="space-y-3.5">
            <div class="meso-group">
              <div class="meso-row-compact">
                <div class="meso-row-title">顺时针旋转</div>
                <MacSelect
                  test-id="knob-cw-select"
                  aria-label="顺时针旋转动作"
                  :model-value="currentLayer.knob.cw"
                  :options="actionSelectOptions"
                  @update:model-value="updateKnobField('cw', String($event))"
                />
              </div>

              <div class="meso-row-compact">
                <div class="meso-row-title">逆时针旋转</div>
                <MacSelect
                  test-id="knob-ccw-select"
                  aria-label="逆时针旋转动作"
                  :model-value="currentLayer.knob.ccw"
                  :options="actionSelectOptions"
                  @update:model-value="updateKnobField('ccw', String($event))"
                />
              </div>

              <div class="meso-row-compact">
                <div class="meso-row-title">按一次</div>
                <MacSelect
                  test-id="knob-press-select"
                  aria-label="旋钮按一次动作"
                  :model-value="currentLayer.knob.press"
                  :options="actionSelectOptions"
                  @update:model-value="updateKnobField('press', String($event))"
                />
              </div>

              <div class="meso-row-compact">
                <div class="meso-row-title">按两次</div>
                <MacSelect
                  test-id="knob-double-press-select"
                  aria-label="旋钮按两次动作"
                  :model-value="normalizedKnobDoublePress"
                  :options="knobDoublePressOptions"
                  @update:model-value="updateKnobField('doublePress', String($event))"
                />
              </div>

              <div class="meso-row-compact">
                <div class="meso-row-title">长按</div>
                <MacSelect
                  test-id="knob-long-select"
                  aria-label="旋钮长按动作"
                  :model-value="currentLayer.knob.longPress"
                  :options="actionSelectOptions"
                  @update:model-value="updateKnobField('longPress', String($event))"
                />
              </div>
            </div>

            <div class="meso-group">
              <div class="meso-row-compact flex-wrap">
                <div class="min-w-0">
                  <div class="meso-row-title">实机触发测试</div>
                  <div class="meso-row-sub">目标 · {{ activeTarget?.name ?? "当前目标" }}</div>
                </div>
                <div class="flex shrink-0 items-center gap-1.5">
                  <button
                    type="button"
                    data-testid="inspector-test-knob-ccw"
                    class="ui-btn-secondary"
                    @click="emit('triggerControl', 5, 'rotate_ccw')"
                  >
                    ↺ 逆转
                  </button>
                  <button
                    type="button"
                    data-testid="inspector-test-knob-press"
                    class="ui-btn-secondary"
                    @click="emit('triggerControl', 3, 'short_press')"
                  >
                    按一次
                  </button>
                  <button
                    type="button"
                    data-testid="inspector-test-knob-double"
                    :disabled="!hasKnobDoublePress"
                    class="ui-btn-secondary"
                    @click="emit('triggerControl', 3, 'double_press')"
                  >
                    按两次
                  </button>
                  <button
                    type="button"
                    data-testid="inspector-test-knob-cw"
                    class="ui-btn-secondary"
                    @click="emit('triggerControl', 4, 'rotate_cw')"
                  >
                    顺转 ↻
                  </button>
                </div>
              </div>
            </div>
          </div>
        </Transition>
      </div>
    </div>
    </div>
  </div>
</template>
