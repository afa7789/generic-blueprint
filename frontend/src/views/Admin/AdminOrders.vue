<template>
  <div class="admin-orders">
    <div class="page-header">
      <h1>Orders</h1>
    </div>

    <div class="filter-row">
      <select v-model="statusFilter" class="input input-sm u-focus-ring">
        <option value="">All Statuses</option>
        <option value="pending">Pending</option>
        <option value="paid">Paid</option>
        <option value="shipped">Shipped</option>
        <option value="delivered">Delivered</option>
        <option value="cancelled">Cancelled</option>
        <option value="awaiting_approval">Awaiting PIX Approval</option>
      </select>
    </div>

    <div v-if="actionError" class="error" role="alert">{{ actionError }}</div>

    <DataTable
      table-id="admin-orders"
      caption="Orders"
      row-key="id"
      :columns="columns"
      :rows="filteredOrders"
      :loading="loading"
      :error="error"
      :page-size="10"
      empty-text="No orders found."
    >
      <template #cell="{ row, column }">
        <span v-if="column.key === 'id'" class="order-id">{{ row.id.slice(0, 8) }}...</span>
        <span v-else-if="column.key === 'user_email'">{{ row.user_email || '-' }}</span>
        <span v-else-if="column.key === 'total'">{{ formatCurrency(row.total) }}</span>
        <StatusBadge
          v-else-if="column.key === 'status'"
          :tone="statusTone(row.status)"
          :label="row.status"
        />
        <span v-else-if="column.key === 'created_at'">{{ formatDate(row.created_at) }}</span>
        <div v-else-if="column.key === 'actions'" class="actions">
          <a v-if="row.receipt_url" :href="row.receipt_url" target="_blank" class="btn-link">View Receipt</a>
          <button
            v-if="row.status === 'awaiting_approval'"
            class="btn btn-approve"
            @click="approvePix(row)"
          >Approve PIX</button>
          <button
            v-if="row.status === 'awaiting_approval'"
            class="btn btn-reject"
            @click="rejectPix(row)"
          >Reject</button>
          <select v-model="row.status" @change="updateStatus(row)" class="input input-sm status-select u-focus-ring">
            <option value="pending">Pending</option>
            <option value="awaiting_approval">Awaiting Approval</option>
            <option value="paid">Paid</option>
            <option value="shipped">Shipped</option>
            <option value="delivered">Delivered</option>
            <option value="cancelled">Cancelled</option>
          </select>
        </div>
      </template>
    </DataTable>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { api } from '../../services/api'
import { formatCurrency } from '../../utils/currency'
import DataTable from '../../components/common/DataTable.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { formatDate } from '../../utils/format'
import type { DataTableColumn } from '../../components/common/tablePreferences'

interface Order {
  id: string
  user_email: string | null
  total: number
  status: string
  created_at: string
  payment_method?: string | null
  receipt_url?: string | null
}

const columns: DataTableColumn[] = [
  { key: 'id', label: 'Order ID', sortable: true, width: 120 },
  { key: 'user_email', label: 'Customer', sortable: true },
  { key: 'total', label: 'Total', sortable: true, width: 120 },
  { key: 'status', label: 'Status', sortable: true, width: 160 },
  { key: 'created_at', label: 'Date', sortable: true, width: 140 },
  { key: 'actions', label: 'Actions', width: 260 },
]

const orders = ref<Order[]>([])
const loading = ref(false)
const error = ref('')
const actionError = ref('')
const statusFilter = ref('')

const STATUS_TONES: Record<string, 'neutral' | 'info' | 'success' | 'warning' | 'danger'> = {
  pending: 'warning',
  awaiting_approval: 'info',
  paid: 'success',
  shipped: 'info',
  delivered: 'success',
  cancelled: 'danger',
}

function statusTone(status: string) {
  return STATUS_TONES[status] ?? 'neutral'
}

const filteredOrders = computed(() => {
  if (!statusFilter.value) return orders.value
  return orders.value.filter(o => o.status === statusFilter.value)
})

async function fetchOrders() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.get<{ data: Order[] }>('/api/v1/admin/orders')
    orders.value = data.data || []
  } catch (e: unknown) {
    error.value = e instanceof Error ? e.message : 'Failed to load orders'
  } finally {
    loading.value = false
  }
}

async function updateStatus(order: Order) {
  actionError.value = ''
  try {
    await api.put(`/api/v1/admin/orders/${order.id}/status`, { status: order.status })
  } catch (e: unknown) {
    actionError.value = e instanceof Error ? e.message : 'Failed to update status'
    await fetchOrders()
  }
}

async function approvePix(order: Order) {
  actionError.value = ''
  try {
    await api.put(`/api/v1/admin/orders/${order.id}/approve-pix`)
    order.status = 'paid'
  } catch (e: unknown) {
    actionError.value = e instanceof Error ? e.message : 'Failed to approve PIX'
  }
}

async function rejectPix(order: Order) {
  actionError.value = ''
  try {
    await api.put(`/api/v1/admin/orders/${order.id}/status`, { status: 'cancelled' })
    order.status = 'cancelled'
  } catch (e: unknown) {
    actionError.value = e instanceof Error ? e.message : 'Failed to reject order'
  }
}

onMounted(fetchOrders)
</script>

<style scoped>
.admin-orders {
  padding: var(--space-8);
  text-align: left;
}

.page-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: var(--space-4);
}

.page-header h1 {
  margin: 0;
}

.filter-row {
  margin-bottom: var(--space-5);
}

.input-sm {
  padding: var(--space-1) var(--space-2);
  font-size: var(--font-size-xs);
}

.order-id {
  font-family: var(--font-mono);
  font-size: var(--font-size-xs);
}

.actions {
  display: flex;
  gap: var(--space-2);
}

.status-select {
  width: auto;
}

.btn-approve {
  background: var(--color-success-bg);
  color: var(--color-success);
  border: 1px solid var(--color-success);
}

.btn-approve:hover {
  background: color-mix(in srgb, var(--color-success) 30%, transparent);
}

.btn-reject {
  background: var(--color-danger-bg);
  color: var(--color-danger);
  border: 1px solid var(--color-danger);
}

.btn-reject:hover {
  background: color-mix(in srgb, var(--color-danger) 20%, transparent);
}

.btn-link {
  font-size: var(--font-size-xs);
  color: var(--color-accent);
  text-decoration: underline;
}

.input {
  padding: var(--space-2) var(--space-3);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-md);
  background: var(--color-surface);
  color: var(--color-text-heading);
  font-size: var(--font-size-sm);
  box-sizing: border-box;
  font-family: inherit;
}
</style>
