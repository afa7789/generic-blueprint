<template>
  <div class="orders-page">
    <h1>My Orders</h1>

    <div v-if="successMessage" class="success-banner">{{ successMessage }}</div>

    <div v-if="loading" class="loading">Loading orders...</div>
    <div v-else-if="error" class="error">{{ error }}</div>
    <EmptyState
      v-else-if="orders.length === 0"
      title="No orders yet."
      description="Your orders will appear here after you check out."
      icon="fa-receipt"
    >
      <router-link to="/store">Start shopping</router-link>
    </EmptyState>
    <div v-else class="orders-list">
      <div v-for="order in orders" :key="order.id" class="order-card">
        <div class="order-header">
          <div>
            <span class="order-id">#{{ order.id.slice(0, 8) }}</span>
            <span class="order-date">{{ formatDate(order.created_at) }}</span>
          </div>
          <StatusBadge :tone="orderTone(order.status)" :label="order.status" />
        </div>
        <div class="order-body">
          <div class="order-total">
            <span>Total:</span>
            <strong>{{ formatCurrency(order.total) }}</strong>
          </div>
          <div v-if="order.tracking_code" class="tracking">
            Tracking: <code>{{ order.tracking_code }}</code>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../../services/api'
import StatusBadge from '../../components/common/StatusBadge.vue'
import EmptyState from '../../components/common/EmptyState.vue'
import { formatCurrency } from '../../utils/currency'
import { formatDate } from '../../utils/format'

interface Order {
  id: string
  created_at: string
  status: string
  total: number
  tracking_code: string | null
}

const route = useRoute()
const orders = ref<Order[]>([])
const loading = ref(false)
const error = ref('')
const successMessage = ref('')

async function fetchOrders() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.get<{ data: Order[] }>('/api/v1/orders/me')
    orders.value = data.data || []
  } catch (e: unknown) {
    error.value = e instanceof Error ? e.message : 'Failed to load orders'
  } finally {
    loading.value = false
  }
}

const ORDER_TONES: Record<string, 'neutral' | 'info' | 'success' | 'warning' | 'danger'> = {
  pending: 'warning',
  paid: 'success',
  shipped: 'info',
  delivered: 'success',
  cancelled: 'danger',
}

function orderTone(status: string) {
  return ORDER_TONES[status] ?? 'neutral'
}

onMounted(async () => {
  await fetchOrders()

  const orderId = typeof route.query.order === 'string' ? route.query.order : ''
  const shortId = orderId.slice(0, 8)
  const claimsPayment =
    route.query.redirect_status === 'succeeded' || route.query.payment === 'success'

  if (claimsPayment) {
    // Never trust query params as proof of payment; verify against the loaded order.
    const confirmedOrder = orderId ? orders.value.find(o => o.id === orderId) : null
    if (confirmedOrder?.status === 'paid') {
      successMessage.value = shortId
        ? `Payment confirmed for order #${shortId}.`
        : 'Payment confirmed.'
      setTimeout(() => { successMessage.value = '' }, 6000)
    }
  } else if (route.query.success) {
    successMessage.value = 'Order placed successfully!'
    setTimeout(() => { successMessage.value = '' }, 5000)
  }
})
</script>

<style scoped>
.orders-page {
  padding: 32px;
  text-align: left;
  max-width: 800px;
  margin: 0 auto;
}

.success-banner {
  background: var(--color-success-bg);
  border: 1px solid var(--color-success);
  border-radius: 6px;
  padding: 12px 16px;
  color: var(--color-success);
  margin-bottom: 20px;
}

.orders-list {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.order-card {
  border: 1px solid var(--color-border);
  border-radius: 8px;
  overflow: hidden;
}

.order-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 16px 20px;
  background: var(--color-surface-sunken);
  border-bottom: 1px solid var(--color-border);
}

.order-id {
  font-family: var(--font-mono);
  font-weight: 600;
  color: var(--color-text-heading);
  margin-right: 12px;
}

.order-date {
  font-size: 13px;
  color: var(--color-text);
}

.order-body {
  padding: 16px 20px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
}

.order-total {
  font-size: 15px;
  color: var(--color-text);
  display: flex;
  gap: 8px;
  align-items: center;
}

.order-total strong {
  color: var(--color-text-heading);
}

.tracking {
  font-size: 13px;
  color: var(--color-text);
}

@media (max-width: 600px) {
  .orders-page {
    padding: 20px;
  }
}
</style>
