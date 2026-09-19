import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

// A rota do viewer é pública: o guard não deve resolver sessão nem feature
// flags antes de liberá-la. Nenhuma chamada de rede é esperada ao navegar até
// ela, então o fetch é instrumentado para provar a ausência.
const fetchMock = vi.fn(async () => ({
  ok: false,
  status: 401,
  statusText: 'Unauthorized',
  headers: { get: () => null },
  json: () => Promise.resolve({ error: 'unauthorized' }),
  blob: () => Promise.resolve(new Blob()),
}))
vi.stubGlobal('fetch', fetchMock)

import router from '../../../router'

describe('router — rota pública do viewer', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    fetchMock.mockClear()
  })

  it('resolve /viewer/:token sem sessão autenticada e sem buscar flags', async () => {
    await router.push('/viewer/share-token-1')

    expect(router.currentRoute.value.name).toBe('ViewerPortal')
    expect(router.currentRoute.value.params.token).toBe('share-token-1')
    expect(router.currentRoute.value.meta.public).toBe(true)
    expect(fetchMock).not.toHaveBeenCalled()
  })
})
