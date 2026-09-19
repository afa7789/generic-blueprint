<template>
  <div class="operator-page">
    <h1>Operator Dashboard</h1>

    <div v-if="error" class="error">{{ error }}</div>
    <div v-if="loading">Loading...</div>

    <template v-else>
      <table v-if="orders.length > 0" class="admin-table">
        <thead>
          <tr>
            <th>Order ID</th>
            <th>Customer</th>
            <th>Total</th>
            <th>Date</th>
            <th>Actions</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="order in orders" :key="order.id">
            <td class="mono">{{ order.id }}</td>
            <td>{{ order.user_email || '—' }}</td>
            <td>{{ formatCurrency(order.total) }}</td>
            <td>{{ formatDate(order.created_at) }}</td>
            <td class="actions-cell">
              <a
                v-if="order.receipt_url"
                :href="order.receipt_url"
                target="_blank"
                class="receipt-link"
              >View Receipt</a>
              <template v-if="shippingOrderId === order.id">
                <div class="inline-form">
                  <input
                    v-model="trackingCode"
                    type="text"
                    class="input"
                    placeholder="Tracking code"
                  />
                  <button class="btn btn-primary" :disabled="actionLoading" @click="submitShipped(order.id)">
                    {{ actionLoading ? 'Saving...' : 'Confirm' }}
                  </button>
                  <button class="btn btn-secondary" @click="shippingOrderId = null">Cancel</button>
                </div>
                <div v-if="actionError" class="action-error">{{ actionError }}</div>
              </template>
              <template v-else>
                <button class="btn btn-primary" @click="startShipping(order.id)">
                  Mark Shipped
                </button>
                <button
                  v-if="order.payment_method === 'pix_manual'"
                  class="btn btn-secondary"
                  :disabled="actionLoading"
                  @click="approvePix(order.id)"
                >
                  Approve PIX
                </button>
              </template>
              <StatusBadge v-if="successOrderId === order.id" tone="success" label="Done" />
            </td>
          </tr>
        </tbody>
      </table>
      <EmptyState v-else title="No paid orders found." icon="fa-receipt" />
    </template>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { api } from '../../services/api'
import EmptyState from '../../components/common/EmptyState.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { formatCurrency } from '../../utils/currency'
import { formatDate } from '../../utils/format'

interface Order {
  id: string
  user_email?: string
  total: number
  created_at: string
  payment_method: string
  receipt_url?: string | null
}

const orders = ref<Order[]>([])
const loading = ref(false)
const error = ref('')
const actionLoading = ref(false)
const actionError = ref('')
const shippingOrderId = ref<string | null>(null)
const trackingCode = ref('')
const successOrderId = ref<string | null>(null)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.get<{ data: Order[] }>('/api/v1/admin/orders?status=paid')
    orders.value = data.data || []
  } catch (e: unknown) {
    error.value = e instanceof Error ? e.message : 'Failed to load orders'
  } finally {
    loading.value = false
  }
}

function startShipping(id: string) {
  shippingOrderId.value = id
  trackingCode.value = ''
  actionError.value = ''
}

async function submitShipped(id: string) {
  actionLoading.value = true
  actionError.value = ''
  try {
    await api.put(`/api/v1/admin/orders/${id}/status`, { status: 'shipped' })
    if (trackingCode.value) {
      await api.put(`/api/v1/admin/orders/${id}/tracking`, { tracking_code: trackingCode.value })
    }
    orders.value = orders.value.filter(o => o.id !== id)
    shippingOrderId.value = null
    successOrderId.value = id
    setTimeout(() => { successOrderId.value = null }, 3000)
  } catch (e: unknown) {
    actionError.value = e instanceof Error ? e.message : 'Failed to update order'
  } finally {
    actionLoading.value = false
  }
}

async function approvePix(id: string) {
  actionLoading.value = true
  actionError.value = ''
  try {
    await api.put(`/api/v1/admin/orders/${id}/approve-pix`)
    orders.value = orders.value.filter(o => o.id !== id)
    successOrderId.value = id
    setTimeout(() => { successOrderId.value = null }, 3000)
  } catch (e: unknown) {
    actionError.value = e instanceof Error ? e.message : 'Failed to approve PIX'
  } finally {
    actionLoading.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.operator-page {
  padding: 32px;
  text-align: left;
}

.admin-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 14px;
}

.admin-table th,
.admin-table td {
  text-align: left;
  padding: 10px 12px;
  border-bottom: 1px solid var(--color-border);
}

.admin-table th {
  color: var(--color-text);
  font-weight: 500;
  font-size: 12px;
  text-transform: uppercase;
  letter-spacing: 0.05em;
}

.mono {
  font-family: var(--font-mono);
  font-size: 12px;
  max-width: 80px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.actions-cell {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.inline-form {
  display: flex;
  gap: 8px;
  align-items: center;
  flex-wrap: wrap;
}

.input {
  padding: 6px 10px;
  border: 1px solid var(--color-border);
  border-radius: 6px;
  background: var(--color-surface);
  color: var(--color-text-heading);
  font-size: 13px;
}

.action-error {
  color: var(--color-danger);
  font-size: 13px;
  width: 100%;
}

.receipt-link {
  font-size: 12px;
  color: var(--color-accent);
  text-decoration: underline;
}

</style>
