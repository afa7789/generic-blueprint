import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import { createPinia } from 'pinia'
import type { ComponentPublicInstance } from 'vue'

// useAccessibility lê localStorage no topo do módulo: o stub precisa existir
// antes de App.vue ser importado, daí o vi.hoisted.
vi.hoisted(() => {
  const store: Record<string, string> = {}
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: (key: string) => store[key] ?? null,
      setItem: (key: string, value: string) => {
        store[key] = value
      },
      removeItem: (key: string) => {
        delete store[key]
      },
      clear: () => Object.keys(store).forEach(key => delete store[key]),
    },
  })
})

vi.mock('../../services/api', () => ({
  api: { get: vi.fn().mockResolvedValue(undefined), post: vi.fn(), put: vi.fn(), delete: vi.fn() },
  ApiError: class ApiError extends Error {
    status = 0
  },
}))

vi.mock('../../services/siteModules', () => ({
  loadSiteModules: vi.fn().mockResolvedValue(undefined),
  refreshSiteModules: vi.fn(),
  siteModules: {},
}))

import App from '../../App.vue'
import { setFeatureFlagEnabled } from '../../services/featureFlags'

const page = { template: '<p>page</p>' }

function buildRouter(): Router {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'Landing', component: page },
      { path: '/store', name: 'Store', component: page },
      { path: '/store/cart', name: 'StoreCart', component: page },
      { path: '/blog', name: 'BlogIndex', component: page },
      { path: '/login', name: 'Login', component: page },
      { path: '/user', name: 'UserProfile', component: page },
      { path: '/admin', name: 'AdminUsers', component: page },
      { path: '/legal/:slug', name: 'LegalPage', component: page },
      { path: '/viewer/:token', name: 'ViewerPortal', component: page, meta: { public: true } },
    ],
  })
}

let wrapper: VueWrapper<ComponentPublicInstance> | null = null

/** Monta o shell; a navegação inicial vem do install do router, como em main.ts. */
async function mountShell(router: Router) {
  wrapper = mount(App, {
    attachTo: document.body,
    global: {
      plugins: [createPinia(), router],
      stubs: {
        DynamicFooter: true,
        UpdateToast: true,
        AccessibilityBar: true,
        PwaInstallPrompt: true,
      },
    },
  })
  await router.isReady()
  await flushPromises()
  return wrapper
}

describe('shell de acessibilidade (FEAT-083)', () => {
  let router: Router

  beforeEach(() => {
    router = buildRouter()
    document.title = ''
    // A navegação só renderiza itens depois que as flags chegam.
    setFeatureFlagEnabled('store_enabled', true)
    setFeatureFlagEnabled('blog_enabled', true)
  })

  afterEach(() => {
    wrapper?.unmount()
    wrapper = null
    document.body.innerHTML = ''
  })

  it('coloca o skip link como primeiro elemento focável e aponta para o main focável', async () => {
    const shell = await mountShell(router)

    const focusables = document.querySelectorAll(
      'a[href], button:not([disabled]), [tabindex]:not([tabindex="-1"])',
    )
    expect(focusables[0].getAttribute('data-testid')).toBe('app-skip-link')

    const skipLink = shell.get('[data-testid="app-skip-link"]')
    const main = shell.get('main')
    expect(skipLink.attributes('href')).toBe(`#${main.attributes('id')}`)
    expect(main.attributes('tabindex')).toBe('-1')

    await skipLink.trigger('click')
    expect(document.activeElement).toBe(main.element)
  })

  it('move o foco para o main e anuncia o título na troca de rota', async () => {
    const shell = await mountShell(router)
    expect(document.activeElement?.id).not.toBe('main-content')

    await router.push('/store/cart')
    await flushPromises()

    expect(document.activeElement?.id).toBe('main-content')
    expect(shell.get('[data-testid="route-announcer"]').text()).toBe('Store cart')
    expect(shell.get('[data-testid="route-announcer"]').attributes('role')).toBe('status')
    expect(shell.get('[data-testid="route-announcer"]').attributes('aria-live')).toBe('polite')
    expect(document.title).toBe('Store cart · Blueprint')
  })

  it('marca a navegação com aria-current: page na rota e true na seção que a contém', async () => {
    const shell = await mountShell(router)
    const storeLink = shell.findAll('.top-nav-center a').find(link => link.text().includes('Store'))!

    await router.push('/store')
    await flushPromises()
    expect(storeLink.attributes('aria-current')).toBe('page')

    await router.push('/store/cart')
    await flushPromises()
    expect(storeLink.attributes('aria-current')).toBe('true')
    expect(shell.get('nav').attributes('aria-label')).toBe('Main')
  })

  it('não monta o shell autenticado numa rota pública', async () => {
    const shell = await mountShell(router)

    await router.push('/viewer/share-token-1')
    await flushPromises()

    expect(shell.find('nav').exists()).toBe(false)
    expect(shell.find('main').exists()).toBe(true)
    expect(shell.find('[data-testid="app-skip-link"]').exists()).toBe(true)
  })
})
