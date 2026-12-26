<script setup lang="ts">
import { onMounted, onUnmounted } from "vue";
import type { StudioState } from "../types/studio";
import PermissionGuidePanel, { type GuideTab } from "./PermissionGuidePanel.vue";

const props = withDefaults(
  defineProps<{
    open: boolean;
    state: StudioState;
    defaultTab?: GuideTab;
  }>(),
  {
    defaultTab: "reinstall",
  }
);

const emit = defineEmits<{
  close: [];
  requestAccessibility: [];
  openSystemSettings: [pane: "accessibility" | "input_monitoring"];
  refreshState: [];
}>();

// 监听全局 Escape 键以关闭权限引导弹窗
function onKeydown(ev: KeyboardEvent) {
  if (!props.open) return;
  if (ev.key === "Escape") {
    ev.preventDefault();
    emit("close");
  }
}

onMounted(() => {
  window.addEventListener("keydown", onKeydown);
});

onUnmounted(() => {
  window.removeEventListener("keydown", onKeydown);
});
</script>

<template>
  <Teleport to="body">
    <Transition name="modal-fade">
      <div
        v-if="open"
        class="fixed inset-0 z-50 flex items-center justify-center p-4"
        style="background: var(--p-scrim);"
        data-testid="permission-guide-modal"
        @click.self="emit('close')"
      >
        <div
          role="dialog"
          aria-modal="true"
          aria-labelledby="permission-guide-title"
          class="modal-panel max-h-[calc(100vh-32px)] w-full max-w-[492px] overflow-y-auto overscroll-contain rounded-[14px] bg-[var(--p-elevated)] p-4"
          style="box-shadow: var(--p-dialog-shadow);"
        >
          <div class="mb-3 flex items-start justify-between gap-3 border-b border-[var(--p-line-subtle)] pb-2.5">
            <div class="min-w-0">
              <h3 id="permission-guide-title" class="text-[14px] font-semibold text-[var(--p-text)]">
                macOS 辅助功能权限引导
              </h3>
              <p class="mt-0.5 text-[11.5px] text-[var(--p-text-2)]">
                首次授权与重装应用后签名失效排查
              </p>
            </div>
            <button
              type="button"
              data-testid="permission-guide-close"
              class="ui-btn-ghost shrink-0"
              @click="emit('close')"
            >
              关闭
            </button>
          </div>

          <PermissionGuidePanel
            :state="state"
            :active="open"
            :default-tab="defaultTab"
            @request-accessibility="emit('requestAccessibility')"
            @open-system-settings="emit('openSystemSettings', $event)"
            @refresh-state="emit('refreshState')"
          />
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
