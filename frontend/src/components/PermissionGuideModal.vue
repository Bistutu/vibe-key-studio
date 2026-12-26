<script setup lang="ts">
import { computed, onMounted, onUnmounted } from "vue";
import type { StudioState } from "../types/studio";
import PermissionGuidePanel from "./PermissionGuidePanel.vue";

const props = defineProps<{
  open: boolean;
  state: StudioState;
}>();

const emit = defineEmits<{
  close: [];
  requestAccessibility: [];
  openSystemSettings: [pane: "accessibility" | "input_monitoring"];
  refreshState: [];
}>();

const isAuthorized = computed(() => props.state.permissions.accessibility);

// 监听全局 Escape 键以关闭极简系统权限弹窗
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
          class="modal-panel max-h-[calc(100vh-32px)] w-full max-w-[420px] overflow-y-auto overscroll-contain rounded-[14px] bg-[var(--p-elevated)] p-5"
          style="box-shadow: var(--p-dialog-shadow);"
        >
          <!-- Centered Apple-Grade Sheet Header -->
          <div class="mb-4 flex flex-col items-center text-center">
            <Transition name="icon-morph" mode="out-in">
              <div
                v-if="isAuthorized"
                key="ready"
                class="flex h-11 w-11 items-center justify-center rounded-[12px]"
                style="background: var(--p-green-soft); color: var(--p-green);"
              >
                <svg width="22" height="22" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                  <path
                    d="M5.5 12.5L10 17L18.5 7.5"
                    stroke="currentColor"
                    stroke-width="2.2"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                  />
                </svg>
              </div>
              <div
                v-else
                key="pending"
                class="flex h-11 w-11 items-center justify-center rounded-[12px]"
                style="background: var(--p-accent-soft); color: var(--p-accent);"
              >
                <svg width="22" height="22" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                  <path
                    d="M12 3L19 5.6V11.1C19 15.6 16 19 12 20.6C8 19 5 15.6 5 11.1V5.6L12 3Z"
                    stroke="currentColor"
                    stroke-width="1.8"
                    stroke-linejoin="round"
                  />
                  <path
                    d="M9.5 12L11.2 13.7L14.8 10.1"
                    stroke="currentColor"
                    stroke-width="1.8"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                  />
                </svg>
              </div>
            </Transition>

            <h3
              id="permission-guide-title"
              class="mt-3 text-[15px] font-semibold tracking-[-0.015em] text-[var(--p-text)]"
            >
              {{ isAuthorized ? "系统权限已就绪" : "授予系统权限" }}
            </h3>
            <p class="mt-1 text-[12px] text-[var(--p-text-2)]">
              允许发送快捷键与拦截离线热键
            </p>
          </div>

          <PermissionGuidePanel
            :state="state"
            :active="open"
            variant="modal"
            @request-accessibility="emit('requestAccessibility')"
            @open-system-settings="emit('openSystemSettings', $event)"
            @refresh-state="emit('refreshState')"
            @close="emit('close')"
          />
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
