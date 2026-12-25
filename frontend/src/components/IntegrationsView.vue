<script setup lang="ts">
import { computed, ref } from "vue";
import { studioBridge } from "../lib/bridge";
import {
  STATUS_META,
  type AgentStatus,
  type SelfCheckReport,
  type SelfCheckStatus,
  type StudioState,
} from "../types/studio";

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
const checking = ref(false);
const selfCheckReport = ref<SelfCheckReport | null>(null);
const selfCheckError = ref("");

const webhookSnippet = computed(
  () =>
    `curl -s -X POST "${props.state.hookServerUrl}/v1/hook/custom-app" -H "Content-Type: application/json" -d '{"status":"waiting_approval"}'`
);

async function runSelfCheck() {
  checking.value = true;
  selfCheckError.value = "";
  try {
    selfCheckReport.value = await studioBridge.runSelfCheck();
  } catch (err) {
    selfCheckError.value = err instanceof Error ? err.message : String(err);
  } finally {
    checking.value = false;
  }
}

function statusPillClass(status: SelfCheckStatus): string {
  switch (status) {
    case "pass":
      return "border-emerald-500/35 bg-emerald-500/12 text-emerald-700 dark:text-emerald-300";
    case "warn":
      return "border-amber-500/40 bg-amber-500/15 text-amber-700 dark:text-amber-300";
    default:
      return "border-rose-500/40 bg-rose-500/15 text-rose-700 dark:text-rose-300";
  }
}

function statusLabel(status: SelfCheckStatus): string {
  switch (status) {
    case "pass":
      return "正常";
    case "warn":
      return "待处理";
    default:
      return "异常";
  }
}

function formatLatencyUs(us: number): string {
  if (us < 1000) return `${us} µs`;
  return `${(us / 1000).toFixed(2)} ms`;
}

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
  { status: "running", label: "运行中", detail: "Agent 正在执行代码生成" },
  { status: "waiting_approval", label: "待审批", detail: "等待用户批准工具调用" },
  { status: "done", label: "已完成", detail: "本轮任务已完成" },
  { status: "idle", label: "空闲", detail: "会话空闲待命" },
  { status: "error", label: "异常", detail: "工具执行返回错误" },
];
</script>

<template>
  <div class="space-y-4">
    <!-- 1-Click Readiness Self-Check -->
    <section class="studio-card rounded-2xl p-4" data-testid="self-check-card">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 class="text-sm font-semibold text-[var(--text-primary)]">系统一键自检</h3>
          <p class="mt-0.5 text-xs text-[var(--text-secondary)]">
            检测辅助功能、豆包语音输入法、AI 状态同步与 AU05 硬件连接状态。
          </p>
        </div>
        <button
          type="button"
          data-testid="run-self-check-btn"
          :disabled="checking"
          class="whitespace-nowrap rounded-xl bg-[var(--accent)] px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-[var(--accent-hover)] disabled:opacity-60 transition"
          @click="runSelfCheck"
        >
          {{ checking ? "正在检测..." : selfCheckReport ? "重新自检" : "一键自检" }}
        </button>
      </div>

      <p v-if="selfCheckError" class="mt-2 text-xs text-rose-500">{{ selfCheckError }}</p>

      <div v-if="selfCheckReport" class="mt-3.5 space-y-2.5" data-testid="self-check-results">
        <div class="grid grid-cols-1 gap-2 md:grid-cols-2">
          <div
            v-for="item in selfCheckReport.items"
            :key="item.id"
            :data-testid="`self-check-item-${item.id}`"
            class="flex items-start justify-between gap-2.5 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)]/55 px-3 py-2.5"
          >
            <div class="min-w-0">
              <div class="text-xs font-semibold text-[var(--text-primary)]">{{ item.label }}</div>
              <div class="mt-0.5 text-[11px] text-[var(--text-secondary)]">{{ item.detail }}</div>
            </div>
            <span
              class="shrink-0 rounded-full border px-2 py-0.5 text-[10px] font-semibold"
              :class="statusPillClass(item.status)"
            >
              {{ statusLabel(item.status) }}
            </span>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-3 text-[11px] text-[var(--text-muted)]">
          <span>前景应用探测：<strong class="font-mono text-[var(--text-secondary)]">{{ formatLatencyUs(selfCheckReport.frontmostLatencyUs) }}</strong></span>
          <span>·</span>
          <span>运行进程扫描：<strong class="font-mono text-[var(--text-secondary)]">{{ formatLatencyUs(selfCheckReport.runningLatencyUs) }}</strong></span>
        </div>
      </div>
    </section>

    <!-- macOS Permissions -->
    <section class="grid grid-cols-1 gap-4 md:grid-cols-2">
      <div class="studio-card rounded-2xl p-4" data-testid="permission-accessibility-card">
        <div class="flex items-start justify-between gap-2">
          <div>
            <h3 class="text-sm font-semibold text-[var(--text-primary)]">辅助功能</h3>
            <p class="mt-1 text-xs text-[var(--text-secondary)]">
              发送快捷键、豆包右 Option 与自动定位输入框所需。
            </p>
          </div>
          <span
            data-testid="permission-accessibility-badge"
            class="shrink-0 rounded-full border px-2 py-0.5 text-[11px] font-semibold"
            :class="
              state.permissions.accessibility
                ? 'border-emerald-500/35 bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
                : 'border-amber-500/40 bg-amber-500/15 text-amber-700 dark:text-amber-300'
            "
          >
            {{ state.permissions.accessibility ? "已授权" : "未授权" }}
          </span>
        </div>

        <div class="mt-3.5 flex flex-wrap gap-2">
          <button
            type="button"
            data-testid="request-accessibility-btn"
            class="rounded-xl bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-white hover:bg-[var(--accent-hover)] transition"
            @click="emit('requestAccessibility')"
          >
            请求权限
          </button>
          <button
            type="button"
            class="studio-btn-secondary rounded-xl px-3 py-1.5 text-xs font-medium transition"
            @click="emit('openSystemSettings', 'accessibility')"
          >
            打开系统设置
          </button>
        </div>
      </div>

      <div class="studio-card rounded-2xl p-4" data-testid="permission-input-card">
        <div class="flex items-start justify-between gap-2">
          <div>
            <h3 class="text-sm font-semibold text-[var(--text-primary)]">输入监控</h3>
            <p class="mt-1 text-xs text-[var(--text-secondary)]">
              直连 AU05 实体按键与旋钮信号；未连接时可使用虚拟模拟模式。
            </p>
          </div>
          <span
            data-testid="permission-input-badge"
            class="shrink-0 rounded-full border px-2 py-0.5 text-[11px] font-semibold"
            :class="
              state.permissions.inputMonitoring
                ? 'border-emerald-500/35 bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
                : 'border-amber-500/40 bg-amber-500/15 text-amber-700 dark:text-amber-300'
            "
          >
            {{ state.permissions.inputMonitoring ? "已就绪" : "需授权" }}
          </span>
        </div>

        <div class="mt-3.5 flex flex-wrap gap-2">
          <button
            type="button"
            class="studio-btn-secondary rounded-xl px-3 py-1.5 text-xs font-medium transition"
            @click="emit('openSystemSettings', 'input_monitoring')"
          >
            打开输入监控设置
          </button>
        </div>
      </div>
    </section>

    <!-- Local Hook Server + 1-Click Installers -->
    <section class="studio-card rounded-2xl p-4">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--border-subtle)] pb-3">
        <div>
          <div class="flex items-center gap-2">
            <h3 class="text-sm font-semibold text-[var(--text-primary)]">AI 状态实时同步</h3>
            <span
              class="rounded-full border px-2 py-0.5 text-[10px] font-medium"
              :class="
                state.hookServerRunning
                  ? 'border-emerald-500/35 bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
                  : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-muted)]'
              "
            >
              {{ state.hookServerRunning ? "监听中" : "未启动" }}
            </span>
          </div>
          <p class="mt-0.5 text-xs text-[var(--text-secondary)]">
            开启后，AU05 按键会自动根据「运行中 / 待审批 / 空闲」切换为批准、拒绝或停止。
          </p>
        </div>
      </div>

      <div class="mt-3.5 grid grid-cols-1 gap-3 md:grid-cols-2">
        <div
          v-for="hook in state.hooks"
          :key="hook.targetId"
          :data-testid="`hook-card-${hook.targetId}`"
          class="flex flex-col justify-between rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)]/55 p-3.5"
        >
          <div>
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold text-[var(--text-primary)]">{{ hook.name }}</span>
              <span
                :data-testid="`hook-status-${hook.targetId}`"
                class="rounded-full border px-2 py-0.5 text-[10px] font-semibold"
                :class="
                  hook.installed
                    ? 'border-emerald-500/35 bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
                    : 'border-[var(--border-subtle)] bg-[var(--bg-surface)] text-[var(--text-muted)]'
                "
              >
                {{ hook.installed ? "已安装" : "未安装" }}
              </span>
            </div>
            <p class="mt-1.5 text-[11px] text-[var(--text-secondary)]">{{ hook.note }}</p>
          </div>

          <div class="mt-3 flex items-center justify-between border-t border-[var(--border-subtle)] pt-2.5">
            <span class="text-[10px] text-[var(--text-muted)]">自动备份 · 无损合并</span>
            <button
              type="button"
              :data-testid="`hook-install-${hook.targetId}`"
              class="rounded-lg px-2.5 py-1 text-[11px] font-semibold transition"
              :class="
                hook.installed
                  ? 'studio-btn-secondary'
                  : 'bg-[var(--accent)] text-white hover:bg-[var(--accent-hover)]'
              "
              @click="emit('installHook', hook.targetId)"
            >
              {{ hook.installed ? "重新校验" : "一键安装" }}
            </button>
          </div>
        </div>
      </div>

      <!-- Advanced Disclosure: Raw Webhook URL & Config Paths -->
      <details
        class="mt-3.5 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)]/40 px-3 py-2 text-xs"
        data-testid="integrations-advanced-details"
      >
        <summary class="cursor-pointer select-none font-medium text-[var(--text-secondary)]">
          高级 · 本地 Webhook 接口与配置文件路径
        </summary>
        <div class="mt-2.5 space-y-2.5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <code class="truncate font-mono text-[11px] text-[var(--text-secondary)]">
              {{ state.hookServerUrl }}/v1/hook/{targetId}
            </code>
            <button
              type="button"
              class="studio-btn-secondary rounded-lg px-2.5 py-1 text-[11px] font-medium transition"
              @click="copyWebhook"
            >
              {{ copied ? "已复制 ✓" : "复制 curl 示例" }}
            </button>
          </div>
          <div class="space-y-1">
            <div
              v-for="hook in state.hooks"
              :key="`path-${hook.targetId}`"
              class="flex items-center justify-between gap-2 text-[11px]"
            >
              <span class="shrink-0 text-[var(--text-muted)]">{{ hook.name }}</span>
              <span class="truncate font-mono text-[10px] text-[var(--text-secondary)]">{{ hook.configPath }}</span>
            </div>
          </div>
        </div>
      </details>
    </section>

    <!-- Status Simulator -->
    <section class="studio-card rounded-2xl p-4" data-testid="status-simulator">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span class="text-xs font-semibold text-[var(--text-primary)]">模拟状态推送测试</span>
        <select
          v-model="selectedSimTarget"
          data-testid="sim-target-select"
          class="studio-input rounded-xl px-2.5 py-1 text-xs"
        >
          <option v-for="t in state.targets" :key="t.id" :value="t.id">
            {{ t.name }} ({{ STATUS_META[t.status].label }})
          </option>
        </select>
      </div>

      <div class="mt-3 flex flex-wrap gap-1.5">
        <button
          v-for="item in simStatuses"
          :key="item.status"
          type="button"
          :data-testid="`sim-status-${item.status}`"
          class="studio-btn-secondary rounded-lg px-2.5 py-1.5 text-xs font-medium transition"
          @click="emit('simulateStatus', selectedSimTarget, item.status, item.detail)"
        >
          {{ item.label }}
        </button>
      </div>
    </section>
  </div>
</template>
