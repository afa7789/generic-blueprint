import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import EmptyState from '../EmptyState.vue'

describe('EmptyState', () => {
  it('always shows the title', () => {
    const wrapper = mount(EmptyState, { props: { title: 'Nenhum pedido ainda' } })

    expect(wrapper.text()).toContain('Nenhum pedido ainda')
    expect(wrapper.find('.empty-state__description').exists()).toBe(false)
    expect(wrapper.find('.empty-state__actions').exists()).toBe(false)
  })

  it('shows the description and a default icon', () => {
    const wrapper = mount(EmptyState, {
      props: { title: 'Nenhum pedido ainda', description: 'Os pedidos aparecem aqui.' },
    })

    expect(wrapper.text()).toContain('Os pedidos aparecem aqui.')
    const icon = wrapper.get('i.empty-state__icon')
    expect(icon.classes()).toContain('fa-inbox')
    expect(icon.attributes('aria-hidden')).toBe('true')
  })

  it('takes a custom icon', () => {
    const wrapper = mount(EmptyState, { props: { title: 'Vazio', icon: 'fa-box-open' } })

    expect(wrapper.get('i.empty-state__icon').classes()).toContain('fa-box-open')
  })

  it('renders a call to action only when one is provided', () => {
    const wrapper = mount(EmptyState, {
      props: { title: 'Nenhum pedido ainda' },
      slots: { default: '<button>Criar pedido</button>' },
    })

    expect(wrapper.get('.empty-state__actions button').text()).toBe('Criar pedido')
  })
})
