<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'

interface ComboBoxOption {
  value: string
  label: string
}

const props = defineProps<{
  options: ComboBoxOption[]
  label: string
  placeholder?: string
  modelValue?: string | null
}>()

const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const listboxId = useId()
const labelId = useId()

const query = ref('')
const open = ref(false)
const activeIndex = ref(-1)

const selected = computed(() => props.options.find(option => option.value === props.modelValue) ?? null)

const filtered = computed(() => {
  const term = query.value.trim().toLowerCase()
  if (term === '' || (selected.value && selected.value.label === query.value)) return props.options
  return props.options.filter(option => option.label.toLowerCase().includes(term))
})

const activeOptionId = computed(() =>
  open.value && activeIndex.value >= 0 ? optionId(activeIndex.value) : undefined,
)

function optionId(index: number) {
  return `${listboxId}-option-${index}`
}

/** O input mostra a escolha atual; abrir de novo mostra todas as opções. */
function syncQueryFromModel() {
  query.value = selected.value?.label ?? ''
}

syncQueryFromModel()
watch(() => props.modelValue, syncQueryFromModel)

function move(delta: number) {
  if (!open.value) {
    // Abrir pelo teclado já destaca uma opção: um ArrowDown leva o usuário a
    // uma escolha, não a uma lista sem foco visual.
    query.value = ''
    open.value = true
    activeIndex.value = delta > 0 ? 0 : Math.max(filtered.value.length - 1, 0)
    return
  }
  const total = filtered.value.length
  if (total === 0) {
    activeIndex.value = -1
    return
  }
  activeIndex.value = (activeIndex.value + delta + total) % total
}

function highlight(index: number) {
  open.value = true
  activeIndex.value = index
}

function choose(index = activeIndex.value) {
  const option = filtered.value[index]
  if (!option) return
  emit('update:modelValue', option.value)
  query.value = option.label
  open.value = false
  activeIndex.value = -1
}

function onInput(event: Event) {
  query.value = (event.target as HTMLInputElement).value
  open.value = true
  activeIndex.value = -1
}

function onKeydown(event: KeyboardEvent) {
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
      if (open.value) {
        event.preventDefault()
        activeIndex.value = 0
      }
      break
    case 'End':
      if (open.value) {
        event.preventDefault()
        activeIndex.value = filtered.value.length - 1
      }
      break
    case 'Enter':
      if (open.value) {
        event.preventDefault()
        choose()
      }
      break
    case 'Escape':
      open.value = false
      activeIndex.value = -1
      break
    default:
      break
  }
}
</script>

<template>
  <div class="combobox">
    <label :id="labelId" class="combobox-label" :for="`${listboxId}-input`">{{ props.label }}</label>
    <input
      :id="`${listboxId}-input`"
      class="combobox-input u-focus-ring"
      type="text"
      role="combobox"
      autocomplete="off"
      aria-autocomplete="list"
      :aria-expanded="open"
      :aria-controls="listboxId"
      :aria-labelledby="labelId"
      :aria-activedescendant="activeOptionId"
      :placeholder="props.placeholder"
      :value="query"
      data-testid="combobox-input"
      @input="onInput"
      @keydown="onKeydown"
      @focus="open = true"
      @blur="open = false"
    />
    <ul v-show="open" :id="listboxId" class="combobox-listbox" role="listbox" :aria-labelledby="labelId" data-testid="combobox-listbox">
      <li
        v-for="(option, index) in filtered"
        :id="optionId(index)"
        :key="option.value"
        class="combobox-option"
        role="option"
        :aria-selected="option.value === props.modelValue"
        :class="{ 'combobox-option--active': index === activeIndex }"
        data-testid="combobox-option"
        @mousedown.prevent="choose(index)"
        @mousemove="highlight(index)"
      >
        {{ option.label }}
      </li>
      <li v-if="filtered.length === 0" class="combobox-empty" role="presentation">No matches</li>
    </ul>
    <p class="combobox-hint" aria-live="polite">
      {{ open ? `${filtered.length} option(s) available` : '' }}
    </p>
  </div>
</template>

<style scoped>
.combobox {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  text-align: start;
}

.combobox-label {
  font-size: var(--font-size-sm);
  color: var(--color-text-muted);
}

.combobox-input {
  min-height: 32px;
  padding: var(--space-2) var(--space-3);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-md);
  background: var(--color-surface-raised);
  color: var(--color-text-heading);
  font-family: var(--font-sans);
  font-size: var(--font-size-sm);
}

.combobox-listbox {
  position: absolute;
  top: 100%;
  inset-inline: 0;
  z-index: 20;
  max-height: 14rem;
  margin: var(--space-1) 0 0;
  padding: var(--space-1);
  overflow-y: auto;
  list-style: none;
  border: 1px solid var(--color-border);
  border-radius: var(--radius-md);
  background: var(--color-surface-raised);
  box-shadow: var(--shadow-md);
}

.combobox-option {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  color: var(--color-text-heading);
  font-size: var(--font-size-sm);
  cursor: pointer;
}

.combobox-option--active {
  background: var(--color-accent-bg);
  color: var(--color-accent);
}

.combobox-empty {
  padding: var(--space-2) var(--space-3);
  color: var(--color-text-muted);
  font-size: var(--font-size-sm);
}

.combobox-hint {
  min-height: 1rem;
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--font-size-xs);
}
</style>
