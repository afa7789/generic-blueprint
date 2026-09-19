<template>
  <div class="user-orders">
    <h2>Orders</h2>

    <div v-if="loading" class="loading">Loading...</div>
    <div v-else-if="error" class="error">{{ error }}</div>

    <table v-else-if="orders.length" class="orders-table">
      <thead>
        <tr>
          <th>Order ID</th>
          <th>Date</th>
          <th>Status</th>
          <th>Total</th>
          <th>Tracking</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="order in orders" :key="order.id">
          <td class="mono">#{{ order.id }}</td>
          <td>{{ formatDate(order.created_at) }}</td>
          <td><StatusBadge :tone="orderTone(order.status)" :label="order.status" /></td>
          <td>{{ formatCurrency(order.total) }}</td>
          <td>
            <a
              v-if="isUrl(order.tracking_code)"
              :href="order.tracking_code ?? ''"
              target="_blank"
              rel="noopener noreferrer"
              class="tracking-link"
            >{{ order.tracking_code }}</a>
            <span v-else>{{ order.tracking_code || '—' }}</span>
          </td>
        </tr>
      </tbody>
    </table>

    <EmptyState v-else title="No orders yet." description="Your orders will show up here after you check out." icon="fa-receipt" />
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { api } from '../../services/api'
import StatusBadge from '../../components/common/StatusBadge.vue'
import EmptyState from '../../components/common/EmptyState.vue'
import { formatCurrency } from '../../utils/currency'
import { formatDate } from '../../utils/format'

interface Order {
  id: number
  created_at: string
  status: string
  total: number
  tracking_code: string | null | undefined
}

const loading = ref(true)
const error = ref('')
const orders = ref<Order[]>([])

onMounted(async () => {
  try {
    const data = await api.get<{ data: Order[]; total: number }>('/api/v1/orders/me')
    orders.value = data.data ?? []
  } catch (e: unknown) {
    error.value = e instanceof Error ? e.message : 'Failed to load orders'
  } finally {
    loading.value = false
  }
})

const ORDER_TONES: Record<string, 'neutral' | 'info' | 'success' | 'warning' | 'danger'> = {
  pending: 'neutral',
  paid: 'info',
  shipped: 'warning',
  delivered: 'success',
  cancelled: 'danger',
}

function orderTone(status: string) {
  return ORDER_TONES[status] ?? 'neutral'
}

function isUrl(val: string | null | undefined): boolean {
  if (!val) return false
  try {
    const u = new URL(val)
    return u.protocol === 'http:' || u.protocol === 'https:'
  } catch {
    return false
  }
}
</script>

<style scoped>
.user-orders h2 {
  margin: 0 0 24px;
}

.orders-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 14px;
}

.orders-table th,
.orders-table td {
  text-align: left;
  padding: 10px 12px;
  border-bottom: 1px solid var(--color-border);
}

.orders-table th {
  font-size: 12px;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--color-text);
}

.mono {
  font-family: monospace;
}

.tracking-link {
  color: var(--color-accent);
  text-decoration: none;
  font-size: 13px;
}

.tracking-link:hover {
  text-decoration: underline;
}

</style>
