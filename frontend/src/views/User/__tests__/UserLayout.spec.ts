import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const { mockGet } = vi.hoisted(() => ({ mockGet: vi.fn() }))
vi.mock('../../../services/api', () => ({ api: { get: mockGet } }))

import UserLayout from '../UserLayout.vue'
import { useAuthStore } from '../../../stores/auth'
import { featureFlags, flagsLoaded, setFeatureFlagEnabled } from '../../../services/featureFlags'

const linkStub = { props: ['to'], template: '<a :href="to"><slot /></a>' }

async function mountUser(role: string | null) {
  mockGet.mockResolvedValue([])
  const auth = useAuthStore()
  auth.user = role
    ? { id: '1', email: 'user@blueprint.dev', name: 'User', role }
    : null

  const wrapper = mount(UserLayout, {
    global: { stubs: { 'router-link': linkStub, 'router-view': true } },
  })
  await flushPromises()
  return wrapper
}

function navHrefs(wrapper: VueWrapper): string[] {
  return wrapper.findAll('nav a').map(link => link.attributes('href') ?? '')
}

describe('UserLayout — navegação declarativa', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    mockGet.mockReset()
    featureFlags.value = []
    flagsLoaded.value = false
  })

  it('esconde o item de flag desligada e mantém os demais', async () => {
    const hrefs = navHrefs(await mountUser('user'))

    expect(hrefs).toEqual(['/user/profile', '/user/password', '/user/orders'])
  })

  it('esconde todos os itens para visitante sem papel', async () => {
    expect(navHrefs(await mountUser(null))).toHaveLength(0)
  })

  it('passa a mostrar o item quando a flag é ligada', async () => {
    const wrapper = await mountUser('user')

    setFeatureFlagEnabled('payments_stripe', true)
    await nextTick()

    expect(navHrefs(wrapper)).toContain('/user/cards')
  })
})
