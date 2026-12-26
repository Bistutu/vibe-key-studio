<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";

let nextSelectUid = 1;

export interface MacSelectOption {
  value: string | number;
  label: string;
  group?: string;
  disabled?: boolean;
}

const props = withDefaults(
  defineProps<{
    id?: string;
    modelValue: string | number;
    options: MacSelectOption[];
    placeholder?: string;
    testId?: string;
    disabled?: boolean;
    size?: "sm" | "xs";
    fullWidth?: boolean;
    ariaLabel?: string;
  }>(),
  {
    placeholder: "请选择",
    disabled: false,
    size: "sm",
    fullWidth: false,
  }
);

const emit = defineEmits<{
  "update:modelValue": [value: string | number];
}>();

const open = ref(false);
const openSide = ref<"bottom" | "top">("bottom");
const listboxId = `mac-select-listbox-${nextSelectUid++}`;
const triggerRef = ref<HTMLButtonElement | null>(null);
const menuRef = ref<HTMLDivElement | null>(null);
const activeIndex = ref(-1);
const menuStyle = ref<Record<string, string>>({});

const activeDescendantId = computed(() =>
  open.value && activeIndex.value >= 0 && activeIndex.value < props.options.length
    ? `${listboxId}-opt-${activeIndex.value}`
    : undefined
);

watch(
  () => props.options,
  (opts) => {
    if (!open.value) return;
    if (opts.length === 0) {
      activeIndex.value = -1;
    } else if (activeIndex.value >= opts.length) {
      activeIndex.value = opts.length - 1;
    } else if (activeIndex.value < 0) {
      activeIndex.value = 0;
    }
  }
);

const selectedOption = computed(
  () => props.options.find((opt) => opt.value === props.modelValue) ?? null
);

const displayLabel = computed(() => selectedOption.value?.label ?? props.placeholder);

interface OptionGroup {
  group: string | null;
  items: { opt: MacSelectOption; flatIdx: number }[];
}

const groupedOptions = computed<OptionGroup[]>(() => {
  const groups: OptionGroup[] = [];
  const byName = new Map<string | null, OptionGroup>();
  props.options.forEach((opt, flatIdx) => {
    const key = opt.group ?? null;
    let bucket = byName.get(key);
    if (!bucket) {
      bucket = { group: key, items: [] };
      byName.set(key, bucket);
      groups.push(bucket);
    }
    bucket.items.push({ opt, flatIdx });
  });
  return groups;
});

// 根据触发按钮在视口中的位置自动计算向下或向上弹出的菜单定位样式
function updatePosition() {
  // Step 1: 计算触发器下方与上方可用空间以决定展开方向
  const el = triggerRef.value;
  if (!el) return;
  const rect = el.getBoundingClientRect();
  const menuMaxH = 236;
  const spaceBelow = window.innerHeight - rect.bottom - 8;
  const openAbove = spaceBelow < 180 && rect.top > spaceBelow;
  openSide.value = openAbove ? "top" : "bottom";
  const minWidth = Math.max(rect.width, 152);
  const left = Math.min(rect.left, window.innerWidth - minWidth - 8);

  // Step 2: 写入固定定位坐标与不超出视口边界的最大高度约束
  if (openAbove) {
    const maxHeight = Math.max(80, Math.min(menuMaxH, Math.floor(rect.top - 12)));
    menuStyle.value = {
      position: "fixed",
      left: `${Math.max(8, left)}px`,
      bottom: `${window.innerHeight - rect.top + 4}px`,
      minWidth: `${minWidth}px`,
      maxWidth: `${Math.max(minWidth, 260)}px`,
      maxHeight: `${maxHeight}px`,
    };
  } else {
    const maxHeight = Math.max(80, Math.min(menuMaxH, Math.floor(spaceBelow)));
    menuStyle.value = {
      position: "fixed",
      left: `${Math.max(8, left)}px`,
      top: `${rect.bottom + 4}px`,
      minWidth: `${minWidth}px`,
      maxWidth: `${Math.max(minWidth, 260)}px`,
      maxHeight: `${maxHeight}px`,
    };
  }
}

// 打开弹出菜单并高亮定位到当前选中项
async function openMenu() {
  // Step 1: 设定展开态与初始高亮索引并计算浮层位置
  if (props.disabled) return;
  open.value = true;
  const idx = props.options.findIndex((o) => o.value === props.modelValue);
  activeIndex.value = idx >= 0 ? idx : 0;
  updatePosition();

  // Step 2: 等待 DOM 渲染后将当前高亮项滚入可视区
  await nextTick();
  scrollActiveIntoView();
}

// 关闭弹出菜单并按需恢复触发按钮键盘焦点
function closeMenu(restoreFocus = false) {
  if (!open.value) return;
  open.value = false;
  if (restoreFocus) {
    triggerRef.value?.focus();
  }
}

// 切换弹出菜单展开与收起状态
function toggleMenu() {
  if (open.value) closeMenu(true);
  else openMenu();
}

// 选中非禁用选项、向外派发新值并收起菜单
function selectOption(opt: MacSelectOption) {
  if (opt.disabled) return;
  emit("update:modelValue", opt.value);
  closeMenu(true);
}

// 将当前键盘高亮项平滑滚动到下拉菜单可视区域内
function scrollActiveIntoView() {
  const menu = menuRef.value;
  if (!menu || activeIndex.value < 0) return;
  const item = menu.querySelector<HTMLElement>(`[data-flat-idx="${activeIndex.value}"]`);
  item?.scrollIntoView({ block: "nearest" });
}

// 按指定步长循环移动键盘高亮索引并跳过禁用项
function moveActive(delta: number) {
  // Step 1: 循环遍历选项数组寻找下一个可用条目并滚动可见
  const len = props.options.length;
  if (len === 0) return;
  let next = activeIndex.value;
  for (let step = 0; step < len; step++) {
    next = (next + delta + len) % len;
    if (!props.options[next]?.disabled) {
      activeIndex.value = next;
      scrollActiveIntoView();
      return;
    }
  }
}

// 处理触发器上的方向键、Home/End、回车、空格、Escape 与 Tab 键盘无障碍交互
function onTriggerKeydown(ev: KeyboardEvent) {
  // Step 1: 处理上下方向键与首尾跳转键
  if (props.disabled) return;
  if (ev.key === "ArrowDown") {
    ev.preventDefault();
    if (!open.value) openMenu();
    else moveActive(1);
    return;
  }
  if (ev.key === "ArrowUp") {
    ev.preventDefault();
    if (!open.value) openMenu();
    else moveActive(-1);
    return;
  }
  if (ev.key === "Home" && open.value) {
    ev.preventDefault();
    activeIndex.value = 0;
    scrollActiveIntoView();
    return;
  }
  if (ev.key === "End" && open.value) {
    ev.preventDefault();
    activeIndex.value = Math.max(0, props.options.length - 1);
    scrollActiveIntoView();
    return;
  }

  // Step 2: 处理确认选中、Escape 取消与 Tab 离焦关闭
  if (ev.key === "Enter" || ev.key === " ") {
    ev.preventDefault();
    if (!open.value) {
      openMenu();
    } else if (activeIndex.value >= 0 && props.options[activeIndex.value]) {
      selectOption(props.options[activeIndex.value]);
    }
  } else if (ev.key === "Escape" && open.value) {
    ev.preventDefault();
    ev.stopPropagation();
    closeMenu(true);
  } else if (ev.key === "Tab" && open.value) {
    closeMenu(false);
  }
}

// 捕获阶段拦截文档 Escape 键，仅收起下拉框而不误关外层弹窗
function onDocumentKeydown(ev: KeyboardEvent) {
  if (!open.value) return;
  if (ev.key === "Escape") {
    ev.preventDefault();
    ev.stopPropagation();
    closeMenu(true);
  }
}

// 点击触发器与菜单外部区域时自动收起下拉框
function onDocumentPointerDown(ev: PointerEvent) {
  if (!open.value) return;
  const target = ev.target as Node | null;
  if (!target) return;
  if (triggerRef.value?.contains(target) || menuRef.value?.contains(target)) return;
  closeMenu(false);
}

// 窗口尺寸变化时实时更新浮层菜单锚点位置
function onWindowResize() {
  if (!open.value) return;
  updatePosition();
}

// 祖先滚动容器滚动时同步锚点位置，仅在触发器移出视口后自动收起菜单
function onAncestorScroll(ev: Event) {
  // Step 1: 忽略菜单未展开或菜单内部自身滚动事件
  if (!open.value) return;
  if (ev.target && menuRef.value?.contains(ev.target as Node)) return;

  // Step 2: 触发器仍在视口内时平滑重算浮层位置，否则收起菜单
  const rect = triggerRef.value?.getBoundingClientRect();
  if (rect && rect.bottom > 0 && rect.top < window.innerHeight) {
    updatePosition();
    return;
  }
  closeMenu(false);
}

onMounted(() => {
  document.addEventListener("keydown", onDocumentKeydown, true);
  document.addEventListener("pointerdown", onDocumentPointerDown, true);
  window.addEventListener("resize", onWindowResize);
  window.addEventListener("scroll", onAncestorScroll, true);
});

onUnmounted(() => {
  document.removeEventListener("keydown", onDocumentKeydown, true);
  document.removeEventListener("pointerdown", onDocumentPointerDown, true);
  window.removeEventListener("resize", onWindowResize);
  window.removeEventListener("scroll", onAncestorScroll, true);
});
</script>

<template>
  <button
    :id="id"
    ref="triggerRef"
    type="button"
    role="combobox"
    aria-haspopup="listbox"
    :aria-expanded="open"
    :aria-controls="open ? listboxId : undefined"
    :aria-activedescendant="activeDescendantId"
    :aria-label="ariaLabel"
    :disabled="disabled"
    :data-testid="testId"
    :data-value="String(modelValue)"
    class="mac-select-trigger"
    :class="[
      size === 'xs' ? 'mac-select-xs' : 'mac-select-sm',
      fullWidth ? 'w-full' : 'mac-select-auto',
      open ? 'is-open' : '',
    ]"
    @click.stop="toggleMenu"
    @keydown="onTriggerKeydown"
  >
    <span class="mac-select-label tabular-nums">{{ displayLabel }}</span>
    <!-- Native macOS Pop-Up Up/Down Double Chevron (⌃⌄) -->
    <svg
      class="mac-select-chevron"
      :class="open ? 'is-open' : ''"
      width="12"
      height="12"
      viewBox="0 0 12 12"
      fill="none"
      aria-hidden="true"
    >
      <path
        d="M3.5 4.4L6 2L8.5 4.4M3.5 7.6L6 10L8.5 7.6"
        stroke="currentColor"
        stroke-width="1.35"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
    </svg>
  </button>

  <Teleport to="body">
    <Transition name="popover-fade">
      <div
        v-if="open"
        :id="listboxId"
        ref="menuRef"
        role="listbox"
        :data-side="openSide"
        class="mac-select-menu"
        :style="menuStyle"
        @click.stop
      >
        <template v-for="(grp, gIdx) in groupedOptions" :key="grp.group ?? `ungrouped-${gIdx}`">
          <div v-if="grp.group" class="mac-select-group">{{ grp.group }}</div>
          <button
            v-for="{ opt, flatIdx } in grp.items"
            :id="`${listboxId}-opt-${flatIdx}`"
            :key="String(opt.value)"
            type="button"
            role="option"
            :disabled="opt.disabled"
            :aria-selected="opt.value === modelValue"
            :data-option-value="String(opt.value)"
            :data-flat-idx="flatIdx"
            class="mac-select-option tabular-nums"
            :class="[
              opt.value === modelValue ? 'is-selected' : '',
              flatIdx === activeIndex ? 'is-highlighted' : '',
            ]"
            @mouseenter="activeIndex = flatIdx"
            @click="selectOption(opt)"
          >
            <span class="mac-select-check" aria-hidden="true">
              <svg
                v-if="opt.value === modelValue"
                width="11"
                height="11"
                viewBox="0 0 12 12"
                fill="none"
              >
                <path
                  d="M2.5 6.3L4.9 8.7L9.5 3.6"
                  stroke="currentColor"
                  stroke-width="1.6"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </svg>
            </span>
            <span class="truncate">{{ opt.label }}</span>
          </button>
        </template>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.mac-select-trigger {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: space-between;
  background: var(--p-field);
  border: 0;
  border-radius: var(--r-sm);
  box-shadow: var(--p-ring);
  color: var(--p-text);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  user-select: none;
  transition:
    transform var(--dur-micro) var(--ease-out-quart),
    background-color var(--dur-instant) var(--ease-out-quart);
}

.mac-select-auto {
  min-width: 112px;
  max-width: 220px;
}

.mac-select-sm {
  height: 30px;
  padding: 0 26px 0 10px;
  font-size: 13px;
  line-height: 1;
}

.mac-select-xs {
  height: 26px;
  padding: 0 24px 0 8px;
  font-size: 12.5px;
  line-height: 1;
}

.mac-select-trigger:hover:not(:disabled) {
  background: var(--p-field-hover);
}

.mac-select-trigger:active:not(:disabled) {
  transform: scale(0.98);
}

.mac-select-trigger.is-open {
  background: var(--p-field-hover);
  box-shadow: var(--p-ring-accent);
}

.mac-select-trigger:disabled {
  opacity: 0.48;
  cursor: default;
}

.mac-select-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mac-select-chevron {
  position: absolute;
  right: 8px;
  top: 50%;
  transform: translate3d(0, -50%, 0);
  color: var(--p-text-2);
  pointer-events: none;
  transition: color var(--dur-instant) var(--ease-out-quart);
}

.mac-select-xs .mac-select-chevron {
  right: 6px;
}

.mac-select-chevron.is-open {
  color: var(--p-accent);
}

/* Concentric Popover: 10px outer = 6px inner option + 4px padding */
.mac-select-menu {
  z-index: 80;
  background: var(--p-elevated);
  border-radius: 10px;
  box-shadow: var(--p-menu-shadow);
  padding: 4px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.mac-select-menu[data-side="bottom"] {
  transform-origin: top center;
}

.mac-select-menu[data-side="top"] {
  transform-origin: bottom center;
}

.mac-select-group {
  padding: 5px 8px 3px 22px;
  font-size: 11px;
  font-weight: 600;
  color: var(--p-text-3);
  letter-spacing: 0.02em;
}

.mac-select-group:not(:first-child) {
  margin-top: 3px;
  border-top: 1px solid var(--p-line-subtle);
  padding-top: 6px;
}

.mac-select-option {
  display: flex;
  align-items: center;
  gap: 5px;
  width: 100%;
  height: 28px;
  padding: 0 8px 0 6px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--p-text);
  font-size: 13px;
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  transition:
    transform var(--dur-micro) var(--ease-out-quart),
    background-color var(--dur-instant) var(--ease-out-quart),
    color var(--dur-instant) var(--ease-out-quart);
}

.mac-select-option:active:not(:disabled) {
  transform: scale(0.985);
}

.mac-select-option.is-highlighted {
  background: var(--p-hover);
}

.mac-select-option.is-selected {
  color: var(--p-accent);
}

.mac-select-option.is-selected.is-highlighted {
  background: var(--p-accent-soft);
}

.mac-select-option:disabled {
  opacity: 0.45;
  cursor: default;
}

.mac-select-check {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 12px;
  height: 12px;
  flex-shrink: 0;
  color: var(--p-accent);
}
</style>
