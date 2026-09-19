/**
 * Base única da API para todo o app. Vazio = mesma origem que o app serve
 * (o dev usa o proxy do Vite); defina VITE_API_URL apenas para API em outro
 * domínio. Views que falam HTTP fora do client usam esta constante, nunca um
 * literal próprio.
 */
export const API_URL = import.meta.env.VITE_API_URL ?? ''

/**
 * Único tipo de erro de API consumido pela aplicação.
 * `code` é o código estável vindo do backend (ex.: "INVALID_TOKEN"); quando o
 * corpo não traz código, deriva de `status` ("HTTP_401") ou "NETWORK_ERROR".
 */
export class ApiError extends Error {
  status: number
  code: string
  constructor(status: number, message: string, code?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code ?? (status > 0 ? `HTTP_${status}` : 'NETWORK_ERROR')
  }
}

let refreshing: Promise<boolean> | null = null

async function tryRefresh(): Promise<boolean> {
  try {
    const res = await fetch(`${API_URL}/api/v1/auth/refresh`, {
      method: 'POST',
      credentials: 'include',
    })
    return res.ok
  } catch {
    return false
  }
}

/** Refresh de 401 em voo único: N chamadas concorrentes compartilham a mesma promise. */
function refreshOnce(): Promise<boolean> {
  if (!refreshing) {
    refreshing = tryRefresh().finally(() => {
      refreshing = null
    })
  }
  return refreshing
}

async function fetchWithAuth(path: string, options: RequestInit | undefined, retry: boolean): Promise<Response> {
  let res: Response
  try {
    res = await fetch(`${API_URL}${path}`, {
      credentials: 'include',
      ...options,
      headers: { 'Content-Type': 'application/json', ...options?.headers },
    })
  } catch (error) {
    throw new ApiError(0, error instanceof Error ? error.message : 'Network error', 'NETWORK_ERROR')
  }

  // Auto-refresh on 401 (expired access token)
  if (res.status === 401 && retry && !path.includes('/auth/refresh')) {
    if (await refreshOnce()) {
      return fetchWithAuth(path, options, false) // retry once, transparente
    }
  }

  return res
}

async function toApiError(res: Response): Promise<ApiError> {
  const body = (await res.json().catch(() => null)) as { error?: string; code?: string } | null
  return new ApiError(res.status, body?.error || res.statusText, body?.code)
}

async function request<T>(path: string, options?: RequestInit): Promise<T> {
  const res = await fetchWithAuth(path, options, true)

  if (!res.ok) {
    throw await toApiError(res)
  }
  if (res.status === 204 || res.headers.get('content-length') === '0') {
    return {} as T
  }
  return res.json()
}

async function download(path: string): Promise<Blob> {
  const res = await fetchWithAuth(path, undefined, true)
  if (!res.ok) {
    throw await toApiError(res)
  }
  return res.blob()
}

export const api = {
  get: <T>(path: string) => request<T>(path),
  post: <T>(path: string, body?: unknown) => request<T>(path, { method: 'POST', body: body ? JSON.stringify(body) : undefined }),
  put: <T>(path: string, body?: unknown) => request<T>(path, { method: 'PUT', body: body ? JSON.stringify(body) : undefined }),
  delete: <T>(path: string) => request<T>(path, { method: 'DELETE' }),
  download,
}
