<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, reactive, ref, watch } from "vue";
import type { ActionSpecType, CustomProfileInput, TargetSummary } from "../types/studio";
import MacSelect, { type MacSelectOption } from "./ui/MacSelect.vue";

const props = withDefaults(
  defineProps<{
    open: boolean;
    editing: TargetSummary | null;
    saving?: boolean;
    errorMessage?: string;
  }>(),
  {
    saving: false,
    errorMessage: "",
  }
);

const emit = defineEmits<{
  close: [];
  save: [profile: CustomProfileInput];
}>();

const dialogRef = ref<HTMLDivElement | null>(null);
const nameInputRef = ref<HTMLInputElement | null>(null);
let previouslyFocused: HTMLElement | null = null;

// 收集弹窗内当前可见且可聚焦的交互元素列表，用于键盘焦点陷阱
function getFocusableElements(): HTMLElement[] {
  const root = dialogRef.value;
  if (!root) return [];
  const selector =
    'button:not(:disabled), [href], input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])';
  return Array.from(root.querySelectorAll<HTMLElement>(selector)).filter(
    (el) => el.offsetParent !== null || el.getClientRects().length > 0
  );
}

// 处理弹窗打开时的 Escape 关闭与 Tab/Shift+Tab 循环焦点陷阱
function onGlobalKeydown(ev: KeyboardEvent) {
  // Step 1: 弹窗未打开或已被内部下拉框消费的事件直接放行
  if (!props.open) return;
  if (ev.defaultPrevented) return;
  if (ev.key === "Escape" && !props.saving) {
    ev.preventDefault();
    emit("close");
    return;
  }

  // Step 2: 拦截 Tab 键将焦点严格循环锁定在弹窗内首尾元素之间
  if (ev.key === "Tab") {
    const focusables = getFocusableElements();
    if (focusables.length === 0) return;
    const first = focusables[0];
    const last = focusables[focusables.length - 1];
    const active = document.activeElement as HTMLElement | null;
    if (ev.shiftKey) {
      if (!active || active === first || !dialogRef.value?.contains(active)) {
        ev.preventDefault();
        last.focus();
      }
    } else if (!active || active === last || !dialogRef.value?.contains(active)) {
      ev.preventDefault();
      first.focus();
    }
  }
}

onMounted(() => {
  window.addEventListener("keydown", onGlobalKeydown);
});

onUnmounted(() => {
  window.removeEventListener("keydown", onGlobalKeydown);
});

interface QuickStarter {
  name: string;
  bundleId: string;
  processName: string;
  accentColor: string;
  voiceShortcut: string;
  newChatShortcut: string;
}

const QUICK_STARTERS: QuickStarter[] = [
  { name: "ChatGPT", bundleId: "com.openai.chat", processName: "ChatGPT", accentColor: "#226f48", voiceShortcut: "opt+space", newChatShortcut: "cmd+n" },
  { name: "Gemini", bundleId: "com.google.gemini", processName: "Gemini", accentColor: "#324e78", voiceShortcut: "fn+fn", newChatShortcut: "cmd+n" },
  { name: "Qoder", bundleId: "com.qoder.desktop", processName: "Qoder", accentColor: "#1d63b8", voiceShortcut: "cmd+shift+d", newChatShortcut: "cmd+n" },
  { name: "DeepSeek Harness", bundleId: "com.deepseek.harness", processName: "DeepSeek Harness", accentColor: "#67509d", voiceShortcut: "fn+fn", newChatShortcut: "cmd+n" },
];

const customActionOptions: MacSelectOption[] = [
  { value: "http", label: "HTTP Webhook" },
  { value: "shortcut", label: "快捷键" },
  { value: "applescript", label: "AppleScript" },
  { value: "cli", label: "CLI 命令" },
  { value: "url", label: "URL Scheme" },
];

const form = reactive({
  id: "",
  name: "",
  bundleId: "",
  processName: "",
  accentColor: "#324e78",
  voiceShortcut: "fn+fn",
  sendShortcut: "return",
  stopShortcut: "escape",
  newChatShortcut: "cmd+n",
  customActionType: "http" as ActionSpecType,
  customActionValue: "",
});

// 将以 + 分隔的快捷键字符串拆分为规范小写数组
function splitKeys(raw: string): string[] {
  return raw
    .split("+")
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean);
}

// 根据编辑态或新建态重置表单所有字段
function resetFromProps() {
  // Step 1: 编辑已有配置时回填全部字段与扩展动作
  if (props.editing) {
    form.id = props.editing.id;
    form.name = props.editing.name;
    form.bundleId = props.editing.bundleIds[0] ?? "";
    form.processName = props.editing.processNames[0] ?? "";
    form.accentColor = props.editing.accentColor || "#324e78";
    form.voiceShortcut = props.editing.actions.voice_toggle?.keys?.join("+") ?? "fn+fn";
    form.sendShortcut = props.editing.actions.send?.keys?.join("+") ?? "return";
    form.stopShortcut = props.editing.actions.stop?.keys?.join("+") ?? "escape";
    form.newChatShortcut = props.editing.actions.new_chat?.keys?.join("+") ?? "cmd+n";
    const custom = props.editing.actions.custom;
    form.customActionType = custom?.type ?? "http";
    form.customActionValue = custom?.url ?? custom?.script ?? custom?.command ?? "";
    return;
  }

  // Step 2: 新建配置时恢复出厂默认值
  form.id = "";
  form.name = "";
  form.bundleId = "";
  form.processName = "";
  form.accentColor = "#324e78";
  form.voiceShortcut = "fn+fn";
  form.sendShortcut = "return";
  form.stopShortcut = "escape";
  form.newChatShortcut = "cmd+n";
  form.customActionType = "http";
  form.customActionValue = "";
}

watch(
  () => [props.open, props.editing],
  async ([isOpen]) => {
    if (isOpen) {
      previouslyFocused = document.activeElement as HTMLElement | null;
      resetFromProps();
      await nextTick();
      nameInputRef.value?.focus();
    } else if (previouslyFocused) {
      previouslyFocused.focus();
      previouslyFocused = null;
    }
  },
  { immediate: true }
);

// 一键填充预设快速模板的标识与快捷键
function applyStarter(starter: QuickStarter) {
  form.name = starter.name;
  form.bundleId = starter.bundleId;
  form.processName = starter.processName;
  form.accentColor = starter.accentColor;
  form.voiceShortcut = starter.voiceShortcut;
  form.newChatShortcut = starter.newChatShortcut;
}

// 非破坏性合并表单字段与既有动作映射后提交自定义应用配置
function submit() {
  // Step 1: 校验名称并基于既有动作非破坏性合并核心快捷键
  if (!form.name.trim()) return;
  const baseActions: CustomProfileInput["actions"] = props.editing
    ? JSON.parse(JSON.stringify(props.editing.actions ?? {}))
    : {};
  const actions: CustomProfileInput["actions"] = {
    ...baseActions,
    focus: baseActions.focus ?? { type: "activate" },
    voice_toggle: { ...(baseActions.voice_toggle ?? {}), type: "shortcut", keys: splitKeys(form.voiceShortcut) },
    send: { ...(baseActions.send ?? {}), type: "shortcut", keys: splitKeys(form.sendShortcut) },
    stop: { ...(baseActions.stop ?? {}), type: "shortcut", keys: splitKeys(form.stopShortcut) },
    new_chat: { ...(baseActions.new_chat ?? {}), type: "shortcut", keys: splitKeys(form.newChatShortcut) },
  };

  // Step 2: 合并可选扩展动作（HTTP / URL / AppleScript / CLI / 快捷键）
  const customVal = form.customActionValue.trim();
  if (customVal) {
    const prevCustom = baseActions.custom?.type === form.customActionType ? baseActions.custom : undefined;
    if (form.customActionType === "http" || form.customActionType === "url") {
      actions.custom = {
        ...(prevCustom ?? {}),
        type: form.customActionType,
        method: prevCustom?.method ?? "POST",
        url: customVal,
      };
    } else if (form.customActionType === "applescript") {
      actions.custom = { ...(prevCustom ?? {}), type: "applescript", script: customVal };
    } else if (form.customActionType === "cli") {
      actions.custom = { ...(prevCustom ?? {}), type: "cli", command: customVal };
    } else if (form.customActionType === "shortcut") {
      actions.custom = { type: "shortcut", keys: splitKeys(customVal) };
    }
  } else {
    delete actions.custom;
  }

  // Step 3: 保留其余 Bundle ID 与进程名并向上派发保存事件
  const extraBundleIds = props.editing ? props.editing.bundleIds.slice(1).filter(Boolean) : [];
  const bundleIds = form.bundleId.trim()
    ? [form.bundleId.trim(), ...extraBundleIds.filter((b) => b !== form.bundleId.trim())]
    : extraBundleIds;

  const extraProcessNames = props.editing ? props.editing.processNames.slice(1).filter(Boolean) : [];
  const primaryProcess = form.processName.trim() || form.name.trim();
  const processNames = [
    primaryProcess,
    ...extraProcessNames.filter((p) => p !== primaryProcess),
  ];

  emit("save", {
    id: form.id || undefined,
    name: form.name.trim(),
    accentColor: form.accentColor,
    bundleIds,
    processNames,
    actions,
  });
}
</script>

<template>
  <Teleport to="body">
    <Transition name="modal-fade">
      <div
        v-if="open"
        class="fixed inset-0 z-50 flex items-center justify-center p-4"
        style="background: var(--ui-scrim);"
        data-testid="custom-profile-modal"
        @click.self="emit('close')"
      >
        <!-- Concentric macOS Sequoia 14px Modal Sheet -->
        <div
          ref="dialogRef"
          role="dialog"
          aria-modal="true"
          aria-labelledby="custom-profile-modal-title"
          class="modal-panel max-h-[calc(100vh-32px)] w-full max-w-[448px] overflow-y-auto overscroll-contain rounded-[14px] bg-[var(--p-elevated)] p-4"
          style="box-shadow: var(--p-dialog-shadow);"
        >
          <div class="flex items-start justify-between gap-3 border-b border-[var(--p-line-subtle)] pb-3">
            <div class="min-w-0">
              <h3 id="custom-profile-modal-title" class="text-[14px] font-semibold text-[var(--p-text)] text-balance">
                {{ editing ? `编辑 · ${editing.name}` : "添加自定义 AI 应用" }}
              </h3>
              <p class="mt-0.5 text-[11.5px] text-[var(--p-text-2)]">
                配置 Bundle ID、快捷键或 Webhook 即可接入 AU05
              </p>
            </div>
            <button
              type="button"
              data-testid="custom-profile-close"
              class="ui-btn-ghost shrink-0"
              @click="emit('close')"
            >
              关闭
            </button>
          </div>

          <div v-if="!editing" class="mt-2.5">
            <div class="text-[11px] font-medium text-[var(--ui-muted)]">快速模板</div>
            <div class="mt-1.5 flex flex-wrap gap-1.5">
              <button
                v-for="starter in QUICK_STARTERS"
                :key="starter.name"
                type="button"
                :data-testid="`starter-${starter.name.toLowerCase().replace(/\s+/g, '-')}`"
                class="ui-btn-compact"
                @click="applyStarter(starter)"
              >
                + {{ starter.name }}
              </button>
            </div>
          </div>

          <form class="mt-3 space-y-2.5" @submit.prevent="submit">
            <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <div>
                <label for="custom-app-name" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">应用名称 *</label>
                <input
                  id="custom-app-name"
                  ref="nameInputRef"
                  v-model="form.name"
                  data-testid="custom-app-name"
                  required
                  placeholder="例如: Qoder"
                  class="ui-input w-full"
                />
              </div>
              <div>
                <label for="custom-app-color" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">标识色</label>
                <div class="flex items-center gap-1.5">
                  <input
                    v-model="form.accentColor"
                    type="color"
                    aria-label="选择标识色"
                    class="h-[26px] w-8 shrink-0 cursor-pointer rounded-[6px] border-0 bg-[var(--ui-surface)] p-0.5"
                    style="box-shadow: var(--ui-shadow-control);"
                  />
                  <input
                    id="custom-app-color"
                    v-model="form.accentColor"
                    class="ui-input w-full font-mono text-[11.5px]"
                  />
                </div>
              </div>
            </div>

            <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <div>
                <label for="custom-app-bundle-id" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">Bundle ID</label>
                <input
                  id="custom-app-bundle-id"
                  v-model="form.bundleId"
                  data-testid="custom-app-bundle-id"
                  placeholder="com.example.app"
                  class="ui-input w-full font-mono text-[11.5px]"
                />
              </div>
              <div>
                <label for="custom-app-process" class="mb-1 block text-[11px] font-medium text-[var(--ui-muted)]">进程名</label>
                <input
                  id="custom-app-process"
                  v-model="form.processName"
                  data-testid="custom-app-process"
                  placeholder="例如: Qoder"
                  class="ui-input w-full font-mono text-[11.5px]"
                />
              </div>
            </div>

            <div class="grid grid-cols-2 gap-2 sm:grid-cols-4">
              <div>
                <label for="custom-shortcut-voice" class="mb-1 block text-[11px] text-[var(--ui-muted)]">语音快捷键</label>
                <input id="custom-shortcut-voice" v-model="form.voiceShortcut" class="ui-input w-full font-mono text-[11px]" />
              </div>
              <div>
                <label for="custom-shortcut-send" class="mb-1 block text-[11px] text-[var(--ui-muted)]">发送</label>
                <input id="custom-shortcut-send" v-model="form.sendShortcut" class="ui-input w-full font-mono text-[11px]" />
              </div>
              <div>
                <label for="custom-shortcut-stop" class="mb-1 block text-[11px] text-[var(--ui-muted)]">停止</label>
                <input id="custom-shortcut-stop" v-model="form.stopShortcut" class="ui-input w-full font-mono text-[11px]" />
              </div>
              <div>
                <label for="custom-shortcut-new" class="mb-1 block text-[11px] text-[var(--ui-muted)]">新建会话</label>
                <input id="custom-shortcut-new" v-model="form.newChatShortcut" class="ui-input w-full font-mono text-[11px]" />
              </div>
            </div>

            <div class="border-t border-[var(--ui-divider-subtle)] pt-2.5">
              <div class="mb-1.5 text-[11px] font-medium text-[var(--ui-muted)]">可选扩展动作</div>
              <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
                <MacSelect
                  aria-label="扩展动作类型"
                  :full-width="true"
                  :model-value="form.customActionType"
                  :options="customActionOptions"
                  @update:model-value="form.customActionType = String($event) as ActionSpecType"
                />
                <input
                  v-model="form.customActionValue"
                  placeholder="URL / 脚本 / 命令"
                  class="ui-input sm:col-span-2 font-mono text-[11.5px]"
                />
              </div>
            </div>

            <p
              v-if="errorMessage"
              role="alert"
              class="rounded-[6px] px-2.5 py-1.5 text-[11px]"
              style="background: var(--ui-card-blocked); color: var(--ui-blocked);"
            >
              {{ errorMessage }}
            </p>

            <div class="flex justify-end gap-2 border-t border-[var(--ui-divider-subtle)] pt-2.5">
              <button
                type="button"
                :disabled="saving"
                class="ui-btn-secondary"
                @click="emit('close')"
              >
                取消
              </button>
              <button
                type="submit"
                :disabled="saving"
                data-testid="custom-app-submit"
                class="ui-btn-primary"
              >
                {{ saving ? "正在保存..." : editing ? "保存修改" : "添加并启用" }}
              </button>
            </div>
          </form>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
