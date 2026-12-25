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
  width: 28px;
  height: 16px;
  flex-shrink: 0;
  vertical-align: middle;
}

.mac-switch.is-disabled {
  opacity: 0.5;
}

.mac-switch-input {
  -webkit-appearance: none;
  appearance: none;
  position: absolute;
  inset: 0;
  width: 28px;
  height: 16px;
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
  width: 28px;
  height: 16px;
  border-radius: 9999px;
  background: var(--ui-switch-track);
  transition: background-color var(--dur-fast) var(--ease-glide);
}

.mac-switch-track.is-checked {
  background: var(--ui-brand);
}

.mac-switch-input:focus-visible + .mac-switch-track {
  outline: 2px solid var(--ui-focus);
  outline-offset: 2px;
}

.mac-switch-thumb {
  position: absolute;
  left: 2px;
  width: 12px;
  height: 12px;
  border-radius: 9999px;
  background: var(--ui-switch-thumb);
  box-shadow: var(--ui-switch-shadow);
  transform: translate3d(0, 0, 0);
  transition: transform var(--dur-fast) var(--ease-glide);
}

.mac-switch-track.is-checked .mac-switch-thumb {
  transform: translate3d(12px, 0, 0);
}
</style>
