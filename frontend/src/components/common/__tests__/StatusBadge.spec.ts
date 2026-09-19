import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import StatusBadge from '../StatusBadge.vue'

const TONES = ['neutral', 'info', 'success', 'warning', 'danger'] as const

describe('StatusBadge', () => {
  it('shows the label it is given', () => {
    const wrapper = mount(StatusBadge, { props: { tone: 'success', label: 'Ativo' } })

    expect(wrapper.text()).toBe('Ativo')
  })

  it('defaults to the neutral tone', () => {
    const wrapper = mount(StatusBadge, { props: { label: 'Rascunho' } })

    expect(wrapper.classes()).toContain('status-badge--neutral')
  })

  it('gives every tone a token class, an icon and the label', () => {
    for (const tone of TONES) {
      const wrapper = mount(StatusBadge, { props: { tone, label: 'Estado' } })

      expect(wrapper.classes(), `${tone} has no tone class`).toContain(`status-badge--${tone}`)
      expect(wrapper.get('i.status-badge__icon').attributes('aria-hidden')).toBe('true')
      expect(wrapper.text()).toBe('Estado')
    }
  })

  it('picks a distinct icon per status tone, so status is not carried by color alone', () => {
    const icons = (['info', 'success', 'warning', 'danger'] as const).map((tone) =>
      mount(StatusBadge, { props: { tone } }).get('i.status-badge__icon').classes().join(' '),
    )

    expect(new Set(icons).size).toBe(icons.length)
  })

  it('lets the slot replace the label', () => {
    const wrapper = mount(StatusBadge, {
      props: { tone: 'danger' },
      slots: { default: '<strong>Falhou</strong>' },
    })

    expect(wrapper.find('strong').text()).toBe('Falhou')
  })
})
