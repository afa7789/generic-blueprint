<script setup lang="ts">
/**
 * Data card (FEAT-092).
 *
 * One shape for a KPI / summary card: label, value, hint, plus header, actions,
 * body and footer slots. `interactive` turns on the hover contract (elevation and
 * stronger border) for cards that lead somewhere; the consumer supplies the link.
 */
withDefaults(
  defineProps<{ label?: string; value?: string; hint?: string; interactive?: boolean }>(),
  { interactive: false },
)
</script>

<template>
  <article class="data-card" :class="{ 'data-card--interactive': interactive }">
    <header v-if="label || $slots.header || $slots.actions" class="data-card__head">
      <slot name="header">
        <p v-if="label" class="data-card__label">{{ label }}</p>
      </slot>
      <div v-if="$slots.actions" class="data-card__actions"><slot name="actions" /></div>
    </header>
    <p v-if="value !== undefined" class="data-card__value">{{ value }}</p>
    <p v-if="hint" class="data-card__hint">{{ hint }}</p>
    <div v-if="$slots.default" class="data-card__body"><slot /></div>
    <footer v-if="$slots.footer" class="data-card__footer"><slot name="footer" /></footer>
  </article>
</template>

<style scoped>
.data-card {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-4);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-lg);
  background: var(--color-surface-raised);
  color: var(--color-text);
}

@media (prefers-reduced-motion: no-preference) {
  .data-card--interactive {
    transition:
      box-shadow 150ms ease,
      border-color 150ms ease;
  }
}

.data-card--interactive:hover,
.data-card--interactive:focus-within {
  border-color: var(--color-border-strong);
  box-shadow: var(--shadow-md);
}

.data-card__head {
  display: flex;
  gap: var(--space-2);
  align-items: baseline;
  justify-content: space-between;
}

.data-card__label {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--font-size-xs);
  font-weight: var(--font-weight-medium);
  letter-spacing: var(--letter-spacing-wide);
  line-height: var(--line-height-snug);
  text-transform: uppercase;
}

.data-card__actions {
  display: flex;
  gap: var(--space-1);
  align-items: center;
}

.data-card__value {
  margin: 0;
  color: var(--color-text-heading);
  font-size: var(--font-size-2xl);
  font-variant-numeric: tabular-nums;
  font-weight: var(--font-weight-semibold);
  line-height: var(--line-height-tight);
}

.data-card__hint {
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--font-size-xs);
  line-height: var(--line-height-normal);
}

.data-card__body,
.data-card__footer {
  color: var(--color-text);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-normal);
}
</style>
