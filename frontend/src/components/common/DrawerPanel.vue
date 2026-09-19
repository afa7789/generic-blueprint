<script setup lang="ts">
import { ref } from 'vue'
import { useFocusTrap } from '../../composables/useFocusTrap'

interface DrawerPanelProps {
  /** Controla a montagem: fechado, o painel não existe no DOM (inerte). */
  open: boolean
  /** Título acessível; vira o nome do diálogo. */
  title: string
  side?: 'start' | 'end'
}

const props = withDefaults(defineProps<DrawerPanelProps>(), { side: 'end' })
const emit = defineEmits<{ close: [] }>()

const panel = ref<HTMLElement | null>(null)

useFocusTrap(panel, () => emit('close'))
</script>

<template>
  <Teleport to="body">
    <div v-if="props.open" class="drawer-backdrop" @click.self="emit('close')">
      <aside
        ref="panel"
        class="drawer"
        :class="`drawer--${props.side}`"
        role="dialog"
        aria-modal="true"
        :aria-label="props.title"
        tabindex="-1"
        data-testid="drawer-panel"
      >
        <header class="drawer-head">
          <h2 class="drawer-title">{{ props.title }}</h2>
          <button
            type="button"
            class="drawer-close u-focus-ring"
            data-testid="drawer-close"
            @click="emit('close')"
          >
            Close
          </button>
        </header>
        <div class="drawer-body">
          <slot />
        </div>
      </aside>
    </div>
  </Teleport>
</template>

<style scoped>
.drawer-backdrop {
  position: fixed;
  inset: 0;
  z-index: 1000;
  display: flex;
  background: color-mix(in srgb, var(--color-surface-sunken) 70%, transparent);
}

.drawer {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  width: min(24rem, 100%);
  height: 100%;
  padding: var(--space-5);
  border-inline-start: 1px solid var(--color-border);
  background: var(--color-surface-raised);
  color: var(--color-text);
  font-family: var(--font-sans);
  overflow-y: auto;
}

.drawer--end {
  margin-inline-start: auto;
}

.drawer--start {
  margin-inline-end: auto;
  border-inline-start: none;
  border-inline-end: 1px solid var(--color-border);
}

.drawer-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.drawer-title {
  margin: 0;
  font-family: var(--font-heading);
  font-size: var(--font-size-lg);
  color: var(--color-text-heading);
}

.drawer-close {
  min-height: 24px;
  padding: var(--space-1) var(--space-2);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-md);
  background: transparent;
  color: var(--color-text);
  font-size: var(--font-size-sm);
  cursor: pointer;
}

.drawer-body {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}
</style>
