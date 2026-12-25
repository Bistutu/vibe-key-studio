<script setup lang="ts">
import { computed } from "vue";
import { formatCleanStatusDetail, formatShortcutGlyphs } from "../lib/studioHelpers";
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

const configuredActions = computed(() => {
  const order: ActionID[] = [
    "voice_toggle",
    "send",
    "approve",
    "reject",
    "stop",
    "new_chat",
    "quick_switcher",
    "prev_session",
    "next_session",
    "toggle_mode",
    "custom",
  ];
  const rows: { id: ActionID; label: string; glyph: string }[] = [];
  for (const id of order) {
    const spec = props.target.actions[id];
    if (!spec) continue;
    let glyph: string = spec.type;
    if (spec.type === "shortcut") {
      glyph = formatShortcutGlyphs(spec.keys);
    } else if (spec.type === "http" || spec.type === "url") {
      glyph = spec.url || spec.type.toUpperCase();
    } else if (spec.type === "cli") {
      glyph = spec.command || "CLI";
    } else if (spec.type === "applescript") {
      glyph = "AppleScript";
    }
    rows.push({
      id,
      label: ACTION_BY_ID[id]?.label ?? id,
      glyph,
    });
  }
  return rows;
});

function onToggleLock(locked: boolean) {
  if (locked) {
    emit("lockTarget", props.target.id);
  } else {
    emit("unlockTarget");
  }
}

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

      <!-- Grouped Card 2: Configured Shortcuts & Direct Test -->
      <section>
        <div class="meso-section-title">动作快捷键</div>
        <div v-if="configuredActions.length > 0" class="meso-group">
          <div
            v-for="item in configuredActions"
            :key="item.id"
            class="meso-row-compact"
          >
            <div class="min-w-0">
              <div class="text-[12.5px] font-medium text-[var(--p-text)]">{{ item.label }}</div>
            </div>
            <div class="flex shrink-0 items-center gap-2.5">
              <kbd
                class="rounded-[6px] px-2 py-0.5 font-mono text-[11px] text-[var(--p-text-2)]"
                style="background: var(--p-canvas); box-shadow: var(--p-ring);"
              >
                {{ item.glyph }}
              </kbd>
              <button
                type="button"
                :data-testid="`app-test-action-${item.id}`"
                class="ui-btn-compact"
                @click="emit('executeAction', target.id, item.id)"
              >
                触发
              </button>
            </div>
          </div>
        </div>

        <div v-else class="meso-group px-4 py-6 text-center text-[12px] text-[var(--p-text-2)]">
          此应用使用默认通用动作策略
        </div>
      </section>
    </div>
  </div>
</template>
