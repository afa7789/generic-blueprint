import type { AccessContext } from './access'

/**
 * Navegação declarativa: cada item carrega os requisitos de papel e flag em vez
 * de condicionais espalhados nas views.
 */
export interface NavItem {
  label: string
  to: string
  /** Classe completa do ícone Font Awesome, ex.: "fas fa-users". */
  icon: string
  /** Papéis que enxergam o item (qualquer um). Ausente = sem exigência de papel. */
  roles?: string[]
  /** Flags que precisam estar ligadas (todas). Ausente = sem exigência de flag. */
  flags?: string[]
  /** Flags que liberam o item (pelo menos uma ligada). */
  anyFlags?: string[]
}

export interface NavSection {
  title: string
  items: NavItem[]
}

export const mainNav: NavItem[] = [
  { label: 'Store', to: '/store', icon: 'fas fa-store', flags: ['store_enabled'] },
  { label: 'Blog', to: '/blog', icon: 'fas fa-pen-to-square', flags: ['blog_enabled'] },
]

export const userNav: NavSection[] = [
  {
    title: 'My Account',
    items: [
      { label: 'Profile', to: '/user/profile', icon: 'fas fa-user', roles: ['user'] },
      { label: 'Security', to: '/user/password', icon: 'fas fa-lock', roles: ['user'] },
      { label: 'Saved Cards', to: '/user/cards', icon: 'fas fa-credit-card', roles: ['user'], flags: ['payments_stripe'] },
      { label: 'Orders', to: '/user/orders', icon: 'fas fa-box', roles: ['user'] },
    ],
  },
]

export const adminNav: NavSection[] = [
  {
    title: 'Admin',
    items: [
      { label: 'Users', to: '/admin/users', icon: 'fas fa-users', roles: ['admin'] },
      { label: 'Waitlist', to: '/admin/waitlist', icon: 'fas fa-clipboard-list', roles: ['admin'], flags: ['waitlist_enabled'] },
      { label: 'Feature Flags', to: '/admin/features', icon: 'fas fa-toggle-on', roles: ['admin'] },
      { label: 'Banners', to: '/admin/banners', icon: 'fas fa-image', roles: ['admin'], flags: ['banners_enabled'] },
      { label: 'Linktree', to: '/admin/linktree', icon: 'fas fa-link', roles: ['admin'], flags: ['linktree_enabled'] },
      { label: 'Theme', to: '/admin/theme', icon: 'fas fa-palette', roles: ['admin'], flags: ['theme_enabled'] },
      { label: 'Email Groups', to: '/admin/email-groups', icon: 'fas fa-envelope', roles: ['admin'], flags: ['email_auto_enabled'] },
      { label: 'Blog', to: '/admin/blog', icon: 'fas fa-pen-to-square', roles: ['admin'], flags: ['blog_enabled'] },
      { label: 'Products', to: '/admin/products', icon: 'fas fa-box-open', roles: ['admin'], flags: ['store_enabled'] },
      { label: 'Orders', to: '/admin/orders', icon: 'fas fa-receipt', roles: ['admin'], flags: ['store_enabled'] },
      { label: 'Coupons', to: '/admin/coupons', icon: 'fas fa-ticket', roles: ['admin'], flags: ['store_enabled'] },
      { label: 'Payments', to: '/admin/payments', icon: 'fas fa-credit-card', roles: ['admin'], anyFlags: ['payments_stripe', 'payments_pix'] },
      { label: 'Jobs', to: '/admin/jobs', icon: 'fas fa-clock', roles: ['admin'] },
      { label: 'Tools Hub', to: '/admin/tools', icon: 'fas fa-toolbox', roles: ['admin'] },
      { label: 'Logs', to: '/admin/logs', icon: 'fas fa-file-lines', roles: ['admin'] },
      { label: 'Audit', to: '/admin/audit', icon: 'fas fa-clipboard-list', roles: ['admin'] },
      { label: 'Legal Pages', to: '/admin/legal', icon: 'fas fa-scale-balanced', roles: ['admin'] },
      { label: 'Security', to: '/admin/security', icon: 'fas fa-shield-halved', roles: ['admin'] },
      { label: 'Config / ENV', to: '/admin/config', icon: 'fas fa-gear', roles: ['admin'] },
    ],
  },
]

function isNavItemVisible(item: NavItem, ctx: AccessContext): boolean {
  if (item.roles && !item.roles.some(role => ctx.roles.includes(role))) return false
  if (item.flags && !item.flags.every(key => ctx.isFeatureEnabled(key))) return false
  if (item.anyFlags && !item.anyFlags.some(key => ctx.isFeatureEnabled(key))) return false
  return true
}

export function visibleNavItems(items: NavItem[], ctx: AccessContext): NavItem[] {
  return items.filter(item => isNavItemVisible(item, ctx))
}

export function visibleNavSections(sections: NavSection[], ctx: AccessContext): NavSection[] {
  return sections
    .map(section => ({ title: section.title, items: visibleNavItems(section.items, ctx) }))
    .filter(section => section.items.length > 0)
}
