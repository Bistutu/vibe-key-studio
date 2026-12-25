<script setup lang="ts">
import { computed, reactive, ref, watch } from "vue";
import { studioBridge, type BridgeMode } from "../lib/bridge";
import { formatDeviceStatusPill } from "../lib/studioHelpers";
import type { HardwareSettings, LEDMode, StudioState, TransportMode } from "../types/studio";

const props = defineProps<{
  state: StudioState;
  bridgeMode: BridgeMode;
}>();

const emit = defineEmits<{
  setTransportMode: [mode: TransportMode];
  updateSettings: [settings: HardwareSettings];
  reconnect: [];
  safeDisconnect: [];
  setReducedMotion: [enabled: boolean];
  setShowHud: [enabled: boolean];
  importConfig: [rawJson: string];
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

async function handleExportConfig() {
  try {
    const raw = await studioBridge.exportConfig();
    configJsonText.value = raw;
    configPanelOpen.value = true;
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

function handleSubmitImport() {
  const raw = configJsonText.value.trim();
  if (!raw) {
    emit("notify", "请先粘贴配置 JSON 内容");
    return;
  }
  emit("importConfig", raw);
}

function applySettings() {
  emit("updateSettings", { ...localSettings });
}

const transportOptions: { id: TransportMode; label: string; desc: string }[] = [
  { id: "auto", label: "自动探测（推荐）", desc: "优先连接 AU05 实机，未插接时静默等待热插拔" },
  { id: "hardware", label: "仅实机模式", desc: "只连接实体 Ulanzi AU05 无线接收器或有线设备" },
  { id: "virtual", label: "虚拟模拟器", desc: "无硬件时在界面内完整体验 3 键、旋钮与遥测" },
];

const ledModes: { id: LEDMode; label: string }[] = [
  { id: "working", label: "随 AI 状态联动" },
  { id: "always_on", label: "常亮" },
  { id: "always_off", label: "关闭" },
];
</script>

<template>
  <div class="space-y-4">
    <section class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <!-- Calm Device Card -->
      <div class="studio-card lg:col-span-5 rounded-2xl p-4">
        <div class="flex items-center justify-between gap-2">
          <h3 class="text-sm font-semibold text-[var(--text-primary)]">AU05 硬件状态</h3>
          <span
            data-testid="hardware-connection-badge"
            class="rounded-full border px-2 py-0.5 text-[11px] font-semibold"
            :class="
              state.device.connected
                ? 'border-emerald-500/35 bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
                : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-muted)]'
            "
          >
            {{ state.device.connected ? "已连接" : "未连接" }}
          </span>
        </div>

        <p class="mt-2 text-xs text-[var(--text-secondary)]">
          {{ statusSummary }}
        </p>

        <dl class="mt-3 space-y-2 text-xs">
          <div class="flex justify-between border-b border-[var(--border-subtle)] pb-1.5">
            <dt class="text-[var(--text-muted)]">电量</dt>
            <dd class="font-mono text-[var(--text-primary)]">{{ batteryDisplay }}</dd>
          </div>
          <div class="flex justify-between">
            <dt class="text-[var(--text-muted)]">连接模式</dt>
            <dd class="text-[var(--text-primary)]">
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

        <div class="mt-4 flex flex-wrap gap-2">
          <button
            type="button"
            data-testid="hardware-reconnect-btn"
            class="rounded-xl bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-white hover:bg-[var(--accent-hover)] transition"
            @click="emit('reconnect')"
          >
            重新连接
          </button>
          <button
            type="button"
            data-testid="hardware-disconnect-btn"
            class="studio-btn-secondary rounded-xl px-3 py-1.5 text-xs font-medium transition"
            @click="emit('safeDisconnect')"
          >
            安全断开
          </button>
        </div>

        <!-- Advanced Hardware Diagnostics Disclosure -->
        <details
          class="mt-3.5 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)]/40 px-3 py-2 text-xs"
          data-testid="hardware-advanced-details"
        >
          <summary class="cursor-pointer select-none font-medium text-[var(--text-secondary)]">
            高级 · 硬件诊断信息
          </summary>
          <dl class="mt-2 space-y-1.5 text-[11px]">
            <div class="flex justify-between">
              <dt class="text-[var(--text-muted)]">USB VID / PID</dt>
              <dd class="font-mono text-[var(--text-primary)]">{{ state.device.vid }} : {{ state.device.pid }}</dd>
            </div>
            <div class="flex justify-between">
              <dt class="text-[var(--text-muted)]">固件 / 硬件</dt>
              <dd class="font-mono text-[var(--text-primary)]">
                {{ state.device.firmwareVersion }} · {{ state.device.hardwareVersion }}
              </dd>
            </div>
            <div class="flex justify-between">
              <dt class="text-[var(--text-muted)]">序列号</dt>
              <dd class="font-mono text-[var(--text-primary)]">{{ state.device.serialNumber }}</dd>
            </div>
            <div class="flex justify-between">
              <dt class="text-[var(--text-muted)]">运行环境</dt>
              <dd class="font-mono text-[var(--text-primary)]">
                {{ state.platform }}/{{ state.arch }} · {{ bridgeMode }}
              </dd>
            </div>
            <div class="flex justify-between">
              <dt class="text-[var(--text-muted)]">Go 版本</dt>
              <dd class="font-mono text-[var(--text-primary)]">{{ state.goVersion }}</dd>
            </div>
          </dl>
        </details>
      </div>

      <!-- Transport Mode Card -->
      <div class="studio-card lg:col-span-7 rounded-2xl p-4">
        <h3 class="text-sm font-semibold text-[var(--text-primary)]">连接方式</h3>
        <p class="mt-0.5 text-xs text-[var(--text-muted)]">
          macOS 原生直连 AU05，无需安装 Ulanzi 官方软件
        </p>

        <div class="mt-3 space-y-2">
          <button
            v-for="opt in transportOptions"
            :key="opt.id"
            type="button"
            :data-testid="`transport-mode-${opt.id}`"
            class="flex w-full items-center justify-between rounded-xl border p-3 text-left transition"
            :class="
              state.device.transportMode === opt.id
                ? 'border-[var(--accent-border)] bg-[var(--accent-soft)]'
                : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)]/50 hover:border-[var(--border-strong)]'
            "
            @click="emit('setTransportMode', opt.id)"
          >
            <div>
              <div class="text-xs font-semibold text-[var(--text-primary)]">{{ opt.label }}</div>
              <div class="mt-0.5 text-[11px] text-[var(--text-secondary)]">{{ opt.desc }}</div>
            </div>
            <span
              class="flex h-4 w-4 shrink-0 items-center justify-center rounded-full border-2"
              :class="state.device.transportMode === opt.id ? 'border-[var(--accent)]' : 'border-[var(--border-strong)]'"
            >
              <span v-if="state.device.transportMode === opt.id" class="h-2 w-2 rounded-full bg-[var(--accent)]" />
            </span>
          </button>
        </div>
      </div>
    </section>

    <!-- Device Parameters -->
    <section class="studio-card rounded-2xl p-4" data-testid="hardware-settings-panel">
      <div class="flex items-center justify-between border-b border-[var(--border-subtle)] pb-3">
        <div>
          <h3 class="text-sm font-semibold text-[var(--text-primary)]">设备参数配置</h3>
          <p class="text-[11px] text-[var(--text-muted)]">安全写入 · 退出或系统休眠时自动归还离线预设</p>
        </div>
        <button
          type="button"
          data-testid="hardware-settings-save"
          class="rounded-xl bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-white hover:bg-[var(--accent-hover)] transition"
          @click="applySettings"
        >
          应用参数
        </button>
      </div>

      <div class="mt-3.5 grid grid-cols-1 gap-3.5 md:grid-cols-2 lg:grid-cols-3">
        <div>
          <label class="block text-[11px] font-medium text-[var(--text-secondary)]">待机超时</label>
          <select v-model.number="localSettings.standbySec" class="studio-input mt-1 w-full rounded-xl px-3 py-1.5 text-xs">
            <option :value="0">永不待机</option>
            <option :value="180">3 分钟 (180s)</option>
            <option :value="300">5 分钟 (300s)</option>
            <option :value="600">10 分钟 (600s)</option>
          </select>
        </div>

        <div>
          <label class="block text-[11px] font-medium text-[var(--text-secondary)]">深度休眠</label>
          <select v-model.number="localSettings.sleepSec" class="studio-input mt-1 w-full rounded-xl px-3 py-1.5 text-xs">
            <option :value="900">15 分钟 (900s)</option>
            <option :value="1800">30 分钟 (1800s)</option>
            <option :value="3600">60 分钟 (3600s)</option>
            <option :value="7200">2 小时 (7200s)</option>
          </select>
        </div>

        <div>
          <label class="block text-[11px] font-medium text-[var(--text-secondary)]">麦克风降噪</label>
          <select v-model.number="localSettings.micNoiseReduction" class="studio-input mt-1 w-full rounded-xl px-3 py-1.5 text-xs">
            <option :value="0">关闭</option>
            <option :value="1">轻度</option>
            <option :value="2">标准</option>
            <option :value="3">强力</option>
          </select>
        </div>

        <div>
          <label class="block text-[11px] font-medium text-[var(--text-secondary)]">状态指示灯</label>
          <select v-model="localSettings.ledMode" class="studio-input mt-1 w-full rounded-xl px-3 py-1.5 text-xs">
            <option v-for="m in ledModes" :key="m.id" :value="m.id">{{ m.label }}</option>
          </select>
        </div>

        <div class="md:col-span-2">
          <div class="flex items-center justify-between">
            <label class="text-[11px] font-medium text-[var(--text-secondary)]">指示灯亮度</label>
            <span class="font-mono text-xs text-[var(--text-primary)]">{{ localSettings.ledBrightness }}%</span>
          </div>
          <input
            v-model.number="localSettings.ledBrightness"
            type="range"
            min="0"
            max="100"
            step="5"
            class="mt-2 w-full accent-indigo-500"
          />
        </div>
      </div>
    </section>

    <!-- Experience & Config Backup/Restore -->
    <section class="studio-card rounded-2xl p-4" data-testid="experience-config-card">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--border-subtle)] pb-3">
        <div>
          <h3 class="text-sm font-semibold text-[var(--text-primary)]">体验偏好与配置备份</h3>
          <p class="text-[11px] text-[var(--text-muted)]">导出或恢复所有键位层、语音配置与自定义 AI 应用</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <button
            type="button"
            data-testid="export-config-btn"
            class="studio-btn-secondary rounded-xl px-3 py-1.5 text-xs font-medium transition"
            @click="handleExportConfig"
          >
            导出配置
          </button>
          <button
            type="button"
            data-testid="import-config-btn"
            class="studio-btn-secondary rounded-xl px-3 py-1.5 text-xs font-medium transition"
            @click="handleOpenImport"
          >
            导入配置
          </button>
        </div>
      </div>

      <div class="mt-3.5 grid grid-cols-1 gap-3 sm:grid-cols-2">
        <label class="flex cursor-pointer items-center justify-between gap-3 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)]/50 px-3 py-2.5 text-xs">
          <div>
            <div class="font-medium text-[var(--text-primary)]">减少动效</div>
            <div class="mt-0.5 text-[11px] text-[var(--text-muted)]">关闭弹性过渡与呼吸动画，优先即时响应</div>
          </div>
          <input
            type="checkbox"
            data-testid="reduced-motion-toggle"
            :checked="state.reducedMotion"
            class="h-4 w-4 accent-indigo-500"
            @change="emit('setReducedMotion', ($event.target as HTMLInputElement).checked)"
          />
        </label>

        <label class="flex cursor-pointer items-center justify-between gap-3 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)]/50 px-3 py-2.5 text-xs">
          <div>
            <div class="font-medium text-[var(--text-primary)]">切换提示浮层</div>
            <div class="mt-0.5 text-[11px] text-[var(--text-muted)]">切层或锁定目标时显示轻量提示</div>
          </div>
          <input
            type="checkbox"
            data-testid="show-hud-toggle"
            :checked="state.showHud"
            class="h-4 w-4 accent-indigo-500"
            @change="emit('setShowHud', ($event.target as HTMLInputElement).checked)"
          />
        </label>
      </div>

      <div v-if="configPanelOpen" class="mt-3.5 space-y-2 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)]/50 p-3">
        <div class="flex items-center justify-between">
          <span class="text-[11px] font-medium text-[var(--text-secondary)]">配置 JSON 快照（可编辑后点「应用导入」）</span>
          <button
            type="button"
            class="text-[11px] text-[var(--text-muted)] hover:text-[var(--text-primary)]"
            @click="configPanelOpen = false"
          >
            收起
          </button>
        </div>
        <textarea
          v-model="configJsonText"
          data-testid="config-json-textarea"
          rows="6"
          placeholder='粘贴导出的 JSON 配置包，例如 {"version":1,"config":{...},"profiles":[...]}'
          class="studio-input w-full rounded-xl p-2.5 font-mono text-[11px]"
        />
        <div class="flex justify-end gap-2">
          <button
            type="button"
            data-testid="config-import-submit"
            class="rounded-xl bg-[var(--accent)] px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-[var(--accent-hover)] transition"
            @click="handleSubmitImport"
          >
            应用导入
          </button>
        </div>
      </div>
    </section>
  </div>
</template>
