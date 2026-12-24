<script setup lang="ts">
import { computed, reactive, watch } from "vue";
import type { HardwareSettings, LEDMode, StudioState, TransportMode } from "../types/studio";

const props = defineProps<{
  state: StudioState;
}>();

const emit = defineEmits<{
  setTransportMode: [mode: TransportMode];
  updateSettings: [settings: HardwareSettings];
  reconnect: [];
  safeDisconnect: [];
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

const batteryDisplay = computed(() => {
  const dev = props.state.device;
  if (!dev.connected) return "未连接";
  if (dev.batteryLevel < 0) return dev.bodyOnline ? "读取中..." : "设备休眠";
  return `${dev.batteryLevel}%${dev.charging ? " (充电中)" : ""}`;
});

function applySettings() {
  emit("updateSettings", { ...localSettings });
}

const transportOptions: { id: TransportMode; label: string; desc: string }[] = [
  { id: "auto", label: "Auto 自动探测", desc: "优先连接 AU05 实机 HID，未插接时等待热插拔" },
  { id: "hardware", label: "实机 HID 模式", desc: "仅通过纯 Go IOKit (Interface 3 · 0xFFFC) 通信" },
  { id: "virtual", label: "虚拟模拟器", desc: "无硬件时完整体验 3 键、旋钮与遥测" },
];

const ledModes: { id: LEDMode; label: string }[] = [
  { id: "working", label: "工作状态联动 (Working)" },
  { id: "always_on", label: "常亮 (Always On)" },
  { id: "always_off", label: "关闭 (Always Off)" },
];
</script>

<template>
  <div class="space-y-4">
    <section class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <!-- Telemetry Card -->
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

        <p v-if="state.device.connectionHint" class="mt-2 text-xs text-[var(--text-secondary)]">
          {{ state.device.connectionHint }}
        </p>

        <dl class="mt-3 space-y-2 text-xs">
          <div class="flex justify-between border-b border-[var(--border-subtle)] pb-1.5">
            <dt class="text-[var(--text-muted)]">USB VID / PID</dt>
            <dd class="font-mono text-[var(--text-primary)]">{{ state.device.vid }} : {{ state.device.pid }}</dd>
          </div>
          <div class="flex justify-between border-b border-[var(--border-subtle)] pb-1.5">
            <dt class="text-[var(--text-muted)]">固件 / 硬件</dt>
            <dd class="font-mono text-[var(--text-primary)]">
              {{ state.device.firmwareVersion }} · {{ state.device.hardwareVersion }}
            </dd>
          </div>
          <div class="flex justify-between border-b border-[var(--border-subtle)] pb-1.5">
            <dt class="text-[var(--text-muted)]">序列号</dt>
            <dd class="font-mono text-[var(--text-primary)]">{{ state.device.serialNumber }}</dd>
          </div>
          <div class="flex justify-between">
            <dt class="text-[var(--text-muted)]">电量</dt>
            <dd class="font-mono text-[var(--text-primary)]">{{ batteryDisplay }}</dd>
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
      </div>

      <!-- Transport Mode Card -->
      <div class="studio-card lg:col-span-7 rounded-2xl p-4">
        <h3 class="text-sm font-semibold text-[var(--text-primary)]">传输驱动模式</h3>
        <p class="mt-0.5 text-xs text-[var(--text-muted)]">
          纯 Go <span class="font-mono">purego + IOKit</span> 直连，无需安装 Ulanzi Studio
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
          <p class="text-[11px] text-[var(--text-muted)]">Read-Before-Write 安全写入 · 退出自动归还离线预设</p>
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
          <label class="block text-[11px] font-medium text-[var(--text-secondary)]">麦克风硬件降噪</label>
          <select v-model.number="localSettings.micNoiseReduction" class="studio-input mt-1 w-full rounded-xl px-3 py-1.5 text-xs">
            <option :value="0">关闭</option>
            <option :value="1">轻度 (Level 1)</option>
            <option :value="2">标准 (Level 2)</option>
            <option :value="3">强力 (Level 3)</option>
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
  </div>
</template>
