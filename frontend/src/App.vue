<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { studioBridge } from "./lib/bridge";
import {
  STATUS_META,
  type ActionID,
  type AgentStatus,
  type ControlIndex,
  type CustomProfileInput,
  type GestureKind,
  type HardwareSettings,
  type LayerConfig,
  type PTTConfig,
  type StudioState,
  type TransportMode,
} from "./types/studio";
import DeckView from "./components/DeckView.vue";
import TargetsView from "./components/TargetsView.vue";
import IntegrationsView from "./components/IntegrationsView.vue";
import HardwareView from "./components/HardwareView.vue";

type TabID = "deck" | "targets" | "integrations" | "hardware";

const activeTab = ref<TabID>("deck");
const state = ref<StudioState | null>(null);
const toast = ref<string>("");
let toastTimer: ReturnType<typeof setTimeout> | null = null;
let unsubscribe: (() => void) | null = null;

function notify(msg: string) {
  toast.value = msg;
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    toast.value = "";
  }, 2400);
}

const activeTarget = computed(() => {
  if (!state.value) return null;
  return (
    state.value.targets.find((t) => t.id === state.value?.activeTargetId) ??
    state.value.targets[0] ??
    null
  );
});

const navItems: { id: TabID; label: string; sub: string; testId: string }[] = [
  { id: "deck", label: "Deck 总览", sub: "实机镜像与键位", testId: "tab-deck" },
  { id: "targets", label: "AI 目标与扩展", sub: "预设与自定义 App", testId: "tab-targets" },
  { id: "integrations", label: "Hooks 与系统权限", sub: "状态同步与授权", testId: "tab-integrations" },
  { id: "hardware", label: "AU05 硬件设置", sub: "HID 与设备参数", testId: "tab-hardware" },
];

async function runUpdate(fn: () => Promise<StudioState>, successMsg?: string) {
  try {
    state.value = await fn();
    if (successMsg) notify(successMsg);
  } catch (err) {
    notify(err instanceof Error ? err.message : String(err));
  }
}

function toggleRoutingMode() {
  if (!state.value) return;
  const next = state.value.routingMode === "auto_follow" ? "locked" : "auto_follow";
  runUpdate(
    () => studioBridge.setRoutingMode(next),
    next === "auto_follow" ? "已切换为自动跟随前景 AI 应用" : "已锁定当前目标应用"
  );
}

function toggleQuickTransport() {
  if (!state.value) return;
  const next: TransportMode = state.value.device.transportMode === "virtual" ? "auto" : "virtual";
  runUpdate(
    () => studioBridge.setTransportMode(next),
    next === "virtual" ? "已切换至虚拟模拟器模式" : "已切换至 Auto 实机 HID 模式"
  );
}

onMounted(async () => {
  unsubscribe = studioBridge.onStateUpdated((next) => {
    state.value = next;
  });
  state.value = await studioBridge.getState();
});

onUnmounted(() => {
  unsubscribe?.();
  if (toastTimer) clearTimeout(toastTimer);
});
</script>

<template>
  <div class="flex h-screen w-screen flex-col overflow-hidden bg-[#090b10] text-zinc-100">
    <!-- Top Status Bar (macOS TitleBarHiddenInset safe drag area) -->
    <header
      class="macos-drag flex h-14 shrink-0 items-center justify-between gap-4 border-b border-white/8 bg-[#0e1118]/90 pl-24 pr-5 backdrop-blur-md"
      data-testid="top-status-bar"
    >
      <!-- Active Target + Live Status Pill -->
      <div class="macos-no-drag flex min-w-0 items-center gap-3">
        <div class="flex items-center gap-2">
          <span
            v-if="activeTarget"
            class="h-2.5 w-2.5 rounded-full"
            :style="{ backgroundColor: activeTarget.accentColor }"
          />
          <span class="truncate text-sm font-semibold text-zinc-100" data-testid="active-target-name">
            {{ activeTarget?.name ?? "Vibe Key Studio" }}
          </span>
        </div>

        <span
          v-if="activeTarget"
          data-testid="active-status-pill"
          class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs font-medium"
          :class="STATUS_META[activeTarget.status].badgeClass"
        >
          <span class="h-1.5 w-1.5 rounded-full" :class="STATUS_META[activeTarget.status].dotClass" />
          {{ STATUS_META[activeTarget.status].label }}
        </span>

        <!-- Routing Mode Toggle -->
        <button
          v-if="state"
          type="button"
          data-testid="routing-mode-toggle"
          class="rounded-full border border-white/10 bg-zinc-900/90 px-2.5 py-1 text-[11px] font-medium text-zinc-300 hover:border-indigo-400/50 hover:text-zinc-100 transition"
          @click="toggleRoutingMode"
        >
          {{ state.routingMode === "auto_follow" ? "自动跟随前景" : "已锁定目标" }}
        </button>

        <span
          v-if="state?.pttActive"
          data-testid="topbar-ptt-badge"
          class="inline-flex items-center gap-1.5 rounded-full border border-emerald-400/50 bg-emerald-500/20 px-2.5 py-0.5 text-[11px] font-semibold text-emerald-200 animate-pulse"
        >
          <span class="h-1.5 w-1.5 rounded-full bg-emerald-400" />
          录音中
        </span>
      </div>

      <!-- Right: Hardware/Simulator Badge & Quick Toggle -->
      <div v-if="state" class="macos-no-drag flex items-center gap-2">
        <button
          type="button"
          data-testid="transport-quick-toggle"
          class="inline-flex items-center gap-1.5 rounded-full border border-white/10 bg-zinc-900/90 px-3 py-1 text-[11px] font-medium text-zinc-200 hover:border-indigo-400/50 transition"
          @click="toggleQuickTransport"
        >
          <span
            class="h-2 w-2 rounded-full"
            :class="state.device.connected ? 'bg-emerald-400' : 'bg-zinc-500'"
          />
          {{ state.device.transportMode === "virtual" ? "虚拟模拟器" : "AU05 实机" }}
        </button>

        <span
          class="hidden rounded-full border border-white/8 bg-zinc-950 px-2.5 py-1 font-mono text-[10px] text-zinc-400 sm:inline"
          data-testid="bridge-mode"
        >
          {{ studioBridge.mode }}
        </span>
      </div>
    </header>

    <!-- Main Split: Left Navigation Sidebar + Content Viewport -->
    <div class="flex min-h-0 flex-1">
      <aside class="flex w-56 shrink-0 flex-col justify-between border-r border-white/8 bg-[#0c0f16]/90 p-3">
        <nav class="space-y-1" aria-label="主导航">
          <button
            v-for="item in navItems"
            :key="item.id"
            type="button"
            :data-testid="item.testId"
            class="flex w-full flex-col rounded-xl px-3 py-2.5 text-left transition"
            :class="
              activeTab === item.id
                ? 'bg-indigo-500/18 text-zinc-100 ring-1 ring-indigo-400/40'
                : 'text-zinc-400 hover:bg-white/5 hover:text-zinc-200'
            "
            @click="activeTab = item.id"
          >
            <span class="text-xs font-semibold">{{ item.label }}</span>
            <span class="mt-0.5 text-[10px] text-zinc-500">{{ item.sub }}</span>
          </button>
        </nav>

        <!-- Sidebar Bottom Summary -->
        <div v-if="state" class="space-y-2 border-t border-white/8 pt-3 text-[11px] text-zinc-400">
          <div class="flex items-center justify-between px-1">
            <span>权限健康度</span>
            <span
              :class="
                state.permissions.accessibility && state.permissions.inputMonitoring
                  ? 'text-emerald-400'
                  : 'text-amber-300'
              "
            >
              {{
                state.permissions.accessibility && state.permissions.inputMonitoring
                  ? "全部就绪"
                  : "待补全授权"
              }}
            </span>
          </div>
          <div class="flex items-center justify-between px-1">
            <span>AU05 电量</span>
            <span class="font-mono text-zinc-200">{{ state.device.batteryLevel }}%</span>
          </div>
          <div class="px-1 font-mono text-[10px] text-zinc-600">
            Vibe Key Studio v{{ state.appVersion }}
          </div>
        </div>
      </aside>

      <!-- Active Tab Viewport -->
      <main class="min-w-0 flex-1 overflow-y-auto p-6">
        <div v-if="!state" class="flex h-full items-center justify-center text-sm text-zinc-400">
          正在加载 Vibe Key Studio...
        </div>

        <DeckView
          v-else-if="activeTab === 'deck'"
          :state="state"
          @select-layer="(idx: number) => runUpdate(() => studioBridge.setActiveLayer(idx))"
          @update-layer="(layer: LayerConfig) => runUpdate(() => studioBridge.updateLayer(layer), '键位映射已保存')"
          @trigger-control="(c: ControlIndex, g: GestureKind) => runUpdate(() => studioBridge.triggerControl(c, g))"
          @key-hold="(c: ControlIndex, down: boolean) => runUpdate(() => studioBridge.simulateKeyHold(c, down))"
          @update-ptt="(ptt: PTTConfig) => runUpdate(() => studioBridge.updatePTTConfig(ptt), 'PTT 语音配置已保存')"
        />

        <TargetsView
          v-else-if="activeTab === 'targets'"
          :state="state"
          @lock-target="(id: string) => runUpdate(() => studioBridge.setActiveTarget(id, true), '已锁定当前控制目标')"
          @focus-target="(id: string) => runUpdate(() => studioBridge.setActiveTarget(id, false), '已聚焦目标应用')"
          @test-action="(id: string, act: ActionID) => runUpdate(() => studioBridge.executeAction(id, act), '已发送测试动作')"
          @save-profile="(p: CustomProfileInput) => runUpdate(() => studioBridge.saveCustomProfile(p), `已保存 ${p.name}`)"
          @delete-profile="(id: string) => runUpdate(() => studioBridge.deleteCustomProfile(id), '已删除自定义应用')"
        />

        <IntegrationsView
          v-else-if="activeTab === 'integrations'"
          :state="state"
          @install-hook="(id: string) => runUpdate(() => studioBridge.installHook(id), 'Hook 配置已更新')"
          @simulate-status="(id: string, s: AgentStatus, d?: string) => runUpdate(() => studioBridge.simulateStatus(id, s, d), `已推送模拟状态: ${STATUS_META[s].label}`)"
          @request-accessibility="() => runUpdate(() => studioBridge.requestAccessibility(), '已触发辅助功能授权检查')"
          @open-system-settings="(pane) => studioBridge.openSystemSettings(pane)"
        />

        <HardwareView
          v-else-if="activeTab === 'hardware'"
          :state="state"
          @set-transport-mode="(m: TransportMode) => runUpdate(() => studioBridge.setTransportMode(m), '传输模式已切换')"
          @update-settings="(s: HardwareSettings) => runUpdate(() => studioBridge.updateHardwareSettings(s), '硬件参数已应用')"
          @reconnect="() => runUpdate(() => studioBridge.reconnectDevice(), '已重新连接 AU05')"
          @safe-disconnect="() => runUpdate(() => studioBridge.safeDisconnect(), '已安全断开并归还离线预设')"
        />
      </main>
    </div>

    <!-- Subtle Floating Toast -->
    <div
      v-if="toast"
      data-testid="studio-toast"
      class="pointer-events-none fixed bottom-5 right-5 z-50 rounded-xl border border-indigo-400/35 bg-[#121624]/95 px-4 py-2 text-xs font-medium text-zinc-100 shadow-xl backdrop-blur"
    >
      {{ toast }}
    </div>
  </div>
</template>
