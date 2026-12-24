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
    `curl -s -X POST "${props.state.hookServerUrl}/v1/hook/custom-app" -H "Content-Type: application/json" -d '{"status":"waiting_approval"}'`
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
  { status: "running", label: "Running", detail: "Agent 正在执行代码生成" },
  { status: "waiting_approval", label: "Waiting Approval", detail: "等待用户批准工具调用" },
  { status: "done", label: "Done", detail: "本轮任务已完成" },
  { status: "idle", label: "Idle", detail: "会话空闲待命" },
  { status: "error", label: "Error", detail: "工具执行返回错误" },
];
</script>

<template>
  <div class="space-y-4">
    <!-- macOS Permissions -->
    <section class="grid grid-cols-1 gap-4 md:grid-cols-2">
      <div class="studio-card rounded-2xl p-4" data-testid="permission-accessibility-card">
        <div class="flex items-start justify-between gap-2">
          <div>
            <h3 class="text-sm font-semibold text-[var(--text-primary)]">辅助功能 (Accessibility)</h3>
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
            <h3 class="text-sm font-semibold text-[var(--text-primary)]">输入监控 (Input Monitoring)</h3>
            <p class="mt-1 text-xs text-[var(--text-secondary)]">
              读取 AU05 Vendor HID 报告（0xFFFC）。未连接时可用模拟模式。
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
            <h3 class="text-sm font-semibold text-[var(--text-primary)]">实时状态 Hooks</h3>
            <span
              class="rounded-full border px-2 py-0.5 text-[10px] font-medium"
              :class="
                state.hookServerRunning
                  ? 'border-emerald-500/35 bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
                  : 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-muted)]'
              "
            >
              {{ state.hookServerRunning ? "运行中" : "已停止" }}
            </span>
          </div>
          <p class="mt-0.5 font-mono text-[11px] text-[var(--text-muted)]">
            {{ state.hookServerUrl }}/v1/hook/{targetId}
          </p>
        </div>
        <button
          type="button"
          class="studio-btn-secondary rounded-xl px-3 py-1.5 text-xs font-medium transition"
          @click="copyWebhook"
        >
          {{ copied ? "已复制 ✓" : "复制 Webhook" }}
        </button>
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
            <div class="mt-1 truncate font-mono text-[10px] text-[var(--text-muted)]">{{ hook.configPath }}</div>
            <p class="mt-1.5 text-[11px] text-[var(--text-secondary)]">{{ hook.note }}</p>
          </div>

          <div class="mt-3 flex items-center justify-between border-t border-[var(--border-subtle)] pt-2.5">
            <span class="text-[10px] text-[var(--text-muted)]">自动 .bak 备份 · 无损合并</span>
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
