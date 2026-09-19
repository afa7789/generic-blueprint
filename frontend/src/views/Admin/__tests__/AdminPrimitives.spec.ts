import { describe, it, expect, beforeEach, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

/**
 * FEAT-092 / FEAT-095 — the admin views render the shared primitives and format
 * dates through the central module.
 *
 * AdminOrders already owns the DataTable integration; this suite proves the same
 * view now paints its status column with the StatusBadge primitive and renders
 * every date through `utils/format.ts`, whose fixed zone makes the output
 * independent from the client machine. AdminConfig covers the EmptyState
 * adoption (its flags panel swaps to the primitive when the API returns none).
 */

const storage: Record<string, string> = {}
vi.stubGlobal('localStorage', {
  getItem: (key: string) => storage[key] ?? null,
  setItem: (key: string, value: string) => {
    storage[key] = value
  },
  removeItem: (key: string) => {
    delete storage[key]
  },
  clear: () => {
    Object.keys(storage).forEach(key => delete storage[key])
  },
})

const { mockGet } = vi.hoisted(() => ({ mockGet: vi.fn() }))
vi.mock('../../../services/api', () => ({
  api: { get: mockGet, put: vi.fn(), delete: vi.fn(), post: vi.fn() },
}))

import AdminOrders from '../AdminOrders.vue'
import AdminConfig from '../AdminConfig.vue'
import DataTable from '../../../components/common/DataTable.vue'
import StatusBadge from '../../../components/common/StatusBadge.vue'
import EmptyState from '../../../components/common/EmptyState.vue'
import { useAuthStore } from '../../../stores/auth'
import { FORMAT_TIME_ZONE, formatDate } from '../../../utils/format'

/** 02:30Z is the 14th in São Paulo (UTC-3) and the 15th in UTC/+13. */
const CROSS_ZONE_INSTANT = '2026-01-15T02:30:00Z'

interface Order {
  id: string
  user_email: string
  total: number
  status: string
  created_at: string
  receipt_url: null
}

const paidOrder: Order = {
  id: 'order-0000-0000-0000-01',
  user_email: 'buyer@blueprint.dev',
  total: 42,
  status: 'paid',
  created_at: CROSS_ZONE_INSTANT,
  receipt_url: null,
}

function signIn() {
  useAuthStore().user = { id: 'admin-1', email: 'admin@blueprint.dev', name: 'Admin', role: 'admin' }
}

async function mountOrders(orders: Order[]) {
  mockGet.mockResolvedValue({ data: orders })
  signIn()
  const wrapper = mount(AdminOrders)
  await flushPromises()
  return wrapper
}

describe('admin views use the shared primitives', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    mockGet.mockReset()
  })

  it('AdminOrders paints its status column with StatusBadge inside the DataTable', async () => {
    const wrapper = await mountOrders([paidOrder])

    expect(wrapper.findComponent(DataTable).exists()).toBe(true)
    const statusCell = wrapper.find('tbody td[data-column="status"]')
    expect(statusCell.findComponent(StatusBadge).exists()).toBe(true)
    expect(statusCell.find('.status-badge').text()).toBe('paid')
  })

  it('AdminOrders formats the date through the shared module, pinned to its zone', async () => {
    const wrapper = await mountOrders([paidOrder])

    const rendered = wrapper.find('tbody td[data-column="created_at"]').text()
    expect(rendered).toBe(formatDate(CROSS_ZONE_INSTANT))
    expect(rendered).toBe('14/01/2026')

    // A formatter pinned to the client's own zone would disagree: UTC reads the 15th.
    const inUtc = new Intl.DateTimeFormat('pt-BR', {
      day: '2-digit',
      month: '2-digit',
      year: 'numeric',
      timeZone: 'UTC',
    }).format(new Date(CROSS_ZONE_INSTANT))
    expect(inUtc).toBe('15/01/2026')
    expect(rendered).not.toBe(inUtc)
    expect(FORMAT_TIME_ZONE).toBe('America/Sao_Paulo')
  })

  it('AdminConfig falls back to the shared EmptyState when the flags list is empty', async () => {
    mockGet.mockImplementation((url: string) => {
      if (url.includes('/config/env')) {
        return Promise.resolve({ data: [{ key: 'STRIPE_KEY', value: 'sk_live', is_set: true, is_secret: true, category: 'payments', description: 'Stripe key', required: true }] })
      }
      return Promise.resolve([])
    })
    const wrapper = mount(AdminConfig)
    await flushPromises()

    const empty = wrapper.findComponent(EmptyState)
    expect(empty.exists()).toBe(true)
    expect(empty.text()).toContain('No feature flags found.')
    // the ENV table still states each variable's state with the badge primitive
    expect(wrapper.findAllComponents(StatusBadge).map(badge => badge.text())).toContain('Set')
  })
})
