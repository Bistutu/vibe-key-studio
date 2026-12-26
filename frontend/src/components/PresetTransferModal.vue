<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import type { KeymapPresetInfo, SaveKeymapPresetRequest } from "../types/studio";
import MacSwitch from "./ui/MacSwitch.vue";

export type PresetModalMode = "save" | "export" | "import";

const props = withDefaults(
  defineProps<{
    open: boolean;
    mode: PresetModalMode;
    editingPreset: KeymapPresetInfo | null;
    layerCount: number;
    exportJson: string;
    exportTitle: string;
    exportFileId: string;
    busy?: boolean;
    errorMessage?: string;
  }>(),
  {
    busy: false,
    errorMessage: "",
  }
);

const emit = defineEmits<{
  close: [];
  save: [req: SaveKeymapPresetRequest];
  import: [rawJson: string, applyNow: boolean];
}>();

const nameInputRef = ref<HTMLInputElement | null>(null);
const importTextareaRef = ref<HTMLTextAreaElement | null>(null);
const fileInputRef = ref<HTMLInputElement | null>(null);

const presetName = ref("");
const presetDesc = ref("");
const importRawJson = ref("");
const importApplyNow = ref(true);
const localError = ref("");
const copied = ref(false);

let copiedTimer: ReturnType<typeof setTimeout> | null = null;
let previouslyFocused: HTMLElement | null = null;

// 按弹窗模式重置表单状态并在打开时聚焦首个控件
async function syncOnOpen() {
  // Step 1: 清理临时校验错误并按模式回填表单初值
  localError.value = "";
  copied.value = false;
  if (props.mode === "save") {
    presetName.value = props.editingPreset?.name ?? "";
    presetDesc.value = props.editingPreset?.description ?? "";
  } else if (props.mode === "import") {
    importRawJson.value = "";
    importApplyNow.value = true;
  }

  // Step 2: 等待弹窗挂载后自动将焦点移入主输入控件
  await nextTick();
  if (props.mode === "save") nameInputRef.value?.focus();
  else if (props.mode === "import") importTextareaRef.value?.focus();
}

watch(
  () => [props.open, props.mode, props.editingPreset?.id] as const,
  ([isOpen]) => {
    if (isOpen) {
      previouslyFocused = document.activeElement as HTMLElement | null;
      syncOnOpen();
    } else if (previouslyFocused) {
      previouslyFocused.focus();
      previouslyFocused = null;
    }
  },
  { immediate: true }
);

// 监听全局 Escape 键以安全关闭当前弹窗
function onGlobalKeydown(ev: KeyboardEvent) {
  if (!props.open || props.busy || ev.defaultPrevented) return;
  if (ev.key === "Escape") {
    ev.preventDefault();
    emit("close");
  }
}

onMounted(() => {
  window.addEventListener("keydown", onGlobalKeydown);
});

onUnmounted(() => {
  window.removeEventListener("keydown", onGlobalKeydown);
  if (copiedTimer) clearTimeout(copiedTimer);
});

// 校验并提交保存自定义键位方案请求
function submitSave() {
  // Step 1: 校验非空名称并向外派发保存或重命名参数
  const trimmedName = presetName.value.trim();
  if (!trimmedName) {
    localError.value = "请输入方案名称";
    return;
  }
  localError.value = "";
  emit("save", {
    id: props.editingPreset?.id,
    name: trimmedName,
    description: presetDesc.value.trim() || undefined,
  });
}

// 校验并提交导入外部键位方案 JSON 请求
function submitImport() {
  const raw = importRawJson.value.trim();
  if (!raw) {
    localError.value = "请粘贴键位方案 JSON 或选择 .json 文件";
    return;
  }
  localError.value = "";
  emit("import", raw, importApplyNow.value);
}

// 触发隐藏文件选择器以读取本地 .json 方案文件
function openFilePicker() {
  fileInputRef.value?.click();
}

// 读取用户选择的本地 .json 文件内容并填充到导入文本框
async function onFileSelected(ev: Event) {
  // Step 1: 读取首个文件并做基本大小防护（<= 256KB）
  const input = ev.target as HTMLInputElement | null;
  const file = input?.files?.[0];
  if (!file) return;
  if (file.size > 262144) {
    localError.value = "所选文件超过 256KB 上限";
    if (input) input.value = "";
    return;
  }

  // Step 2: 异步读取 UTF-8 文本并回填导入框
  try {
    importRawJson.value = await file.text();
    localError.value = "";
  } catch {
    localError.value = "读取文件失败，请重试";
  } finally {
    if (input) input.value = "";
  }
}

// 复制导出 JSON 到系统剪贴板并展示“已复制”短反馈
async function copyExportJson() {
  // Step 1: 优先调用 Clipboard API，受限时回退 execCommand 复制
  try {
    await navigator.clipboard.writeText(props.exportJson);
  } catch {
    const helper = document.createElement("textarea");
    helper.value = props.exportJson;
    helper.style.position = "fixed";
    helper.style.opacity = "0";
    document.body.appendChild(helper);
    helper.select();
    document.execCommand("copy");
    document.body.removeChild(helper);
  }

  // Step 2: 展示 1.8 秒已复制确认状态
  copied.value = true;
  if (copiedTimer) clearTimeout(copiedTimer);
  copiedTimer = setTimeout(() => {
    copied.value = false;
  }, 1800);
}

// 将导出的方案 JSON 打包为本地 .json 文件触发浏览器/WKWebView 下载
function downloadExportJson() {
  // Step 1: 组装安全文件名与 UTF-8 Blob 并触发下载
  const safeSlug = (props.exportFileId || "preset").replace(/[^a-z0-9_-]/gi, "-");
  const blob = new Blob([props.exportJson], { type: "application/json;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = `keymote-preset-${safeSlug}.json`;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  URL.revokeObjectURL(url);
}
</script>

<template>
  <Teleport to="body">
    <Transition name="modal-fade">
      <div
        v-if="open"
        class="fixed inset-0 z-50 flex items-center justify-center p-4"
        style="background: var(--p-scrim);"
        :data-testid="`preset-${mode}-modal`"
        @click.self="!busy && emit('close')"
      >
        <div
          role="dialog"
          aria-modal="true"
          class="modal-panel w-full max-w-[460px] rounded-[14px] bg-[var(--p-elevated)] p-5"
          style="box-shadow: var(--p-dialog-shadow);"
        >
          <!-- Mode 1: Save / Rename Custom Preset -->
          <template v-if="mode === 'save'">
            <div class="mb-4">
              <h3 class="text-[16px] font-semibold tracking-[-0.015em] text-[var(--p-text)]">
                {{ editingPreset ? "编辑自定义方案" : "保存当前键位为方案" }}
              </h3>
              <p class="mt-1 text-[12.5px] text-[var(--p-text-2)]">
                将保存当前全部 {{ layerCount }} 个按键档位的旋钮与按键绑定。
              </p>
            </div>

            <div class="space-y-3">
              <div>
                <label
                  for="preset-name-input"
                  class="mb-1.5 block text-[12.5px] font-medium text-[var(--p-text-2)]"
                >
                  方案名称
                </label>
                <input
                  id="preset-name-input"
                  ref="nameInputRef"
                  v-model="presetName"
                  data-testid="preset-name-input"
                  type="text"
                  maxlength="40"
                  placeholder="例如：我的 Codex 审批流"
                  class="ui-input w-full"
                  @keydown.enter.prevent="submitSave"
                />
              </div>

              <div>
                <label
                  for="preset-desc-input"
                  class="mb-1.5 block text-[12.5px] font-medium text-[var(--p-text-2)]"
                >
                  简短说明（可选）
                </label>
                <input
                  id="preset-desc-input"
                  v-model="presetDesc"
                  data-testid="preset-desc-input"
                  type="text"
                  maxlength="120"
                  placeholder="说明旋钮与 K1/K2/K3 的主要用途"
                  class="ui-input w-full"
                  @keydown.enter.prevent="submitSave"
                />
              </div>

              <div
                v-if="localError || errorMessage"
                data-testid="preset-modal-error"
                class="rounded-[8px] px-3 py-2 text-[12.5px]"
                style="background: var(--p-red-soft); color: var(--p-red);"
              >
                {{ localError || errorMessage }}
              </div>
            </div>

            <div class="mt-5 flex justify-end gap-2">
              <button
                type="button"
                class="ui-btn-secondary"
                :disabled="busy"
                @click="emit('close')"
              >
                取消
              </button>
              <button
                type="button"
                data-testid="preset-save-submit"
                class="ui-btn-primary"
                :disabled="busy"
                @click="submitSave"
              >
                {{ busy ? "保存中..." : "保存当前键位配置" }}
              </button>
            </div>
          </template>

          <!-- Mode 2: Export Preset JSON -->
          <template v-else-if="mode === 'export'">
            <div class="mb-3.5">
              <h3 class="text-[16px] font-semibold tracking-[-0.015em] text-[var(--p-text)]">
                导出键位方案
              </h3>
              <p class="mt-1 truncate text-[12.5px] text-[var(--p-text-2)]">
                {{ exportTitle }} · keymote.keymap-preset/v1
              </p>
            </div>

            <textarea
              readonly
              :value="exportJson"
              data-testid="preset-export-textarea"
              rows="9"
              class="ui-textarea w-full resize-none font-mono text-[11.5px]"
            />

            <div class="mt-4 flex items-center justify-between gap-2">
              <div class="flex items-center gap-2">
                <button
                  type="button"
                  data-testid="preset-export-copy-btn"
                  class="ui-btn-primary"
                  @click="copyExportJson"
                >
                  {{ copied ? "已复制 ✓" : "复制 JSON" }}
                </button>
                <button
                  type="button"
                  data-testid="preset-export-download-btn"
                  class="ui-btn-secondary"
                  @click="downloadExportJson"
                >
                  下载 .json
                </button>
              </div>
              <button
                type="button"
                data-testid="preset-export-close-btn"
                class="ui-btn-ghost"
                @click="emit('close')"
              >
                完成
              </button>
            </div>
          </template>

          <!-- Mode 3: Import Preset JSON -->
          <template v-else>
            <div class="mb-3.5 flex items-start justify-between gap-2">
              <div>
                <h3 class="text-[16px] font-semibold tracking-[-0.015em] text-[var(--p-text)]">
                  导入键位方案
                </h3>
                <p class="mt-1 text-[12.5px] text-[var(--p-text-2)]">
                  粘贴分享的 JSON 或从本地导入 `.json` 文件
                </p>
              </div>
              <input
                ref="fileInputRef"
                type="file"
                accept=".json,application/json"
                class="hidden"
                @change="onFileSelected"
              />
              <button
                type="button"
                data-testid="preset-import-file-btn"
                class="ui-btn-compact shrink-0"
                @click="openFilePicker"
              >
                选择 .json 文件
              </button>
            </div>

            <div class="space-y-3">
              <textarea
                ref="importTextareaRef"
                v-model="importRawJson"
                data-testid="preset-import-textarea"
                rows="7"
                placeholder="粘贴 Keymote 键位预设 JSON（支持 keymote.keymap-preset/v1）..."
                class="ui-textarea w-full resize-none font-mono text-[11.5px]"
              />

              <div class="meso-group">
                <div class="meso-row-compact">
                  <span class="meso-row-title">导入后立即启用</span>
                  <MacSwitch
                    test-id="preset-import-apply-switch"
                    aria-label="导入后立即启用"
                    :model-value="importApplyNow"
                    @update:model-value="importApplyNow = $event"
                  />
                </div>
              </div>

              <div
                v-if="localError || errorMessage"
                data-testid="preset-modal-error"
                class="rounded-[8px] px-3 py-2 text-[12.5px]"
                style="background: var(--p-red-soft); color: var(--p-red);"
              >
                {{ localError || errorMessage }}
              </div>
            </div>

            <div class="mt-4 flex justify-end gap-2">
              <button
                type="button"
                class="ui-btn-secondary"
                :disabled="busy"
                @click="emit('close')"
              >
                取消
              </button>
              <button
                type="button"
                data-testid="preset-import-submit"
                class="ui-btn-primary"
                :disabled="busy"
                @click="submitImport"
              >
                {{ busy ? "导入中..." : "导入方案" }}
              </button>
            </div>
          </template>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
