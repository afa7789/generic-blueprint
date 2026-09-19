<script setup lang="ts">
/**
 * Status badge (FEAT-092).
 *
 * Status never travels by color alone: the tone picks a semantic token trio
 * (icon color, border and tint), the icon glyph restates the state and the label
 * states it in words. Views use this primitive instead of their own
 * `status-badge status-pending` variants.
 *
 * The tone set is the status family of src/styles/tokens.css (`info`, `success`,
 * `warning`, `danger`) plus `neutral`, which is the absent-state tone.
 */
type StatusTone = 'neutral' | 'info' | 'success' | 'warning' | 'danger'

const TONE_ICONS: Record<StatusTone, string> = {
  neutral: 'fa-minus',
  info: 'fa-circle-info',
  success: 'fa-circle-check',
  warning: 'fa-triangle-exclamation',
  danger: 'fa-circle-xmark',
}

const props = withDefaults(defineProps<{ tone?: StatusTone; label?: string }>(), {
  tone: 'neutral',
})
</script>

<template>
  <span class="status-badge" :class="`status-badge--${props.tone}`">
    <i class="status-badge__icon fas" :class="TONE_ICONS[props.tone]" aria-hidden="true"></i>
    <span class="status-badge__label"><slot>{{ props.label }}</slot></span>
  </span>
</template>

<style scoped>
.status-badge {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-1) var(--space-2);
  border: 1px solid var(--status-badge-border, var(--color-border));
  border-radius: var(--radius-full);
  background: var(--status-badge-bg, var(--color-surface-subtle));
  /* The tone lives in the icon, the border and the tint; the label stays on the
   * heading token so it clears AA on every tint (see the contrast report). */
  color: var(--color-text-heading);
  font-size: var(--font-size-xs);
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-snug);
  white-space: nowrap;
}

.status-badge__icon {
  color: var(--status-badge-fg, var(--color-text));
  font-size: var(--font-size-xs);
}

.status-badge--neutral {
  --status-badge-fg: var(--color-text);
  --status-badge-bg: var(--color-surface-subtle);
  --status-badge-border: var(--color-border);
}

.status-badge--info {
  --status-badge-fg: var(--color-info);
  --status-badge-bg: var(--color-info-bg);
  --status-badge-border: var(--color-info);
}

.status-badge--success {
  --status-badge-fg: var(--color-success);
  --status-badge-bg: var(--color-success-bg);
  --status-badge-border: var(--color-success);
}

.status-badge--warning {
  --status-badge-fg: var(--color-warning);
  --status-badge-bg: var(--color-warning-bg);
  --status-badge-border: var(--color-warning);
}

.status-badge--danger {
  --status-badge-fg: var(--color-danger);
  --status-badge-bg: var(--color-danger-bg);
  --status-badge-border: var(--color-danger);
}
</style>
