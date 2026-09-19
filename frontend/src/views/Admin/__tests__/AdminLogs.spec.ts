import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'

const { mockGet, streams } = vi.hoisted(() => ({
  mockGet: vi.fn(),
  streams: [] as string[],
}))

// API_URL vazio = base same-origin, o que o client compartilhado resolve quando
// VITE_API_URL não está definido (docker-compose.yml define VITE_API_URL: "").
vi.mock('../../../services/api', () => ({
  api: { get: mockGet, put: vi.fn(), post: vi.fn(), delete: vi.fn() },
  API_URL: '',
}))

class FakeEventSource {
  onmessage: ((event: MessageEvent) => void) | null = null
  onerror: (() => void) | null = null
  url: string

  constructor(url: string) {
    this.url = url
    streams.push(url)
  }

  close() {}
}

import AdminLogs from '../AdminLogs.vue'

describe('AdminLogs log stream', () => {
  beforeEach(() => {
    mockGet.mockReset()
    mockGet.mockImplementation((path: string) =>
      path.includes('/logs/config')
        ? Promise.resolve({ retention_days: 30, min_level: 'debug' })
        : Promise.resolve({ data: [] }),
    )
    streams.length = 0
    vi.stubGlobal('EventSource', FakeEventSource)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('streams from the document origin when the API base is same-origin', async () => {
    const wrapper = mount(AdminLogs, {
      global: { stubs: { HelperBox: true, StatusBadge: true, EmptyState: true } },
    })
    await flushPromises()

    await wrapper.get('button').trigger('click')

    expect(streams).toHaveLength(1)
    const stream = new URL(streams[0])
    expect(stream.origin).toBe(window.location.origin)
    expect(stream.pathname).toBe('/api/v1/admin/logs/stream')
  })
})
