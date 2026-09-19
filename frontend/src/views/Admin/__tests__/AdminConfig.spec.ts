import { describe, it, expect, beforeEach, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'

const { mockGet } = vi.hoisted(() => ({ mockGet: vi.fn() }))
vi.mock('../../../services/api', () => ({
  api: { get: mockGet, put: vi.fn(), delete: vi.fn(), post: vi.fn() },
}))

import AdminConfig from '../AdminConfig.vue'

const ENV_VARS = [
  {
    key: 'APP_ENV',
    value: 'development',
    is_set: true,
    is_secret: false,
    category: 'app',
    description: 'Runtime environment',
    required: true,
  },
]

function answerWith() {
  mockGet.mockImplementation((path: string) =>
    path.includes('/config/env')
      ? Promise.resolve({ data: ENV_VARS })
      : Promise.resolve([{ id: 1, key: 'ai_blog_enabled', enabled: true }]),
  )
}

describe('AdminConfig', () => {
  beforeEach(() => {
    mockGet.mockReset()
  })

  it('renders the ENV table when the API answers', async () => {
    answerWith()
    const wrapper = mount(AdminConfig)
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('APP_ENV')
  })

  it('renders the error state and reloads the screen from its retry action', async () => {
    mockGet.mockRejectedValueOnce(new Error('config unavailable'))
    answerWith()
    const wrapper = mount(AdminConfig)
    await flushPromises()

    const alert = wrapper.get('[role="alert"]')
    expect(alert.text()).toContain('config unavailable')
    expect(wrapper.find('table').exists()).toBe(false)

    await alert.get('button').trigger('click')
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('APP_ENV')
  })
})
