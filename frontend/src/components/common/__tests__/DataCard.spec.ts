import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import DataCard from '../DataCard.vue'

describe('DataCard', () => {
  it('renders label, value and hint', () => {
    const wrapper = mount(DataCard, {
      props: { label: 'Receita', value: 'R$ 1.234,50', hint: 'últimos 30 dias' },
    })

    expect(wrapper.text()).toContain('Receita')
    expect(wrapper.text()).toContain('R$ 1.234,50')
    expect(wrapper.text()).toContain('últimos 30 dias')
  })

  it('renders the header only when it has something to show', () => {
    const bare = mount(DataCard, { props: { value: '42' } })
    expect(bare.find('.data-card__head').exists()).toBe(false)

    const titled = mount(DataCard, {
      props: { value: '42' },
      slots: { header: '<h3>Pedidos</h3>' },
    })
    expect(titled.get('.data-card__head h3').text()).toBe('Pedidos')
  })

  it('renders actions, body and footer slots', () => {
    const wrapper = mount(DataCard, {
      props: { label: 'Receita' },
      slots: {
        actions: '<button>Ver</button>',
        default: '<p>Corpo</p>',
        footer: '<p>Rodapé</p>',
      },
    })

    expect(wrapper.get('.data-card__actions button').text()).toBe('Ver')
    expect(wrapper.get('.data-card__body p').text()).toBe('Corpo')
    expect(wrapper.get('.data-card__footer p').text()).toBe('Rodapé')
  })

  it('turns on the hover contract only when interactive', () => {
    const plain = mount(DataCard, { props: { label: 'Receita' } })
    const interactive = mount(DataCard, { props: { label: 'Receita', interactive: true } })

    expect(plain.classes()).not.toContain('data-card--interactive')
    expect(interactive.classes()).toContain('data-card--interactive')
  })
})
