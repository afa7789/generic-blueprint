import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import router from '../../router'

/**
 * Wiring do guard: prova que o contrato de meta está montado no router real
 * (inclusive o await da sessão). As asserções dependem da ordem porque a sessão
 * e as flags são resolvidas uma única vez por carga do módulo.
 */
vi.stubGlobal('fetch', vi.fn(async (url: unknown) => {
  const target = String(url)
  const isMe = target.includes('/auth/me')
  const isFlags = target.includes('/features')
  const body = isMe
    ? { id: '1', email: 'admin@example.com', name: 'Admin', role: 'admin' }
    : isFlags
      ? [{ id: 1, key: 'store_enabled', enabled: false }, { id: 2, key: 'blog_enabled', enabled: true }]
      : { error: 'unauthorized' }
  const status = isMe || isFlags ? 200 : 401
  return {
    ok: status === 200,
    status,
    statusText: status === 200 ? 'OK' : 'Unauthorized',
    headers: { get: () => null },
    json: () => Promise.resolve(body),
    blob: () => Promise.resolve(new Blob()),
  }
}))

describe('router guard wiring', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('aguarda a sessão pronta antes de liberar rota de admin', async () => {
    await router.push('/admin/users')

    expect(router.currentRoute.value.name).toBe('AdminUsers')
  })

  it('redireciona rota com featureFlag desligada', async () => {
    await router.push('/store')

    expect(router.currentRoute.value.name).toBe('Landing')
  })

  it('mantém rota com featureFlag ligada', async () => {
    await router.push('/blog')

    expect(router.currentRoute.value.name).toBe('BlogIndex')
  })
})
