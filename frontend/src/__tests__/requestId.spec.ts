import { describe, expect, it, vi } from 'vitest'

import { REQUEST_ID_HEADER, installRequestIdPropagation } from '../services/requestId'

type FetchLike = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>

function fakeTarget() {
  const calls: RequestInit[] = []
  const target = {
    fetch: vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(init ?? {})
      return new Response('{}', { status: 200, headers: { [REQUEST_ID_HEADER]: 'server-echo' } })
    }) as unknown as FetchLike,
  }
  return { target, calls }
}

describe('installRequestIdPropagation', () => {
  it('sends a generated request id and keeps the id the backend echoes', async () => {
    const { target, calls } = fakeTarget()
    const uninstall = installRequestIdPropagation(target)
    try {
      const res = await target.fetch('/api/v1/products')
      expect(new Headers(calls[0]?.headers).get(REQUEST_ID_HEADER)).toBeTruthy()
      expect(res.headers.get(REQUEST_ID_HEADER)).toBe('server-echo')
    } finally {
      uninstall()
    }
  })

  it('preserves a request id the caller already supplied', async () => {
    const { target, calls } = fakeTarget()
    const uninstall = installRequestIdPropagation(target)
    try {
      await target.fetch('/api/v1/products', { headers: { [REQUEST_ID_HEADER]: 'client-supplied' } })
      expect(new Headers(calls[0]?.headers).get(REQUEST_ID_HEADER)).toBe('client-supplied')
    } finally {
      uninstall()
    }
  })
})
