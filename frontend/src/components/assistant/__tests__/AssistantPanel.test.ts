/**
 * Painel do assistente (FEAT-056): catálogo exposto por papel, turno com
 * resposta, cota e trava de turno traduzidas em mensagem, e o portão de
 * confirmação que impede aplicar uma ação destrutiva sem confirmação.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'

import AssistantPanel from '../AssistantPanel.vue'

const mockFetch = vi.fn()
vi.stubGlobal('fetch', mockFetch)

interface RecordedCall {
  url: string
  method: string
  body: string | undefined
}

interface Route {
  method: string
  path: string
  status?: number
  body: unknown
}

let calls: RecordedCall[] = []

/** Stub de fetch por rota: qualquer rota não declarada falha o teste. */
function stubRoutes(routes: Route[]) {
  mockFetch.mockImplementation((input: string, init?: RequestInit) => {
    const url = String(input)
    const method = (init?.method ?? 'GET').toUpperCase()
    calls.push({ url, method, body: init?.body as string | undefined })
    const route = routes.find((r) => r.method === method && url.endsWith(r.path))
    if (!route) return Promise.reject(new Error(`unexpected ${method} ${url}`))
    const status = route.status ?? 200
    return Promise.resolve({
      ok: status < 400,
      status,
      statusText: '',
      // O cliente de API lê content-length para decidir se há corpo.
      headers: { get: () => null },
      json: () => Promise.resolve(route.body),
    })
  })
}

function callsTo(path: string, method = 'POST'): RecordedCall[] {
  return calls.filter((call) => call.method === method && call.url.includes(path))
}

const tools = {
  tools: [
    { name: 'read_post', description: 'Lê um post', destructive: false },
    { name: 'delete_post', description: 'Apaga um post', destructive: true },
  ],
}

beforeEach(() => {
  calls = []
  mockFetch.mockReset()
})

afterEach(() => {
  document.body.innerHTML = ''
})

describe('AssistantPanel — envelope do assistente (FEAT-056)', () => {
  it('lista as ferramentas expostas e marca as destrutivas', async () => {
    stubRoutes([{ method: 'GET', path: '/api/v1/assistant/tools', body: tools }])

    const wrapper = mount(AssistantPanel, { props: { sessionId: 's1' } })
    await flushPromises()

    const options = wrapper.findAll('[data-testid="assistant-tool"] option')
    expect(options).toHaveLength(3)
    expect(wrapper.text()).toContain('delete_post (needs confirmation)')
    expect(wrapper.text()).toContain('read_post')
  })

  it('envia o turno e mostra a resposta do assistente', async () => {
    stubRoutes([
      { method: 'GET', path: '/api/v1/assistant/tools', body: tools },
      { method: 'POST', path: '/api/v1/assistant/sessions/s1/turns', body: { reply: 'Olá!', tools: [] } },
    ])

    const wrapper = mount(AssistantPanel, { props: { sessionId: 's1' } })
    await flushPromises()
    await wrapper.find('[data-testid="assistant-input"]').setValue('resuma o post')
    await wrapper.find('[data-testid="assistant-send"]').trigger('submit')
    await flushPromises()

    expect(wrapper.find('[data-testid="assistant-transcript"]').text()).toContain('resuma o post')
    expect(wrapper.find('[data-testid="assistant-transcript"]').text()).toContain('Olá!')
    expect(callsTo('/turns')[0].body).toBe(JSON.stringify({ message: 'resuma o post' }))
  })

  it('abre a sessão quando o host não fornece uma', async () => {
    stubRoutes([
      { method: 'GET', path: '/api/v1/assistant/tools', body: tools },
      { method: 'POST', path: '/api/v1/assistant/sessions', status: 201, body: { id: 's9' } },
      { method: 'POST', path: '/api/v1/assistant/sessions/s9/turns', body: { reply: 'ok', tools: [] } },
    ])

    const wrapper = mount(AssistantPanel)
    await flushPromises()
    await wrapper.find('[data-testid="assistant-input"]').setValue('oi')
    await wrapper.find('[data-testid="assistant-send"]').trigger('submit')
    await flushPromises()

    expect(calls[1].url).toContain('/api/v1/assistant/sessions')
    expect(calls[2].url).toContain('/api/v1/assistant/sessions/s9/turns')
  })

  it('traduz a cota excedida em limite, sem erro genérico', async () => {
    stubRoutes([
      { method: 'GET', path: '/api/v1/assistant/tools', body: tools },
      {
        method: 'POST',
        path: '/api/v1/assistant/sessions/s1/turns',
        status: 429,
        body: { error: 'assistant turn limit reached', code: 'quota_exceeded', limit: 2 },
      },
    ])

    const wrapper = mount(AssistantPanel, { props: { sessionId: 's1' } })
    await flushPromises()
    await wrapper.find('[data-testid="assistant-input"]').setValue('oi')
    await wrapper.find('[data-testid="assistant-send"]').trigger('submit')
    await flushPromises()

    expect(wrapper.find('[data-testid="assistant-notice"]').text()).toContain('turn limit')
    expect(wrapper.find('[data-testid="assistant-error"]').exists()).toBe(false)
  })

  it('traduz a trava de turno em aviso, não em falha', async () => {
    stubRoutes([
      { method: 'GET', path: '/api/v1/assistant/tools', body: tools },
      {
        method: 'POST',
        path: '/api/v1/assistant/sessions/s1/turns',
        status: 409,
        body: { error: 'a turn is already in progress for this session', code: 'turn_in_progress' },
      },
    ])

    const wrapper = mount(AssistantPanel, { props: { sessionId: 's1' } })
    await flushPromises()
    await wrapper.find('[data-testid="assistant-input"]').setValue('oi')
    await wrapper.find('[data-testid="assistant-send"]').trigger('submit')
    await flushPromises()

    expect(wrapper.find('[data-testid="assistant-notice"]').text()).toContain('turn is already running')
  })

  it('não aplica uma ferramenta destrutiva antes da confirmação', async () => {
    stubRoutes([
      { method: 'GET', path: '/api/v1/assistant/tools', body: tools },
      {
        method: 'POST',
        path: '/api/v1/assistant/sessions/s1/tools/delete_post',
        status: 202,
        body: {
          status: 'proposed',
          tool: 'delete_post',
          proposal: { token: 'tok-1', tool: 'delete_post', session_id: 's1' },
        },
      },
      { method: 'POST', path: '/api/v1/assistant/confirmations/tok-1', body: { status: 'executed', tool: 'delete_post', output: 'apagado' } },
    ])

    const wrapper = mount(AssistantPanel, { props: { sessionId: 's1' }, attachTo: document.body })
    await flushPromises()
    await wrapper.find('[data-testid="assistant-tool"]').setValue('delete_post')
    await wrapper.find('[data-testid="assistant-call-tool"]').trigger('click')
    await flushPromises()

    // A proposta aparece como portão: nada foi aplicado e nada foi confirmado.
    expect(wrapper.find('[data-testid="assistant-confirmation"]').exists()).toBe(true)
    expect(callsTo('/confirmations/')).toHaveLength(0)
    expect(wrapper.find('[data-testid="assistant-operations"]').exists()).toBe(false)
    // O foco começa na saída segura: a ação perigosa não é o padrão.
    expect(document.activeElement?.getAttribute('data-testid')).toBe('assistant-cancel')

    await wrapper.find('[data-testid="assistant-confirm"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="assistant-confirmation"]').exists()).toBe(false)
    const operations = wrapper.find('[data-testid="assistant-operations"]')
    expect(operations.text()).toContain('delete_post')
    expect(operations.text()).toContain('apagado')
  })

  it('descarta a proposta no cancelamento, sem aplicar', async () => {
    stubRoutes([
      { method: 'GET', path: '/api/v1/assistant/tools', body: tools },
      {
        method: 'POST',
        path: '/api/v1/assistant/sessions/s1/tools/delete_post',
        status: 202,
        body: {
          status: 'proposed',
          tool: 'delete_post',
          proposal: { token: 'tok-2', tool: 'delete_post', session_id: 's1' },
        },
      },
    ])

    const wrapper = mount(AssistantPanel, { props: { sessionId: 's1' } })
    await flushPromises()
    await wrapper.find('[data-testid="assistant-tool"]').setValue('delete_post')
    await wrapper.find('[data-testid="assistant-call-tool"]').trigger('click')
    await flushPromises()

    await wrapper.find('[data-testid="assistant-cancel"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="assistant-confirmation"]').exists()).toBe(false)
    expect(callsTo('/confirmations/')).toHaveLength(0)
    expect(wrapper.find('[data-testid="assistant-operations"]').exists()).toBe(false)
  })

  it('aplica uma ferramenta não destrutiva direto, sem portão', async () => {
    stubRoutes([
      { method: 'GET', path: '/api/v1/assistant/tools', body: tools },
      {
        method: 'POST',
        path: '/api/v1/assistant/sessions/s1/tools/read_post',
        body: { status: 'executed', tool: 'read_post', output: 'conteúdo' },
      },
    ])

    const wrapper = mount(AssistantPanel, { props: { sessionId: 's1' } })
    await flushPromises()
    await wrapper.find('[data-testid="assistant-tool"]').setValue('read_post')
    await wrapper.find('[data-testid="assistant-call-tool"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="assistant-confirmation"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="assistant-operations"]').text()).toContain('conteúdo')
  })

  it('recusa argumentos que não são JSON antes de chamar o backend', async () => {
    stubRoutes([{ method: 'GET', path: '/api/v1/assistant/tools', body: tools }])

    const wrapper = mount(AssistantPanel, { props: { sessionId: 's1' } })
    await flushPromises()
    await wrapper.find('[data-testid="assistant-tool"]').setValue('read_post')
    await wrapper.find('[data-testid="assistant-tool-args"]').setValue('{')
    await wrapper.find('[data-testid="assistant-call-tool"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="assistant-error"]').text()).toContain('valid JSON')
    expect(callsTo('/tools/')).toHaveLength(0)
  })
})
