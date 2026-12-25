<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from "vue";
import { studioBridge, type BridgeMode } from "../lib/bridge";
import { formatDeviceStatusPill } from "../lib/studioHelpers";
import type { HardwareSettings, LEDMode, StudioState, TransportMode } from "../types/studio";
import MacSelect, { type MacSelectOption } from "./ui/MacSelect.vue";
import MacSwitch from "./ui/MacSwitch.vue";

const props = defineProps<{
  state: StudioState;
  bridgeMode: BridgeMode;
  onImportConfig: (rawJson: string) => Promise<void>;
}>();

const emit = defineEmits<{
  setTransportMode: [mode: TransportMode];
  updateSettings: [settings: HardwareSettings];
  reconnect: [];
  safeDisconnect: [];
  setReducedMotion: [enabled: boolean];
  setShowHud: [enabled: boolean];
  notify: [message: string];
}>();

const localSettings = reactive<HardwareSettings>({
  standbySec: props.state.device.settings.standbySec,
  sleepSec: props.state.device.settings.sleepSec,
  micNoiseReduction: props.state.device.settings.micNoiseReduction,
  ledMode: props.state.device.settings.ledMode,
  ledBrightness: props.state.device.settings.ledBrightness,
});

let lastSyncedJson = "";
watch(
  () => props.state.device.settings,
  (next) => {
    const raw = JSON.stringify(next);
    if (raw === lastSyncedJson) return;
    lastSyncedJson = raw;
    localSettings.standbySec = next.standbySec;
    localSettings.sleepSec = next.sleepSec;
    localSettings.micNoiseReduction = next.micNoiseReduction;
    localSettings.ledMode = next.ledMode;
    localSettings.ledBrightness = next.ledBrightness;
  },
  { immediate: true, deep: true }
);

const statusSummary = computed(() => formatDeviceStatusPill(props.state.device));

const batteryDisplay = computed(() => {
  const dev = props.state.device;
  if (!dev.connected) return "未连接";
  if (dev.batteryLevel < 0) return dev.bodyOnline ? "读取中..." : "设备休眠";
  return `${dev.batteryLevel}%${dev.charging ? " (充电中)" : ""}`;
});

const configPanelOpen = ref(false);
const configJsonText = ref("");
const importing = ref(false);
const exportedCopied = ref(false);
let exportTimer: ReturnType<typeof setTimeout> | null = null;

onUnmounted(() => {
  if (exportTimer) clearTimeout(exportTimer);
});

async function handleExportConfig() {
  try {
    const raw = await studioBridge.exportConfig();
    configJsonText.value = raw;
    configPanelOpen.value = true;
    exportedCopied.value = true;
    if (exportTimer) clearTimeout(exportTimer);
    exportTimer = setTimeout(() => {
      exportedCopied.value = false;
      exportTimer = null;
    }, 1800);
    try {
      await navigator.clipboard.writeText(raw);
      emit("notify", "配置 JSON 已导出并复制到剪贴板");
    } catch {
      emit("notify", "配置 JSON 已导出");
    }
  } catch (err) {
    emit("notify", err instanceof Error ? err.message : String(err));
  }
}

function handleOpenImport() {
  configPanelOpen.value = true;
}

async function handleSubmitImport() {
  const raw = configJsonText.value.trim();
  if (!raw) {
    emit("notify", "请先粘贴配置 JSON 内容");
    return;
  }
  importing.value = true;
  try {
    await props.onImportConfig(raw);
    configPanelOpen.value = false;
  } catch {
    // Error toast is handled by App.vue.
  } finally {
    importing.value = false;
  }
}

function applySettings() {
  emit("updateSettings", { ...localSettings });
}

const transportOptions: { id: TransportMode; label: string; desc: string }[] = [
  { id: "auto", label: "自动探测（推荐）", desc: "优先连接 AU05 实机，未插接时静默等待热插拔" },
  { id: "hardware", label: "仅实机模式", desc: "只连接实体 Ulanzi AU05 无线接收器或有线设备" },
  { id: "virtual", label: "虚拟模拟器", desc: "无硬件时在界面内完整体验 3 键、旋钮与遥测" },
];

const STANDBY_PRESETS: MacSelectOption[] = [
  { value: 0, label: "永不待机" },
  { value: 180, label: "3 分钟 (180s)" },
  { value: 300, label: "5 分钟 (300s)" },
  { value: 600, label: "10 分钟 (600s)" },
];

const SLEEP_PRESETS: MacSelectOption[] = [
  { value: 900, label: "15 分钟 (900s)" },
  { value: 1800, label: "30 分钟 (1800s)" },
  { value: 3600, label: "60 分钟 (3600s)" },
  { value: 7200, label: "2 小时 (7200s)" },
];

const standbyOptions = computed<MacSelectOption[]>(() => {
  const cur = localSettings.standbySec;
  if (STANDBY_PRESETS.some((o) => o.value === cur)) return STANDBY_PRESETS;
  return [{ value: cur, label: `${cur}s（固件当前）` }, ...STANDBY_PRESETS];
});

const sleepOptions = computed<MacSelectOption[]>(() => {
  const cur = localSettings.sleepSec;
  if (SLEEP_PRESETS.some((o) => o.value === cur)) return SLEEP_PRESETS;
  return [{ value: cur, label: `${cur}s（固件当前）` }, ...SLEEP_PRESETS];
});

const MIC_NR_PRESETS: MacSelectOption[] = [
  { value: 0, label: "关闭" },
  { value: 1, label: "轻度" },
  { value: 2, label: "标准" },
];

const micNoiseOptions = computed<MacSelectOption[]>(() => {
  const cur = localSettings.micNoiseReduction;
  if (MIC_NR_PRESETS.some((o) => o.value === cur)) return MIC_NR_PRESETS;
  return [{ value: cur, label: `档位 ${cur}（固件当前）` }, ...MIC_NR_PRESETS];
});

const ledModeOptions: MacSelectOption[] = [
  { value: "working", label: "随 AI 状态联动" },
  { value: "always_on", label: "常亮" },
  { value: "always_off", label: "关闭" },
];
</script>

<template>
  <div class="h-full overflow-y-auto overscroll-contain bg-[var(--ui-canvas)] p-3.5">
    <div class="space-y-3">
      <!-- 1. Hardware Status & Connection Mode (Compact 2-Column Sequoia Inset Cards) -->
      <section class="grid grid-cols-1 gap-2.5 min-[580px]:grid-cols-12">
        <!-- Left: AU05 Status -->
        <div class="ui-group-card flex flex-col justify-between p-3.5 min-[580px]:col-span-5">
          <div>
            <div class="flex items-center justify-between gap-2">
              <h3 class="text-[12.5px] font-semibold text-[var(--ui-ink)]">AU05 硬件状态</h3>
              <span
                data-testid="hardware-connection-badge"
                class="status-pill"
                :class="state.device.connected ? 'status-pill-done' : 'status-pill-todo'"
              >
                {{ state.device.connected ? "已连接" : "未连接" }}
              </span>
            </div>

            <p class="mt-1 text-[11px] text-[var(--ui-muted)] text-pretty">
              {{ statusSummary }}
            </p>

            <dl class="mt-2.5 divide-y divide-[var(--ui-divider-subtle)] border-y border-[var(--ui-divider-subtle)] text-[11.5px]">
              <div class="flex items-center justify-between py-1.5">
                <dt class="text-[var(--ui-muted)]">电量</dt>
                <dd class="font-mono text-[11px] text-[var(--ui-ink)] tabular-nums">{{ batteryDisplay }}</dd>
              </div>
              <div class="flex items-center justify-between py-1.5">
                <dt class="text-[var(--ui-muted)]">连接模式</dt>
                <dd class="text-[var(--ui-ink)]">
                  {{
                    state.device.transportMode === "virtual"
                      ? "虚拟模拟器"
                      : state.device.transportMode === "hardware"
                        ? "仅实机"
                        : "自动探测"
                  }}
                </dd>
              </div>
            </dl>

            <div class="mt-3 flex flex-wrap gap-1.5">
              <button
                type="button"
                data-testid="hardware-reconnect-btn"
                class="ui-btn-primary"
                @click="emit('reconnect')"
              >
                重新连接
              </button>
              <button
                type="button"
                data-testid="hardware-disconnect-btn"
                class="ui-btn-secondary"
                @click="emit('safeDisconnect')"
              >
                安全断开
              </button>
            </div>
          </div>

          <details
            class="mt-3 rounded-[6px] bg-[var(--ui-canvas)] px-2.5 py-1.5 text-[11px]"
            style="box-shadow: inset 0 0 0 1px var(--ui-divider-subtle);"
            data-testid="hardware-advanced-details"
          >
            <summary class="cursor-pointer select-none font-medium text-[var(--ui-ink-secondary)]">
              高级 · 硬件诊断信息
            </summary>
            <dl class="mt-2 space-y-1 border-t border-[var(--ui-divider-subtle)] pt-1.5 text-[10.5px] tabular-nums">
              <div class="flex justify-between gap-2">
                <dt class="text-[var(--ui-muted)]">USB VID / PID</dt>
                <dd class="font-mono text-[var(--ui-ink)]">{{ state.device.vid }} : {{ state.device.pid }}</dd>
              </div>
              <div class="flex justify-between gap-2">
                <dt class="text-[var(--ui-muted)]">固件 / 硬件</dt>
                <dd class="font-mono text-[var(--ui-ink)]">
                  {{ state.device.firmwareVersion }} · {{ state.device.hardwareVersion }}
                </dd>
              </div>
              <div class="flex justify-between gap-2">
                <dt class="text-[var(--ui-muted)]">序列号</dt>
                <dd class="font-mono text-[var(--ui-ink)]">{{ state.device.serialNumber }}</dd>
              </div>
              <div class="flex justify-between gap-2">
                <dt class="text-[var(--ui-muted)]">运行环境</dt>
                <dd class="font-mono text-[var(--ui-ink)]">
                  {{ state.platform }}/{{ state.arch }} · {{ bridgeMode }}
                </dd>
              </div>
              <div class="flex justify-between gap-2">
                <dt class="text-[var(--ui-muted)]">Go 版本</dt>
                <dd class="font-mono text-[var(--ui-ink)]">{{ state.goVersion }}</dd>
              </div>
            </dl>
          </details>
        </div>

        <!-- Right: Connection Mode Selector -->
        <div class="ui-group-card p-3.5 min-[580px]:col-span-7">
          <h3 class="text-[12.5px] font-semibold text-[var(--ui-ink)]">连接方式</h3>
          <p class="mt-0.5 text-[11px] text-[var(--ui-muted)]">
            macOS 原生直连 AU05，无需安装 Ulanzi 官方软件
          </p>

          <div class="mt-2.5 space-y-1.5" role="radiogroup" aria-label="连接方式">
            <button
              v-for="opt in transportOptions"
              :key="opt.id"
              type="button"
              role="radio"
              :aria-checked="state.device.transportMode === opt.id"
              :data-testid="`transport-mode-${opt.id}`"
              class="ui-pressable flex w-full items-center justify-between gap-3 rounded-[6px] px-2.5 py-2 text-left cursor-pointer"
              :style="{
                background:
                  state.device.transportMode === opt.id
                    ? 'var(--ui-selection)'
                    : 'var(--ui-canvas)',
                boxShadow:
                  state.device.transportMode === opt.id
                    ? 'var(--ui-ring-brand)'
                    : 'inset 0 0 0 1px var(--ui-divider-subtle)',
              }"
              @click="emit('setTransportMode', opt.id)"
            >
              <div class="min-w-0">
                <div class="text-[12px] font-medium text-[var(--ui-ink)]">{{ opt.label }}</div>
                <div class="mt-0.5 text-[10.5px] text-[var(--ui-muted)] text-pretty">{{ opt.desc }}</div>
              </div>
              <span
                class="flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-full border"
                :style="{
                  borderColor: state.device.transportMode === opt.id ? 'var(--ui-brand)' : 'var(--ui-line)',
                }"
              >
                <span
                  v-if="state.device.transportMode === opt.id"
                  class="h-2 w-2 rounded-full"
                  style="background: var(--ui-brand);"
                />
              </span>
            </button>
          </div>
        </div>
      </section>

      <!-- 2. Device Parameters Inset Card -->
      <section class="ui-group-card p-3.5" data-testid="hardware-settings-panel">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 class="text-[12.5px] font-semibold text-[var(--ui-ink)]">设备参数配置</h3>
            <p class="mt-0.5 text-[11px] text-[var(--ui-muted)]">
              安全写入 · 退出或系统休眠时自动归还离线预设
            </p>
          </div>
          <button
            type="button"
            data-testid="hardware-settings-save"
            class="ui-btn-primary"
            @click="applySettings"
          >
            应用参数
          </button>
        </div>

        <div class="mt-3 grid grid-cols-1 gap-2.5 min-[540px]:grid-cols-2">
          <div>
            <label for="hw-standby" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">待机超时</label>
            <MacSelect
              id="hw-standby"
              aria-label="待机超时"
              :model-value="localSettings.standbySec"
              :options="standbyOptions"
              @update:model-value="localSettings.standbySec = Number($event)"
            />
          </div>

          <div>
            <label for="hw-sleep" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">深度休眠</label>
            <MacSelect
              id="hw-sleep"
              aria-label="深度休眠"
              :model-value="localSettings.sleepSec"
              :options="sleepOptions"
              @update:model-value="localSettings.sleepSec = Number($event)"
            />
          </div>

          <div>
            <label for="hw-mic-nr" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">麦克风降噪</label>
            <MacSelect
              id="hw-mic-nr"
              aria-label="麦克风降噪"
              :model-value="localSettings.micNoiseReduction"
              :options="micNoiseOptions"
              @update:model-value="localSettings.micNoiseReduction = Number($event)"
            />
          </div>

          <div>
            <label for="hw-led-mode" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">状态指示灯</label>
            <MacSelect
              id="hw-led-mode"
              aria-label="状态指示灯"
              :model-value="localSettings.ledMode"
              :options="ledModeOptions"
              @update:model-value="localSettings.ledMode = String($event) as LEDMode"
            />
          </div>

          <div class="min-[540px]:col-span-2">
            <div class="mb-1.5 flex items-center justify-between">
              <label for="hw-led-brightness" class="text-[11px] font-medium text-[var(--ui-muted)]">指示灯亮度</label>
              <span class="font-mono text-[11px] text-[var(--ui-ink)] tabular-nums">
                {{ localSettings.ledBrightness }}%
              </span>
            </div>
            <input
              id="hw-led-brightness"
              v-model.number="localSettings.ledBrightness"
              type="range"
              min="0"
              max="100"
              step="5"
              class="ui-range"
              :style="{
                background: `linear-gradient(to right, var(--ui-brand) 0%, var(--ui-brand) ${localSettings.ledBrightness}%, var(--ui-range-track) ${localSettings.ledBrightness}%, var(--ui-range-track) 100%)`,
              }"
            />
          </div>
        </div>
      </section>

      <!-- 3. Experience & Config Backup Inset Card -->
      <section class="ui-group-card p-3.5" data-testid="experience-config-card">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 class="text-[12.5px] font-semibold text-[var(--ui-ink)]">体验偏好与配置备份</h3>
            <p class="mt-0.5 text-[11px] text-[var(--ui-muted)]">
              导出或恢复所有键位层、语音配置与自定义 AI 应用
            </p>
          </div>
          <div class="flex flex-wrap gap-1.5">
            <button
              type="button"
              data-testid="export-config-btn"
              class="ui-btn-secondary"
              @click="handleExportConfig"
            >
              <Transition name="icon-morph" mode="out-in">
                <svg
                  v-if="exportedCopied"
                  key="check"
                  class="h-3 w-3 shrink-0"
                  style="color: var(--ui-done);"
                  viewBox="0 0 12 12"
                  fill="none"
                  aria-hidden="true"
                >
                  <path d="M2.5 6.3L4.9 8.7L9.5 3.6" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" />
                </svg>
                <svg
                  v-else
                  key="export"
                  class="h-3 w-3 shrink-0 opacity-75"
                  viewBox="0 0 14 14"
                  fill="none"
                  aria-hidden="true"
                >
                  <path d="M7 2.25V8.75M7 2.25L4.5 4.75M7 2.25L9.5 4.75" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round" />
                  <path d="M2.5 9.25V10.75C2.5 11.3 2.95 11.75 3.5 11.75H10.5C11.05 11.75 11.5 11.3 11.5 10.75V9.25" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" />
                </svg>
              </Transition>
              <span>{{ exportedCopied ? "已导出复制" : "导出配置" }}</span>
            </button>
            <button
              type="button"
              data-testid="import-config-btn"
              class="ui-btn-secondary"
              @click="handleOpenImport"
            >
              导入配置
            </button>
          </div>
        </div>

        <div class="mt-2.5 divide-y divide-[var(--ui-divider-subtle)] border-t border-[var(--ui-divider-subtle)]">
          <label class="flex cursor-pointer items-center justify-between gap-4 py-2">
            <div>
              <div class="text-[12px] font-medium text-[var(--ui-ink)]">减少动效</div>
              <div class="mt-0.5 text-[10.5px] text-[var(--ui-muted)]">
                关闭过渡与呼吸动画，优先即时响应
              </div>
            </div>
            <MacSwitch
              test-id="reduced-motion-toggle"
              aria-label="减少动效"
              :model-value="state.reducedMotion"
              @update:model-value="emit('setReducedMotion', $event)"
            />
          </label>

          <label class="flex cursor-pointer items-center justify-between gap-4 py-2">
            <div>
              <div class="text-[12px] font-medium text-[var(--ui-ink)]">切换提示浮层</div>
              <div class="mt-0.5 text-[10.5px] text-[var(--ui-muted)]">
                切层或锁定目标时显示轻量提示
              </div>
            </div>
            <MacSwitch
              test-id="show-hud-toggle"
              aria-label="切换提示浮层"
              :model-value="state.showHud"
              @update:model-value="emit('setShowHud', $event)"
            />
          </label>
        </div>

        <div v-if="configPanelOpen" class="mt-2.5 space-y-2 border-t border-[var(--ui-divider-subtle)] pt-2.5">
          <div class="flex items-center justify-between">
            <span class="text-[11px] font-medium text-[var(--ui-muted)]">
              配置 JSON 快照（可编辑后点击「应用导入」）
            </span>
            <button
              type="button"
              class="ui-btn-ghost"
              @click="configPanelOpen = false"
            >
              收起
            </button>
          </div>
          <textarea
            v-model="configJsonText"
            data-testid="config-json-textarea"
            rows="5"
            placeholder='粘贴导出的 JSON 配置包，例如 {"version":1,"config":{...},"profiles":[...]}'
            class="ui-textarea w-full font-mono"
          />
          <div class="flex justify-end">
            <button
              type="button"
              :disabled="importing"
              data-testid="config-import-submit"
              class="ui-btn-primary"
              @click="handleSubmitImport"
            >
              {{ importing ? "正在导入..." : "应用导入" }}
            </button>
          </div>
        </div>
      </section>
    </div>
  </div>
</template>
