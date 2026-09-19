import { describe, it, expect, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import EntitlementGate from '../EntitlementGate.vue'
import { resetEntitlements, setEntitlements } from '../../../services/entitlements'

const slots = { default: '<button>Create</button>' }

describe('EntitlementGate', () => {
  beforeEach(() => resetEntitlements())

  it('bloqueia a ação sem assinatura e sem saldo', () => {
    const wrapper = mount(EntitlementGate, { props: { action: 'create a project' }, slots })

    expect(wrapper.find('button').exists()).toBe(false)
    expect(wrapper.text()).toContain('create a project')
  })

  it('libera com assinatura ativa', () => {
    setEntitlements({ subscriptionActive: true })
    const wrapper = mount(EntitlementGate, { slots })

    expect(wrapper.find('button').exists()).toBe(true)
  })

  it('libera com saldo de créditos', () => {
    setEntitlements({ creditBalance: 3 })
    const wrapper = mount(EntitlementGate, { slots })

    expect(wrapper.find('button').exists()).toBe(true)
  })
})
