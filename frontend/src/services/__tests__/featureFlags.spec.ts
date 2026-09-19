import { describe, it, expect, vi, beforeEach } from 'vitest'

const { mockGet } = vi.hoisted(() => ({ mockGet: vi.fn() }))
vi.mock('../api', () => ({ api: { get: mockGet } }))

import { featureFlags, flagsLoaded, fetchFeatureFlags, isFeatureEnabled } from '../featureFlags'

describe('featureFlags service', () => {
  beforeEach(() => {
    mockGet.mockReset()
    featureFlags.value = []
    flagsLoaded.value = false
  })

  it('resolve fail-open enquanto o backend nunca respondeu', () => {
    expect(isFeatureEnabled('store_enabled')).toBe(true)
  })

  it('aplica a resposta válida e fecha para flags desligadas', async () => {
    mockGet.mockResolvedValue([{ id: 1, key: 'store_enabled', enabled: true }])
    await fetchFeatureFlags()

    expect(isFeatureEnabled('store_enabled')).toBe(true)
    expect(isFeatureEnabled('blog_enabled')).toBe(false)
  })

  it('mantém o último resultado bom quando a busca falha', async () => {
    mockGet.mockResolvedValue([{ id: 1, key: 'store_enabled', enabled: true }])
    await fetchFeatureFlags()

    mockGet.mockRejectedValue(new Error('offline'))
    await fetchFeatureFlags(true)

    expect(isFeatureEnabled('store_enabled')).toBe(true)
    expect(flagsLoaded.value).toBe(true)
  })

  it('deduplica buscas concorrentes', async () => {
    mockGet.mockResolvedValue([])
    await Promise.all([fetchFeatureFlags(), fetchFeatureFlags()])

    expect(mockGet).toHaveBeenCalledTimes(1)
  })
})
