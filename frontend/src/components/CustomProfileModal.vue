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
  accentColor: "#8b5cf6",
  voiceShortcut: "fn+fn",
  sendShortcut: "return",
  stopShortcut: "escape",
  newChatShortcut: "cmd+n",
  customActionType: "http" as ActionSpecType,
  customActionValue: "http://127.0.0.1:8080/trigger",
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
    form.accentColor = props.editing.accentColor || "#8b5cf6";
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
    form.accentColor = "#8b5cf6";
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
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm"
      data-testid="custom-profile-modal"
      @click.self="emit('close')"
    >
      <div class="w-full max-w-xl rounded-2xl border border-white/12 bg-[#11141d] p-6 shadow-2xl">
        <div class="flex items-start justify-between gap-4 border-b border-white/8 pb-3">
          <div class="min-w-0">
            <h3 class="text-base font-semibold text-zinc-100">
              {{ editing ? `编辑应用配置 · ${editing.name}` : "添加自定义 AI 应用" }}
            </h3>
            <p class="text-xs text-zinc-400">
              无需写代码，配置 Bundle ID、快捷键、AppleScript、CLI 或本地 Webhook 即可接入 AU05
            </p>
          </div>
          <button
            type="button"
            data-testid="custom-profile-close"
            class="shrink-0 whitespace-nowrap rounded-lg px-2.5 py-1 text-xs text-zinc-400 hover:bg-white/5 hover:text-zinc-100"
            @click="emit('close')"
          >
            关闭
          </button>
        </div>

        <!-- Quick Starters -->
        <div v-if="!editing" class="mt-4">
          <div class="text-[11px] font-medium text-zinc-400">快速填充常见应用模板</div>
          <div class="mt-2 flex flex-wrap gap-2">
            <button
              v-for="starter in QUICK_STARTERS"
              :key="starter.name"
              type="button"
              :data-testid="`starter-${starter.name.toLowerCase().replace(/\s+/g, '-')}`"
              class="rounded-lg border border-white/10 bg-zinc-900 px-2.5 py-1 text-xs text-zinc-200 hover:border-indigo-400/50 hover:bg-zinc-800 transition"
              @click="applyStarter(starter)"
            >
              + {{ starter.name }}
            </button>
          </div>
        </div>

        <form class="mt-4 space-y-3.5" @submit.prevent="submit">
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label class="block text-xs font-medium text-zinc-400">应用名称 *</label>
              <input
                v-model="form.name"
                data-testid="custom-app-name"
                required
                placeholder="例如: Qoder / ChatGPT"
                class="mt-1 w-full rounded-xl border border-white/10 bg-zinc-950 px-3 py-2 text-sm text-zinc-100 focus:border-indigo-400 focus:outline-none"
              />
            </div>
            <div>
              <label class="block text-xs font-medium text-zinc-400">主题色 (Accent Color)</label>
              <div class="mt-1 flex items-center gap-2">
                <input
                  v-model="form.accentColor"
                  type="color"
                  class="h-9 w-11 cursor-pointer rounded-lg border border-white/10 bg-zinc-950 p-1"
                />
                <input
                  v-model="form.accentColor"
                  class="w-full rounded-xl border border-white/10 bg-zinc-950 px-3 py-2 font-mono text-xs text-zinc-200 focus:border-indigo-400 focus:outline-none"
                />
              </div>
            </div>
          </div>

          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label class="block text-xs font-medium text-zinc-400">macOS Bundle ID</label>
              <input
                v-model="form.bundleId"
                data-testid="custom-app-bundle-id"
                placeholder="com.example.app"
                class="mt-1 w-full rounded-xl border border-white/10 bg-zinc-950 px-3 py-2 font-mono text-xs text-zinc-100 focus:border-indigo-400 focus:outline-none"
              />
            </div>
            <div>
              <label class="block text-xs font-medium text-zinc-400">进程名 (Process Name)</label>
              <input
                v-model="form.processName"
                data-testid="custom-app-process"
                placeholder="例如: ChatGPT"
                class="mt-1 w-full rounded-xl border border-white/10 bg-zinc-950 px-3 py-2 font-mono text-xs text-zinc-100 focus:border-indigo-400 focus:outline-none"
              />
            </div>
          </div>

          <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <div>
              <label class="block text-[11px] text-zinc-400">语音快捷键</label>
              <input
                v-model="form.voiceShortcut"
                class="mt-1 w-full rounded-lg border border-white/10 bg-zinc-950 px-2.5 py-1.5 font-mono text-xs text-zinc-100"
              />
            </div>
            <div>
              <label class="block text-[11px] text-zinc-400">发送快捷键</label>
              <input
                v-model="form.sendShortcut"
                class="mt-1 w-full rounded-lg border border-white/10 bg-zinc-950 px-2.5 py-1.5 font-mono text-xs text-zinc-100"
              />
            </div>
            <div>
              <label class="block text-[11px] text-zinc-400">停止快捷键</label>
              <input
                v-model="form.stopShortcut"
                class="mt-1 w-full rounded-lg border border-white/10 bg-zinc-950 px-2.5 py-1.5 font-mono text-xs text-zinc-100"
              />
            </div>
            <div>
              <label class="block text-[11px] text-zinc-400">新建会话</label>
              <input
                v-model="form.newChatShortcut"
                class="mt-1 w-full rounded-lg border border-white/10 bg-zinc-950 px-2.5 py-1.5 font-mono text-xs text-zinc-100"
              />
            </div>
          </div>

          <div class="rounded-xl border border-white/8 bg-zinc-950/70 p-3">
            <div class="text-xs font-medium text-zinc-300">可选扩展动作 (Custom Action)</div>
            <div class="mt-2 grid grid-cols-1 gap-2 sm:grid-cols-3">
              <select
                v-model="form.customActionType"
                class="rounded-lg border border-white/10 bg-zinc-900 px-2.5 py-1.5 text-xs text-zinc-100"
              >
                <option value="http">HTTP Webhook</option>
                <option value="shortcut">快捷键组合</option>
                <option value="applescript">AppleScript</option>
                <option value="cli">CLI 命令</option>
                <option value="url">URL Scheme</option>
              </select>
              <input
                v-model="form.customActionValue"
                placeholder="URL / 脚本 / CLI 命令 / 快捷键"
                class="sm:col-span-2 rounded-lg border border-white/10 bg-zinc-900 px-2.5 py-1.5 font-mono text-xs text-zinc-100"
              />
            </div>
          </div>

          <div class="flex justify-end gap-2 pt-2">
            <button
              type="button"
              class="rounded-xl border border-white/10 px-4 py-2 text-xs font-medium text-zinc-300 hover:bg-white/5"
              @click="emit('close')"
            >
              取消
            </button>
            <button
              type="submit"
              data-testid="custom-app-submit"
              class="rounded-xl bg-indigo-500 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-400 transition"
            >
              {{ editing ? "保存修改" : "添加并启用" }}
            </button>
          </div>
        </form>
      </div>
    </div>
  </Teleport>
</template>
