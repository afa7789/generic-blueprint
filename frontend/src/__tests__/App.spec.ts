import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'

const { mockGet } = vi.hoisted(() => ({ mockGet: vi.fn() }))
vi.mock('../services/api', () => ({
  api: { get: mockGet },
  ApiError: class ApiError extends Error {},
}))

// useAccessibility lê localStorage no import do módulo: o stub precisa vir antes dele.
vi.hoisted(() => {
  const store: Record<string, string> = {}
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => store[key] ?? null,
    setItem: (key: string, value: string) => { store[key] = value },
    removeItem: (key: string) => { delete store[key] },
    clear: () => { Object.keys(store).forEach(key => delete store[key]) },
  })
})

import App from '../App.vue'
import { featureFlags, flagsLoaded, setFeatureFlagEnabled } from '../services/featureFlags'

const linkStub = { props: ['to'], template: '<a :href="to"><slot /></a>' }

function mountApp() {
  return mount(App, {
    global: {
      plugins: [
        createPinia(),
        createRouter({ history: createMemoryHistory(), routes: [] }),
      ],
      stubs: {
        'router-link': linkStub,
        'router-view': true,
        DynamicFooter: true,
        UpdateToast: true,
        AccessibilityBar: true,
        PwaInstallPrompt: true,
      },
    },
  })
}

const topNavHrefs = (wrapper: VueWrapper) =>
  wrapper.find('.top-nav-center').findAll('a').map(link => link.attributes('href'))

describe('App — top-nav declarativo', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    mockGet.mockReset()
    mockGet.mockResolvedValue([])
    featureFlags.value = []
    flagsLoaded.value = false
  })

  it('não anuncia módulo enquanto as flags são desconhecidas', () => {
    // Sem await: a resposta das flags ainda não chegou, e o fail-open não vale para o nav.
    expect(topNavHrefs(mountApp())).toEqual([])
  })

  it('esconde Store e Blog com as flags desligadas', async () => {
    const wrapper = mountApp()
    await flushPromises()

    expect(topNavHrefs(wrapper)).toEqual([])
  })

  it('mostra o item do módulo quando a flag é ligada', async () => {
    const wrapper = mountApp()
    await flushPromises()

    setFeatureFlagEnabled('store_enabled', true)
    await nextTick()

    expect(topNavHrefs(wrapper)).toEqual(['/store'])
  })
})
