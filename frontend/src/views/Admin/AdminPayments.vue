<template>
  <div>
    <HelperBox
      title="Payments"
      description="Configure payment methods and monitor transactions. Stripe requires a secret key, PIX manual uses admin approval."
      envVar="STRIPE_KEY, STRIPE_WEBHOOK_SECRET"
      featureFlag="payments_stripe, payments_pix, pix_auto_enabled, pix_manual_enabled"
    />

    <h2>Payment Methods</h2>

    <!-- Section 1: Payment Methods Status -->
    <div class="methods-grid">
      <DataCard
        :hint="stripeConfigured ? 'STRIPE_KEY is configured' : 'STRIPE_KEY not set — configure in Config / ENV'"
      >
        <template #header>
          <p class="method-title"><i class="fas fa-credit-card" aria-hidden="true"></i> Stripe</p>
        </template>
        <template #actions>
          <StatusBadge :tone="stripeTone" :label="stripeStatusLabel" />
        </template>
      </DataCard>

      <DataCard hint="Requires gateway integration">
        <template #header>
          <p class="method-title"><i class="fas fa-bolt" aria-hidden="true"></i> PIX Auto</p>
        </template>
        <template #actions>
          <StatusBadge :tone="pixAutoFlag ? 'success' : 'neutral'" :label="pixAutoFlag ? 'Enabled' : 'Disabled'" />
        </template>
      </DataCard>

      <DataCard hint="Admin approval workflow">
        <template #header>
          <p class="method-title"><i class="fas fa-file-invoice" aria-hidden="true"></i> PIX Manual</p>
        </template>
        <template #actions>
          <StatusBadge :tone="pixManualFlag ? 'success' : 'neutral'" :label="pixManualFlag ? 'Enabled' : 'Disabled'" />
        </template>
      </DataCard>
    </div>

    <!-- Section 2: Quick Actions -->
    <h2>Quick Actions</h2>
    <div class="quick-actions">
      <router-link to="/admin/orders" class="action-card">
        <i class="fas fa-hourglass-half"></i>
        <span>View Orders Awaiting PIX Approval</span>
      </router-link>
      <router-link to="/admin/features" class="action-card">
        <i class="fas fa-toggle-on"></i>
        <span>Manage Feature Flags</span>
      </router-link>
      <router-link to="/admin/config" class="action-card">
        <i class="fas fa-key"></i>
        <span>Configure Stripe Key</span>
      </router-link>
    </div>

    <!-- Section PIX Configuration -->
    <h2>PIX Configuration</h2>
    <div v-if="pixSaveError" class="error">{{ pixSaveError }}</div>
    <div v-if="pixSaveSuccess" class="success">PIX config saved.</div>
    <section class="section-card">
      <div class="pix-form">
        <label>PIX Key Type
          <select v-model="pixForm.key_type" class="input">
            <option value="cpf">CPF</option>
            <option value="email">Email</option>
            <option value="phone">Phone</option>
            <option value="random">Random Key</option>
          </select>
        </label>
        <label>PIX Key
          <input v-model="pixForm.pix_key" class="input" placeholder="Your PIX key (CPF, email, phone, or random)" />
        </label>
        <label>Beneficiary Name (max 25 chars)
          <input v-model="pixForm.beneficiary" class="input" maxlength="25" placeholder="Joao Silva" />
        </label>
        <label>City (max 15 chars)
          <input v-model="pixForm.city" class="input" maxlength="15" placeholder="SAO PAULO" />
        </label>
        <button class="btn-primary" @click="savePixConfig">Save PIX Config</button>
      </div>
    </section>

    <!-- Section 3: Payment Flags -->
    <h2>Payment Feature Flags</h2>
    <div v-if="flagsError" class="error">{{ flagsError }}</div>
    <div v-if="flagsLoading">Loading flags...</div>
    <div v-else class="flag-list">
      <div v-for="flag in paymentFlags" :key="flag.key" class="flag-row">
        <div class="flag-info">
          <span class="flag-key">{{ flag.key }}</span>
          <StatusBadge :tone="flag.enabled ? 'success' : 'neutral'" :label="flag.enabled ? 'Enabled' : 'Disabled'" />
        </div>
        <label class="toggle">
          <input type="checkbox" :checked="flag.enabled" @change="toggleFlag(flag, ($event.target as HTMLInputElement).checked)" />
          <span class="slider"></span>
        </label>
      </div>
      <EmptyState v-if="paymentFlags.length === 0 && !flagsLoading" title="No payment flags found." icon="fa-flag" />
    </div>

    <!-- Section 4: Recent Payments -->
    <h2>Recent Payments</h2>
    <div v-if="ordersError" class="error">{{ ordersError }}</div>
    <div v-if="ordersLoading">Loading orders...</div>
    <table v-else class="data-table">
      <thead>
        <tr>
          <th>Order ID</th>
          <th>Date</th>
          <th>Payment Method</th>
          <th>Status</th>
          <th>Total</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="recentOrders.length === 0">
          <td colspan="5"><EmptyState title="No recent payment activity." icon="fa-receipt" /></td>
        </tr>
        <tr v-for="order in recentOrders" :key="order.id">
          <td class="order-id">{{ order.id.slice(0, 8) }}...</td>
          <td>{{ formatDate(order.created_at) }}</td>
          <td>{{ order.payment_method || '—' }}</td>
          <td>
            <StatusBadge :tone="orderTone(order.status)" :label="order.status" />
          </td>
          <td>{{ formatCurrency(order.total) }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { api } from '../../services/api'
import HelperBox from '../../components/admin/HelperBox.vue'
import DataCard from '../../components/common/DataCard.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import EmptyState from '../../components/common/EmptyState.vue'
import { setFeatureFlagEnabled } from '../../services/featureFlags'
import { refreshSiteModules } from '../../services/siteModules'
import { formatCurrency } from '../../utils/currency'
import { formatDate } from '../../utils/format'

interface Flag {
  key: string
  enabled: boolean
}

interface Order {
  id: string
  created_at: string
  payment_method: string | null
  status: string
  total: number
}

const PAYMENT_FLAG_KEYS = ['payments_stripe', 'payments_pix', 'pix_auto_enabled', 'pix_manual_enabled']

const allFlags = ref<Flag[]>([])
const flagsLoading = ref(false)
const flagsError = ref('')

const recentOrders = ref<Order[]>([])
const ordersLoading = ref(false)
const ordersError = ref('')

const stripeConfigured = ref(false)

interface PixForm {
  key_type: string
  pix_key: string
  beneficiary: string
  city: string
}
const pixForm = ref<PixForm>({ key_type: 'random', pix_key: '', beneficiary: '', city: '' })
const pixSaveError = ref('')
const pixSaveSuccess = ref(false)

const paymentFlags = computed(() =>
  allFlags.value.filter(f => PAYMENT_FLAG_KEYS.includes(f.key))
)

const stripeFlag = computed(() => allFlags.value.find(f => f.key === 'payments_stripe')?.enabled ?? false)
const pixAutoFlag = computed(() => allFlags.value.find(f => f.key === 'pix_auto_enabled')?.enabled ?? false)
const pixManualFlag = computed(() => allFlags.value.find(f => f.key === 'pix_manual_enabled')?.enabled ?? false)

const stripeStatus = computed(() => {
  if (!stripeFlag.value) return 'gray'
  return stripeConfigured.value ? 'green' : 'yellow'
})

const stripeStatusLabel = computed(() => {
  if (!stripeFlag.value) return 'Disabled'
  return stripeConfigured.value ? 'Enabled & Configured' : 'Enabled (missing STRIPE_KEY)'
})

const STRIPE_TONES = { gray: 'neutral', green: 'success', yellow: 'warning' } as const
const stripeTone = computed(() => STRIPE_TONES[stripeStatus.value])

const STATUS_TONES: Record<string, 'neutral' | 'info' | 'success' | 'warning' | 'danger'> = {
  pending: 'warning',
  awaiting_approval: 'info',
  paid: 'success',
  shipped: 'info',
  delivered: 'success',
  cancelled: 'danger',
}

function orderTone(status: string) {
  return STATUS_TONES[status] ?? 'neutral'
}

async function loadFlags() {
  flagsLoading.value = true
  flagsError.value = ''
  try {
    allFlags.value = await api.get<Flag[]>('/api/v1/admin/features')
  } catch (e: unknown) {
    flagsError.value = e instanceof Error ? e.message : 'Failed to load feature flags'
  } finally {
    flagsLoading.value = false
  }
}

async function loadEnv() {
  try {
    const envData = await api.get<{ data: Array<{ key: string; is_set: boolean }> }>('/api/v1/admin/config/env')
    stripeConfigured.value = envData.data.find(e => e.key === 'STRIPE_KEY')?.is_set ?? false
  } catch {
    // non-fatal
  }
}

async function loadOrders() {
  ordersLoading.value = true
  ordersError.value = ''
  try {
    const data = await api.get<{ data: Order[] }>('/api/v1/admin/orders?limit=10')
    const all = data.data || []
    recentOrders.value = all.filter(o => o.payment_method).slice(0, 10)
  } catch (e: unknown) {
    ordersError.value = e instanceof Error ? e.message : 'Failed to load orders'
  } finally {
    ordersLoading.value = false
  }
}

async function toggleFlag(flag: Flag, enabled: boolean) {
  try {
    await api.put(`/api/v1/admin/features/${flag.key}`, { enabled })
    flag.enabled = enabled
    setFeatureFlagEnabled(flag.key, enabled)
    await refreshSiteModules()
  } catch (e: unknown) {
    flagsError.value = e instanceof Error ? e.message : 'Failed to update flag'
  }
}

async function loadPixConfig() {
  try {
    const data = await api.get<PixForm>('/api/v1/admin/pix-config')
    pixForm.value = { key_type: data.key_type || 'random', pix_key: data.pix_key || '', beneficiary: data.beneficiary || '', city: data.city || '' }
  } catch {
    // non-fatal
  }
}

async function savePixConfig() {
  pixSaveError.value = ''
  pixSaveSuccess.value = false
  try {
    await api.put('/api/v1/admin/pix-config', pixForm.value)
    pixSaveSuccess.value = true
    setTimeout(() => { pixSaveSuccess.value = false }, 3000)
  } catch (e: unknown) {
    pixSaveError.value = e instanceof Error ? e.message : 'Failed to save PIX config'
  }
}

onMounted(async () => {
  await Promise.all([loadFlags(), loadEnv(), loadOrders(), loadPixConfig()])
})
</script>

<style scoped>
h2 {
  margin: 28px 0 14px;
  font-size: 16px;
  color: var(--color-text-heading);
}

/* Method Cards */
.methods-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
  gap: 14px;
  margin-bottom: 8px;
}

.method-title {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  margin: 0;
  color: var(--color-text-heading);
  font-size: var(--font-size-sm);
  font-weight: var(--font-weight-semibold);
}

/* Quick Actions */
.quick-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 8px;
}

.action-card {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 16px;
  background: var(--color-surface-sunken);
  border: 1px solid var(--color-border);
  border-radius: 6px;
  color: var(--color-accent);
  text-decoration: none;
  font-size: 13px;
  transition: background 0.15s;
}

.action-card:hover {
  background: var(--color-accent-bg);
  border-color: var(--color-accent-border);
}

.action-card i {
  font-size: 13px;
  opacity: 0.8;
}

/* Flag list */
.flag-list {
  display: flex;
  flex-direction: column;
  gap: 0;
  margin-bottom: 8px;
}

.flag-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 14px 0;
  border-bottom: 1px solid var(--color-border);
}

.flag-info {
  display: flex;
  align-items: center;
  gap: 12px;
}

.flag-key {
  font-family: var(--font-mono);
  font-size: 14px;
  color: var(--color-text-heading);
}

.flag-status {
  font-size: 12px;
  padding: 2px 8px;
  border-radius: 4px;
}
.flag-status.enabled { background: var(--color-success-bg); color: var(--color-success); }
.flag-status.disabled { background: var(--color-surface-sunken); color: var(--color-text); }

.toggle {
  position: relative;
  display: inline-block;
  width: 44px;
  height: 24px;
  cursor: pointer;
}
.toggle input { opacity: 0; width: 0; height: 0; }
.slider {
  position: absolute;
  inset: 0;
  background: var(--color-border);
  border-radius: 24px;
  transition: background 0.2s;
}
.slider::before {
  content: '';
  position: absolute;
  height: 18px;
  width: 18px;
  left: 3px;
  top: 3px;
  background: white;
  border-radius: 50%;
  transition: transform 0.2s;
}
.toggle input:checked + .slider { background: var(--color-accent); }
.toggle input:checked + .slider::before { transform: translateX(20px); }

/* Data table */
.data-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 14px;
}
.data-table th,
.data-table td {
  text-align: left;
  padding: 12px 16px;
  border-bottom: 1px solid var(--color-border);
}
.data-table th {
  color: var(--color-text);
  font-weight: 500;
  background: var(--color-surface-sunken);
  font-size: 11px;
  text-transform: uppercase;
  letter-spacing: 0.05em;
}
.data-table tr:hover td { background: var(--color-surface-subtle); }

.order-id { font-family: monospace; font-size: 12px; }

.section-card {
  background: var(--color-surface-sunken);
  border: 1px solid var(--color-border);
  border-radius: 8px;
  padding: 20px;
  margin-bottom: 8px;
}

.pix-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.pix-form label {
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: 13px;
  color: var(--color-text);
  font-weight: 500;
}

.input {
  padding: 8px 12px;
  border: 1px solid var(--color-border);
  border-radius: 6px;
  background: var(--color-surface);
  color: var(--color-text-heading);
  font-size: 14px;
  width: 100%;
  box-sizing: border-box;
}

.btn-primary {
  align-self: flex-start;
}

.success {
  color: var(--color-success);
  padding: 10px 12px;
  border: 1px solid var(--color-success);
  border-radius: 6px;
  font-size: 13px;
  margin-bottom: 12px;
}

</style>
