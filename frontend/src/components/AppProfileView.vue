<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from "vue";
import {
  captureShortcutFromKeyEvent,
  formatCleanStatusDetail,
  formatShortcutGlyphs,
} from "../lib/studioHelpers";
import {
  ACTION_BY_ID,
  getStatusMeta,
  type ActionID,
  type HookStatus,
  type StudioState,
  type TargetSummary,
} from "../types/studio";
import MacSwitch from "./ui/MacSwitch.vue";

const props = defineProps<{
  state: StudioState;
  target: TargetSummary;
}>();

const emit = defineEmits<{
  setTargetEnabled: [targetId: string, enabled: boolean];
  lockTarget: [targetId: string];
  unlockTarget: [];
  focusWindow: [targetId: string];
  executeAction: [targetId: string, actionId: ActionID];
  setActionShortcut: [targetId: string, actionId: ActionID, keys: string[]];
  resetShortcuts: [targetId: string];
  installHook: [targetId: string];
  uninstallHook: [targetId: string];
  editCustom: [target: TargetSummary];
  deleteCustom: [targetId: string];
}>();

const isEnabled = computed(() => props.target.enabled !== false);
const statusMeta = computed(() => getStatusMeta(props.target.status));
const cleanStatusSubtitle = computed(() =>
  formatCleanStatusDetail(props.target, {
    runningFallback: "当前正在运行",
    offlineFallback: "未检测到运行实例",
  })
);

const isLockedHere = computed(
  () => props.state.routingMode === "locked" && props.state.activeTargetId === props.target.id
);

const targetHook = computed<HookStatus | null>(
  () => props.state.hooks.find((h) => h.targetId === props.target.id) ?? null
);

const overriddenSet = computed(() => new Set<string>(props.target.overriddenActions ?? []));
const hasAnyOverride = computed(() => overriddenSet.value.size > 0);

const CORE_RECORDABLE_ACTIONS: ActionID[] = [
  "voice_toggle",
  "send",
  "approve",
  "reject",
  "stop",
  "new_chat",
  "prev_session",
  "next_session",
  "quick_switcher",
  "toggle_mode",
  "toggle_diff",
];

const EXTRA_ACTION_ORDER: ActionID[] = [
  "toggle_sidebar",
  "toggle_terminal",
  "command_palette",
  "custom",
];

interface ShortcutRow {
  id: ActionID;
  label: string;
  glyph: string;
  recordable: boolean;
  isOverridden: boolean;
  isBound: boolean;
}

const configuredActions = computed<ShortcutRow[]>(() => {
  const rows: ShortcutRow[] = [];
  const seen = new Set<ActionID>();

  const pushAction = (id: ActionID, includeIfMissing: boolean) => {
    if (seen.has(id)) return;
    const spec = props.target.actions[id];
    if (!spec && !includeIfMissing) return;
    seen.add(id);

    let glyph = "未绑定";
    let recordable = true;
    let isBound = false;

    if (spec) {
      isBound = true;
      if (spec.type === "shortcut") {
        glyph = formatShortcutGlyphs(spec.keys);
      } else if (spec.type === "http" || spec.type === "url") {
        glyph = spec.url || spec.type.toUpperCase();
        recordable = false;
      } else if (spec.type === "cli") {
        glyph = spec.command || "CLI";
        recordable = false;
      } else if (spec.type === "applescript") {
        glyph = "AppleScript";
        recordable = false;
      } else {
        glyph = spec.type;
      }
    }

    rows.push({
      id,
      label: ACTION_BY_ID[id]?.label ?? id,
      glyph,
      recordable,
      isOverridden: overriddenSet.value.has(id),
      isBound,
    });
  };

  for (const id of CORE_RECORDABLE_ACTIONS) {
    pushAction(id, true);
  }
  for (const id of EXTRA_ACTION_ORDER) {
    pushAction(id, false);
  }
  return rows;
});

/* ---- Live Click-to-Record Shortcut Capture ---- */
const recordingActionId = ref<ActionID | null>(null);

// 停止当前快捷键录制并卸载捕获阶段全局监听
function stopRecording() {
  if (recordingActionId.value === null) return;
  recordingActionId.value = null;
  window.removeEventListener("keydown", onRecordKeydown, true);
  window.removeEventListener("pointerdown", onRecordOutsidePointerDown, true);
}

// 捕获录制期间的键盘事件并提交规范化快捷键组合
function onRecordKeydown(ev: KeyboardEvent) {
  // Step 1: 拦截事件冒泡并将按键转换为规范快捷键结果
  const actId = recordingActionId.value;
  if (!actId) return;
  ev.preventDefault();
  ev.stopPropagation();

  // Step 2: 单独 Esc 取消录制，合法组合立即落盘
  const res = captureShortcutFromKeyEvent(ev);
  if (res.kind === "cancel") {
    stopRecording();
    return;
  }
  if (res.kind === "recorded") {
    stopRecording();
    emit("setActionShortcut", props.target.id, actId, res.keys);
  }
}

// 点击录制胶囊外部区域时取消当前快捷键录制
function onRecordOutsidePointerDown(ev: PointerEvent) {
  const el = ev.target as HTMLElement | null;
  if (el?.closest(`[data-testid="shortcut-record-${recordingActionId.value}"]`)) return;
  stopRecording();
}

// 切换指定动作的快捷键录制状态并挂载捕获监听
function toggleRecord(actionId: ActionID) {
  // Step 1: 若点击同一按钮则停止录制，否则重置旧会话
  if (recordingActionId.value === actionId) {
    stopRecording();
    return;
  }
  stopRecording();

  // Step 2: 进入录制态并注册全局捕获监听
  recordingActionId.value = actionId;
  window.addEventListener("keydown", onRecordKeydown, true);
  window.addEventListener("pointerdown", onRecordOutsidePointerDown, true);
}

watch(
  () => props.target.id,
  () => stopRecording()
);

onUnmounted(() => {
  stopRecording();
});

// 切换是否将 AU05 锁定到当前应用
function onToggleLock(locked: boolean) {
  if (locked) {
    emit("lockTarget", props.target.id);
  } else {
    emit("unlockTarget");
  }
}

// 切换当前应用的实时状态同步 Hook 开关
function onToggleHook(enabled: boolean) {
  if (!targetHook.value) return;
  if (enabled) emit("installHook", props.target.id);
  else emit("uninstallHook", props.target.id);
}
</script>

<template>
  <div class="h-full overflow-y-auto overscroll-contain px-6 py-5" data-testid="app-profile-view">
    <div class="meso-content-container space-y-6">
      <!-- App Identity Header -->
      <div class="flex items-start justify-between gap-4">
        <div class="flex min-w-0 items-center gap-3.5">
          <span
            class="flex h-10 w-10 shrink-0 items-center justify-center rounded-[11px] text-[15px] font-semibold text-white"
            :style="{ backgroundColor: target.accentColor }"
          >
            {{ target.name.slice(0, 1).toUpperCase() }}
          </span>
          <div class="min-w-0">
            <div class="flex items-center gap-2">
              <h2
                data-testid="app-profile-name"
                class="truncate text-[16px] font-semibold tracking-[-0.015em] text-[var(--p-text)]"
              >
                {{ target.name }}
              </h2>
              <span :class="statusMeta.badgeClass">
                <span class="h-1.5 w-1.5 rounded-full" :class="statusMeta.dotClass" />
                {{ statusMeta.label }}
              </span>
              <span
                v-if="target.kind === 'custom'"
                class="rounded-full px-2 py-0.5 text-[10.5px] font-medium"
                style="background: var(--p-field); color: var(--p-text-2);"
              >
                自定义
              </span>
            </div>
            <p class="mt-0.5 truncate text-[12px] text-[var(--p-text-2)]">
              {{ cleanStatusSubtitle }}
            </p>
          </div>
        </div>

        <div class="flex shrink-0 items-center gap-1.5">
          <button
            v-if="target.kind === 'custom'"
            type="button"
            data-testid="app-edit-custom-btn"
            class="ui-btn-secondary"
            @click="emit('editCustom', target)"
          >
            编辑
          </button>
          <button
            v-if="target.kind === 'custom'"
            type="button"
            data-testid="app-delete-custom-btn"
            class="ui-btn-ghost"
            style="color: var(--p-red);"
            @click="emit('deleteCustom', target.id)"
          >
            删除
          </button>
          <!-- Explicit Secondary Action: ONLY button that focuses/activates the external macOS window -->
          <button
            type="button"
            data-testid="app-focus-btn"
            class="ui-btn-secondary"
            @click="emit('focusWindow', target.id)"
          >
            前往窗口
          </button>
        </div>
      </div>

      <!-- Grouped Card 1: Routing & Live Hook Sync -->
      <section>
        <div class="meso-section-title">路由与状态同步</div>
        <div class="meso-group">
          <div class="meso-row">
            <div class="min-w-0">
              <div class="meso-row-title">在 {{ target.name }} 中生效</div>
              <div class="meso-row-sub">
                开启后 AU05 可自动跟随并控制此应用；关闭后自动忽略此应用
              </div>
            </div>
            <MacSwitch
              test-id="app-enabled-switch"
              :aria-label="`在 ${target.name} 中生效`"
              :model-value="isEnabled"
              @update:model-value="emit('setTargetEnabled', target.id, $event)"
            />
          </div>

          <div class="meso-row" :class="!isEnabled ? 'opacity-50' : ''">
            <div class="min-w-0">
              <div class="meso-row-title">锁定 AU05 到 {{ target.name }}</div>
              <div class="meso-row-sub">
                {{
                  isEnabled
                    ? "开启后硬件按键将始终发送到此应用，关闭则自动跟随当前最前方 AI 应用"
                    : "请先开启上方「生效」开关后再锁定此应用"
                }}
              </div>
            </div>
            <MacSwitch
              test-id="app-lock-switch"
              :aria-label="`锁定 AU05 到 ${target.name}`"
              :disabled="!isEnabled"
              :model-value="isLockedHere && isEnabled"
              @update:model-value="onToggleLock"
            />
          </div>

          <div v-if="targetHook && targetHook.supported" class="meso-row">
            <div class="min-w-0">
              <div class="meso-row-title">实时状态同步 (Hook)</div>
              <div class="meso-row-sub truncate" :title="targetHook.configPath">
                {{ targetHook.note || targetHook.configPath }}
              </div>
            </div>
            <MacSwitch
              test-id="app-hook-switch"
              :aria-label="`${target.name} 实时状态同步`"
              :model-value="targetHook.installed"
              @update:model-value="onToggleHook"
            />
          </div>

          <div class="meso-row-compact">
            <div class="meso-row-title">应用识别标识</div>
            <div class="flex min-w-0 items-center gap-2 font-mono text-[11px] text-[var(--p-text-2)]">
              <span class="truncate">{{ target.bundleIds[0] || target.processNames[0] || target.id }}</span>
            </div>
          </div>
        </div>
      </section>

      <!-- Grouped Card 2: Click-to-Record Action Shortcuts -->
      <section>
        <div class="mb-2 flex items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <div class="meso-section-title mb-0">动作快捷键</div>
            <span class="text-[11px] text-[var(--p-text-3)]">点击快捷键即可录制自定义组合键</span>
          </div>
          <button
            v-if="hasAnyOverride"
            type="button"
            data-testid="app-reset-shortcuts-btn"
            class="ui-btn-ghost"
            @click="emit('resetShortcuts', target.id)"
          >
            恢复默认键位
          </button>
        </div>

        <div class="meso-group">
          <div
            v-for="item in configuredActions"
            :key="item.id"
            class="meso-row-compact"
          >
            <div class="flex min-w-0 items-center gap-2">
              <span class="truncate text-[12.5px] font-medium text-[var(--p-text)]">
                {{ item.label }}
              </span>
              <span
                v-if="item.isOverridden"
                class="shrink-0 rounded-[4px] px-1.5 py-0.5 text-[10px] font-medium"
                style="background: var(--p-accent-soft); color: var(--p-accent);"
              >
                已自定义
              </span>
            </div>

            <div class="flex shrink-0 items-center gap-1.5">
              <button
                v-if="item.isOverridden"
                type="button"
                :data-testid="`shortcut-reset-${item.id}`"
                class="ui-btn-ghost text-[11px]"
                @click="emit('setActionShortcut', target.id, item.id, [])"
              >
                恢复
              </button>

              <button
                v-if="item.recordable"
                type="button"
                :data-testid="`shortcut-record-${item.id}`"
                :title="recordingActionId === item.id ? '按下组合键保存，按 Esc 取消' : '点击录制快捷键'"
                class="ui-pressable inline-flex h-[24px] min-w-[68px] items-center justify-center rounded-[6px] px-2 font-mono text-[11px] font-medium cursor-pointer"
                :style="
                  recordingActionId === item.id
                    ? {
                        background: 'var(--p-accent)',
                        color: 'var(--p-on-accent)',
                        boxShadow: 'var(--p-ring-accent)',
                      }
                    : {
                        background: 'var(--p-canvas)',
                        color: item.isBound ? 'var(--p-text)' : 'var(--p-text-3)',
                        boxShadow: 'var(--p-ring)',
                      }
                "
                @click.stop="toggleRecord(item.id)"
              >
                {{ recordingActionId === item.id ? "按下快捷键…" : item.glyph }}
              </button>

              <kbd
                v-else
                class="rounded-[6px] px-2 py-0.5 font-mono text-[11px] text-[var(--p-text-2)]"
                style="background: var(--p-canvas); box-shadow: var(--p-ring);"
              >
                {{ item.glyph }}
              </kbd>

              <button
                type="button"
                :data-testid="`app-test-action-${item.id}`"
                :disabled="!item.isBound"
                class="ui-btn-compact"
                @click="emit('executeAction', target.id, item.id)"
              >
                触发
              </button>
            </div>
          </div>
        </div>
      </section>
    </div>
  </div>
</template>
