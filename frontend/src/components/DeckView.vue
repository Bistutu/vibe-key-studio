<script setup lang="ts">
import { computed, reactive, ref, watch } from "vue";
import {
  STATUS_META,
  type ControlIndex,
  type GestureKind,
  type LayerConfig,
  type PTTConfig,
  type StudioState,
} from "../types/studio";
import VibeKeyDeck from "./VibeKeyDeck.vue";

const props = defineProps<{
  state: StudioState;
}>();

const emit = defineEmits<{
  selectLayer: [index: number];
  updateLayer: [layer: LayerConfig];
  triggerControl: [control: ControlIndex, gesture: GestureKind];
  keyHold: [control: ControlIndex, down: boolean];
  updatePtt: [ptt: PTTConfig];
}>();

const activeLayer = computed(
  () => props.state.layers[props.state.activeLayer] ?? props.state.layers[0]
);

const activeTarget = computed(
  () => props.state.targets.find((t) => t.id === props.state.activeTargetId) ?? props.state.targets[0] ?? null
);

const PRESET_TRIGGERS = ["right_opt", "left_opt", "right_cmd", "fn"] as const;

const pttForm = reactive<PTTConfig>({
  enabled: true,
  triggerKeys: ["right_opt"],
  autoFocusInput: true,
  autoSendOnRelease: false,
  autoSendDelayMs: 260,
  switchInputSource: false,
  inputSourceId: "com.bytedance.inputmethod.doubaoime",
  maxHoldSec: 60,
});

const triggerPreset = ref<string>("right_opt");
const customKeysText = ref<string>("right_opt");
let lastSyncedPttJson = "";

function syncFromProps(ptt: PTTConfig) {
  const serialized = JSON.stringify(ptt);
  if (serialized === lastSyncedPttJson) {
    return;
  }
  lastSyncedPttJson = serialized;

  pttForm.enabled = ptt.enabled;
  pttForm.triggerKeys = [...(ptt.triggerKeys?.length ? ptt.triggerKeys : ["right_opt"])];
  pttForm.autoFocusInput = ptt.autoFocusInput;
  pttForm.autoSendOnRelease = ptt.autoSendOnRelease;
  pttForm.autoSendDelayMs = ptt.autoSendDelayMs || 260;
  pttForm.switchInputSource = ptt.switchInputSource;
  pttForm.inputSourceId = ptt.inputSourceId || "com.bytedance.inputmethod.doubaoime";
  pttForm.maxHoldSec = ptt.maxHoldSec || 60;

  const joined = pttForm.triggerKeys.join("+");
  if (pttForm.triggerKeys.length === 1 && (PRESET_TRIGGERS as readonly string[]).includes(pttForm.triggerKeys[0])) {
    triggerPreset.value = pttForm.triggerKeys[0];
  } else {
    triggerPreset.value = "custom";
  }
  customKeysText.value = joined;
}

watch(
  () => props.state.ptt,
  (next) => {
    if (next) syncFromProps(next);
  },
  { immediate: true, deep: true }
);

function onPresetChange(val: string) {
  triggerPreset.value = val;
  if (val !== "custom") {
    pttForm.triggerKeys = [val];
    customKeysText.value = val;
  }
}

function savePTT() {
  const keys =
    triggerPreset.value === "custom"
      ? customKeysText.value
          .split("+")
          .map((s) => s.trim().toLowerCase())
          .filter(Boolean)
      : [triggerPreset.value];
  emit("updatePtt", {
    ...pttForm,
    triggerKeys: keys.length > 0 ? keys : ["right_opt"],
  });
}

function formatTime(iso: string): string {
  try {
    return new Date(iso).toLocaleTimeString("zh-CN", {
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
      hour12: false,
    });
  } catch {
    return iso;
  }
}
</script>

<template>
  <div class="space-y-5">
    <!-- 3-Layer Switcher Bar -->
    <section class="grid grid-cols-1 gap-3 md:grid-cols-3" data-testid="layer-switcher">
      <button
        v-for="layer in state.layers"
        :key="layer.index"
        type="button"
        :data-testid="`layer-tab-${layer.index}`"
        class="rounded-2xl border p-3.5 text-left transition-all"
        :class="
          state.activeLayer === layer.index
            ? 'border-indigo-400/55 bg-indigo-500/12 shadow-[0_0_24px_rgba(99,102,241,0.12)]'
            : 'border-white/8 bg-zinc-900/50 hover:border-white/15 hover:bg-zinc-900/80'
        "
        @click="emit('selectLayer', layer.index)"
      >
        <div class="flex items-center justify-between">
          <span class="text-sm font-semibold text-zinc-100">{{ layer.name }}</span>
          <span
            v-if="state.activeLayer === layer.index"
            class="rounded-full bg-indigo-500/25 px-2 py-0.5 text-[10px] font-semibold text-indigo-200"
          >
            当前层
          </span>
        </div>
        <p class="mt-1 line-clamp-1 text-xs text-zinc-400">{{ layer.subtitle }}</p>
      </button>
    </section>

    <!-- Interactive AU05 Deck + Inline Keymap Editor -->
    <VibeKeyDeck
      :layer="activeLayer"
      :device="state.device"
      :ptt="state.ptt"
      :ptt-active="state.pttActive"
      :active-target="activeTarget"
      :targets="state.targets"
      @trigger="(c, g) => emit('triggerControl', c, g)"
      @key-hold="(c, down) => emit('keyHold', c, down)"
      @update-layer="(l) => emit('updateLayer', l)"
    />

    <!-- Doubao Voice Input PTT Config Card -->
    <section
      class="rounded-2xl border border-white/10 bg-zinc-900/60 p-5"
      data-testid="ptt-config-card"
    >
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-white/8 pb-3.5">
        <div class="min-w-0">
          <div class="flex items-center gap-2.5">
            <h3 class="text-sm font-semibold text-zinc-100">语音输入法 PTT 配置（豆包按住说话）</h3>
            <span
              data-testid="ptt-active-badge"
              class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] font-semibold transition"
              :class="
                state.pttActive
                  ? 'border-emerald-400/60 bg-emerald-500/20 text-emerald-200 animate-pulse'
                  : 'border-white/10 bg-zinc-950/70 text-zinc-400'
              "
            >
              <span
                class="h-1.5 w-1.5 rounded-full"
                :class="state.pttActive ? 'bg-emerald-400' : 'bg-zinc-500'"
              />
              {{ state.pttActive ? "录音中 (PTT Held)" : "待命中" }}
            </span>
          </div>
          <p class="mt-0.5 text-xs text-zinc-400">
            按下 AU05 PTT 键自动定位聊天输入框并按住豆包语音热键，松开立即释放（含防卡键看门狗）
          </p>
        </div>

        <button
          type="button"
          data-testid="ptt-save-btn"
          class="shrink-0 whitespace-nowrap rounded-xl bg-indigo-500 px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-indigo-400 transition"
          @click="savePTT"
        >
          保存 PTT 配置
        </button>
      </div>

      <div class="mt-4 grid grid-cols-1 gap-4 lg:grid-cols-12">
        <!-- Trigger Key Selector -->
        <div class="lg:col-span-5 space-y-2.5">
          <div>
            <label class="block text-xs font-medium text-zinc-400">语音输入法触发热键</label>
            <select
              data-testid="ptt-trigger-select"
              :value="triggerPreset"
              class="mt-1.5 w-full rounded-xl border border-white/10 bg-zinc-950 px-3 py-2 text-xs text-zinc-100 focus:border-indigo-400 focus:outline-none"
              @change="onPresetChange(($event.target as HTMLSelectElement).value)"
            >
              <option value="right_opt">右 Option (豆包默认 · right_opt)</option>
              <option value="left_opt">左 Option (left_opt)</option>
              <option value="right_cmd">右 Command (right_cmd)</option>
              <option value="fn">Fn / Globe (fn)</option>
              <option value="custom">自定义快捷键组合...</option>
            </select>
          </div>

          <div v-if="triggerPreset === 'custom'">
            <label class="block text-[11px] text-zinc-400">自定义组合键（用 + 分隔，如 ctrl+shift+space）</label>
            <input
              v-model="customKeysText"
              data-testid="ptt-custom-keys-input"
              placeholder="ctrl+shift+space"
              class="mt-1 w-full rounded-xl border border-white/10 bg-zinc-950 px-3 py-1.5 font-mono text-xs text-zinc-100 focus:border-indigo-400 focus:outline-none"
            />
          </div>

          <div class="flex items-center gap-3 pt-0.5 text-[11px] text-zinc-400">
            <label class="inline-flex items-center gap-1.5">
              <span>最大按住保护</span>
              <select
                v-model.number="pttForm.maxHoldSec"
                class="rounded-lg border border-white/10 bg-zinc-950 px-2 py-1 font-mono text-[11px] text-zinc-200"
              >
                <option :value="30">30s</option>
                <option :value="60">60s</option>
                <option :value="120">120s</option>
              </select>
            </label>
            <span class="text-zinc-600">·</span>
            <span>断连 / 切层 / 退出自动释放</span>
          </div>
        </div>

        <!-- 3 Automation Toggles -->
        <div class="lg:col-span-7 grid grid-cols-1 gap-2.5 sm:grid-cols-3">
          <!-- Auto-Focus Input Box -->
          <label
            class="flex cursor-pointer flex-col justify-between rounded-xl border p-3 transition"
            :class="
              pttForm.autoFocusInput
                ? 'border-indigo-400/40 bg-indigo-500/8'
                : 'border-white/8 bg-zinc-950/60'
            "
          >
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold text-zinc-100">自动聚焦输入框</span>
              <input
                v-model="pttForm.autoFocusInput"
                data-testid="ptt-auto-focus-toggle"
                type="checkbox"
                class="h-4 w-4 accent-indigo-500"
              />
            </div>
            <p class="mt-2 text-[10px] leading-relaxed text-zinc-400">
              Tier 0 已在输入框 0ms 直通 → Tier 1 原生快捷键 → Tier 2 Electron AX 智能定位
            </p>
          </label>

          <!-- Auto-Send on Release -->
          <label
            class="flex cursor-pointer flex-col justify-between rounded-xl border p-3 transition"
            :class="
              pttForm.autoSendOnRelease
                ? 'border-indigo-400/40 bg-indigo-500/8'
                : 'border-white/8 bg-zinc-950/60'
            "
          >
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold text-zinc-100">松开自动回车发送</span>
              <input
                v-model="pttForm.autoSendOnRelease"
                data-testid="ptt-auto-send-toggle"
                type="checkbox"
                class="h-4 w-4 accent-indigo-500"
              />
            </div>
            <div class="mt-2 flex items-center justify-between gap-1 text-[10px] text-zinc-400">
              <span>上屏等待</span>
              <select
                v-model.number="pttForm.autoSendDelayMs"
                class="rounded border border-white/10 bg-zinc-900 px-1.5 py-0.5 font-mono text-[10px] text-zinc-200"
                @click.stop
              >
                <option :value="180">180ms</option>
                <option :value="260">260ms</option>
                <option :value="400">400ms</option>
                <option :value="600">600ms</option>
              </select>
            </div>
          </label>

          <!-- Switch Input Source to Doubao -->
          <label
            class="flex cursor-pointer flex-col justify-between rounded-xl border p-3 transition"
            :class="
              pttForm.switchInputSource
                ? 'border-indigo-400/40 bg-indigo-500/8'
                : 'border-white/8 bg-zinc-950/60'
            "
          >
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold text-zinc-100">自动切豆包输入法</span>
              <input
                v-model="pttForm.switchInputSource"
                data-testid="ptt-switch-ime-toggle"
                type="checkbox"
                class="h-4 w-4 accent-indigo-500"
              />
            </div>
            <input
              v-model="pttForm.inputSourceId"
              type="text"
              class="mt-2 w-full rounded border border-white/10 bg-zinc-900 px-1.5 py-0.5 font-mono text-[10px] text-zinc-300 focus:border-indigo-400 focus:outline-none"
              @click.stop
            />
          </label>
        </div>
      </div>
    </section>

    <!-- Live Activity Feed -->
    <section
      class="rounded-2xl border border-white/10 bg-zinc-900/55 p-5"
      data-testid="activity-feed"
    >
      <div class="mb-3 flex items-center justify-between">
        <div>
          <h3 class="text-sm font-semibold text-zinc-100">实时动作日志 (Live Activity Feed)</h3>
          <p class="text-xs text-zinc-400">记录 AU05 物理按键、旋钮、模拟器与 Hook 推送的每一条事件</p>
        </div>
        <span
          v-if="activeTarget"
          class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs"
          :class="STATUS_META[activeTarget.status].badgeClass"
        >
          <span class="h-1.5 w-1.5 rounded-full" :class="STATUS_META[activeTarget.status].dotClass" />
          {{ activeTarget.name }} · {{ STATUS_META[activeTarget.status].label }}
        </span>
      </div>

      <div v-if="state.activities.length === 0" class="py-8 text-center text-xs text-zinc-500">
        暂无活动记录，点击或按住上方 AU05 按键与旋钮即可测试。
      </div>

      <div v-else class="max-h-60 divide-y divide-white/6 overflow-y-auto pr-1">
        <div
          v-for="item in state.activities.slice(0, 15)"
          :key="item.id"
          class="flex items-center justify-between gap-3 py-2.5 text-xs"
          data-testid="activity-item"
        >
          <div class="flex min-w-0 items-center gap-2.5">
            <span class="font-mono text-[11px] text-zinc-500">{{ formatTime(item.timestamp) }}</span>
            <span
              class="shrink-0 rounded-md border border-white/10 bg-zinc-800/80 px-1.5 py-0.5 font-mono text-[10px] text-zinc-300"
            >
              {{ item.control }} · {{ item.gesture }}
            </span>
            <span class="shrink-0 font-medium text-indigo-300">{{ item.targetName }}</span>
            <span class="truncate text-zinc-200">{{ item.actionLabel }}</span>
            <span class="hidden truncate text-zinc-500 md:inline">— {{ item.message }}</span>
          </div>
          <span
            class="shrink-0 rounded-full px-2 py-0.5 text-[10px] font-medium"
            :class="item.ok ? 'bg-emerald-500/15 text-emerald-300' : 'bg-rose-500/15 text-rose-300'"
          >
            {{ item.ok ? "成功" : "提示" }}
          </span>
        </div>
      </div>
    </section>
  </div>
</template>
