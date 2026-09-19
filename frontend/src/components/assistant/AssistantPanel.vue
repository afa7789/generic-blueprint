/**
 * Painel do assistente (FEAT-056). Consome o envelope do backend:
 * ferramentas expostas por papel, turno com cota por usuário e trava de turno,
 * e o portão de confirmação que separa a proposta da aplicação de uma ação
 * destrutiva.
 *
 * O componente não decide autorização nem cota: o backend recusa com código
 * estável (`quota_exceeded`, `turn_in_progress`) e o painel traduz isso em uma
 * mensagem que o usuário entende.
 */
<script setup lang="ts">
import { nextTick, onMounted, ref, useId } from 'vue'
import { api, ApiError } from '../../services/api'

interface AssistantTool {
  name: string
  description: string
  destructive: boolean
}

interface AssistantProposal {
  token: string
  tool: string
  session_id: string
}

interface ToolCallResponse {
  status: 'proposed' | 'executed'
  tool: string
  output?: string
  proposal?: AssistantProposal
}

interface TurnResponse {
  reply: string
  tools: AssistantTool[]
}

interface TranscriptLine {
  id: number
  role: 'user' | 'assistant'
  text: string
}

interface AppliedOperation {
  tool: string
  output: string
}

const props = defineProps<{ sessionId?: string; title?: string }>()

const headingId = useId()
const gateId = useId()
const inputId = useId()
const toolSelectId = useId()
const toolArgsId = useId()

const session = ref(props.sessionId ?? '')
const draft = ref('')
const toolName = ref('')
const toolArgs = ref('{}')
const lines = ref<TranscriptLine[]>([])
const tools = ref<AssistantTool[]>([])
const operations = ref<AppliedOperation[]>([])
const proposal = ref<AssistantProposal | null>(null)
const notice = ref('')
const failureMessage = ref('')
const sending = ref(false)
const cancelButton = ref<HTMLButtonElement | null>(null)
let lineId = 0

/** Mensagens do backend com código estável viram texto acionável. */
function describe(failure: unknown): void {
  if (failure instanceof ApiError) {
    if (failure.code === 'quota_exceeded') {
      notice.value = 'You have reached the assistant turn limit. Try again later.'
      return
    }
    if (failure.code === 'turn_in_progress') {
      notice.value = 'A turn is already running on this session.'
      return
    }
    if (failure.status === 401 || failure.status === 403) {
      notice.value = 'Your role cannot use the assistant.'
      return
    }
  }
  failureMessage.value = failure instanceof Error ? failure.message : 'Could not reach the assistant.'
}

/** Abre a sessão na primeira ação quando o host não forneceu uma. */
async function ensureSession(): Promise<string> {
  if (session.value) return session.value
  const created = await api.post<{ id: string }>('/api/v1/assistant/sessions', {
    title: props.title ?? 'Assistant',
  })
  session.value = created.id
  return session.value
}

async function loadTools(): Promise<void> {
  try {
    const exposed = await api.get<{ tools: AssistantTool[] }>('/api/v1/assistant/tools')
    tools.value = exposed.tools
  } catch (failure) {
    describe(failure)
  }
}

async function sendTurn(): Promise<void> {
  const message = draft.value.trim()
  if (!message || sending.value) return
  notice.value = ''
  failureMessage.value = ''
  sending.value = true
  lines.value.push({ id: (lineId += 1), role: 'user', text: message })
  draft.value = ''
  try {
    const id = await ensureSession()
    const turn = await api.post<TurnResponse>(`/api/v1/assistant/sessions/${id}/turns`, { message })
    lines.value.push({ id: (lineId += 1), role: 'assistant', text: turn.reply })
    tools.value = turn.tools
  } catch (failure) {
    describe(failure)
  } finally {
    sending.value = false
  }
}

/** Executa a tool; uma destrutiva volta como proposta, nunca aplicada aqui. */
async function callTool(): Promise<void> {
  if (!toolName.value) return
  notice.value = ''
  failureMessage.value = ''
  let args: unknown
  try {
    args = JSON.parse(toolArgs.value.trim() || '{}')
  } catch {
    failureMessage.value = 'The arguments must be valid JSON.'
    return
  }
  try {
    const id = await ensureSession()
    const call = await api.post<ToolCallResponse>(
      `/api/v1/assistant/sessions/${id}/tools/${toolName.value}`,
      args,
    )
    if (call.status === 'proposed' && call.proposal) {
      proposal.value = call.proposal
      await nextTick()
      // O padrão do projeto: o foco começa na saída segura, nunca na ação perigosa.
      cancelButton.value?.focus()
      return
    }
    operations.value.push({ tool: call.tool, output: call.output ?? '' })
  } catch (failure) {
    describe(failure)
  }
}

async function confirmProposal(): Promise<void> {
  const pending = proposal.value
  if (!pending) return
  notice.value = ''
  failureMessage.value = ''
  try {
    const applied = await api.post<ToolCallResponse>(`/api/v1/assistant/confirmations/${pending.token}`)
    operations.value.push({ tool: applied.tool, output: applied.output ?? '' })
    proposal.value = null
  } catch (failure) {
    describe(failure)
  }
}

function cancelProposal(): void {
  proposal.value = null
}

onMounted(loadTools)
</script>

<template>
  <section class="assistant" :aria-labelledby="headingId">
    <h3 :id="headingId" class="assistant-title">{{ title ?? 'Assistant' }}</h3>

    <p v-if="notice" class="assistant-notice" role="status" data-testid="assistant-notice">
      {{ notice }}
    </p>
    <p v-if="failureMessage" class="assistant-error" role="alert" data-testid="assistant-error">
      {{ failureMessage }}
    </p>

    <ol class="assistant-transcript" role="log" data-testid="assistant-transcript" aria-live="polite">
      <li v-for="line in lines" :key="line.id" :class="`assistant-line assistant-line--${line.role}`">
        {{ line.text }}
      </li>
    </ol>

    <form class="assistant-composer" @submit.prevent="sendTurn">
      <label :for="inputId" class="assistant-label">Message</label>
      <textarea
        :id="inputId"
        v-model="draft"
        class="assistant-input"
        rows="2"
        data-testid="assistant-input"
      ></textarea>
      <button type="submit" class="assistant-button" :disabled="sending" data-testid="assistant-send">
        {{ sending ? 'Sending…' : 'Send' }}
      </button>
    </form>

    <div v-if="tools.length" class="assistant-tools">
      <label :for="toolSelectId" class="assistant-label">Tool</label>
      <select :id="toolSelectId" v-model="toolName" class="assistant-select" data-testid="assistant-tool">
        <option value="" disabled>Select a tool</option>
        <option v-for="tool in tools" :key="tool.name" :value="tool.name">
          {{ tool.name }}{{ tool.destructive ? ' (needs confirmation)' : '' }}
        </option>
      </select>

      <label :for="toolArgsId" class="assistant-label">Arguments (JSON)</label>
      <textarea
        :id="toolArgsId"
        v-model="toolArgs"
        class="assistant-input"
        rows="2"
        data-testid="assistant-tool-args"
      ></textarea>

      <button type="button" class="assistant-button" @click="callTool" data-testid="assistant-call-tool">
        Run tool
      </button>
    </div>

    <div
      v-if="proposal"
      class="assistant-gate"
      role="group"
      :aria-labelledby="gateId"
      data-testid="assistant-confirmation"
    >
      <p :id="gateId" class="assistant-gate-text">
        Apply <strong>{{ proposal.tool }}</strong>? This changes data, and only happens if you
        confirm.
      </p>
      <div class="assistant-gate-actions">
        <button ref="cancelButton" type="button" class="assistant-button" @click="cancelProposal" data-testid="assistant-cancel">
          Cancel
        </button>
        <button
          type="button"
          class="assistant-button assistant-button--danger"
          @click="confirmProposal"
          data-testid="assistant-confirm"
        >
          Confirm
        </button>
      </div>
    </div>

    <div v-if="operations.length" class="assistant-operations">
      <h4 class="assistant-subtitle">Applied actions</h4>
      <ul class="assistant-operation-list" data-testid="assistant-operations">
        <li v-for="(operation, index) in operations" :key="index" class="assistant-operation">
          <span class="assistant-operation-tool">{{ operation.tool }}</span>
          <span v-if="operation.output" class="assistant-operation-output">{{ operation.output }}</span>
        </li>
      </ul>
    </div>
  </section>
</template>

<style scoped>
.assistant {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-lg);
  background: var(--color-surface-raised);
  color: var(--color-text);
  font-family: var(--font-sans);
}

.assistant-title,
.assistant-subtitle {
  margin: 0;
  font-family: var(--font-heading);
  color: var(--color-text-heading);
}

.assistant-title {
  font-size: var(--font-size-lg);
}

.assistant-subtitle {
  font-size: var(--font-size-sm);
}

.assistant-notice,
.assistant-error {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-md);
  font-size: var(--font-size-sm);
}

.assistant-notice {
  border: 1px solid var(--color-warning);
  background: var(--color-warning-bg);
  color: var(--color-warning);
}

.assistant-error {
  border: 1px solid var(--color-danger);
  background: var(--color-danger-bg);
  color: var(--color-danger);
}

.assistant-transcript {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.assistant-line {
  max-width: 90%;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-md);
  background: var(--color-surface-subtle);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-normal);
  white-space: pre-wrap;
}

.assistant-line--user {
  align-self: flex-end;
  background: var(--color-accent-bg);
  color: var(--color-accent);
}

.assistant-composer,
.assistant-tools {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.assistant-label {
  font-size: var(--font-size-xs);
  color: var(--color-text-muted);
}

.assistant-input,
.assistant-select {
  width: 100%;
  padding: var(--space-2);
  border: 1px solid var(--color-border-strong);
  border-radius: var(--radius-md);
  background: var(--color-surface);
  color: var(--color-text);
  font-family: inherit;
  font-size: var(--font-size-sm);
}

.assistant-button {
  align-self: flex-start;
  min-height: 32px;
  padding: var(--space-2) var(--space-4);
  border: 1px solid var(--color-accent-border);
  border-radius: var(--radius-md);
  background: var(--color-accent-bg);
  color: var(--color-accent);
  font-size: var(--font-size-sm);
  cursor: pointer;
}

.assistant-button:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.assistant-button--danger {
  border-color: var(--color-danger);
  background: var(--color-danger-bg);
  color: var(--color-danger);
}

.assistant-gate {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border: 1px solid var(--color-warning);
  border-radius: var(--radius-md);
  background: var(--color-warning-bg);
}

.assistant-gate-text {
  margin: 0;
  font-size: var(--font-size-sm);
  color: var(--color-text-heading);
}

.assistant-gate-actions {
  display: flex;
  gap: var(--space-2);
}

.assistant-operation-list {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.assistant-operation {
  display: flex;
  gap: var(--space-2);
  align-items: baseline;
  padding: var(--space-1) var(--space-3);
  border: 1px solid var(--color-success);
  border-radius: var(--radius-lg);
  background: var(--color-success-bg);
  font-size: var(--font-size-xs);
  color: var(--color-success);
}
</style>
