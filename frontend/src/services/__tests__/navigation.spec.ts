import { describe, it, expect } from 'vitest'
import { adminNav, mainNav, userNav, visibleNavItems, visibleNavSections } from '../navigation'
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

const adminItems = adminNav[0].items

describe('navegação declarativa', () => {
  it('esconde item de papel sem permissão', () => {
    expect(visibleNavItems(adminItems, ctx({ roles: ['user'] }))).toEqual([])
  })

  it('mostra todos os itens ao admin quando as flags estão ligadas', () => {
    const admin = ctx({ roles: ['user', 'operator', 'admin'] })

    expect(visibleNavItems(adminItems, admin)).toHaveLength(adminItems.length)
  })

  it('esconde item com flag desligada', () => {
    const visible = visibleNavItems(
      adminItems,
      ctx({ roles: ['admin'], isFeatureEnabled: key => key !== 'banners_enabled' })
    )

    expect(visible.find(item => item.to === '/admin/banners')).toBeUndefined()
    expect(visible.find(item => item.to === '/admin/users')).toBeDefined()
  })

  it('libera item com anyFlags quando uma das flags está ligada', () => {
    const visible = visibleNavItems(
      adminItems,
      ctx({ roles: ['admin'], isFeatureEnabled: key => key === 'payments_pix' })
    )

    expect(visible.find(item => item.to === '/admin/payments')).toBeDefined()
  })

  it('remove seções sem itens visíveis', () => {
    expect(visibleNavSections(userNav, ctx({ isAuthenticated: false, roles: [] }))).toEqual([])
  })

  it('filtra o menu principal pela flag', () => {
    const visible = visibleNavItems(mainNav, ctx({ isFeatureEnabled: key => key === 'blog_enabled' }))

    expect(visible.map(item => item.to)).toEqual(['/blog'])
  })
})
