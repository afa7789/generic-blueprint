import { describe, it, expect, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import type { ComponentPublicInstance } from 'vue'

import DropdownMenu from '../DropdownMenu.vue'

const items = [
  { key: 'duplicate', label: 'Duplicate' },
  { key: 'archive', label: 'Archive' },
  { key: 'delete', label: 'Delete', disabled: true },
]

let wrapper: VueWrapper<ComponentPublicInstance> | null = null

function mountMenu() {
  wrapper = mount(DropdownMenu, {
    attachTo: document.body,
    props: { label: 'Post actions', items },
  })
  return wrapper
}

function trigger() {
  return document.querySelector<HTMLButtonElement>('[data-testid="dropdown-trigger"]')!
}

function menuItems() {
  return Array.from(document.querySelectorAll<HTMLElement>('[data-testid="dropdown-item"]'))
}

function pressOn(key: string, target: Element) {
  target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }))
}

describe('DropdownMenu — navegação por teclado (FEAT-085)', () => {
  afterEach(() => {
    wrapper?.unmount()
    wrapper = null
    document.body.innerHTML = ''
  })

  it('expõe o contrato de menu fechado', async () => {
    mountMenu()
    await flushPromises()

    const button = trigger()
    expect(button.getAttribute('aria-haspopup')).toBe('menu')
    expect(button.getAttribute('aria-expanded')).toBe('false')

    const menu = document.querySelector('[data-testid="dropdown-menu"]')!
    expect(menu.getAttribute('role')).toBe('menu')
    expect(button.getAttribute('aria-controls')).toBe(menu.getAttribute('id'))
    expect(menuItems().map(item => item.getAttribute('role'))).toEqual(['menuitem', 'menuitem', 'menuitem'])
  })

  it('abre com ArrowDown e move o foco pelos itens habilitados, pulando o desabilitado', async () => {
    mountMenu()
    const button = trigger()

    pressOn('ArrowDown', button)
    await flushPromises()
    expect(button.getAttribute('aria-expanded')).toBe('true')
    expect(document.activeElement?.textContent?.trim()).toBe('Duplicate')

    pressOn('ArrowDown', document.activeElement!)
    expect(document.activeElement?.textContent?.trim()).toBe('Archive')

    // Só dois itens habilitados: circular volta para o primeiro.
    pressOn('ArrowDown', document.activeElement!)
    expect(document.activeElement?.textContent?.trim()).toBe('Duplicate')

    pressOn('End', document.activeElement!)
    expect(document.activeElement?.textContent?.trim()).toBe('Archive')
    pressOn('Home', document.activeElement!)
    expect(document.activeElement?.textContent?.trim()).toBe('Duplicate')
  })

  it('fecha no Escape devolvendo o foco ao gatilho', async () => {
    mountMenu()
    const button = trigger()

    pressOn('ArrowDown', button)
    await flushPromises()
    pressOn('Escape', document.activeElement!)
    await flushPromises()

    expect(button.getAttribute('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(button)
  })

  it('emite a ação escolhida e fecha ao ativar um item', async () => {
    mountMenu()
    const button = trigger()

    pressOn('ArrowDown', button)
    await flushPromises()
    menuItems()[1].click()
    await flushPromises()

    expect(wrapper!.emitted('select')).toEqual([['archive']])
    expect(button.getAttribute('aria-expanded')).toBe('false')
  })

  it('fecha ao clicar fora e não ativa item desabilitado', async () => {
    mountMenu()
    const button = trigger()

    pressOn('ArrowDown', button)
    await flushPromises()
    menuItems()[2].click()
    await flushPromises()
    expect(wrapper!.emitted('select')).toBeUndefined()
    expect(button.getAttribute('aria-expanded')).toBe('true')

    document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }))
    await flushPromises()
    expect(button.getAttribute('aria-expanded')).toBe('false')
  })
})
