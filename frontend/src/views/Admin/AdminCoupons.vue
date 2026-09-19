<template>
  <div class="admin-coupons">
    <div class="page-header">
      <h1>Coupons</h1>
      <button @click="openCreate" class="btn btn-primary">+ New Coupon</button>
    </div>

    <div v-if="loading" class="loading">Loading coupons...</div>
    <div v-else-if="error" class="error">{{ error }}</div>
    <table v-else class="data-table">
      <thead>
        <tr>
          <th>Code</th>
          <th>Type</th>
          <th>Value</th>
          <th>Uses</th>
          <th>Expires</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="coupons.length === 0">
          <td colspan="5"><EmptyState title="No coupons yet." icon="fa-ticket" /></td>
        </tr>
        <tr v-for="coupon in coupons" :key="coupon.id">
          <td class="coupon-code">{{ coupon.code }}</td>
          <td>
            <span v-if="coupon.discount_type === 'percentage'">percentage</span>
            <span v-else-if="coupon.discount_type === 'fixed'">fixed</span>
            <span v-else>unknown</span>
          </td>
          <td>{{ coupon.discount_type === 'percentage' ? `${coupon.discount_value}%` : (coupon.discount_type === 'fixed' ? formatCurrency(coupon.discount_value) : '-') }}</td>
          <td>{{ coupon.uses_count }} / {{ coupon.max_uses ?? '∞' }}</td>
          <td>{{ coupon.valid_until ? formatDate(coupon.valid_until) : 'Never' }}</td>
        </tr>
      </tbody>
    </table>

    <!-- Create Modal -->
    <div v-if="showForm" class="modal-overlay" @click.self="closeForm">
      <div class="modal">
        <h2>New Coupon</h2>

        <div class="form-group">
          <label>Code</label>
          <input v-model="form.code" type="text" class="input" placeholder="SAVE10" />
        </div>

        <div class="form-row">
          <div class="form-group">
            <label>Type</label>
            <select v-model="form.discount_type" class="input">
              <option value="percentage">Percent off</option>
              <option value="fixed">Fixed amount (R$)</option>
            </select>
          </div>
          <div class="form-group">
            <label>Value</label>
            <input v-model.number="form.discount_value" type="number" class="input" :placeholder="form.discount_type === 'percentage' ? '10' : '25'" />
          </div>
        </div>

        <div class="form-row">
          <div class="form-group">
            <label>Max Uses (blank = unlimited)</label>
            <input v-model.number="form.max_uses" type="number" class="input" placeholder="100" />
          </div>
          <div class="form-group">
            <label>Expires At (optional)</label>
            <input v-model="form.valid_until" type="date" class="input" />
          </div>
        </div>

        <p v-if="formError" class="field-error">{{ formError }}</p>

        <div class="modal-actions">
          <button @click="closeForm" class="btn btn-ghost">Cancel</button>
          <button @click="submitForm" class="btn btn-primary" :disabled="formSubmitting">
            {{ formSubmitting ? 'Saving...' : 'Create' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import EmptyState from '../../components/common/EmptyState.vue'
import { api } from '../../services/api'
import { formatCurrency } from '../../utils/currency'
import { formatDate } from '../../utils/format'

interface Coupon {
  id: string
  code: string
  discount_type: 'percentage' | 'fixed' | null
  discount_value: number
  used_count: number
  uses_count?: number
  max_uses: number | null
  valid_until: string | null
}

const coupons = ref<Coupon[]>([])
const loading = ref(false)
const error = ref('')
const showForm = ref(false)
const formSubmitting = ref(false)
const formError = ref('')

const form = ref({
  code: '',
  discount_type: 'percentage' as 'percentage' | 'fixed',
  discount_value: 0,
  max_uses: null as number | null,
  valid_until: '',
})

async function fetchCoupons() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.get<{ data: Coupon[] }>('/api/v1/admin/coupons')
    coupons.value = (data.data || []).map(coupon => ({
      ...coupon,
      uses_count: coupon.used_count,
    }))
  } catch (e: unknown) {
    error.value = e instanceof Error ? e.message : 'Failed to load coupons'
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.value = { code: '', discount_type: 'percentage', discount_value: 0, max_uses: null, valid_until: '' }
  formError.value = ''
  showForm.value = true
}

function closeForm() {
  showForm.value = false
}

async function submitForm() {
  formSubmitting.value = true
  formError.value = ''
  try {
    const payload = {
      code: form.value.code,
      discount_type: form.value.discount_type,
      discount_value: form.value.discount_value,
      max_uses: form.value.max_uses || null,
      valid_until: form.value.valid_until || null,
      is_active: true,
    }
    await api.post('/api/v1/admin/coupons', payload)
    await fetchCoupons()
    closeForm()
  } catch (e: unknown) {
    formError.value = e instanceof Error ? e.message : 'Failed to create coupon'
  } finally {
    formSubmitting.value = false
  }
}

onMounted(fetchCoupons)
</script>

<style scoped>
.admin-coupons {
  padding: 32px;
  text-align: left;
}

.page-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 24px;
}

.page-header h1 {
  margin: 0;
}

.loading {
  text-align: center;
  color: var(--color-text-muted);
  padding: 32px;
}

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
}

.data-table tr:hover td {
  background: var(--color-surface-subtle);
}

.coupon-code {
  font-family: monospace;
  font-weight: 600;
  letter-spacing: 0.05em;
}

.actions {
  display: flex;
  gap: 8px;
}

.form-row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
}

.form-group label {
  margin-bottom: 6px;
  display: block;
}

.input {
  width: 100%;
  padding: 10px 12px;
  border: 1px solid var(--color-border);
  border-radius: 6px;
  background: var(--color-surface);
  color: var(--color-text-heading);
  font-size: 14px;
  box-sizing: border-box;
  font-family: inherit;
}

.input:focus {
  outline: 2px solid var(--color-accent);
  outline-offset: -1px;
}

.field-error {
  color: var(--color-danger);
  font-size: 13px;
  margin: 8px 0 0;
}

</style>
