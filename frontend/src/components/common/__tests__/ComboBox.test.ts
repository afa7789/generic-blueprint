import { describe, it, expect, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import type { ComponentPublicInstance } from 'vue'

import ComboBox from '../ComboBox.vue'

const options = [
  { value: 'draft', label: 'Draft' },
  { value: 'review', label: 'In review' },
  { value: 'published', label: 'Published' },
]

function mountCombo(modelValue: string | null = null) {
  mounted = mount(ComboBox, {
    attachTo: document.body,
    props: { options, label: 'Status', modelValue },
  })
  return mounted
}

function input(wrapper: VueWrapper<ComponentPublicInstance>) {
  return wrapper.get<HTMLInputElement>('[data-testid="combobox-input"]')
}

function options0() {
  return Array.from(document.querySelectorAll<HTMLElement>('[data-testid="combobox-option"]'))
}

let mounted: VueWrapper<ComponentPublicInstance> | null = null

describe('ComboBox — navegação por teclado e anúncio ARIA (FEAT-085)', () => {
  afterEach(() => {
    mounted?.unmount()
    mounted = null
    document.body.innerHTML = ''
  })

  it('expõe o contrato ARIA de combobox fechado', async () => {
    const wrapper = mountCombo()
    await flushPromises()

    const field = input(wrapper)
    expect(field.attributes('role')).toBe('combobox')
    expect(field.attributes('aria-expanded')).toBe('false')
    expect(field.attributes('aria-autocomplete')).toBe('list')
    expect(field.attributes('aria-labelledby')).toBe(wrapper.get('label').attributes('id'))

    const listboxId = field.attributes('aria-controls')!
    expect(document.getElementById(listboxId)?.getAttribute('role')).toBe('listbox')
  })

  it('abre com ArrowDown e move o foco por aria-activedescendant entre opções existentes', async () => {
    const wrapper = mountCombo()
    const field = input(wrapper)

    await field.trigger('keydown', { key: 'ArrowDown' })
    expect(field.attributes('aria-expanded')).toBe('true')

    const firstId = field.attributes('aria-activedescendant')!
    expect(document.getElementById(firstId)?.textContent?.trim()).toBe('Draft')

    await field.trigger('keydown', { key: 'ArrowDown' })
    const secondId = field.attributes('aria-activedescendant')!
    expect(secondId).not.toBe(firstId)
    expect(document.getElementById(secondId)?.textContent?.trim()).toBe('In review')

    await field.trigger('keydown', { key: 'End' })
    expect(document.getElementById(field.attributes('aria-activedescendant')!)?.textContent?.trim()).toBe('Published')

    await field.trigger('keydown', { key: 'Home' })
    expect(document.getElementById(field.attributes('aria-activedescendant')!)?.textContent?.trim()).toBe('Draft')
  })

  it('filtra pelo texto digitado e anuncia a contagem na live region', async () => {
    const wrapper = mountCombo()
    const field = input(wrapper)

    await field.setValue('pub')
    await flushPromises()

    expect(options0().map(option => option.textContent?.trim())).toEqual(['Published'])
    expect(field.attributes('aria-activedescendant')).toBeUndefined()
    expect(wrapper.text()).toContain('1 option(s) available')

    await field.setValue('zzz')
    await flushPromises()
    expect(wrapper.text()).toContain('No matches')
    expect(wrapper.text()).toContain('0 option(s) available')
  })

  it('seleciona com Enter e emite o valor, marcando a opção como selecionada', async () => {
    const wrapper = mountCombo()
    const field = input(wrapper)

    await field.setValue('review')
    await field.trigger('keydown', { key: 'ArrowDown' })
    await field.trigger('keydown', { key: 'Enter' })

    expect(wrapper.emitted('update:modelValue')).toEqual([['review']])
    expect(field.attributes('aria-expanded')).toBe('false')
  })

  it('fecha no Escape sem alterar a seleção', async () => {
    const wrapper = mountCombo('draft')
    const field = input(wrapper)

    await field.trigger('focus')
    expect(field.attributes('aria-expanded')).toBe('true')

    await field.trigger('keydown', { key: 'Escape' })
    expect(field.attributes('aria-expanded')).toBe('false')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(document.querySelector('[role="option"][aria-selected="true"]')?.textContent?.trim()).toBe('Draft')
  })
})
