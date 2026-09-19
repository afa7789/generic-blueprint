import { describe, it, expect, beforeEach, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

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
import DataTable from '../../../components/common/DataTable.vue'
import { useAuthStore } from '../../../stores/auth'

interface Order {
  id: string
  user_email: string
  total: number
  status: string
  created_at: string
  receipt_url: null
}

function order(index: number): Order {
  return {
    id: `order-0000-0000-0000-${String(index).padStart(2, '0')}`,
    user_email: `buyer${index}@blueprint.dev`,
    total: index * 10,
    status: index % 2 === 0 ? 'paid' : 'pending',
    created_at: '2026-01-01T00:00:00.000Z',
    receipt_url: null,
  }
}

async function mountOrders(orders: Order[]) {
  mockGet.mockResolvedValue({ data: orders })
  useAuthStore().user = { id: 'admin-1', email: 'admin@blueprint.dev', name: 'Admin', role: 'admin' }
  const wrapper = mount(AdminOrders)
  await flushPromises()
  return wrapper
}

describe('AdminOrders', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    mockGet.mockReset()
  })

  it('renders the shared DataTable instead of its own table markup', async () => {
    const wrapper = await mountOrders([order(1), order(2)])

    expect(wrapper.findComponent(DataTable).exists()).toBe(true)
    expect(wrapper.find('table.data-table__table').exists()).toBe(true)
    expect(wrapper.find('table.data-table').exists()).toBe(false)
    expect(wrapper.findAll('tbody td[data-column="user_email"]').map(td => td.text())).toEqual([
      'buyer1@blueprint.dev',
      'buyer2@blueprint.dev',
    ])
  })

  it('sorts through the shared header control', async () => {
    const wrapper = await mountOrders([order(1), order(2), order(3)])
    const emails = () =>
      wrapper.findAll('tbody td[data-column="user_email"]').map(td => td.text())
    const totalHeader = wrapper.find('thead th[data-column="total"]')

    expect(emails()).toEqual([
      'buyer1@blueprint.dev',
      'buyer2@blueprint.dev',
      'buyer3@blueprint.dev',
    ])

    await totalHeader.find('button').trigger('click')
    expect(totalHeader.attributes('aria-sort')).toBe('ascending')
    expect(emails()).toEqual([
      'buyer1@blueprint.dev',
      'buyer2@blueprint.dev',
      'buyer3@blueprint.dev',
    ])

    await totalHeader.find('button').trigger('click')
    expect(totalHeader.attributes('aria-sort')).toBe('descending')
    expect(emails()).toEqual([
      'buyer3@blueprint.dev',
      'buyer2@blueprint.dev',
      'buyer1@blueprint.dev',
    ])
  })

  it('renders the shared empty state when the API returns no orders', async () => {
    const wrapper = await mountOrders([])

    expect(wrapper.find('td.data-table__empty').text()).toBe('No orders found.')
  })

  it('paginates the full order list', async () => {
    const wrapper = await mountOrders(Array.from({ length: 12 }, (_, index) => order(index + 1)))

    const nav = wrapper.find('nav[aria-label="Pagination"]')
    expect(nav.text()).toContain('Page 1 of 2')
    expect(wrapper.findAll('tbody td[data-column="user_email"]')).toHaveLength(10)

    await nav.findAll('button')[1].trigger('click')
    expect(nav.text()).toContain('Page 2 of 2')
    expect(wrapper.findAll('tbody td[data-column="user_email"]')).toHaveLength(2)
  })

  it('shows a load error through the shared error state', async () => {
    mockGet.mockRejectedValue(new Error('Failed to load orders'))
    useAuthStore().user = { id: 'admin-1', email: 'admin@blueprint.dev', name: 'Admin', role: 'admin' }
    const wrapper = mount(AdminOrders)
    await flushPromises()

    expect(wrapper.find('[role="alert"]').text()).toBe('Failed to load orders')
    expect(wrapper.find('table').exists()).toBe(false)
  })
})
