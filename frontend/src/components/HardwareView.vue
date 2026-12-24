<script setup lang="ts">
import { reactive, watch } from "vue";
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

watch(
  () => props.state.device.settings,
  (next) => {
    localSettings.standbySec = next.standbySec;
    localSettings.sleepSec = next.sleepSec;
    localSettings.micNoiseReduction = next.micNoiseReduction;
    localSettings.ledMode = next.ledMode;
    localSettings.ledBrightness = next.ledBrightness;
  },
  { deep: true }
);

function applySettings() {
  emit("updateSettings", { ...localSettings });
}

const transportOptions: { id: TransportMode; label: string; desc: string }[] = [
  { id: "auto", label: "Auto 自动探测", desc: "优先连接 AU05 实机 HID，未插接时自动回退模拟器" },
  { id: "hardware", label: "实机 HID 模式", desc: "仅通过纯 Go IOKit (Interface 3 · 0xFFFC) 连接 AU05" },
  { id: "virtual", label: "虚拟模拟器", desc: "无需硬件，完整模拟 3 键、旋钮与遥测反馈" },
];

const ledModes: { id: LEDMode; label: string }[] = [
  { id: "working", label: "工作状态联动 (Working)" },
  { id: "always_on", label: "常亮 (Always On)" },
  { id: "always_off", label: "关闭 (Always Off)" },
];
</script>

<template>
  <div class="space-y-6">
    <!-- Transport Mode & Connection Overview -->
    <section class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <!-- Connection & Telemetry -->
      <div class="lg:col-span-5 rounded-2xl border border-white/10 bg-zinc-900/60 p-5">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-semibold text-zinc-100">AU05 硬件状态</h3>
          <span
            data-testid="hardware-connection-badge"
            class="rounded-full border px-2.5 py-0.5 text-[11px] font-semibold"
            :class="
              state.device.connected
                ? 'border-emerald-500/35 bg-emerald-500/15 text-emerald-300'
                : 'border-zinc-700 bg-zinc-800 text-zinc-400'
            "
          >
            {{ state.device.connected ? "已接管软件控制" : "已断开" }}
          </span>
        </div>

        <dl class="mt-4 space-y-2.5 text-xs">
          <div class="flex justify-between border-b border-white/6 pb-2">
            <dt class="text-zinc-400">设备型号</dt>
            <dd class="font-medium text-zinc-100">{{ state.device.product }}</dd>
          </div>
          <div class="flex justify-between border-b border-white/6 pb-2">
            <dt class="text-zinc-400">USB VID / PID</dt>
            <dd class="font-mono text-zinc-200">{{ state.device.vid }} : {{ state.device.pid }}</dd>
          </div>
          <div class="flex justify-between border-b border-white/6 pb-2">
            <dt class="text-zinc-400">固件 / 硬件版本</dt>
            <dd class="font-mono text-zinc-200">
              {{ state.device.firmwareVersion }} · {{ state.device.hardwareVersion }}
            </dd>
          </div>
          <div class="flex justify-between border-b border-white/6 pb-2">
            <dt class="text-zinc-400">序列号 (SN)</dt>
            <dd class="font-mono text-zinc-200">{{ state.device.serialNumber }}</dd>
          </div>
          <div class="flex justify-between border-b border-white/6 pb-2">
            <dt class="text-zinc-400">电量 / 充电</dt>
            <dd class="font-mono text-emerald-300">
              {{ state.device.batteryLevel }}% {{ state.device.charging ? "(充电中)" : "(无线 2.4G)" }}
            </dd>
          </div>
          <div class="flex justify-between">
            <dt class="text-zinc-400">主体唤醒状态</dt>
            <dd class="text-zinc-200">{{ state.device.bodyOnline ? "在线唤醒" : "休眠/离线" }}</dd>
          </div>
        </dl>

        <div class="mt-5 flex flex-wrap gap-2">
          <button
            type="button"
            data-testid="hardware-reconnect-btn"
            class="rounded-xl bg-indigo-500 px-3.5 py-2 text-xs font-semibold text-white hover:bg-indigo-400 transition"
            @click="emit('reconnect')"
          >
            重新连接
          </button>
          <button
            type="button"
            data-testid="hardware-disconnect-btn"
            class="rounded-xl border border-amber-500/35 bg-amber-500/10 px-3.5 py-2 text-xs font-medium text-amber-200 hover:bg-amber-500/20 transition"
            @click="emit('safeDisconnect')"
          >
            安全断开（归还离线预设）
          </button>
        </div>
      </div>

      <!-- Transport Mode Selector -->
      <div class="lg:col-span-7 rounded-2xl border border-white/10 bg-zinc-900/60 p-5">
        <h3 class="text-sm font-semibold text-zinc-100">传输驱动模式 (Transport Mode)</h3>
        <p class="mt-1 text-xs text-zinc-400">
          使用纯 Go <span class="font-mono text-zinc-300">purego + IOKit</span> 直接通信，无需安装 Ulanzi Studio 桌面端。
        </p>

        <div class="mt-4 space-y-2.5">
          <button
            v-for="opt in transportOptions"
            :key="opt.id"
            type="button"
            :data-testid="`transport-mode-${opt.id}`"
            class="flex w-full items-center justify-between rounded-xl border p-3.5 text-left transition"
            :class="
              state.device.transportMode === opt.id
                ? 'border-indigo-400/60 bg-indigo-500/12'
                : 'border-white/8 bg-zinc-950/70 hover:border-white/15'
            "
            @click="emit('setTransportMode', opt.id)"
          >
            <div>
              <div class="text-xs font-semibold text-zinc-100">{{ opt.label }}</div>
              <div class="mt-0.5 text-[11px] text-zinc-400">{{ opt.desc }}</div>
            </div>
            <span
              class="h-4 w-4 rounded-full border-2 flex items-center justify-center"
              :class="state.device.transportMode === opt.id ? 'border-indigo-400' : 'border-zinc-600'"
            >
              <span
                v-if="state.device.transportMode === opt.id"
                class="h-2 w-2 rounded-full bg-indigo-400"
              />
            </span>
          </button>
        </div>
      </div>
    </section>

    <!-- Safe Device Settings -->
    <section class="rounded-2xl border border-white/10 bg-zinc-900/60 p-5" data-testid="hardware-settings-panel">
      <div class="flex items-center justify-between border-b border-white/8 pb-3">
        <div>
          <h3 class="text-sm font-semibold text-zinc-100">设备参数配置 (Read-Before-Write 安全写入)</h3>
          <p class="text-xs text-zinc-400">修改待机、休眠、麦克风降噪与状态指示灯参数；退出应用时自动发送 Software Offline</p>
        </div>
        <button
          type="button"
          data-testid="hardware-settings-save"
          class="rounded-xl bg-indigo-500 px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-indigo-400 transition"
          @click="applySettings"
        >
          应用设备参数
        </button>
      </div>

      <div class="mt-4 grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3">
        <div>
          <label class="block text-xs font-medium text-zinc-400">待机超时 (Standby)</label>
          <select
            v-model.number="localSettings.standbySec"
            class="mt-1.5 w-full rounded-xl border border-white/10 bg-zinc-950 px-3 py-2 text-xs text-zinc-100"
          >
            <option :value="0">永不待机</option>
            <option :value="180">3 分钟 (180s)</option>
            <option :value="300">5 分钟 (300s · 默认)</option>
            <option :value="600">10 分钟 (600s)</option>
          </select>
        </div>

        <div>
          <label class="block text-xs font-medium text-zinc-400">深度休眠 (Sleep)</label>
          <select
            v-model.number="localSettings.sleepSec"
            class="mt-1.5 w-full rounded-xl border border-white/10 bg-zinc-950 px-3 py-2 text-xs text-zinc-100"
          >
            <option :value="900">15 分钟 (900s)</option>
            <option :value="1800">30 分钟 (1800s)</option>
            <option :value="3600">60 分钟 (3600s · 默认)</option>
            <option :value="7200">2 小时 (7200s)</option>
          </select>
        </div>

        <div>
          <label class="block text-xs font-medium text-zinc-400">内置麦克风硬件降噪</label>
          <select
            v-model.number="localSettings.micNoiseReduction"
            class="mt-1.5 w-full rounded-xl border border-white/10 bg-zinc-950 px-3 py-2 text-xs text-zinc-100"
          >
            <option :value="0">关闭 (Raw)</option>
            <option :value="1">轻度降噪 (Level 1)</option>
            <option :value="2">标准降噪 (Level 2 · 推荐)</option>
            <option :value="3">强力降噪 (Level 3)</option>
          </select>
        </div>

        <div>
          <label class="block text-xs font-medium text-zinc-400">状态指示灯模式</label>
          <select
            v-model="localSettings.ledMode"
            class="mt-1.5 w-full rounded-xl border border-white/10 bg-zinc-950 px-3 py-2 text-xs text-zinc-100"
          >
            <option v-for="m in ledModes" :key="m.id" :value="m.id">{{ m.label }}</option>
          </select>
        </div>

        <div class="md:col-span-2">
          <div class="flex items-center justify-between">
            <label class="text-xs font-medium text-zinc-400">指示灯亮度 (Brightness)</label>
            <span class="font-mono text-xs text-zinc-200">{{ localSettings.ledBrightness }}%</span>
          </div>
          <input
            v-model.number="localSettings.ledBrightness"
            type="range"
            min="0"
            max="100"
            step="5"
            class="mt-2.5 w-full accent-indigo-500"
          />
        </div>
      </div>
    </section>
  </div>
</template>
