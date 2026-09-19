<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId } from 'vue'

interface DropdownItem {
  key: string
  label: string
  disabled?: boolean
}

const props = defineProps<{
  label: string
  items: DropdownItem[]
}>()

const emit = defineEmits<{ select: [key: string] }>()

const menuId = useId()
const trigger = ref<HTMLButtonElement | null>(null)
const menu = ref<HTMLElement | null>(null)
const open = ref(false)
const activeIndex = ref(-1)

const enabledIndexes = computed(() =>
  props.items.map((item, index) => (item.disabled ? -1 : index)).filter(index => index >= 0),
)

function focusItem(index: number) {
  menu.value?.querySelectorAll<HTMLElement>('[role="menuitem"]')[index]?.focus()
}

function openAt(index: number) {
  open.value = true
  activeIndex.value = index
  void nextTick(() => focusItem(index))
}

function close(returnFocus = true) {
  open.value = false
  activeIndex.value = -1
  if (returnFocus) trigger.value?.focus()
}

function move(delta: number) {
  const indexes = enabledIndexes.value
  if (indexes.length === 0) return
  const current = indexes.indexOf(activeIndex.value)
  const next = indexes[(current + delta + indexes.length) % indexes.length]
  activeIndex.value = next
  focusItem(next)
}

/** Home/End saltam para a borda da lista, não somam passos. */
function focusEdge(last: boolean) {
  const indexes = enabledIndexes.value
  const index = last ? indexes[indexes.length - 1] : indexes[0]
  if (index === undefined) return
  activeIndex.value = index
  focusItem(index)
}

function select(index: number) {
  const item = props.items[index]
  if (!item || item.disabled) return
  close()
  emit('select', item.key)
}

function onTriggerKeydown(event: KeyboardEvent) {
  if (event.key === 'ArrowDown') {
    event.preventDefault()
    openAt(enabledIndexes.value[0] ?? 0)
  } else if (event.key === 'ArrowUp') {
    event.preventDefault()
    openAt(enabledIndexes.value[enabledIndexes.value.length - 1] ?? 0)
  }
}

function onMenuKeydown(event: KeyboardEvent) {
  switch (event.key) {
    case 'ArrowDown':
      event.preventDefault()
      move(1)
      break
    case 'ArrowUp':
      event.preventDefault()
      move(-1)
      break
    case 'Home':
      event.preventDefault()
      focusEdge(false)
      break
    case 'End':
      event.preventDefault()
      focusEdge(true)
      break
    case 'Escape':
      event.preventDefault()
      close()
      break
    case 'Tab':
      close(false)
      break
    default:
      break
  }
}

function onDocumentPointerDown(event: PointerEvent) {
  const target = event.target as Node
  if (menu.value?.contains(target) || trigger.value?.contains(target)) return
  close(false)
}

onMounted(() => document.addEventListener('pointerdown', onDocumentPointerDown))
onBeforeUnmount(() => document.removeEventListener('pointerdown', onDocumentPointerDown))
</script>

<template>
  <div class="dropdown">
    <button
      ref="trigger"
      type="button"
      class="dropdown-trigger u-focus-ring"
      aria-haspopup="menu"
      :aria-expanded="open"
      :aria-controls="menuId"
      data-testid="dropdown-trigger"
      @click="open ? close(false) : openAt(enabledIndexes[0] ?? 0)"
      @keydown="onTriggerKeydown"
    >
      {{ props.label }}
    </button>
    <ul
      v-show="open"
      :id="menuId"
      ref="menu"
      class="dropdown-menu"
      role="menu"
      :aria-label="props.label"
      data-testid="dropdown-menu"
      @keydown="onMenuKeydown"
    >
      <li
        v-for="(item, index) in props.items"
        :key="item.key"
        class="dropdown-item"
        role="menuitem"
        :tabindex="index === activeIndex ? 0 : -1"
        :aria-disabled="item.disabled ? 'true' : undefined"
        :class="{ 'dropdown-item--disabled': item.disabled }"
        data-testid="dropdown-item"
        @click="select(index)"
      >
        {{ item.label }}
      </li>
    </ul>
  </div>
</template>

<style scoped>
.dropdown {
  position: relative;
  display: inline-flex;
  text-align: start;
}

.dropdown-trigger {
  min-height: 24px;
  padding: var(--space-1) var(--space-3);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-md);
  background: var(--color-surface-raised);
  color: var(--color-text-heading);
  font-family: var(--font-sans);
  font-size: var(--font-size-sm);
  cursor: pointer;
}

.dropdown-menu {
  position: absolute;
  top: calc(100% + var(--space-1));
  inset-inline-start: 0;
  z-index: 20;
  min-width: 10rem;
  margin: 0;
  padding: var(--space-1);
  list-style: none;
  border: 1px solid var(--color-border);
  border-radius: var(--radius-md);
  background: var(--color-surface-raised);
  box-shadow: var(--shadow-md);
}

.dropdown-item {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  color: var(--color-text-heading);
  font-size: var(--font-size-sm);
  cursor: pointer;
}

.dropdown-item:focus-visible {
  outline: var(--focus-ring);
  outline-offset: calc(-1 * var(--focus-ring-offset));
  background: var(--color-accent-bg);
}

.dropdown-item--disabled {
  color: var(--color-text-muted);
  cursor: not-allowed;
}
</style>
