import { describe, it, expect, vi, beforeEach } from 'vitest'

// Mock fetch
const mockFetch = vi.fn()
vi.stubGlobal('fetch', mockFetch)

// Need to import after mocking
import { api, ApiError } from '../api'

// Build a minimal Response-like stub. The real `api.request` reads
// `res.headers.get('content-length')` to decide whether to parse a body,
// so mocks must expose a `headers.get` function.
function mockResponse(body: {
  ok: boolean
  status?: number
  statusText?: string
  json?: unknown
  blob?: Blob
  contentLength?: string | null
}) {
  return {
    ok: body.ok,
    status: body.status ?? (body.ok ? 200 : 500),
    statusText: body.statusText ?? '',
    headers: {
      get: (name: string) =>
        name.toLowerCase() === 'content-length' ? (body.contentLength ?? null) : null,
    },
    json: () => Promise.resolve(body.json ?? {}),
    blob: () => Promise.resolve(body.blob ?? new Blob()),
  }
}

describe('api service', () => {
  beforeEach(() => {
    mockFetch.mockReset()
  })

  it('GET returns parsed JSON', async () => {
    mockFetch.mockResolvedValue(mockResponse({ ok: true, json: { data: 'test' } }))
    const result = await api.get('/test')
    expect(result).toEqual({ data: 'test' })
    expect(mockFetch).toHaveBeenCalledWith(expect.stringContaining('/test'), expect.any(Object))
  })

  it('POST sends JSON body', async () => {
    mockFetch.mockResolvedValue(mockResponse({ ok: true, json: { ok: true } }))
    await api.post('/test', { email: 'a@b.com' })
    expect(mockFetch).toHaveBeenCalledWith(
      expect.any(String),
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ email: 'a@b.com' }),
      })
    )
  })

  it('throws ApiError on non-ok response', async () => {
    mockFetch.mockResolvedValue(
      mockResponse({
        ok: false,
        status: 401,
        statusText: 'Unauthorized',
        json: { error: 'invalid token' },
      })
    )
    await expect(api.get('/test')).rejects.toThrow(ApiError)
    await expect(api.get('/test')).rejects.toMatchObject({ status: 401 })
  })

  it('DELETE sends correct method', async () => {
    mockFetch.mockResolvedValue(mockResponse({ ok: true, json: { deleted: true } }))
    await api.delete('/test/123')
    expect(mockFetch).toHaveBeenCalledWith(
      expect.any(String),
      expect.objectContaining({ method: 'DELETE' })
    )
  })

  it('exposes the stable code from the error body', async () => {
    mockFetch.mockResolvedValue(
      mockResponse({
        ok: false,
        status: 422,
        statusText: 'Unprocessable Entity',
        json: { error: 'invalid email', code: 'INVALID_EMAIL' },
      })
    )
    await expect(api.get('/test')).rejects.toMatchObject({
      status: 422,
      code: 'INVALID_EMAIL',
      message: 'invalid email',
    })
  })

  it('derives a code from the status when the body has none', async () => {
    mockFetch.mockResolvedValue(mockResponse({ ok: false, status: 403, statusText: 'Forbidden', json: {} }))
    await expect(api.get('/test')).rejects.toMatchObject({ status: 403, code: 'HTTP_403' })
  })

  it('resolves one shared base: the env value when set, same-origin when empty', async () => {
    // `../api` reads VITE_API_URL once at module evaluation, so the test must
    // re-import it after changing the env — a static import cannot re-evaluate.
    vi.resetModules()
    vi.stubEnv('VITE_API_URL', 'http://api.example.com')
    expect((await import('../api')).API_URL).toBe('http://api.example.com')

    vi.resetModules()
    vi.stubEnv('VITE_API_URL', '')
    expect((await import('../api')).API_URL).toBe('')

    vi.unstubAllEnvs()
  })

  it('normalizes network failures into ApiError', async () => {
    mockFetch.mockRejectedValue(new TypeError('Failed to fetch'))
    await expect(api.get('/test')).rejects.toMatchObject({ status: 0, code: 'NETWORK_ERROR' })
  })

  it('triggers a single refresh for concurrent 401 responses', async () => {
    let refreshed = false
    mockFetch.mockImplementation(async (url: string) => {
      if (url.includes('/auth/refresh')) {
        refreshed = true
        return mockResponse({ ok: true })
      }
      return refreshed
        ? mockResponse({ ok: true, json: { ok: true } })
        : mockResponse({ ok: false, status: 401, statusText: 'Unauthorized', json: { error: 'expired' } })
    })

    const results = await Promise.all([api.get('/a'), api.get('/b'), api.get('/c')])

    expect(results).toEqual([{ ok: true }, { ok: true }, { ok: true }])
    const refreshes = mockFetch.mock.calls.filter(call => String(call[0]).includes('/auth/refresh'))
    expect(refreshes).toHaveLength(1)
  })

  it('download returns the body as a Blob', async () => {
    const blob = new Blob(['binary'])
    mockFetch.mockResolvedValue(mockResponse({ ok: true, blob }))
    await expect(api.download('/api/v1/files/1')).resolves.toBe(blob)
  })
})
