<template>
  <div>
    <HelperBox title="External Tool URLs" description="Configure tool URLs via environment variables. Empty URLs will show tools as unconfigured." envVar="PGWEB_URL, GRAFANA_URL, PROMETHEUS_URL" />
    <div class="page-header">
      <h2>Tools Hub</h2>
      <button class="btn-primary" @click="openCreate">Add Tool</button>
    </div>

    <div v-if="error" class="error">{{ error }}</div>
    <div v-if="loading">Loading...</div>

    <template v-else>
      <div v-for="(group, category) in grouped" :key="category" class="category-group">
        <h3 class="category-title">{{ categoryEmoji(String(category)) }} {{ category }}</h3>
        <div class="tools-grid">
          <DataCard v-for="tool in group" :key="tool.id">
            <template #header>
              <span class="tool-name">{{ tool.name }}</span>
            </template>
            <template #actions>
              <StatusBadge :tone="pingTone(tool.id)" :label="pingLabel(tool.id)" />
            </template>
            <p class="tool-desc">{{ tool.description }}</p>
            <template #footer>
              <div class="tool-footer">
                <a v-if="tool.url" :href="tool.url" target="_blank" class="link-open"><i class="fas fa-external-link-alt"></i> Open</a>
                <span v-else class="link-disabled">No URL</span>
                <button @click="openEdit(tool)">Edit</button>
                <button class="btn-danger" @click="deleteTool(tool.id)">Delete</button>
              </div>
            </template>
          </DataCard>
        </div>
      </div>
      <EmptyState v-if="!Object.keys(grouped).length" title="No tools configured." icon="fa-toolbox" />
    </template>

    <!-- Assistente: catálogo de tools por papel, com portão de confirmação -->
    <AssistantPanel class="tools-assistant" title="Assistente" />

    <!-- Add/Edit Modal -->
    <div v-if="showForm" class="modal-overlay" @click.self="showForm = false">
      <div class="modal">
        <h3>{{ editingId ? 'Edit Tool' : 'Add Tool' }}</h3>
        <div v-if="formError" class="error">{{ formError }}</div>
        <label>Name
          <input v-model="form.name" placeholder="My Tool" />
        </label>
        <label>Description
          <input v-model="form.description" placeholder="Brief description" />
        </label>
        <label>Category
          <input v-model="form.category" placeholder="database" />
        </label>
        <label>URL
          <input v-model="form.url" placeholder="https://..." />
        </label>
        <div class="modal-actions">
          <button class="btn" @click="showForm = false">Cancel</button>
          <button class="btn-primary" @click="saveTool">{{ editingId ? 'Save' : 'Add' }}</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { api } from '../../services/api'
import HelperBox from '../../components/admin/HelperBox.vue'
import AssistantPanel from '../../components/assistant/AssistantPanel.vue'
import DataCard from '../../components/common/DataCard.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import EmptyState from '../../components/common/EmptyState.vue'

interface Tool {
  id: string
  name: string
  description: string
  category: string
  url: string
}

const tools = ref<Tool[]>([])
const loading = ref(false)
const error = ref('')
const pingStatus = ref<Record<string, 'up' | 'down' | 'unconfigured' | 'pending'>>({})

const PING_TONES = {
  up: 'success',
  down: 'danger',
  unconfigured: 'warning',
  pending: 'neutral',
} as const

function pingTone(id: string) {
  return PING_TONES[pingStatus.value[id] ?? 'pending']
}

function pingLabel(id: string) {
  const status = pingStatus.value[id]
  return status === 'pending' || !status ? 'checking…' : status
}
const showForm = ref(false)
const formError = ref('')
const editingId = ref<string | null>(null)
const form = ref({ name: '', description: '', category: '', url: '' })

const grouped = computed(() => {
  const g: Record<string, Tool[]> = {}
  for (const t of tools.value) {
    const cat = t.category || 'other'
    if (!g[cat]) g[cat] = []
    g[cat].push(t)
  }
  return g
})

function categoryEmoji(cat: string) {
  const map: Record<string, string> = {
    database: '🗄️',
    cache: '⚡',
    monitoring: '📊',
    storage: '📦',
  }
  return map[cat.toLowerCase()] || '🔧'
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.get<{ data: Tool[] }>('/api/v1/admin/tools')
    tools.value = data.data
    pingAll()
  } catch (e: unknown) {
    error.value = e instanceof Error ? e.message : 'Failed to load tools'
  } finally {
    loading.value = false
  }
}

function pingAll() {
  for (const tool of tools.value) {
    pingStatus.value[tool.id] = 'pending'
    api.get<{ status: string }>(`/api/v1/admin/tools/${tool.id}/ping`)
      .then((res) => { pingStatus.value[tool.id] = res.status === 'unconfigured' ? 'unconfigured' : res.status === 'up' ? 'up' : 'down' })
      .catch(() => { pingStatus.value[tool.id] = 'down' })
  }
}

function openCreate() {
  editingId.value = null
  form.value = { name: '', description: '', category: '', url: '' }
  formError.value = ''
  showForm.value = true
}

function openEdit(tool: Tool) {
  editingId.value = tool.id
  form.value = { name: tool.name, description: tool.description, category: tool.category, url: tool.url }
  formError.value = ''
  showForm.value = true
}

async function saveTool() {
  formError.value = ''
  if (!form.value.name) { formError.value = 'Name required'; return }
  try {
    if (editingId.value) {
      const data = await api.put<Tool>(`/api/v1/admin/tools/${editingId.value}`, form.value)
      const idx = tools.value.findIndex(t => t.id === editingId.value)
      if (idx !== -1) tools.value[idx] = data
    } else {
      const data = await api.post<Tool>('/api/v1/admin/tools', form.value)
      tools.value.push(data)
      pingStatus.value[data.id] = 'pending'
      api.get(`/api/v1/admin/tools/${data.id}/ping`)
        .then(() => { pingStatus.value[data.id] = 'up' })
        .catch(() => { pingStatus.value[data.id] = 'down' })
    }
    showForm.value = false
  } catch (e: unknown) {
    formError.value = e instanceof Error ? e.message : 'Failed to save'
  }
}

async function deleteTool(id: string) {
  if (!confirm('Delete this tool?')) return
  try {
    await api.delete(`/api/v1/admin/tools/${id}`)
    tools.value = tools.value.filter(t => t.id !== id)
  } catch (e: unknown) {
    error.value = e instanceof Error ? e.message : 'Failed to delete'
  }
}

onMounted(load)
</script>

<style scoped>
.page-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 24px;
}

.page-header h2 { margin: 0; }

.category-group { margin-bottom: 32px; }

.category-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--color-text);
  text-transform: uppercase;
  letter-spacing: 0.05em;
  margin: 0 0 12px;
}

.tools-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
  gap: 16px;
}

.tool-name {
  font-weight: 500;
  font-size: 14px;
  color: var(--color-text-heading);
}

.tool-desc {
  font-size: 13px;
  color: var(--color-text);
  margin: 0;
  flex: 1;
}

.tool-footer {
  display: flex;
  gap: 6px;
  align-items: center;
  flex-wrap: wrap;
}

.link-open {
  border: 1px solid var(--color-accent);
  color: var(--color-accent);
  padding: 4px 10px;
  border-radius: 4px;
  font-size: 12px;
  text-decoration: none;
}

.tool-footer button {
  border: 1px solid var(--color-border);
  background: var(--color-surface);
  color: var(--color-text-heading);
  padding: 4px 10px;
  border-radius: 4px;
  cursor: pointer;
  font-size: 12px;
}

.tool-footer button:hover {
  background: var(--color-surface-sunken);
}

.modal {
  flex-direction: column;
  gap: 12px;
  display: flex;
}

</style>
