/**
 * Modelo compartilhado de acesso: quem é o usuário e o que ele pode ver/fazer.
 * Consumido pelo guard de rota e pela navegação declarativa.
 */
export interface AccessContext {
  isAuthenticated: boolean
  /** Papéis satisfeitos pelo usuário, do mais amplo ao mais restrito. */
  roles: string[]
  isFeatureEnabled: (key: string) => boolean
  entitled: boolean
}

/** Papéis satisfeitos por um usuário; hierarquia: admin também é operator e user. */
export function rolesFor(user: { role: string } | null): string[] {
  if (!user) return []
  const roles = ['user']
  if (user.role === 'operator' || user.role === 'admin') roles.push('operator')
  if (user.role === 'admin') roles.push('admin')
  return roles
}
