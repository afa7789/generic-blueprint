<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api, ApiError } from '../../services/api'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { formatCurrency } from '../../utils/currency'
import { formatDate } from '../../utils/format'

/** Projeção read-only que o token de compartilhamento libera no backend. */
interface PublicOrder {
  id: string
  status: string
  total: number
  tracking_code: string | null
  created_at: string
  updated_at: string
  read_only: boolean
}

const route = useRoute()
const order = ref<PublicOrder | null>(null)
const loading = ref(true)
const error = ref('')

const ORDER_TONES: Record<string, 'neutral' | 'info' | 'success' | 'warning' | 'danger'> = {
  pending: 'warning',
  paid: 'success',
  shipped: 'info',
  delivered: 'success',
  cancelled: 'danger',
}

function statusTone(status: string) {
  return ORDER_TONES[status] ?? 'neutral'
}

/** Um link inválido e um expirado são indistinguíveis: o backend responde 404 nos dois. */
function messageFor(err: unknown): string {
  if (err instanceof ApiError && err.status === 404) {
    return 'This link is invalid or has expired.'
  }
  return 'We could not load this shared page. Try again later.'
}

onMounted(async () => {
  try {
    order.value = await api.get<PublicOrder>(`/api/v1/public/viewer/${encodeURIComponent(String(route.params.token))}`)
  } catch (err) {
    error.value = messageFor(err)
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <div class="viewer" data-testid="viewer-portal">
    <p v-if="loading" class="viewer-status" role="status" data-testid="viewer-loading">Loading shared page…</p>

    <template v-else-if="order">
      <h1 class="viewer-title" data-testid="viewer-title">Shared order</h1>
      <p class="viewer-readonly" data-testid="viewer-readonly-note">
        Read-only view. This link cannot change the order.
      </p>

      <dl class="viewer-facts">
        <div class="viewer-fact">
          <dt>Order</dt>
          <dd data-testid="viewer-order-id">{{ order.id }}</dd>
        </div>
        <div class="viewer-fact">
          <dt>Status</dt>
          <dd data-testid="viewer-order-status"><StatusBadge :tone="statusTone(order.status)" :label="order.status" /></dd>
        </div>
        <div class="viewer-fact">
          <dt>Total</dt>
          <dd data-testid="viewer-order-total">{{ formatCurrency(order.total) }}</dd>
        </div>
        <div v-if="order.tracking_code" class="viewer-fact">
          <dt>Tracking</dt>
          <dd data-testid="viewer-order-tracking">{{ order.tracking_code }}</dd>
        </div>
        <div class="viewer-fact">
          <dt>Placed</dt>
          <dd data-testid="viewer-order-created">{{ formatDate(order.created_at) }}</dd>
        </div>
      </dl>
    </template>

    <p v-else class="viewer-error" role="alert" data-testid="viewer-error">{{ error }}</p>
  </div>
</template>

<style scoped>
.viewer {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  max-width: 32rem;
  margin: 0 auto;
  padding: var(--space-8) var(--space-4);
  text-align: start;
  color: var(--color-text);
  font-family: var(--font-sans);
}

.viewer-title {
  margin: 0;
  font-family: var(--font-heading);
  font-size: var(--font-size-2xl);
  color: var(--color-text-heading);
  letter-spacing: var(--letter-spacing-snug);
}

.viewer-readonly,
.viewer-status {
  margin: 0;
  font-size: var(--font-size-sm);
  color: var(--color-text-muted);
}

.viewer-error {
  margin: 0;
  padding: var(--space-4);
  border: 1px solid var(--color-danger);
  border-radius: var(--radius-md);
  background: var(--color-danger-bg);
  color: var(--color-danger);
  font-size: var(--font-size-sm);
}

.viewer-facts {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  padding: var(--space-4);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-lg);
  background: var(--color-surface-raised);
}

.viewer-fact {
  display: flex;
  justify-content: space-between;
  gap: var(--space-4);
}

.viewer-fact dt {
  color: var(--color-text-muted);
  font-size: var(--font-size-sm);
}

.viewer-fact dd {
  margin: 0;
  color: var(--color-text-heading);
  font-size: var(--font-size-sm);
  font-variant-numeric: tabular-nums;
}
</style>
