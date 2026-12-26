<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from "vue";
import { formatDeviceStatusPill, formatTriggerKeys } from "../lib/studioHelpers";
import {
  getStatusMeta,
  type AgentStatus,
  type HardwareSettings,
  type LEDMode,
  type PTTConfig,
  type SelfCheckReport,
  type StudioState,
  type ThemeMode,
  type TransportMode,
  type WindowStyle,
} from "../types/studio";
import PermissionGuidePanel from "./PermissionGuidePanel.vue";
import MacSelect, { type MacSelectOption } from "./ui/MacSelect.vue";
import MacSwitch from "./ui/MacSwitch.vue";

export type SettingsSection =
  | "general"
  | "voice"
  | "device"
  | "integrations"
  | "permissions"
  | "data"
  | "about";

const props = defineProps<{
  section: SettingsSection;
  state: StudioState;
  selfCheckReport: SelfCheckReport | null;
  runningSelfCheck: boolean;
}>();

const emit = defineEmits<{
  setTheme: [theme: ThemeMode];
  setWindowStyle: [style: WindowStyle];
  setHideDockOnClose: [hide: boolean];
  setShowHud: [enabled: boolean];
  setReducedMotion: [enabled: boolean];
  setAutoFollow: [enabled: boolean];
  setAutoJumpOnKey: [enabled: boolean];
  updatePtt: [ptt: PTTConfig];
  setTransportMode: [mode: TransportMode];
  updateHardwareSettings: [settings: HardwareSettings];
  reconnectDevice: [];
  safeDisconnect: [];
  setTargetEnabled: [targetId: string, enabled: boolean];
  installHook: [targetId: string];
  uninstallHook: [targetId: string];
  simulateStatus: [targetId: string, status: AgentStatus, detail?: string];
  requestAccessibility: [];
  openSystemSettings: [pane: "accessibility" | "input_monitoring"];
  refreshState: [];
  runSelfCheck: [];
  exportConfig: [];
  importConfig: [rawJson: string];
}>();

/* ---- Appearance Controls ---- */
const themeOptions: { id: ThemeMode; label: string }[] = [
  { id: "system", label: "自动" },
  { id: "light", label: "浅色" },
  { id: "dark", label: "深色" },
];
const themeIndex = computed(() =>
  Math.max(0, themeOptions.findIndex((o) => o.id === props.state.theme))
);

const windowStyleOptions: { id: WindowStyle; label: string }[] = [
  { id: "solid", label: "素白" },
  { id: "glass", label: "玻璃" },
  { id: "translucent", label: "通透" },
];
const currentWindowStyle = computed<WindowStyle>(() => props.state.windowStyle ?? "solid");
const windowStyleIndex = computed(() =>
  Math.max(0, windowStyleOptions.findIndex((o) => o.id === currentWindowStyle.value))
);

/* ---- Voice / PTT Controls ---- */
const pttTriggerOptions: MacSelectOption[] = [
  { value: "right_opt", label: "右 Option（豆包默认）" },
  { value: "fn", label: "Fn / Globe" },
  { value: "right_cmd", label: "右 Command" },
  { value: "left_opt", label: "左 Option" },
  { value: "custom", label: "自定义按键..." },
];
const maxHoldOptions: MacSelectOption[] = [
  { value: 30, label: "30 秒" },
  { value: 60, label: "60 秒" },
  { value: 120, label: "120 秒" },
];
const pttPreset = ref("right_opt");
const pttCustomKey = ref("");

watch(
  () => props.state.ptt,
  (ptt) => {
    const joined = (ptt.triggerKeys ?? ["right_opt"]).join("+");
    if (["right_opt", "fn", "right_cmd", "left_opt"].includes(joined)) {
      pttPreset.value = joined;
      pttCustomKey.value = "";
    } else {
      pttPreset.value = "custom";
      pttCustomKey.value = joined;
    }
  },
  { immediate: true, deep: true }
);

// 提交豆包按住说话配置的增量补丁
function patchPtt(patch: Partial<PTTConfig>) {
  emit("updatePtt", { ...props.state.ptt, ...patch });
}

// 切换豆包语音热键预设，非自定义选项立即生效
function onPttPresetChange(val: string | number) {
  const s = String(val);
  pttPreset.value = s;
  if (s !== "custom") {
    patchPtt({ enabled: true, triggerKeys: [s] });
  }
}

// 保存用户手动输入的自定义语音组合热键
function saveCustomPttKey() {
  const keys = pttCustomKey.value
    .split("+")
    .map((k) => k.trim().toLowerCase())
    .filter(Boolean);
  patchPtt({ enabled: true, triggerKeys: keys.length > 0 ? keys : ["right_opt"] });
}

/* ---- Device Hardware Settings ---- */
const transportOptions: { id: TransportMode; label: string; desc: string }[] = [
  { id: "auto", label: "自动识别", desc: "优先连接实体 AU05 接收器，未插入时保持安全待机" },
  { id: "hardware", label: "仅实体硬件", desc: "严格使用 2.4GHz USB 接收器通信" },
  { id: "virtual", label: "虚拟模拟器", desc: "无硬件时用于调试键位映射与 Hook 状态流" },
];

const standbyOptions: MacSelectOption[] = [
  { value: 60, label: "1 分钟" },
  { value: 300, label: "5 分钟" },
  { value: 600, label: "10 分钟" },
  { value: 1800, label: "30 分钟" },
];
const sleepOptions: MacSelectOption[] = [
  { value: 900, label: "15 分钟" },
  { value: 1800, label: "30 分钟" },
  { value: 3600, label: "1 小时" },
  { value: 7200, label: "2 小时" },
];
const micNrOptions: MacSelectOption[] = [
  { value: 0, label: "关闭" },
  { value: 1, label: "轻度降噪" },
  { value: 2, label: "标准降噪" },
];
const ledModeOptions: MacSelectOption[] = [
  { value: "working", label: "工作时亮起" },
  { value: "always_on", label: "常亮" },
  { value: "always_off", label: "始终关闭" },
];
const longPressOptions: MacSelectOption[] = [
  { value: 300, label: "300ms · 灵敏" },
  { value: 450, label: "450ms · 标准" },
  { value: 650, label: "650ms · 防误触" },
  { value: 800, label: "800ms · 长按" },
];
const doublePressOptions: MacSelectOption[] = [
  { value: 200, label: "200ms · 紧凑" },
  { value: 260, label: "260ms · 标准" },
  { value: 340, label: "340ms · 宽松" },
  { value: 420, label: "420ms · 舒缓" },
];
const scrollStepOptions: MacSelectOption[] = [
  { value: 1, label: "1 行 · 微调" },
  { value: 3, label: "3 行 · 标准" },
  { value: 5, label: "5 行 · 快速" },
  { value: 8, label: "8 行 · 极速" },
];

const hwForm = reactive<HardwareSettings>({
  standbySec: 300,
  sleepSec: 3600,
  micNoiseReduction: 1,
  ledMode: "working",
  ledBrightness: 75,
  longPressMs: 450,
  doublePressMs: 260,
  scrollStep: 3,
  naturalScroll: false,
});

watch(
  () => props.state.device.settings,
  (s) => {
    hwForm.standbySec = s.standbySec;
    hwForm.sleepSec = s.sleepSec;
    hwForm.micNoiseReduction = s.micNoiseReduction;
    hwForm.ledMode = s.ledMode;
    hwForm.ledBrightness = s.ledBrightness;
    hwForm.longPressMs = s.longPressMs && s.longPressMs > 0 ? s.longPressMs : 450;
    hwForm.doublePressMs = s.doublePressMs && s.doublePressMs > 0 ? s.doublePressMs : 260;
    hwForm.scrollStep = s.scrollStep && s.scrollStep > 0 ? s.scrollStep : 3;
    hwForm.naturalScroll = Boolean(s.naturalScroll);
  },
  { immediate: true, deep: true }
);

// 组装当前硬件与手势表单的完整参数载荷（用于显式点击“应用参数”）
function buildHardwarePayload(): HardwareSettings {
  // Step 1: 规范数值字段并合并硬件 EEPROM 参数与手势手感参数
  return {
    standbySec: Number(hwForm.standbySec),
    sleepSec: Number(hwForm.sleepSec),
    micNoiseReduction: Number(hwForm.micNoiseReduction),
    ledMode: hwForm.ledMode as LEDMode,
    ledBrightness: Number(hwForm.ledBrightness),
    longPressMs: Number(hwForm.longPressMs ?? 450),
    doublePressMs: Number(hwForm.doublePressMs ?? 260),
    scrollStep: Number(hwForm.scrollStep ?? 3),
    naturalScroll: Boolean(hwForm.naturalScroll),
  };
}

// 显式提交硬件 EEPROM 与手感参数到 AU05 设备
function applyHardwareSettings() {
  emit("updateHardwareSettings", buildHardwarePayload());
}

// 仅即时保存手势与滚轮手感，严格保留已持久化硬件 EEPROM 参数以避免误提交未应用修改
function updateGestureFeel(patch: Partial<HardwareSettings>) {
  // Step 1: 同步本地手感字段状态
  Object.assign(hwForm, patch);

  // Step 2: 基于服务端已持久化的硬件参数拼接新手感值，避免触发多余 HID 写入
  const persisted = props.state.device.settings;
  emit("updateHardwareSettings", {
    standbySec: Number(persisted.standbySec),
    sleepSec: Number(persisted.sleepSec),
    micNoiseReduction: Number(persisted.micNoiseReduction),
    ledMode: persisted.ledMode as LEDMode,
    ledBrightness: Number(persisted.ledBrightness),
    longPressMs: Number(hwForm.longPressMs ?? 450),
    doublePressMs: Number(hwForm.doublePressMs ?? 260),
    scrollStep: Number(hwForm.scrollStep ?? 3),
    naturalScroll: Boolean(hwForm.naturalScroll),
  });
}

const deviceStatusSummary = computed(() => {
  const base = formatDeviceStatusPill(props.state.device);
  const mv = props.state.device.batteryVoltageMv;
  if (mv && mv > 0 && props.state.device.connected) {
    return `${base} (${(mv / 1000).toFixed(2)}V)`;
  }
  return base;
});

const brightnessTrackBg = computed(
  () =>
    `linear-gradient(to right, var(--p-accent) 0%, var(--p-accent) ${hwForm.ledBrightness}%, var(--p-field-hover) ${hwForm.ledBrightness}%, var(--p-field-hover) 100%)`
);

/* ---- Integrations / Status Simulator / Copy Morph ---- */
const simTargetId = ref(props.state.activeTargetId || "antigravity");
watch(
  () => props.state.activeTargetId,
  (id) => {
    if (id) simTargetId.value = id;
  }
);

const simTargetOptions = computed<MacSelectOption[]>(() =>
  props.state.targets.map((t) => ({ value: t.id, label: t.name }))
);

const simStatuses: { status: AgentStatus; label: string; detail: string }[] = [
  { status: "running", label: "运行中", detail: "模拟：Agent 正在生成代码" },
  { status: "waiting_approval", label: "等待审批", detail: "模拟：等待批准命令执行" },
  { status: "done", label: "已完成", detail: "模拟：任务已完成" },
  { status: "idle", label: "空闲", detail: "模拟：空闲待命" },
  { status: "error", label: "异常", detail: "模拟：运行出现错误" },
];

const webhookCopied = ref(false);
const exportCopied = ref(false);
let webhookTimer: ReturnType<typeof setTimeout> | null = null;
let exportTimer: ReturnType<typeof setTimeout> | null = null;

// 复制正确的 /v1/hook/ Webhook 调试 curl 示例到剪贴板
async function copyWebhook() {
  // Step 1: 构造指向 /v1/hook/antigravity 的示例命令并写入剪贴板
  const curl = `curl -X POST ${props.state.hookServerUrl}/v1/hook/antigravity -H 'Content-Type: application/json' -d '{"event":"PreToolUse","detail":"等待批准"}'`;
  try {
    await navigator.clipboard.writeText(curl);
  } catch {
    // 无头浏览器环境可能限制剪贴板访问
  }

  // Step 2: 触发图标态过渡并在 1.8 秒后恢复按钮标签
  webhookCopied.value = true;
  if (webhookTimer) clearTimeout(webhookTimer);
  webhookTimer = setTimeout(() => {
    webhookCopied.value = false;
  }, 1800);
}

/* ---- Data Export / Import ---- */
const configJsonText = ref("");

// 触发配置导出并展示短暂已导出反馈
function onExportClick() {
  emit("exportConfig");
  exportCopied.value = true;
  if (exportTimer) clearTimeout(exportTimer);
  exportTimer = setTimeout(() => {
    exportCopied.value = false;
  }, 1800);
}

// 校验文本框非空后提交 JSON 配置导入
function onImportClick() {
  if (!configJsonText.value.trim()) return;
  emit("importConfig", configJsonText.value.trim());
}

defineExpose({
  // 回填后端导出的 JSON 字符串到配置文本框
  setExportedJson(raw: string) {
    configJsonText.value = raw;
  },
});

onUnmounted(() => {
  if (webhookTimer) clearTimeout(webhookTimer);
  if (exportTimer) clearTimeout(exportTimer);
});
</script>

<template>
  <div class="h-full overflow-y-auto overscroll-contain px-6 py-5" data-testid="settings-view">
    <div class="meso-content-container space-y-6">
      <!-- 1. 通用 (Pixel-Fidelity Meso Settings Layout) -->
      <template v-if="section === 'general'">
        <section>
          <div class="meso-section-title">通用</div>
          <div class="meso-group">
            <div class="meso-row">
              <div>
                <div class="meso-row-title">关闭时隐藏程序坞图标</div>
                <div class="meso-row-sub">关闭窗口后仅保留顶部菜单栏常驻，保持桌面清爽</div>
              </div>
              <MacSwitch
                test-id="settings-hide-dock-switch"
                aria-label="关闭时隐藏程序坞图标"
                :model-value="Boolean(state.hideDockOnClose)"
                @update:model-value="emit('setHideDockOnClose', $event)"
              />
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">切层浮层提示</div>
                <div class="meso-row-sub">切换按键层或锁定目标应用时在系统通知栏轻提示</div>
              </div>
              <MacSwitch
                test-id="settings-hud-switch"
                aria-label="切层浮层提示"
                :model-value="state.showHud"
                @update:model-value="emit('setShowHud', $event)"
              />
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">自动跟随前景 AI 应用</div>
                <div class="meso-row-sub">根据当前最前方的 AI 应用自动切换 AU05 按键路由</div>
              </div>
              <MacSwitch
                test-id="settings-autofollow-switch"
                aria-label="自动跟随前景 AI 应用"
                :model-value="state.routingMode === 'auto_follow'"
                @update:model-value="emit('setAutoFollow', $event)"
              />
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">按键时自动跳转到目标 AI 应用</div>
                <div class="meso-row-sub">
                  关闭时为「全局前景模式」：语音与滚动直接在当前窗口生效，仅旋钮短按显式切到 AI 应用
                </div>
              </div>
              <MacSwitch
                test-id="settings-auto-jump-switch"
                aria-label="按键时自动跳转到目标 AI 应用"
                :model-value="Boolean(state.autoJumpOnKey)"
                @update:model-value="emit('setAutoJumpOnKey', $event)"
              />
            </div>
          </div>
        </section>

        <section>
          <div class="meso-section-title">外观</div>
          <div class="meso-group">
            <div class="meso-row">
              <div>
                <div class="meso-row-title">模式</div>
                <div class="meso-row-sub">选择浅色、深色或跟随系统外观</div>
              </div>
              <div
                class="seg-track h-[28px] w-[168px] shrink-0"
                style="--seg-count: 3;"
                :style="{ '--seg-index': themeIndex }"
                role="radiogroup"
                aria-label="外观模式"
              >
                <span class="seg-thumb" aria-hidden="true" />
                <button
                  v-for="opt in themeOptions"
                  :key="opt.id"
                  type="button"
                  :data-testid="`theme-${opt.id}`"
                  class="seg-btn"
                  :class="state.theme === opt.id ? 'is-active' : ''"
                  @click="emit('setTheme', opt.id)"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">窗口样式</div>
                <div class="meso-row-sub">选择窗口背景的原生材质通透效果</div>
              </div>
              <div
                class="seg-track h-[28px] w-[168px] shrink-0"
                style="--seg-count: 3;"
                :style="{ '--seg-index': windowStyleIndex }"
                role="radiogroup"
                aria-label="窗口样式"
              >
                <span class="seg-thumb" aria-hidden="true" />
                <button
                  v-for="opt in windowStyleOptions"
                  :key="opt.id"
                  type="button"
                  :data-testid="`window-style-${opt.id}`"
                  class="seg-btn"
                  :class="currentWindowStyle === opt.id ? 'is-active' : ''"
                  @click="emit('setWindowStyle', opt.id)"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">减少动效</div>
                <div class="meso-row-sub">停用过渡与脉冲动画，同步尊重系统“减弱动态效果”</div>
              </div>
              <MacSwitch
                test-id="settings-reduced-motion-switch"
                aria-label="减少动效"
                :model-value="state.reducedMotion"
                @update:model-value="emit('setReducedMotion', $event)"
              />
            </div>
          </div>
        </section>
      </template>

      <!-- 2. 语音输入 -->
      <template v-else-if="section === 'voice'">
        <section>
          <div class="meso-section-title">豆包按住说话 (Push-to-Talk)</div>
          <div class="meso-group">
            <div class="meso-row">
              <div>
                <div class="meso-row-title">启用按住说话</div>
                <div class="meso-row-sub">按住 AU05 语音键持续录音，松开即自动结束并上屏</div>
              </div>
              <MacSwitch
                test-id="settings-ptt-enabled"
                aria-label="启用按住说话"
                :model-value="state.ptt.enabled"
                @update:model-value="patchPtt({ enabled: $event })"
              />
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">豆包语音触发热键</div>
                <div class="meso-row-sub">当前热键：{{ formatTriggerKeys(state.ptt.triggerKeys) }}</div>
              </div>
              <MacSelect
                test-id="settings-ptt-trigger"
                aria-label="豆包语音触发热键"
                :model-value="pttPreset"
                :options="pttTriggerOptions"
                @update:model-value="onPttPresetChange"
              />
            </div>

            <div v-if="pttPreset === 'custom'" class="meso-row">
              <div>
                <div class="meso-row-title">自定义热键</div>
                <div class="meso-row-sub">多个键用 + 分隔，例如 right_opt</div>
              </div>
              <div class="flex items-center gap-1.5">
                <input
                  v-model="pttCustomKey"
                  class="ui-input w-[140px] font-mono text-[11.5px]"
                  @keydown.enter.prevent="saveCustomPttKey"
                />
                <button type="button" class="ui-btn-secondary" @click="saveCustomPttKey">保存</button>
              </div>
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">说话前自动聚焦输入框</div>
                <div class="meso-row-sub">通过 3 层渐进焦点探测自动定位 AI 对话输入框</div>
              </div>
              <MacSwitch
                test-id="settings-ptt-focus"
                aria-label="说话前自动聚焦输入框"
                :model-value="state.ptt.autoFocusInput"
                @update:model-value="patchPtt({ autoFocusInput: $event })"
              />
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">松开自动回车发送</div>
                <div class="meso-row-sub">语音文字上屏后延迟自动提交到当前对话</div>
              </div>
              <MacSwitch
                test-id="settings-ptt-autosend"
                aria-label="松开自动回车发送"
                :model-value="state.ptt.autoSendOnRelease"
                @update:model-value="patchPtt({ autoSendOnRelease: $event })"
              />
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">自动切换到豆包输入法</div>
                <div class="meso-row-sub">输入源 ID：{{ state.ptt.inputSourceId || "自动匹配豆包" }}</div>
              </div>
              <MacSwitch
                test-id="settings-ptt-ime"
                aria-label="自动切换到豆包输入法"
                :model-value="state.ptt.switchInputSource"
                @update:model-value="patchPtt({ switchInputSource: $event })"
              />
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">单次最长录音保护</div>
                <div class="meso-row-sub">防止意外卡键导致无限持续按住热键</div>
              </div>
              <MacSelect
                aria-label="单次最长录音保护"
                :model-value="state.ptt.maxHoldSec"
                :options="maxHoldOptions"
                @update:model-value="patchPtt({ maxHoldSec: Number($event) })"
              />
            </div>
          </div>
        </section>
      </template>

      <!-- 3. 设备 -->
      <template v-else-if="section === 'device'">
        <section>
          <div class="meso-section-title">AU05 连接状态</div>
          <div class="meso-group">
            <div class="meso-row">
              <div>
                <div class="meso-row-title">{{ state.device.product }}</div>
                <div class="meso-row-sub tabular-nums">
                  {{ deviceStatusSummary }} · 固件 {{ state.device.firmwareVersion }} · SN {{ state.device.serialNumber }}
                </div>
              </div>
              <div class="flex shrink-0 items-center gap-1.5">
                <button
                  type="button"
                  data-testid="device-reconnect-btn"
                  class="ui-btn-secondary"
                  @click="emit('reconnectDevice')"
                >
                  重新连接
                </button>
                <button
                  type="button"
                  data-testid="device-disconnect-btn"
                  class="ui-btn-ghost"
                  @click="emit('safeDisconnect')"
                >
                  安全断开
                </button>
              </div>
            </div>

            <div class="meso-row-compact">
              <div>
                <div class="meso-row-title">WorkBuddy 离线按键防弹窗</div>
                <div class="meso-row-sub">
                  {{
                    state.device.interface2Seized
                      ? "已接管 AU05 标准 HID 接口，唤醒时不再弹出 WorkBuddy"
                      : "授予「输入监控」权限后可自动拦截离线快捷键弹窗"
                  }}
                </div>
              </div>
              <span
                class="status-pill shrink-0"
                :class="state.device.interface2Seized ? 'status-pill-done' : 'status-pill-todo'"
              >
                {{ state.device.interface2Seized ? "已启用" : "未接管" }}
              </span>
            </div>
          </div>
        </section>

        <section>
          <div class="meso-section-title">连接方式</div>
          <div class="meso-group">
            <button
              v-for="opt in transportOptions"
              :key="opt.id"
              type="button"
              :data-testid="`transport-${opt.id}`"
              class="meso-row w-full text-left hover:bg-[var(--p-hover)] cursor-pointer"
              @click="emit('setTransportMode', opt.id)"
            >
              <div>
                <div class="meso-row-title">{{ opt.label }}</div>
                <div class="meso-row-sub">{{ opt.desc }}</div>
              </div>
              <span
                class="flex h-4 w-4 shrink-0 items-center justify-center rounded-full"
                :style="{
                  border:
                    state.device.transportMode === opt.id
                      ? '5px solid var(--p-accent)'
                      : '1.5px solid var(--p-text-3)',
                }"
              />
            </button>
          </div>
        </section>

        <section>
          <div class="meso-section-title">手势与滚轮手感</div>
          <div class="meso-group" data-testid="settings-gesture-feel-card">
            <div class="meso-row">
              <div>
                <div class="meso-row-title">长按判定时长</div>
                <div class="meso-row-sub">实时生效，调节按键与旋钮触发长按的按住时间</div>
              </div>
              <MacSelect
                test-id="hw-long-press-select"
                aria-label="长按判定时长"
                :model-value="hwForm.longPressMs ?? 450"
                :options="longPressOptions"
                @update:model-value="updateGestureFeel({ longPressMs: Number($event) })"
              />
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">双击判定窗口</div>
                <div class="meso-row-sub">仅对配置了双击动作的按键/旋钮生效，其余按键保持零延迟</div>
              </div>
              <MacSelect
                test-id="hw-double-press-select"
                aria-label="双击判定窗口"
                :model-value="hwForm.doublePressMs ?? 260"
                :options="doublePressOptions"
                @update:model-value="updateGestureFeel({ doublePressMs: Number($event) })"
              />
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">旋钮滚动步长</div>
                <div class="meso-row-sub">每次顺/逆时针旋转一格滚动的行数</div>
              </div>
              <MacSelect
                test-id="hw-scroll-step-select"
                aria-label="旋钮滚动步长"
                :model-value="hwForm.scrollStep ?? 3"
                :options="scrollStepOptions"
                @update:model-value="updateGestureFeel({ scrollStep: Number($event) })"
              />
            </div>

            <div class="meso-row">
              <div>
                <div class="meso-row-title">反向滚动方向</div>
                <div class="meso-row-sub">反转旋钮顺时针 / 逆时针的上下滚动方向</div>
              </div>
              <MacSwitch
                test-id="hw-natural-scroll-switch"
                aria-label="反向滚动方向"
                :model-value="Boolean(hwForm.naturalScroll)"
                @update:model-value="updateGestureFeel({ naturalScroll: $event })"
              />
            </div>
          </div>
        </section>

        <section>
          <div class="mb-2 flex items-center justify-between">
            <div class="meso-section-title mb-0">硬件参数</div>
            <button
              type="button"
              data-testid="hw-save-btn"
              class="ui-btn-primary"
              @click="applyHardwareSettings"
            >
              应用参数
            </button>
          </div>
          <div class="meso-group">
            <div class="meso-row">
              <div class="meso-row-title">待机时间</div>
              <MacSelect
                test-id="hw-standby-select"
                aria-label="待机时间"
                :model-value="hwForm.standbySec"
                :options="standbyOptions"
                @update:model-value="hwForm.standbySec = Number($event)"
              />
            </div>

            <div class="meso-row">
              <div class="meso-row-title">深度休眠时间</div>
              <MacSelect
                test-id="hw-sleep-select"
                aria-label="深度休眠时间"
                :model-value="hwForm.sleepSec"
                :options="sleepOptions"
                @update:model-value="hwForm.sleepSec = Number($event)"
              />
            </div>

            <div class="meso-row">
              <div class="meso-row-title">麦克风降噪</div>
              <MacSelect
                test-id="hw-mic-nr-select"
                aria-label="麦克风降噪"
                :model-value="hwForm.micNoiseReduction"
                :options="micNrOptions"
                @update:model-value="hwForm.micNoiseReduction = Number($event)"
              />
            </div>

            <div class="meso-row">
              <div class="meso-row-title">指示灯策略</div>
              <MacSelect
                test-id="hw-led-mode-select"
                aria-label="指示灯策略"
                :model-value="hwForm.ledMode"
                :options="ledModeOptions"
                @update:model-value="hwForm.ledMode = String($event) as LEDMode"
              />
            </div>

            <div class="meso-row">
              <div class="shrink-0">
                <div class="meso-row-title">指示灯亮度</div>
                <div class="meso-row-sub tabular-nums">{{ hwForm.ledBrightness }}%</div>
              </div>
              <div class="w-[180px] shrink-0">
                <input
                  v-model.number="hwForm.ledBrightness"
                  data-testid="hw-brightness-range"
                  aria-label="指示灯亮度"
                  type="range"
                  min="0"
                  max="100"
                  class="ui-range"
                  :style="{ background: brightnessTrackBg }"
                />
              </div>
            </div>
          </div>
        </section>
      </template>

      <!-- 4. AI 集成 -->
      <template v-else-if="section === 'integrations'">
        <section>
          <div class="mb-2 flex items-center justify-between">
            <div class="meso-section-title mb-0">生效的 AI 应用</div>
            <span class="text-[11.5px] text-[var(--p-text-3)] tabular-nums">
              已启用 {{ state.targets.filter((t) => t.enabled !== false).length }} / {{ state.targets.length }}
            </span>
          </div>
          <div class="meso-group" data-testid="settings-enabled-targets-card">
            <div
              v-for="target in state.targets"
              :key="target.id"
              class="meso-row-compact"
              :class="target.enabled === false ? 'opacity-60' : ''"
            >
              <div class="flex min-w-0 items-center gap-2.5">
                <span
                  class="flex h-6 w-6 shrink-0 items-center justify-center rounded-[6px] text-[11px] font-semibold text-white"
                  :style="{ backgroundColor: target.accentColor }"
                >
                  {{ target.name.slice(0, 1).toUpperCase() }}
                </span>
                <span class="truncate text-[13px] font-medium text-[var(--p-text)]">
                  {{ target.name }}
                </span>
                <span :class="getStatusMeta(target.status).badgeClass">
                  <span class="h-1.5 w-1.5 rounded-full" :class="getStatusMeta(target.status).dotClass" />
                  {{ getStatusMeta(target.status).label }}
                </span>
              </div>
              <MacSwitch
                :test-id="`settings-target-enabled-${target.id}`"
                :aria-label="`在 ${target.name} 中生效`"
                :model-value="target.enabled !== false"
                @update:model-value="emit('setTargetEnabled', target.id, $event)"
              />
            </div>
          </div>
        </section>

        <section>
          <div class="mb-2 flex items-center justify-between">
            <div class="meso-section-title mb-0">实时状态同步 (Hooks)</div>
            <span
              class="status-pill"
              :class="state.hookServerRunning ? 'status-pill-done' : 'status-pill-todo'"
            >
              <span
                class="h-1.5 w-1.5 rounded-full"
                :class="state.hookServerRunning ? 'status-dot-done' : 'status-dot-todo'"
              />
              {{ state.hookServerRunning ? "本地监听中" : "未启动" }}
            </span>
          </div>
          <div class="meso-group">
            <div
              v-for="hook in state.hooks"
              :key="hook.targetId"
              :data-testid="`hook-row-${hook.targetId}`"
              class="meso-row"
            >
              <div class="min-w-0">
                <div class="meso-row-title">{{ hook.name }}</div>
                <div class="meso-row-sub truncate" :title="hook.configPath">
                  {{ hook.configPath }} · {{ hook.note }}
                </div>
              </div>
              <MacSwitch
                :test-id="`hook-toggle-${hook.targetId}`"
                :aria-label="`开关 ${hook.name} 状态 Hook`"
                :disabled="!hook.supported"
                :model-value="hook.installed"
                @update:model-value="
                  $event ? emit('installHook', hook.targetId) : emit('uninstallHook', hook.targetId)
                "
              />
            </div>
          </div>
        </section>

        <section>
          <div class="meso-section-title">Webhook 端点</div>
          <div class="meso-group">
            <div class="meso-row">
              <div class="min-w-0">
                <div class="meso-row-title font-mono text-[12px]">{{ state.hookServerUrl }}/v1/hook/&lt;target&gt;</div>
                <div class="meso-row-sub">支持外部 CLI 或自定义脚本直接推送 Agent 状态</div>
              </div>
              <button
                type="button"
                data-testid="copy-webhook-btn"
                class="ui-btn-secondary shrink-0"
                @click="copyWebhook"
              >
                <Transition name="icon-morph" mode="out-in">
                  <svg v-if="webhookCopied" key="ok" width="12" height="12" viewBox="0 0 12 12" fill="none" style="color: var(--p-green);">
                    <path d="M2.4 6.2L4.9 8.7L9.6 3.5" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                  <svg v-else key="cp" width="12" height="12" viewBox="0 0 14 14" fill="none">
                    <rect x="4.5" y="4.5" width="7" height="7" rx="1.5" stroke="currentColor" stroke-width="1.2" />
                    <path d="M9.5 4.5V3a1 1 0 00-1-1H3a1 1 0 00-1 1v5.5a1 1 0 001 1h1.5" stroke="currentColor" stroke-width="1.2" />
                  </svg>
                </Transition>
                <span>{{ webhookCopied ? "已复制" : "复制示例" }}</span>
              </button>
            </div>
          </div>
        </section>

        <section>
          <div class="meso-section-title">状态演练</div>
          <div class="meso-group">
            <div class="meso-row">
              <div class="meso-row-title">模拟目标</div>
              <MacSelect
                test-id="sim-target-select"
                aria-label="状态模拟目标"
                :model-value="simTargetId"
                :options="simTargetOptions"
                @update:model-value="simTargetId = String($event)"
              />
            </div>
            <div class="meso-row flex-wrap">
              <div class="meso-row-title">触发状态</div>
              <div class="flex flex-wrap gap-1.5">
                <button
                  v-for="item in simStatuses"
                  :key="item.status"
                  type="button"
                  :data-testid="`sim-status-${item.status}`"
                  class="ui-btn-compact"
                  @click="emit('simulateStatus', simTargetId, item.status, item.detail)"
                >
                  {{ item.label }}
                </button>
              </div>
            </div>
          </div>
        </section>
      </template>

      <!-- 5. 权限与自检 -->
      <template v-else-if="section === 'permissions'">
        <section>
          <div class="meso-section-title">交互式权限引导</div>
          <PermissionGuidePanel
            :state="state"
            :active="section === 'permissions'"
            @request-accessibility="emit('requestAccessibility')"
            @open-system-settings="emit('openSystemSettings', $event)"
            @refresh-state="emit('refreshState')"
          />
        </section>

        <section>
          <div class="meso-section-title">macOS 系统权限状态</div>
          <div class="meso-group">
            <div class="meso-row">
              <div class="min-w-0">
                <div class="flex items-center gap-2">
                  <span class="meso-row-title">辅助功能</span>
                  <span
                    class="status-pill"
                    :class="state.permissions.accessibility ? 'status-pill-done' : 'status-pill-waiting'"
                  >
                    {{ state.permissions.accessibility ? "已授权" : "需要授权" }}
                  </span>
                </div>
                <div class="meso-row-sub">用于发送快捷键、豆包右 Option 语音触发与输入框聚焦</div>
              </div>
              <div class="flex shrink-0 items-center gap-1.5">
                <button
                  v-if="!state.permissions.accessibility"
                  type="button"
                  data-testid="request-accessibility-btn"
                  class="ui-btn-primary"
                  @click="emit('requestAccessibility')"
                >
                  请求授权
                </button>
                <button
                  type="button"
                  data-testid="open-accessibility-settings-btn"
                  class="ui-btn-secondary"
                  @click="emit('openSystemSettings', 'accessibility')"
                >
                  打开系统设置
                </button>
              </div>
            </div>

            <div class="meso-row">
              <div class="min-w-0">
                <div class="flex items-center gap-2">
                  <span class="meso-row-title">输入监控</span>
                  <span
                    class="status-pill"
                    :class="state.permissions.inputMonitoring ? 'status-pill-done' : 'status-pill-todo'"
                  >
                    {{ state.permissions.inputMonitoring ? "已授权" : "按需授权" }}
                  </span>
                </div>
                <div class="meso-row-sub">直连实体 AU05 USB 接收器时用于读取原生 HID 按键事件</div>
              </div>
              <button
                type="button"
                data-testid="open-input-monitoring-settings-btn"
                class="ui-btn-secondary shrink-0"
                @click="emit('openSystemSettings', 'input_monitoring')"
              >
                打开系统设置
              </button>
            </div>
          </div>
        </section>

        <section>
          <div class="mb-2 flex items-center justify-between">
            <div class="meso-section-title mb-0">系统一键自检</div>
            <button
              type="button"
              data-testid="run-selfcheck-btn"
              :disabled="runningSelfCheck"
              class="ui-btn-primary"
              @click="emit('runSelfCheck')"
            >
              {{ runningSelfCheck ? "检测中..." : "立即自检" }}
            </button>
          </div>

          <div v-if="selfCheckReport" data-testid="selfcheck-report" class="meso-group">
            <div class="meso-row-compact">
              <div class="text-[12px] text-[var(--p-text-2)]">前景 / 进程探测延迟</div>
              <div class="font-mono text-[11.5px] text-[var(--p-text)] tabular-nums">
                {{ selfCheckReport.frontmostLatencyUs }} µs / {{ selfCheckReport.runningLatencyUs }} µs
              </div>
            </div>
            <div
              v-for="item in selfCheckReport.items"
              :key="item.id"
              class="meso-row-compact"
            >
              <div class="min-w-0">
                <div class="text-[12.5px] font-medium text-[var(--p-text)]">{{ item.label }}</div>
                <div class="text-[11px] text-[var(--p-text-2)]">{{ item.detail }}</div>
              </div>
              <span
                class="status-pill shrink-0"
                :class="
                  item.status === 'pass'
                    ? 'status-pill-done'
                    : item.status === 'warn'
                      ? 'status-pill-waiting'
                      : 'status-pill-blocked'
                "
              >
                {{ item.status === "pass" ? "正常" : item.status === "warn" ? "提醒" : "异常" }}
              </span>
            </div>
          </div>

          <div v-else class="meso-group px-4 py-6 text-center text-[12px] text-[var(--p-text-2)]">
            点击“立即自检”核验辅助功能、豆包输入法、本地 Hook 与 AU05 硬件链路
          </div>
        </section>
      </template>

      <!-- 6. 数据 -->
      <template v-else-if="section === 'data'">
        <section>
          <div class="meso-section-title">配置导出与导入</div>
          <div class="meso-group">
            <div class="meso-row">
              <div>
                <div class="meso-row-title">便携 JSON 备份</div>
                <div class="meso-row-sub">包含全部 3 层按键映射、豆包 PTT 设置及自定义 AI 应用</div>
              </div>
              <div class="flex shrink-0 items-center gap-1.5">
                <button
                  type="button"
                  data-testid="export-config-btn"
                  class="ui-btn-secondary"
                  @click="onExportClick"
                >
                  <Transition name="icon-morph" mode="out-in">
                    <svg v-if="exportCopied" key="ok" width="12" height="12" viewBox="0 0 12 12" fill="none" style="color: var(--p-green);">
                      <path d="M2.4 6.2L4.9 8.7L9.6 3.5" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" />
                    </svg>
                    <svg v-else key="ex" width="12" height="12" viewBox="0 0 14 14" fill="none">
                      <path d="M7 2.5v6.5M4.5 5L7 2.5 9.5 5M2.5 9.5v1.5a1 1 0 001 1h7a1 1 0 001-1V9.5" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round" />
                    </svg>
                  </Transition>
                  <span>{{ exportCopied ? "已导出" : "导出 JSON" }}</span>
                </button>
                <button
                  type="button"
                  data-testid="import-config-btn"
                  :disabled="!configJsonText.trim()"
                  class="ui-btn-primary"
                  @click="onImportClick"
                >
                  导入并应用
                </button>
              </div>
            </div>
            <div class="px-4 pb-3.5">
              <textarea
                v-model="configJsonText"
                data-testid="config-json-textarea"
                rows="8"
                placeholder="点击「导出 JSON」生成当前配置，或粘贴备份 JSON 后点击「导入并应用」..."
                class="ui-textarea w-full font-mono"
              />
            </div>
          </div>
        </section>
      </template>

      <!-- 7. 关于 -->
      <template v-else-if="section === 'about'">
        <section class="flex flex-col items-center pt-4 text-center">
          <div
            class="flex h-14 w-14 items-center justify-center rounded-[14px]"
            style="background: var(--p-card); box-shadow: var(--p-bento-shadow);"
          >
            <svg width="24" height="36" viewBox="0 0 24 36" fill="none" aria-hidden="true">
              <rect x="4" y="1.5" width="16" height="33" rx="5" stroke="var(--p-text)" stroke-width="1.6" />
              <circle cx="12" cy="12" r="4.2" stroke="var(--p-text)" stroke-width="1.5" />
              <rect x="8.5" y="19" width="7" height="3" rx="1" fill="var(--p-text)" />
              <rect x="8.5" y="23.5" width="7" height="3" rx="1" fill="var(--p-text)" />
              <rect x="8.5" y="28" width="7" height="3" rx="1" fill="var(--p-text)" />
            </svg>
          </div>
          <h2 class="mt-3 text-[16px] font-semibold text-[var(--p-text)]">Vibe Key Studio</h2>
          <p class="mt-0.5 text-[12px] text-[var(--p-text-2)] tabular-nums">
            版本 v{{ state.appVersion }} · Native macOS 硬件控制中心
          </p>

          <div class="meso-group mt-6 w-full text-left">
            <div class="meso-row-compact">
              <span class="meso-row-title">运行平台</span>
              <span class="font-mono text-[11.5px] text-[var(--p-text-2)]">
                {{ state.platform }} / {{ state.arch }}
              </span>
            </div>
            <div class="meso-row-compact">
              <span class="meso-row-title">Go 运行时</span>
              <span class="font-mono text-[11.5px] text-[var(--p-text-2)]">
                {{ state.goVersion }}
              </span>
            </div>
            <div class="meso-row-compact">
              <span class="meso-row-title">硬件适配</span>
              <span class="text-[12px] text-[var(--p-text-2)]">Ulanzi AU05 Vibe Key (2.4GHz HID)</span>
            </div>
          </div>
        </section>
      </template>
    </div>
  </div>
</template>
