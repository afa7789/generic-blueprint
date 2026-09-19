/**
 * Correlação ponta a ponta: o frontend gera um `X-Request-ID` por requisição e
 * o envia ao backend, que o preserva e o ecoa no header de resposta. Assim um
 * erro relatado pelo usuário pode ser encontrado nos logs do servidor e no
 * Sentry pelo mesmo id.
 */

export const REQUEST_ID_HEADER = 'X-Request-ID'

type FetchLike = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>

function newRequestId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `web-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
}

/**
 * Devolve os headers da requisição com um `X-Request-ID`, reutilizando o id já
 * presente (inclusive o de um `Request`) para que uma retentativa não troque o
 * id da mesma operação lógica.
 */
function headersWithRequestId(input: RequestInfo | URL, init?: RequestInit): Headers {
  const fromRequest = typeof Request !== 'undefined' && input instanceof Request ? input.headers : undefined
  const headers = new Headers(init?.headers ?? fromRequest)
  if (!headers.has(REQUEST_ID_HEADER)) {
    headers.set(REQUEST_ID_HEADER, newRequestId())
  }
  return headers
}

/**
 * Instala a propagação do `X-Request-ID` no `fetch` global. Cobre todo o app,
 * inclusive `services/api.ts`, sem exigir mudança em cada chamada.
 *
 * @returns função que restaura o `fetch` original (usada em testes).
 */
export function installRequestIdPropagation(target: { fetch: FetchLike } = window): () => void {
  const originalFetch = target.fetch.bind(target)
  target.fetch = (input: RequestInfo | URL, init?: RequestInit): Promise<Response> =>
    originalFetch(input, { ...init, headers: headersWithRequestId(input, init) })
  return () => {
    target.fetch = originalFetch
  }
}
