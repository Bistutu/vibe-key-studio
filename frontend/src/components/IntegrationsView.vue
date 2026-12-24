<script setup lang="ts">
import { computed, ref } from "vue";
import { STATUS_META, type AgentStatus, type StudioState } from "../types/studio";

const props = defineProps<{
  state: StudioState;
}>();

const emit = defineEmits<{
  installHook: [targetId: string];
  simulateStatus: [targetId: string, status: AgentStatus, detail?: string];
  requestAccessibility: [];
  openSystemSettings: [pane: "accessibility" | "input_monitoring"];
}>();

const selectedSimTarget = ref("antigravity");
const copied = ref(false);

const webhookSnippet = computed(
  () =>
    `curl -s -X POST "${props.state.hookServerUrl}/v1/hook/custom-app" \\\n  -H "Content-Type: application/json" \\\n  -d '{"status":"waiting_approval","detail":"需要确认工具执行"}'`
);

async function copyWebhook() {
  try {
    await navigator.clipboard.writeText(webhookSnippet.value);
    copied.value = true;
    setTimeout(() => {
      copied.value = false;
    }, 1800);
  } catch {
    copied.value = false;
  }
}

const simStatuses: { status: AgentStatus; label: string; detail: string }[] = [
  { status: "running", label: "模拟 Running", detail: "Agent 正在执行代码生成..." },
  { status: "waiting_approval", label: "模拟 Waiting Approval", detail: "等待用户批准工具调用" },
  { status: "done", label: "模拟 Done", detail: "本轮任务已完成" },
  { status: "idle", label: "模拟 Idle", detail: "会话空闲待命" },
  { status: "error", label: "模拟 Error", detail: "工具执行返回错误" },
];
</script>

<template>
  <div class="space-y-6">
    <!-- macOS System Permissions -->
    <section class="grid grid-cols-1 gap-4 md:grid-cols-2">
      <!-- Accessibility -->
      <div
        class="rounded-2xl border border-white/10 bg-zinc-900/60 p-5"
        data-testid="permission-accessibility-card"
      >
        <div class="flex items-start justify-between gap-3">
          <div>
            <h3 class="text-sm font-semibold text-zinc-100">macOS 辅助功能 (Accessibility)</h3>
            <p class="mt-1 text-xs text-zinc-400">
              用于通过纯 Go CoreGraphics 发送快捷键（语音、发送、批准、停止）及平滑旋钮滚动。
            </p>
          </div>
          <span
            data-testid="permission-accessibility-badge"
            class="shrink-0 rounded-full border px-2.5 py-0.5 text-[11px] font-semibold"
            :class="
              state.permissions.accessibility
                ? 'border-emerald-500/35 bg-emerald-500/15 text-emerald-300'
                : 'border-amber-500/40 bg-amber-500/15 text-amber-200'
            "
          >
            {{ state.permissions.accessibility ? "已授权" : "未授权" }}
          </span>
        </div>

        <p class="mt-3 rounded-xl border border-white/6 bg-zinc-950/70 p-2.5 text-[11px] text-zinc-400">
          未授权时仍可正常使用：AU05 硬件连接、实时 Hook 状态监控、应用窗口聚焦与 URL Scheme / CLI 动作。
        </p>

        <div class="mt-4 flex flex-wrap gap-2">
          <button
            type="button"
            data-testid="request-accessibility-btn"
            class="rounded-xl bg-indigo-500 px-3 py-1.5 text-xs font-semibold text-white hover:bg-indigo-400 transition"
            @click="emit('requestAccessibility')"
          >
            请求辅助功能权限
          </button>
          <button
            type="button"
            class="rounded-xl border border-white/10 bg-zinc-900 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-800 transition"
            @click="emit('openSystemSettings', 'accessibility')"
          >
            打开系统设置
          </button>
        </div>
      </div>

      <!-- Input Monitoring -->
      <div
        class="rounded-2xl border border-white/10 bg-zinc-900/60 p-5"
        data-testid="permission-input-card"
      >
        <div class="flex items-start justify-between gap-3">
          <div>
            <h3 class="text-sm font-semibold text-zinc-100">macOS 输入监控 (Input Monitoring)</h3>
            <p class="mt-1 text-xs text-zinc-400">
              用于读取 AU05 Vendor HID 报告（Usage Page 0xFFFC）。部分 macOS 版本需要在此面板允许访问。
            </p>
          </div>
          <span
            data-testid="permission-input-badge"
            class="shrink-0 rounded-full border px-2.5 py-0.5 text-[11px] font-semibold"
            :class="
              state.permissions.inputMonitoring
                ? 'border-emerald-500/35 bg-emerald-500/15 text-emerald-300'
                : 'border-amber-500/40 bg-amber-500/15 text-amber-200'
            "
          >
            {{ state.permissions.inputMonitoring ? "已就绪" : "需授权" }}
          </span>
        </div>

        <p class="mt-3 rounded-xl border border-white/6 bg-zinc-950/70 p-2.5 text-[11px] text-zinc-400">
          未连接实机或未授权时可无缝切换至「虚拟模拟器」体验完整 3 键 + 旋钮工作流。
        </p>

        <div class="mt-4 flex flex-wrap gap-2">
          <button
            type="button"
            class="rounded-xl border border-white/10 bg-zinc-900 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-800 transition"
            @click="emit('openSystemSettings', 'input_monitoring')"
          >
            打开输入监控设置
          </button>
        </div>
      </div>
    </section>

    <!-- Local Hook Server + 1-Click Installers -->
    <section class="rounded-2xl border border-white/10 bg-zinc-900/60 p-5">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-white/8 pb-4">
        <div>
          <div class="flex items-center gap-2">
            <h3 class="text-sm font-semibold text-zinc-100">本地实时 Hook 接收服务</h3>
            <span
              class="rounded-full border px-2 py-0.5 text-[11px] font-medium"
              :class="
                state.hookServerRunning
                  ? 'border-emerald-500/35 bg-emerald-500/15 text-emerald-300'
                  : 'border-zinc-700 bg-zinc-800 text-zinc-400'
              "
            >
              {{ state.hookServerRunning ? "运行中" : "已停止" }}
            </span>
          </div>
          <p class="mt-1 font-mono text-xs text-zinc-400">
            {{ state.hookServerUrl }}/v1/hook/{targetId}
          </p>
        </div>
        <button
          type="button"
          class="rounded-xl border border-white/10 bg-zinc-950 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:border-indigo-400/40 transition"
          @click="copyWebhook"
        >
          {{ copied ? "已复制 Webhook 示例 ✓" : "复制自定义 App Webhook" }}
        </button>
      </div>

      <!-- 1-Click Hook Installer Cards -->
      <div class="mt-4 grid grid-cols-1 gap-3 md:grid-cols-2">
        <div
          v-for="hook in state.hooks"
          :key="hook.targetId"
          :data-testid="`hook-card-${hook.targetId}`"
          class="flex flex-col justify-between rounded-xl border border-white/8 bg-zinc-950/75 p-4"
        >
          <div>
            <div class="flex items-center justify-between gap-2">
              <div class="font-semibold text-sm text-zinc-100">{{ hook.name }}</div>
              <span
                :data-testid="`hook-status-${hook.targetId}`"
                class="rounded-full border px-2 py-0.5 text-[10px] font-semibold"
                :class="
                  hook.installed
                    ? 'border-emerald-500/35 bg-emerald-500/15 text-emerald-300'
                    : 'border-zinc-700 bg-zinc-800 text-zinc-400'
                "
              >
                {{ hook.installed ? "已安装" : "未安装" }}
              </span>
            </div>
            <div class="mt-1 font-mono text-[11px] text-zinc-500">{{ hook.configPath }}</div>
            <p class="mt-2 text-xs text-zinc-400">{{ hook.note }}</p>
          </div>

          <div class="mt-3 flex items-center justify-between pt-2 border-t border-white/6">
            <span class="text-[11px] text-zinc-500">
              {{ hook.installed ? "安装前已自动创建 .bak 备份" : "无损合并 JSON，不覆盖现有配置" }}
            </span>
            <button
              type="button"
              :data-testid="`hook-install-${hook.targetId}`"
              class="rounded-lg px-3 py-1.5 text-xs font-semibold transition"
              :class="
                hook.installed
                  ? 'border border-white/10 bg-zinc-900 text-zinc-200 hover:bg-zinc-800'
                  : 'bg-indigo-500 text-white hover:bg-indigo-400'
              "
              @click="emit('installHook', hook.targetId)"
            >
              {{ hook.installed ? "重新校验安装" : "一键安装 Hook" }}
            </button>
          </div>
        </div>
      </div>

      <!-- Copyable Webhook Snippet -->
      <pre class="mt-4 overflow-x-auto rounded-xl border border-white/8 bg-black/50 p-3 font-mono text-[11px] text-zinc-300">{{ webhookSnippet }}</pre>
    </section>

    <!-- Status Simulation Tester -->
    <section
      class="rounded-2xl border border-white/10 bg-zinc-900/60 p-5"
      data-testid="status-simulator"
    >
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 class="text-sm font-semibold text-zinc-100">发送模拟状态测试 (Live Status Simulator)</h3>
          <p class="text-xs text-zinc-400">
            模拟 Hook 实时推送，验证顶部状态条、AU05 LED 光晕与智能确认/取消按键联动
          </p>
        </div>
        <select
          v-model="selectedSimTarget"
          data-testid="sim-target-select"
          class="rounded-xl border border-white/10 bg-zinc-950 px-3 py-1.5 text-xs text-zinc-100"
        >
          <option v-for="t in state.targets" :key="t.id" :value="t.id">
            {{ t.name }} ({{ STATUS_META[t.status].label }})
          </option>
        </select>
      </div>

      <div class="mt-4 flex flex-wrap gap-2">
        <button
          v-for="item in simStatuses"
          :key="item.status"
          type="button"
          :data-testid="`sim-status-${item.status}`"
          class="rounded-xl border border-white/10 bg-zinc-950 px-3 py-2 text-xs font-medium text-zinc-200 hover:border-indigo-400/50 hover:bg-zinc-800 transition"
          @click="emit('simulateStatus', selectedSimTarget, item.status, item.detail)"
        >
          {{ item.label }}
        </button>
      </div>
    </section>
  </div>
</template>
