<script setup lang="ts">
/**
 * Empty state (FEAT-092).
 *
 * One shape for "there is nothing here yet": title always visible, optional
 * description, optional icon and an actions slot for the CTA. Replaces the
 * `empty` / `empty-row` / `empty-note` snippets scattered across views.
 */
withDefaults(defineProps<{ title: string; description?: string; icon?: string }>(), {
  icon: 'fa-inbox',
})
</script>

<template>
  <div class="empty-state">
    <i class="empty-state__icon fas" :class="icon" aria-hidden="true"></i>
    <p class="empty-state__title">{{ title }}</p>
    <p v-if="description" class="empty-state__description">{{ description }}</p>
    <div v-if="$slots.default" class="empty-state__actions"><slot /></div>
  </div>
</template>

<style scoped>
.empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-8) var(--space-4);
  border: 1px dashed var(--color-border);
  border-radius: var(--radius-lg);
  background: var(--color-surface-subtle);
  color: var(--color-text-muted);
  text-align: center;
}

.empty-state__icon {
  color: var(--color-text-muted);
  font-size: var(--font-size-2xl);
}

.empty-state__title {
  margin: 0;
  color: var(--color-text-heading);
  font-size: var(--font-size-md);
  font-weight: var(--font-weight-semibold);
  line-height: var(--line-height-snug);
}

.empty-state__description {
  max-width: 42ch;
  margin: 0;
  color: var(--color-text-muted);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-normal);
}

.empty-state__actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  justify-content: center;
}
</style>
