import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const { mockGet } = vi.hoisted(() => ({ mockGet: vi.fn() }))
vi.mock('../../../services/api', () => ({ api: { get: mockGet } }))

import AdminLayout from '../AdminLayout.vue'
import { useAuthStore } from '../../../stores/auth'
import { featureFlags, flagsLoaded, setFeatureFlagEnabled } from '../../../services/featureFlags'

const linkStub = { props: ['to'], template: '<a :href="to"><slot /></a>' }

async function mountAdmin(role: string | null) {
  mockGet.mockResolvedValue([])
  const auth = useAuthStore()
  auth.user = role
    ? { id: '1', email: 'admin@blueprint.dev', name: 'Admin', role }
    : null

  const wrapper = mount(AdminLayout, {
    global: { stubs: { 'router-link': linkStub, 'router-view': true } },
  })
  await flushPromises()
  return wrapper
}

function navHrefs(wrapper: VueWrapper): string[] {
  return wrapper.findAll('nav a').map(link => link.attributes('href') ?? '')
}

describe('AdminLayout — navegação declarativa', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    mockGet.mockReset()
    featureFlags.value = []
    flagsLoaded.value = false
  })

  it('renderiza a lista de navigation.ts sem os itens de flag desligada', async () => {
    const hrefs = navHrefs(await mountAdmin('admin'))

    expect(hrefs).toContain('/admin/users')
    expect(hrefs).toContain('/admin/config')
    expect(hrefs).not.toContain('/admin/banners')
    expect(hrefs).not.toContain('/admin/products')
    expect(hrefs).not.toContain('/admin/payments')
    expect(hrefs).toHaveLength(9)
  })

  it('some com o item de papel não autorizado', async () => {
    expect(navHrefs(await mountAdmin('user'))).toHaveLength(0)
  })

  it('passa a mostrar o item quando a flag é ligada', async () => {
    const wrapper = await mountAdmin('admin')

    setFeatureFlagEnabled('banners_enabled', true)
    await nextTick()

    expect(navHrefs(wrapper)).toContain('/admin/banners')
  })
})
