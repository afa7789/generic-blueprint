import { describe, it, expect, vi, afterEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'

type Listener = () => void

/** Container de service worker falso: só o que o composable usa (controller + evento). */
function stubServiceWorker(controller: object | null) {
  const listeners = new Set<Listener>()
  Object.defineProperty(navigator, 'serviceWorker', {
    configurable: true,
    value: {
      controller,
      addEventListener: (_type: string, listener: Listener) => listeners.add(listener),
    },
  })

  return {
    emitControllerChange() {
      listeners.forEach(listener => listener())
    },
  }
}

async function mountToast() {
  // Módulo do zero por teste: a inscrição no evento é única por carga do módulo.
  vi.resetModules()
  const UpdateToast = (await import('../../components/common/UpdateToast.vue')).default
  return mount(UpdateToast)
}

describe('useServiceWorker — aviso de atualização da PWA (registerType autoUpdate)', () => {
  afterEach(() => {
    delete (navigator as { serviceWorker?: unknown }).serviceWorker
    vi.restoreAllMocks()
  })

  it('avisa e recarrega quando o service worker novo assume uma página já controlada', async () => {
    const sw = stubServiceWorker({}) // página já controlada por um SW antigo
    const reload = vi.fn()
    Object.defineProperty(window.location, 'reload', { configurable: true, value: reload })

    const wrapper = await mountToast()
    expect(wrapper.find('button.update-toast').exists()).toBe(false)

    sw.emitControllerChange()
    await nextTick()

    const toast = wrapper.find('button.update-toast')
    expect(toast.exists()).toBe(true)
    expect(toast.text()).toContain('New version available')

    await toast.trigger('click')
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('não avisa na primeira visita, quando o controllerchange é a instalação inicial', async () => {
    const sw = stubServiceWorker(null)
    const wrapper = await mountToast()

    sw.emitControllerChange()
    await nextTick()

    expect(wrapper.find('button.update-toast').exists()).toBe(false)
  })
})
