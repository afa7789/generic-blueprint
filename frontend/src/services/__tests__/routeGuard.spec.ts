import { describe, it, expect } from 'vitest'
import { evaluateRouteAccess } from '../routeGuard'
import type { AccessContext } from '../access'

function ctx(over: Partial<AccessContext> = {}): AccessContext {
  return {
    isAuthenticated: true,
    roles: ['user'],
    isFeatureEnabled: () => true,
    entitled: true,
    ...over,
  }
}

describe('evaluateRouteAccess', () => {
  it('libera rota pública sem meta', () => {
    expect(evaluateRouteAccess({}, ctx({ isAuthenticated: false, roles: [] }))).toBe(true)
  })

  it('redireciona para Login quando exige auth sem sessão', () => {
    expect(evaluateRouteAccess({ requiresAuth: true }, ctx({ isAuthenticated: false, roles: [] }))).toEqual({
      name: 'Login',
    })
  })

  it('libera quando a sessão está pronta', () => {
    expect(evaluateRouteAccess({ requiresAuth: true }, ctx())).toBe(true)
  })

  it('redireciona quando o papel não satisfaz a rota', () => {
    expect(evaluateRouteAccess({ requiresRole: 'admin' }, ctx())).toEqual({ name: 'Landing' })
  })

  it('admin satisfaz rota de operator', () => {
    expect(evaluateRouteAccess({ requiresRole: 'operator' }, ctx({ roles: ['user', 'operator', 'admin'] }))).toBe(true)
  })

  it('redireciona quando a flag está desligada', () => {
    expect(evaluateRouteAccess({ featureFlag: 'store_enabled' }, ctx({ isFeatureEnabled: () => false }))).toEqual({
      name: 'Landing',
    })
  })

  it('exige todas as flags listadas', () => {
    const isFeatureEnabled = (key: string) => key === 'store_enabled'
    expect(evaluateRouteAccess({ featureFlag: ['store_enabled', 'payments_stripe'] }, ctx({ isFeatureEnabled }))).toEqual({
      name: 'Landing',
    })
  })

  it('redireciona quando falta entitlement', () => {
    expect(evaluateRouteAccess({ requiresEntitlement: true }, ctx({ entitled: false }))).toEqual({ name: 'Landing' })
  })

  it('libera com entitlement', () => {
    expect(evaluateRouteAccess({ requiresEntitlement: true }, ctx({ entitled: true }))).toBe(true)
  })
})
