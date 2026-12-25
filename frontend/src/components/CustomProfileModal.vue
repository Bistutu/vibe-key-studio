<script setup lang="ts">
import { reactive, watch } from "vue";
import type { ActionSpecType, CustomProfileInput, TargetSummary } from "../types/studio";

const props = defineProps<{
  open: boolean;
  editing: TargetSummary | null;
}>();

const emit = defineEmits<{
  close: [];
  save: [profile: CustomProfileInput];
}>();

interface QuickStarter {
  name: string;
  bundleId: string;
  processName: string;
  accentColor: string;
  voiceShortcut: string;
  newChatShortcut: string;
}

const QUICK_STARTERS: QuickStarter[] = [
  { name: "ChatGPT", bundleId: "com.openai.chat", processName: "ChatGPT", accentColor: "#10b981", voiceShortcut: "opt+space", newChatShortcut: "cmd+n" },
  { name: "Gemini", bundleId: "com.google.gemini", processName: "Gemini", accentColor: "#6366f1", voiceShortcut: "fn+fn", newChatShortcut: "cmd+n" },
  { name: "Qoder", bundleId: "com.qoder.desktop", processName: "Qoder", accentColor: "#06b6d4", voiceShortcut: "cmd+shift+d", newChatShortcut: "cmd+n" },
  { name: "DeepSeek Harness", bundleId: "com.deepseek.harness", processName: "DeepSeek Harness", accentColor: "#3b82f6", voiceShortcut: "fn+fn", newChatShortcut: "cmd+n" },
];

const form = reactive({
  id: "",
  name: "",
  bundleId: "",
  processName: "",
  accentColor: "#6366f1",
  voiceShortcut: "fn+fn",
  sendShortcut: "return",
  stopShortcut: "escape",
  newChatShortcut: "cmd+n",
  customActionType: "http" as ActionSpecType,
  customActionValue: "",
});

function splitKeys(raw: string): string[] {
  return raw
    .split("+")
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean);
}

function resetFromProps() {
  if (props.editing) {
    form.id = props.editing.id;
    form.name = props.editing.name;
    form.bundleId = props.editing.bundleIds[0] ?? "";
    form.processName = props.editing.processNames[0] ?? "";
    form.accentColor = props.editing.accentColor || "#6366f1";
    form.voiceShortcut = props.editing.actions.voice_toggle?.keys?.join("+") ?? "fn+fn";
    form.sendShortcut = props.editing.actions.send?.keys?.join("+") ?? "return";
    form.stopShortcut = props.editing.actions.stop?.keys?.join("+") ?? "escape";
    form.newChatShortcut = props.editing.actions.new_chat?.keys?.join("+") ?? "cmd+n";
    const custom = props.editing.actions.custom;
    form.customActionType = custom?.type ?? "http";
    form.customActionValue = custom?.url ?? custom?.script ?? custom?.command ?? "";
  } else {
    form.id = "";
    form.name = "";
    form.bundleId = "";
    form.processName = "";
    form.accentColor = "#6366f1";
    form.voiceShortcut = "fn+fn";
    form.sendShortcut = "return";
    form.stopShortcut = "escape";
    form.newChatShortcut = "cmd+n";
    form.customActionType = "http";
    form.customActionValue = "";
  }
}

watch(
  () => [props.open, props.editing],
  () => resetFromProps(),
  { immediate: true }
);

function applyStarter(starter: QuickStarter) {
  form.name = starter.name;
  form.bundleId = starter.bundleId;
  form.processName = starter.processName;
  form.accentColor = starter.accentColor;
  form.voiceShortcut = starter.voiceShortcut;
  form.newChatShortcut = starter.newChatShortcut;
}

function submit() {
  if (!form.name.trim()) return;
  const actions: CustomProfileInput["actions"] = {
    focus: { type: "activate" },
    voice_toggle: { type: "shortcut", keys: splitKeys(form.voiceShortcut) },
    send: { type: "shortcut", keys: splitKeys(form.sendShortcut) },
    stop: { type: "shortcut", keys: splitKeys(form.stopShortcut) },
    new_chat: { type: "shortcut", keys: splitKeys(form.newChatShortcut) },
  };
  if (form.customActionValue.trim()) {
    if (form.customActionType === "http" || form.customActionType === "url") {
      actions.custom = { type: form.customActionType, method: "POST", url: form.customActionValue.trim() };
    } else if (form.customActionType === "applescript") {
      actions.custom = { type: "applescript", script: form.customActionValue.trim() };
    } else if (form.customActionType === "cli") {
      actions.custom = { type: "cli", command: form.customActionValue.trim() };
    } else if (form.customActionType === "shortcut") {
      actions.custom = { type: "shortcut", keys: splitKeys(form.customActionValue) };
    }
  }
  emit("save", {
    id: form.id || undefined,
    name: form.name.trim(),
    accentColor: form.accentColor,
    bundleIds: form.bundleId ? [form.bundleId.trim()] : [],
    processNames: form.processName ? [form.processName.trim()] : [form.name.trim()],
    actions,
  });
}
</script>

<template>
  <Teleport to="body">
    <Transition name="modal-fade">
      <div
        v-if="open"
        class="fixed inset-0 z-50 flex items-center justify-center bg-black/55 p-4 backdrop-blur-sm"
        data-testid="custom-profile-modal"
        @click.self="emit('close')"
      >
        <div class="modal-panel studio-card w-full max-w-lg rounded-2xl p-5">
        <div class="flex items-start justify-between gap-4 border-b border-[var(--border-subtle)] pb-3">
          <div class="min-w-0">
            <h3 class="text-sm font-semibold text-[var(--text-primary)]">
              {{ editing ? `编辑 · ${editing.name}` : "添加自定义 AI 应用" }}
            </h3>
            <p class="mt-0.5 text-xs text-[var(--text-muted)]">
              配置 Bundle ID、快捷键或 Webhook 即可接入 AU05
            </p>
          </div>
          <button
            type="button"
            data-testid="custom-profile-close"
            class="shrink-0 whitespace-nowrap rounded-lg px-2.5 py-1 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
            @click="emit('close')"
          >
            关闭
          </button>
        </div>

        <div v-if="!editing" class="mt-3.5">
          <div class="text-[11px] font-medium text-[var(--text-muted)]">快速模板</div>
          <div class="mt-1.5 flex flex-wrap gap-1.5">
            <button
              v-for="starter in QUICK_STARTERS"
              :key="starter.name"
              type="button"
              :data-testid="`starter-${starter.name.toLowerCase().replace(/\s+/g, '-')}`"
              class="studio-btn-secondary rounded-lg px-2.5 py-1 text-xs transition"
              @click="applyStarter(starter)"
            >
              + {{ starter.name }}
            </button>
          </div>
        </div>

        <form class="mt-4 space-y-3" @submit.prevent="submit">
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label class="block text-[11px] font-medium text-[var(--text-secondary)]">应用名称 *</label>
              <input
                v-model="form.name"
                data-testid="custom-app-name"
                required
                placeholder="例如: Qoder"
                class="studio-input mt-1 w-full rounded-xl px-3 py-1.5 text-xs"
              />
            </div>
            <div>
              <label class="block text-[11px] font-medium text-[var(--text-secondary)]">主题色</label>
              <div class="mt-1 flex items-center gap-2">
                <input
                  v-model="form.accentColor"
                  type="color"
                  class="studio-input h-8 w-10 cursor-pointer rounded-lg p-0.5"
                />
                <input
                  v-model="form.accentColor"
                  class="studio-input w-full rounded-xl px-3 py-1.5 font-mono text-xs"
                />
              </div>
            </div>
          </div>

          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label class="block text-[11px] font-medium text-[var(--text-secondary)]">Bundle ID</label>
              <input
                v-model="form.bundleId"
                data-testid="custom-app-bundle-id"
                placeholder="com.example.app"
                class="studio-input mt-1 w-full rounded-xl px-3 py-1.5 font-mono text-xs"
              />
            </div>
            <div>
              <label class="block text-[11px] font-medium text-[var(--text-secondary)]">进程名</label>
              <input
                v-model="form.processName"
                data-testid="custom-app-process"
                placeholder="例如: Qoder"
                class="studio-input mt-1 w-full rounded-xl px-3 py-1.5 font-mono text-xs"
              />
            </div>
          </div>

          <div class="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
            <div>
              <label class="block text-[10px] text-[var(--text-muted)]">语音快捷键</label>
              <input v-model="form.voiceShortcut" class="studio-input mt-1 w-full rounded-lg px-2 py-1 font-mono text-xs" />
            </div>
            <div>
              <label class="block text-[10px] text-[var(--text-muted)]">发送</label>
              <input v-model="form.sendShortcut" class="studio-input mt-1 w-full rounded-lg px-2 py-1 font-mono text-xs" />
            </div>
            <div>
              <label class="block text-[10px] text-[var(--text-muted)]">停止</label>
              <input v-model="form.stopShortcut" class="studio-input mt-1 w-full rounded-lg px-2 py-1 font-mono text-xs" />
            </div>
            <div>
              <label class="block text-[10px] text-[var(--text-muted)]">新建会话</label>
              <input v-model="form.newChatShortcut" class="studio-input mt-1 w-full rounded-lg px-2 py-1 font-mono text-xs" />
            </div>
          </div>

          <div class="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)]/60 p-3">
            <div class="text-[11px] font-medium text-[var(--text-secondary)]">可选扩展动作</div>
            <div class="mt-2 grid grid-cols-1 gap-2 sm:grid-cols-3">
              <select v-model="form.customActionType" class="studio-input rounded-lg px-2.5 py-1.5 text-xs">
                <option value="http">HTTP Webhook</option>
                <option value="shortcut">快捷键</option>
                <option value="applescript">AppleScript</option>
                <option value="cli">CLI 命令</option>
                <option value="url">URL Scheme</option>
              </select>
              <input
                v-model="form.customActionValue"
                placeholder="URL / 脚本 / 命令"
                class="studio-input sm:col-span-2 rounded-lg px-2.5 py-1.5 font-mono text-xs"
              />
            </div>
          </div>

          <div class="flex justify-end gap-2 pt-1">
            <button
              type="button"
              class="studio-btn-secondary rounded-xl px-4 py-1.5 text-xs font-medium"
              @click="emit('close')"
            >
              取消
            </button>
            <button
              type="submit"
              data-testid="custom-app-submit"
              class="rounded-xl bg-[var(--accent)] px-4 py-1.5 text-xs font-semibold text-white hover:bg-[var(--accent-hover)] transition"
            >
              {{ editing ? "保存修改" : "添加并启用" }}
            </button>
          </div>
        </form>
      </div>
    </div>
    </Transition>
  </Teleport>
</template>
