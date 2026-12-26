<script setup lang="ts">
withDefaults(
  defineProps<{
    modelValue: boolean;
    testId?: string;
    disabled?: boolean;
    ariaLabel?: string;
    id?: string;
  }>(),
  {
    disabled: false,
  }
);

const emit = defineEmits<{
  "update:modelValue": [value: boolean];
}>();

// 同步原生 checkbox 变更事件并向外派发开关布尔值
function onChange(ev: Event) {
  const checked = (ev.target as HTMLInputElement).checked;
  emit("update:modelValue", checked);
}
</script>

<template>
  <span class="mac-switch" :class="{ 'is-disabled': disabled }">
    <input
      :id="id"
      type="checkbox"
      role="switch"
      :data-testid="testId"
      :aria-label="ariaLabel"
      :aria-checked="modelValue"
      :checked="modelValue"
      :disabled="disabled"
      class="mac-switch-input"
      @change="onChange"
    />
    <span class="mac-switch-track" :class="{ 'is-checked': modelValue }" aria-hidden="true">
      <span class="mac-switch-thumb" />
    </span>
  </span>
</template>

<style scoped>
.mac-switch {
  position: relative;
  display: inline-flex;
  align-items: center;
  width: 36px;
  height: 20px;
  flex-shrink: 0;
  vertical-align: middle;
}

.mac-switch.is-disabled {
  opacity: 0.48;
}

.mac-switch-input {
  -webkit-appearance: none;
  appearance: none;
  position: absolute;
  inset: 0;
  width: 36px;
  height: 20px;
  margin: 0;
  padding: 0;
  border: 0;
  background: transparent;
  cursor: pointer;
  z-index: 2;
}

.mac-switch-input:disabled {
  cursor: default;
}

.mac-switch-input:focus-visible {
  outline: none;
}

.mac-switch-track {
  position: relative;
  display: inline-flex;
  align-items: center;
  width: 36px;
  height: 20px;
  border-radius: 9999px;
  background: var(--p-switch-off);
  transition: background-color var(--dur-fast) var(--ease-meso);
}

.mac-switch-track.is-checked {
  background: var(--p-accent);
}

.mac-switch-input:focus-visible + .mac-switch-track {
  outline: 2px solid var(--p-accent);
  outline-offset: 2px;
}

.mac-switch-thumb {
  position: absolute;
  left: 2px;
  width: 16px;
  height: 16px;
  border-radius: 9999px;
  background: var(--p-switch-thumb);
  box-shadow: var(--p-switch-shadow);
  transform: translate3d(0, 0, 0);
  transition: transform var(--dur-fast) var(--ease-meso);
}

.mac-switch-track.is-checked .mac-switch-thumb {
  transform: translate3d(16px, 0, 0);
}

.mac-switch-input:active:not(:disabled) + .mac-switch-track .mac-switch-thumb {
  transform: translate3d(0, 0, 0) scaleX(1.1);
}

.mac-switch-input:active:not(:disabled) + .mac-switch-track.is-checked .mac-switch-thumb {
  transform: translate3d(15px, 0, 0) scaleX(1.1);
}
</style>
