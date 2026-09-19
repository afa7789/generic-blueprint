<script setup lang="ts">
import { computed } from 'vue'
import { entitlements, hasEntitlement } from '../../services/entitlements'

defineProps<{ action?: string }>()

const allowed = computed(() => hasEntitlement(entitlements))
</script>

<template>
  <slot v-if="allowed" />
  <div v-else class="entitlement-gate">
    <slot name="fallback">
      <p class="entitlement-gate-message">
        An active subscription or credits are required to {{ action ?? 'use this feature' }}.
      </p>
    </slot>
  </div>
</template>

<style scoped>
.entitlement-gate {
  border: 1px solid var(--color-border);
  border-radius: 8px;
  padding: 16px;
  background: var(--color-surface);
  color: var(--color-text);
}

.entitlement-gate-message {
  margin: 0;
}
</style>
