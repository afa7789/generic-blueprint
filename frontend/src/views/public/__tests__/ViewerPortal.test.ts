import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'

const mocks = vi.hoisted(() => ({ apiGet: vi.fn() }))

vi.mock('../../../services/api', () => ({
  api: { get: mocks.apiGet, post: vi.fn(), put: vi.fn(), delete: vi.fn() },
  ApiError: class ApiError extends Error {
    status: number
    code: string
    constructor(status: number, message: string) {
      super(message)
      this.status = status
      this.code = `HTTP_${status}`
    }
  },
}))

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { token: 'share-token-1' }, meta: { public: true } }),
}))

import ViewerPortal from '../ViewerPortal.vue'
import { ApiError } from '../../../services/api'

describe('ViewerPortal — token-gated read-only page', () => {
  beforeEach(() => {
    mocks.apiGet.mockReset()
  })

  it('reads the shared order from the public viewer endpoint and renders it read-only', async () => {
    mocks.apiGet.mockResolvedValue({
      id: 'order-1',
      status: 'paid',
      total: 149.9,
      tracking_code: 'BR123456789',
      created_at: '2026-01-05T12:00:00Z',
      updated_at: '2026-01-05T12:00:00Z',
      read_only: true,
    })

    const wrapper = mount(ViewerPortal)
    await flushPromises()

    expect(mocks.apiGet).toHaveBeenCalledWith('/api/v1/public/viewer/share-token-1')
    expect(wrapper.get('[data-testid="viewer-order-id"]').text()).toBe('order-1')
    expect(wrapper.get('[data-testid="viewer-order-status"]').text()).toBe('paid')
    expect(wrapper.get('[data-testid="viewer-order-tracking"]').text()).toBe('BR123456789')
    expect(wrapper.get('[data-testid="viewer-readonly-note"]').text()).toContain('Read-only')
    expect(wrapper.find('[data-testid="viewer-error"]').exists()).toBe(false)

    // A página não oferece nenhuma ação de escrita.
    expect(wrapper.findAll('button')).toHaveLength(0)
    expect(wrapper.findAll('input')).toHaveLength(0)
  })

  it('reports an invalid or expired link as a 404 without rendering order data', async () => {
    mocks.apiGet.mockRejectedValue(new ApiError(404, 'not found'))

    const wrapper = mount(ViewerPortal)
    await flushPromises()

    const alert = wrapper.get('[data-testid="viewer-error"]')
    expect(alert.text()).toContain('invalid or has expired')
    expect(alert.attributes('role')).toBe('alert')
    expect(wrapper.find('[data-testid="viewer-order-id"]').exists()).toBe(false)
  })

  it('keeps a generic message for failures that are not a rejected link', async () => {
    mocks.apiGet.mockRejectedValue(new ApiError(500, 'internal server error'))

    const wrapper = mount(ViewerPortal)
    await flushPromises()

    expect(wrapper.get('[data-testid="viewer-error"]').text()).toContain('could not load')
  })

  it('shows a live loading status before the token resolves', async () => {
    mocks.apiGet.mockResolvedValue({
      id: 'order-1',
      status: 'paid',
      total: 1,
      tracking_code: null,
      created_at: '2026-01-05T12:00:00Z',
      updated_at: '2026-01-05T12:00:00Z',
      read_only: true,
    })

    const wrapper = mount(ViewerPortal)
    // Sem await: o fetch ainda não resolveu, o estado de carregamento está no ar.
    expect(wrapper.get('[data-testid="viewer-loading"]').attributes('role')).toBe('status')

    await flushPromises()

    expect(wrapper.find('[data-testid="viewer-loading"]').exists()).toBe(false)
  })
})
