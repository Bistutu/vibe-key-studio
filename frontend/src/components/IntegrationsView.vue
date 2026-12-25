<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import { studioBridge } from "../lib/bridge";
import {
  getStatusMeta,
  type AgentStatus,
  type SelfCheckReport,
  type SelfCheckStatus,
  type StudioState,
} from "../types/studio";
import MacSelect, { type MacSelectOption } from "./ui/MacSelect.vue";

const props = defineProps<{
  state: StudioState;
}>();

const emit = defineEmits<{
  installHook: [targetId: string];
  uninstallHook: [targetId: string];
  simulateStatus: [targetId: string, status: AgentStatus, detail?: string];
  requestAccessibility: [];
  openSystemSettings: [pane: "accessibility" | "input_monitoring"];
}>();

const selectedSimTarget = ref("antigravity");
const copied = ref(false);
const checking = ref(false);
const selfCheckReport = ref<SelfCheckReport | null>(null);
const selfCheckError = ref("");
let copiedTimer: ReturnType<typeof setTimeout> | null = null;

onUnmounted(() => {
  if (copiedTimer) clearTimeout(copiedTimer);
});

const simTargetOptions = computed<MacSelectOption[]>(() =>
  props.state.targets.map((t) => ({
    value: t.id,
    label: `${t.name} (${getStatusMeta(t.status).label})`,
  }))
);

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
      return "status-pill status-pill-done";
    case "warn":
      return "status-pill status-pill-waiting";
    default:
      return "status-pill status-pill-blocked";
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
    if (copiedTimer) clearTimeout(copiedTimer);
    copiedTimer = setTimeout(() => {
      copied.value = false;
      copiedTimer = null;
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
  <div class="h-full overflow-y-auto overscroll-contain bg-[var(--ui-canvas)] p-3.5">
    <div class="space-y-3">
      <!-- 1. 1-Click Readiness Self-Check Inset Card -->
      <section class="ui-group-card p-3.5" data-testid="self-check-card">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="min-w-0">
            <h3 class="text-[12.5px] font-semibold text-[var(--ui-ink)] text-balance">系统一键自检</h3>
            <p class="mt-0.5 text-[11px] text-[var(--ui-muted)] text-pretty">
              检测辅助功能、豆包语音输入法、AI 状态同步与 AU05 硬件连接状态
            </p>
          </div>
          <button
            type="button"
            data-testid="run-self-check-btn"
            :disabled="checking"
            class="ui-btn-primary shrink-0"
            @click="runSelfCheck"
          >
            {{ checking ? "正在检测..." : selfCheckReport ? "重新自检" : "一键自检" }}
          </button>
        </div>

        <p v-if="selfCheckError" class="mt-2 text-[11px]" style="color: var(--ui-blocked);">
          {{ selfCheckError }}
        </p>

        <div v-if="selfCheckReport" class="mt-3 space-y-2" data-testid="self-check-results">
          <div class="grid grid-cols-1 gap-x-5 border-t border-[var(--ui-divider-subtle)] min-[540px]:grid-cols-2">
            <div
              v-for="item in selfCheckReport.items"
              :key="item.id"
              :data-testid="`self-check-item-${item.id}`"
              class="flex items-start justify-between gap-2.5 border-b border-[var(--ui-divider-subtle)] py-2"
            >
              <div class="min-w-0">
                <div class="text-[12px] font-medium text-[var(--ui-ink)]">{{ item.label }}</div>
                <div class="mt-0.5 text-[11px] text-[var(--ui-muted)] text-pretty">{{ item.detail }}</div>
              </div>
              <span class="shrink-0" :class="statusPillClass(item.status)">
                {{ statusLabel(item.status) }}
              </span>
            </div>
          </div>

          <div class="flex flex-wrap items-center gap-2.5 text-[11px] text-[var(--ui-muted)] tabular-nums">
            <span>
              前景应用探测：<strong class="font-mono font-medium text-[var(--ui-ink-secondary)]">{{ formatLatencyUs(selfCheckReport.frontmostLatencyUs) }}</strong>
            </span>
            <span class="text-[var(--ui-divider)]">·</span>
            <span>
              运行进程扫描：<strong class="font-mono font-medium text-[var(--ui-ink-secondary)]">{{ formatLatencyUs(selfCheckReport.runningLatencyUs) }}</strong>
            </span>
          </div>
        </div>
      </section>

      <!-- 2. macOS Permissions (Compact 2-Column Inset Cards) -->
      <section class="grid grid-cols-1 gap-2.5 min-[540px]:grid-cols-2">
        <div class="ui-group-card flex flex-col justify-between p-3.5" data-testid="permission-accessibility-card">
          <div>
            <div class="flex items-center justify-between gap-2">
              <h3 class="text-[12.5px] font-semibold text-[var(--ui-ink)]">辅助功能</h3>
              <span
                data-testid="permission-accessibility-badge"
                class="status-pill shrink-0"
                :class="state.permissions.accessibility ? 'status-pill-done' : 'status-pill-waiting'"
              >
                {{ state.permissions.accessibility ? "已授权" : "未授权" }}
              </span>
            </div>
            <p class="mt-1 text-[11px] text-[var(--ui-muted)] text-pretty">
              发送快捷键、豆包右 Option 与自动定位输入框所需
            </p>
          </div>

          <div class="mt-3 flex flex-wrap gap-1.5">
            <button
              type="button"
              data-testid="request-accessibility-btn"
              class="ui-btn-primary"
              @click="emit('requestAccessibility')"
            >
              请求权限
            </button>
            <button
              type="button"
              class="ui-btn-secondary"
              @click="emit('openSystemSettings', 'accessibility')"
            >
              打开系统设置
            </button>
          </div>
        </div>

        <div class="ui-group-card flex flex-col justify-between p-3.5" data-testid="permission-input-card">
          <div>
            <div class="flex items-center justify-between gap-2">
              <h3 class="text-[12.5px] font-semibold text-[var(--ui-ink)]">输入监控</h3>
              <span
                data-testid="permission-input-badge"
                class="status-pill shrink-0"
                :class="state.permissions.inputMonitoring ? 'status-pill-done' : 'status-pill-waiting'"
              >
                {{ state.permissions.inputMonitoring ? "已就绪" : "需授权" }}
              </span>
            </div>
            <p class="mt-1 text-[11px] text-[var(--ui-muted)] text-pretty">
              直连 AU05 实体按键与旋钮信号；未连接时可用模拟模式
            </p>
          </div>

          <div class="mt-3 flex flex-wrap gap-1.5">
            <button
              type="button"
              class="ui-btn-secondary"
              @click="emit('openSystemSettings', 'input_monitoring')"
            >
              打开输入监控设置
            </button>
          </div>
        </div>
      </section>

      <!-- 3. Local Hook Server + 1-Click Installers (Concentric Nested Rows, Zero Card-in-Card) -->
      <section class="ui-group-card p-3.5">
        <div class="flex items-center justify-between gap-2">
          <div class="min-w-0">
            <div class="flex items-center gap-2">
              <h3 class="text-[12.5px] font-semibold text-[var(--ui-ink)]">AI 状态实时同步</h3>
              <span
                class="status-pill"
                :class="state.hookServerRunning ? 'status-pill-done' : 'status-pill-todo'"
              >
                {{ state.hookServerRunning ? "监听中" : "未启动" }}
              </span>
            </div>
            <p class="mt-0.5 text-[11px] text-[var(--ui-muted)] text-pretty">
              开启后，AU05 按键会自动根据「运行中 / 待审批 / 空闲」切换为批准、拒绝或停止
            </p>
          </div>
        </div>

        <div class="mt-3 grid grid-cols-1 gap-2 min-[540px]:grid-cols-2">
          <div
            v-for="hook in state.hooks"
            :key="hook.targetId"
            :data-testid="`hook-card-${hook.targetId}`"
            class="flex flex-col justify-between rounded-[6px] bg-[var(--ui-canvas)] p-2.5"
            style="box-shadow: inset 0 0 0 1px var(--ui-divider-subtle);"
          >
            <div>
              <div class="flex items-center justify-between gap-2">
                <span class="truncate text-[12px] font-medium text-[var(--ui-ink)]">{{ hook.name }}</span>
                <span
                  :data-testid="`hook-status-${hook.targetId}`"
                  class="status-pill shrink-0"
                  :class="hook.installed ? 'status-pill-done' : 'status-pill-todo'"
                >
                  {{ hook.installed ? "已安装" : "未安装" }}
                </span>
              </div>
              <p class="mt-1 text-[11px] leading-[1.4] text-[var(--ui-muted)] text-pretty">{{ hook.note }}</p>
            </div>

            <div class="mt-2.5 flex items-center justify-between gap-2 border-t border-[var(--ui-divider-subtle)] pt-2">
              <span class="text-[10px] text-[var(--ui-muted)]">自动备份 · 无损合并</span>
              <div class="flex items-center gap-1">
                <button
                  v-if="hook.installed"
                  type="button"
                  :data-testid="`hook-uninstall-${hook.targetId}`"
                  class="ui-btn-ghost"
                  @click="emit('uninstallHook', hook.targetId)"
                >
                  卸载
                </button>
                <button
                  type="button"
                  :data-testid="`hook-install-${hook.targetId}`"
                  class="ui-pressable inline-flex h-[22px] items-center rounded-[6px] px-2 text-[11px] font-medium cursor-pointer"
                  :class="
                    hook.installed
                      ? 'ui-btn-compact'
                      : 'bg-[var(--ui-brand)] text-[var(--ui-on-brand)] hover:bg-[var(--ui-brand-strong)]'
                  "
                  @click="emit('installHook', hook.targetId)"
                >
                  {{ hook.installed ? "重新校验" : "一键安装" }}
                </button>
              </div>
            </div>
          </div>
        </div>

        <!-- Advanced Disclosure with Signature Copy -> Check Blur-Scale Icon Morph -->
        <details
          class="mt-3 rounded-[6px] bg-[var(--ui-canvas)] px-2.5 py-2 text-[11px]"
          style="box-shadow: inset 0 0 0 1px var(--ui-divider-subtle);"
          data-testid="integrations-advanced-details"
        >
          <summary class="cursor-pointer select-none font-medium text-[var(--ui-ink-secondary)]">
            高级 · 本地 Webhook 接口与配置文件路径
          </summary>
          <div class="mt-2 space-y-2 border-t border-[var(--ui-divider-subtle)] pt-2">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <code class="truncate font-mono text-[10.5px] text-[var(--ui-ink-secondary)]">
                {{ state.hookServerUrl }}/v1/hook/{targetId}
              </code>
              <button
                type="button"
                class="ui-btn-compact"
                @click="copyWebhook"
              >
                <Transition name="icon-morph" mode="out-in">
                  <svg
                    v-if="copied"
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
                    key="copy"
                    class="h-3 w-3 shrink-0 opacity-75"
                    viewBox="0 0 14 14"
                    fill="none"
                    aria-hidden="true"
                  >
                    <rect x="4.5" y="4.5" width="7" height="7" rx="1.4" stroke="currentColor" stroke-width="1.25" />
                    <path d="M9.5 4.5V3.4A1.4 1.4 0 0 0 8.1 2H3.4A1.4 1.4 0 0 0 2 3.4V8.1A1.4 1.4 0 0 0 3.4 9.5H4.5" stroke="currentColor" stroke-width="1.25" />
                  </svg>
                </Transition>
                <span>{{ copied ? "已复制" : "复制 curl" }}</span>
              </button>
            </div>
            <div class="space-y-1">
              <div
                v-for="hook in state.hooks"
                :key="`path-${hook.targetId}`"
                class="flex items-center justify-between gap-2 text-[10.5px]"
              >
                <span class="shrink-0 text-[var(--ui-muted)]">{{ hook.name }}</span>
                <span class="truncate font-mono text-[var(--ui-ink-secondary)]" :title="hook.configPath">
                  {{ hook.configPath }}
                </span>
              </div>
            </div>
          </div>
        </details>
      </section>

      <!-- 4. Status Simulator Compact Card -->
      <section class="ui-group-card p-3.5" data-testid="status-simulator">
        <div class="flex flex-wrap items-center justify-between gap-2.5">
          <span class="text-[12.5px] font-semibold text-[var(--ui-ink)]">模拟状态推送测试</span>
          <div class="w-44">
            <MacSelect
              test-id="sim-target-select"
              aria-label="选择模拟目标"
              :model-value="selectedSimTarget"
              :options="simTargetOptions"
              @update:model-value="selectedSimTarget = String($event)"
            />
          </div>
        </div>

        <div class="mt-2.5 flex flex-wrap gap-1.5">
          <button
            v-for="item in simStatuses"
            :key="item.status"
            type="button"
            :data-testid="`sim-status-${item.status}`"
            class="ui-btn-compact"
            @click="emit('simulateStatus', selectedSimTarget, item.status, item.detail)"
          >
            {{ item.label }}
          </button>
        </div>
      </section>
    </div>
  </div>
</template>
