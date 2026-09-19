<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { useFocusTrap } from '../../composables/useFocusTrap'
import { usePromiseDialog } from '../../composables/usePromiseDialog'

const { request, resolve } = usePromiseDialog()

const titleId = useId()
const descriptionId = useId()
const panel = ref<HTMLElement | null>(null)

const tone = computed(() => request.value?.tone ?? 'default')

useFocusTrap(panel, () => resolve(false))
</script>

<template>
  <Teleport to="body">
    <div v-if="request" class="dialog-backdrop" @click.self="resolve(false)">
      <div
        ref="panel"
        class="dialog"
        :class="`dialog--${tone}`"
        role="alertdialog"
        aria-modal="true"
        :aria-labelledby="titleId"
        :aria-describedby="descriptionId"
        tabindex="-1"
        data-testid="promise-dialog"
      >
        <h2 :id="titleId" class="dialog-title">{{ request.title }}</h2>
        <p :id="descriptionId" class="dialog-message">{{ request.message }}</p>
        <div class="dialog-actions">
          <!-- Cancelar é o foco inicial: a decisão perigosa nunca é a padrão. -->
          <button
            type="button"
            class="dialog-button u-focus-ring"
            autofocus
            data-testid="promise-dialog-cancel"
            @click="resolve(false)"
          >
            {{ request.cancelLabel ?? 'Cancel' }}
          </button>
          <button
            type="button"
            class="dialog-button dialog-button--primary u-focus-ring"
            data-testid="promise-dialog-confirm"
            @click="resolve(true)"
          >
            {{ request.confirmLabel ?? 'Confirm' }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.dialog-backdrop {
  position: fixed;
  inset: 0;
  z-index: 1100;
  display: grid;
  place-items: center;
  padding: var(--space-4);
  background: color-mix(in srgb, var(--color-surface-sunken) 70%, transparent);
}

.dialog {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  width: min(26rem, 100%);
  padding: var(--space-5);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-lg);
  background: var(--color-surface-raised);
  box-shadow: var(--shadow-lg);
  color: var(--color-text);
  font-family: var(--font-sans);
  text-align: start;
}

.dialog--danger {
  border-color: var(--color-danger);
}

.dialog-title {
  margin: 0;
  font-family: var(--font-heading);
  font-size: var(--font-size-lg);
  color: var(--color-text-heading);
}

.dialog-message {
  margin: 0;
  font-size: var(--font-size-sm);
  color: var(--color-text);
}

.dialog-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--space-2);
}

.dialog-button {
  min-height: 28px;
  padding: var(--space-2) var(--space-4);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-md);
  background: transparent;
  color: var(--color-text-heading);
  font-size: var(--font-size-sm);
  cursor: pointer;
}

.dialog-button--primary {
  border-color: var(--color-accent-border);
  background: var(--color-accent-bg);
  color: var(--color-accent);
}

.dialog--danger .dialog-button--primary {
  border-color: var(--color-danger);
  background: var(--color-danger-bg);
  color: var(--color-danger);
}
</style>
