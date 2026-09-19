import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import type { ComponentPublicInstance } from 'vue'

import DrawerPanel from '../DrawerPanel.vue'

let wrapper: VueWrapper<ComponentPublicInstance> | null = null
let opener: HTMLButtonElement

function panel() {
  return document.querySelector<HTMLElement>('[data-testid="drawer-panel"]')
}

function drawerFocusables(): HTMLElement[] {
  return Array.from(panel()!.querySelectorAll<HTMLElement>('button, [tabindex]:not([tabindex="-1"])'))
}

function mountDrawer(open: boolean) {
  opener = document.createElement('button')
  opener.textContent = 'open drawer'
  document.body.appendChild(opener)
  opener.focus()

  wrapper = mount(DrawerPanel, {
    attachTo: document.body,
    props: { open, title: 'Drawer' },
    slots: { default: '<button type="button">First control</button><button type="button">Last control</button>' },
  })
  return wrapper
}

async function setOpen(open: boolean) {
  await wrapper!.setProps({ open })
  await flushPromises()
}

function pressOnDocument(key: string, shiftKey = false) {
  document.dispatchEvent(new KeyboardEvent('keydown', { key, shiftKey, bubbles: true }))
}

describe('DrawerPanel — primitiva acessível (FEAT-085)', () => {
  beforeEach(() => {
    const app = document.createElement('div')
    app.id = 'app'
    document.body.appendChild(app)
  })

  afterEach(() => {
    wrapper?.unmount()
    wrapper = null
    document.body.innerHTML = ''
    document.body.style.overflow = ''
  })

  it('não existe no DOM enquanto fechado', async () => {
    mountDrawer(false)
    await flushPromises()

    expect(panel()).toBeNull()
    expect(document.body.textContent).not.toContain('First control')
    expect(document.body.style.overflow).toBe('')
  })

  it('prende o foco, marca o background como inerte e trava o scroll ao abrir', async () => {
    mountDrawer(true)
    await flushPromises()

    const focusables = drawerFocusables()
    const first = focusables[0]
    const last = focusables[focusables.length - 1]
    expect(focusables).toHaveLength(3)
    expect(document.activeElement).toBe(first)
    expect(document.body.style.overflow).toBe('hidden')
    expect(document.getElementById('app')?.hasAttribute('inert')).toBe(true)

    // Tab no último devolve ao primeiro; Shift+Tab no primeiro vai ao último.
    last.focus()
    pressOnDocument('Tab')
    expect(document.activeElement).toBe(first)

    pressOnDocument('Tab', true)
    expect(document.activeElement).toBe(last)
  })

  it('fecha no Escape e devolve o foco ao elemento que abriu', async () => {
    mountDrawer(true)
    await flushPromises()

    pressOnDocument('Escape')
    expect(wrapper!.emitted('close')).toHaveLength(1)

    await setOpen(false)

    expect(panel()).toBeNull()
    expect(document.activeElement).toBe(opener)
    expect(document.body.style.overflow).toBe('')
    expect(document.getElementById('app')?.hasAttribute('inert')).toBe(false)
  })

  it('devolve o foco também quando o fechamento vem do botão Close', async () => {
    mountDrawer(true)
    await flushPromises()

    document.querySelector<HTMLButtonElement>('[data-testid="drawer-close"]')!.click()
    await setOpen(false)

    expect(wrapper!.emitted('close')).toHaveLength(1)
    expect(document.activeElement).toBe(opener)
  })
})
