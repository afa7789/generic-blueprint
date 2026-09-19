<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { api, API_URL } from '../../services/api'
import HelperBox from '../../components/admin/HelperBox.vue'
import EmptyState from '../../components/common/EmptyState.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'

interface EnvVar {
  key: string
  value: string
  is_set: boolean
  is_secret: boolean
  category: string
  description: string
  required: boolean
}

interface FeatureFlag {
  id: number
  key: string
  enabled: boolean
}

interface FeatureDep {
  flagKey: string
  requiredEnvs: string[]
}

const FEATURE_DEPS: FeatureDep[] = [
  { flagKey: 'payments_stripe',           requiredEnvs: ['STRIPE_KEY'] },
  { flagKey: 'payments_pix',              requiredEnvs: ['STRIPE_KEY'] },
  { flagKey: 'ai_blog_enabled',           requiredEnvs: ['OPENAI_KEY'] },
  { flagKey: 'email_auto_enabled',        requiredEnvs: ['SMTP_HOST', 'SMTP_PORT'] },
  { flagKey: 'email_verification_required', requiredEnvs: ['SMTP_HOST', 'REDIS_URL'] },
]

const envVars = ref<EnvVar[]>([])
const features = ref<FeatureFlag[]>([])
const error = ref('')
const filterCategory = ref('all')
const importText = ref('')
const importResult = ref<{ updated: number; skipped: number; message: string; errors?: string[] } | null>(null)
const showImport = ref(false)

const categories = computed(() => {
  const cats = new Set(envVars.value.map(v => v.category))
  return ['all', ...Array.from(cats).sort()]
})

const filtered = computed(() => {
  if (filterCategory.value === 'all') return envVars.value
  return envVars.value.filter(v => v.category === filterCategory.value)
})

const missingRequired = computed(() => envVars.value.filter(v => v.required && !v.is_set))
const missingOptional = computed(() => envVars.value.filter(v => !v.required && !v.is_set && !v.is_secret))

// For each feature dep entry, compute which ENVs are missing
const featureDepsWithStatus = computed(() => {
  const envMap = new Map(envVars.value.map(v => [v.key, v.is_set]))
  return FEATURE_DEPS.map(dep => {
    const flag = features.value.find(f => f.key === dep.flagKey)
    const missingEnvs = dep.requiredEnvs.filter(k => !envMap.get(k))
    return {
      flagKey: dep.flagKey,
      enabled: flag?.enabled ?? false,
      requiredEnvs: dep.requiredEnvs,
      missingEnvs,
      warn: (flag?.enabled ?? false) && missingEnvs.length > 0,
    }
  })
})

async function load() {
  error.value = ''
  try {
    const [envData, featData] = await Promise.all([
      api.get<{ data: EnvVar[] }>('/api/v1/admin/config/env'),
      api.get<FeatureFlag[]>('/api/v1/admin/features').catch(() => [] as FeatureFlag[]),
    ])
    envVars.value = envData.data || []
    features.value = Array.isArray(featData) ? featData : []
  } catch (e: unknown) {
    error.value = e instanceof Error ? e.message : 'Failed to load configuration'
  }
}

function exportEnv() {
  window.open('/api/v1/admin/config/export', '_blank')
}

async function doImport() {
  if (!importText.value.trim()) return
  try {
    const res = await fetch(`${API_URL}/api/v1/admin/config/import`, {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': 'text/plain' },
      body: importText.value,
    })
    const result = await res.json() as { updated: number; skipped: number; message: string; errors?: string[] }
    importResult.value = result
    await load()
  } catch (e: any) {
    importResult.value = { updated: 0, skipped: 0, message: e.message || 'Import failed' }
  }
}

async function importFile(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  importText.value = await file.text()
  input.value = ''
}

onMounted(load)
</script>

<template>
  <div>
    <HelperBox
      title="Configuration Panel"
      description="View environment variable status, export DB settings as .env, and import settings from .env files. ENV vars require server restart. DB-backed settings (security, feature flags) take effect immediately."
    />

    <div class="header">
      <h2>Configuration</h2>
      <div class="actions">
        <button @click="exportEnv" class="btn">Export .env</button>
        <button @click="showImport = !showImport" class="btn">{{ showImport ? 'Cancel Import' : 'Import .env' }}</button>
      </div>
    </div>

    <!-- ── Load failure: keeps the screen usable and reloadable ── -->
    <EmptyState
      v-if="error"
      role="alert"
      icon="fa-triangle-exclamation"
      title="Could not load configuration"
      :description="error"
    >
      <button class="btn" @click="load">Try again</button>
    </EmptyState>

    <!-- ── Active Feature Flags ── -->
    <section v-if="!error" class="section-card">
      <h3 class="section-title">Active Feature Flags</h3>
      <EmptyState v-if="features.length === 0" title="No feature flags found." icon="fa-flag" />
      <div v-else class="flag-grid">
        <StatusBadge
          v-for="f in features"
          :key="f.id"
          :tone="f.enabled ? 'success' : 'neutral'"
          :label="f.key"
        />
      </div>
    </section>

    <!-- ── Feature → ENV Dependency Map ── -->
    <section v-if="!error" class="section-card">
      <h3 class="section-title">Feature → ENV Dependencies</h3>
      <table class="dep-table">
        <thead>
          <tr>
            <th>Flag</th>
            <th>Flag Status</th>
            <th>Required ENVs</th>
            <th>ENV Status</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="dep in featureDepsWithStatus" :key="dep.flagKey" :class="{ 'dep-warn': dep.warn }">
            <td><code>{{ dep.flagKey }}</code></td>
            <td>
              <StatusBadge :tone="dep.enabled ? 'success' : 'neutral'" :label="dep.enabled ? 'Enabled' : 'Disabled'" />
            </td>
            <td>
              <span v-for="env in dep.requiredEnvs" :key="env" class="env-tag">{{ env }}</span>
            </td>
            <td>
              <span v-if="dep.missingEnvs.length === 0" class="env-ok">All set</span>
              <span v-else class="env-missing">
                Missing: {{ dep.missingEnvs.join(', ') }}
                <span v-if="dep.warn" class="warn-icon" title="Feature is enabled but ENV is missing">⚠</span>
              </span>
            </td>
          </tr>
        </tbody>
      </table>
    </section>

    <!-- Import panel -->
    <div v-if="showImport" class="import-panel">
      <h3>Import Settings</h3>
      <p class="hint">Paste .env content or upload a file. Only DB-backed settings (security, feature flags) will be updated. ENV vars are shown for reference but require server restart.</p>
      <div class="import-actions">
        <label class="btn file-btn">
          Upload .env file
          <input type="file" accept=".env,.txt" @change="importFile" hidden />
        </label>
      </div>
      <textarea v-model="importText" rows="10" placeholder="# Paste .env content here&#10;RATE_LIMIT_API=60&#10;FLAG_STORE_ENABLED=true"></textarea>
      <button @click="doImport" class="btn btn-primary" :disabled="!importText.trim()">Apply Import</button>
      <div v-if="importResult" class="import-result" :class="{ success: importResult.updated > 0 }">
        <p>{{ importResult.message }}</p>
        <ul v-if="importResult.errors?.length">
          <li v-for="(err, i) in importResult.errors" :key="i" class="error-line">{{ err }}</li>
        </ul>
      </div>
    </div>

    <!-- Missing required / optional alerts (contextual, above the ENV table) -->
    <div v-if="!error && missingRequired.length" class="alert alert-error">
      <strong>Missing required ENV vars:</strong>
      <StatusBadge v-for="v in missingRequired" :key="v.key" tone="danger" :label="v.key" />
    </div>
    <div v-if="!error && missingOptional.length" class="alert alert-warn">
      <strong>Unconfigured optional features:</strong>
      <StatusBadge v-for="v in missingOptional" :key="v.key" tone="warning" :label="v.key" />
    </div>

    <!-- Category filter -->
    <div v-if="!error" class="filter-bar">
      <button
        v-for="cat in categories"
        :key="cat"
        :class="['filter-btn', { active: filterCategory === cat }]"
        @click="filterCategory = cat"
      >
        {{ cat }}
      </button>
    </div>

    <!-- ENV vars table -->
    <table v-if="!error">
      <thead>
        <tr>
          <th>Variable</th>
          <th>Status</th>
          <th>Value</th>
          <th>Description</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="v in filtered" :key="v.key" :class="{ missing: v.required && !v.is_set }">
          <td>
            <code>{{ v.key }}</code>
            <span v-if="v.required" class="required-dot" title="Required">*</span>
          </td>
          <td>
            <StatusBadge :tone="v.is_set ? 'success' : 'neutral'" :label="v.is_set ? 'Set' : 'Not set'" />
          </td>
          <td class="value-cell">
            <template v-if="v.is_secret && v.is_set">
              <span class="secret">***</span>
            </template>
            <template v-else-if="v.value">
              <span class="val">{{ v.value }}</span>
            </template>
            <template v-else>
              <span class="empty">—</span>
            </template>
          </td>
          <td class="desc">{{ v.description }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<style scoped>
.header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 20px;
}
h2 { margin: 0; }
.actions { display: flex; gap: 8px; }

.file-btn { cursor: pointer; }

.alert {
  padding: 12px 16px;
  border-radius: 6px;
  margin-bottom: 16px;
  font-size: 13px;
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  align-items: center;
}
.alert-error { background: var(--color-danger-bg); border: 1px solid var(--color-danger); color: var(--color-danger); }
.alert-warn { background: var(--color-warning-bg); border: 1px solid var(--color-warning); color: var(--color-warning); }

.import-panel {
  background: var(--color-surface-sunken);
  border: 1px solid var(--color-border);
  border-radius: 8px;
  padding: 20px;
  margin-bottom: 20px;
}
.import-panel h3 { margin: 0 0 8px; font-size: 16px; color: var(--color-text-heading); }
.hint { font-size: 13px; color: var(--color-text); margin: 0 0 12px; }
.import-actions { margin-bottom: 12px; }
.import-panel textarea {
  width: 100%;
  padding: 12px;
  border: 1px solid var(--color-border);
  border-radius: 6px;
  background: var(--color-surface);
  color: var(--color-text-heading);
  font-family: var(--font-mono);
  font-size: 13px;
  resize: vertical;
  box-sizing: border-box;
  margin-bottom: 12px;
}
.import-result { margin-top: 12px; font-size: 13px; padding: 10px; border-radius: 6px; background: var(--color-surface); }
.import-result.success { border-left: 3px solid var(--color-success); }
.error-line { color: var(--color-danger); font-size: 12px; }

.filter-bar {
  display: flex;
  gap: 4px;
  margin-bottom: 16px;
  flex-wrap: wrap;
}
.filter-btn {
  padding: 6px 12px;
  border: 1px solid var(--color-border);
  border-radius: 4px;
  background: var(--color-surface);
  color: var(--color-text);
  cursor: pointer;
  font-size: 12px;
  text-transform: capitalize;
}
.filter-btn.active {
  background: var(--color-accent-bg);
  color: var(--color-accent);
  border-color: var(--color-accent-border);
}

table { width: 100%; border-collapse: collapse; }
th, td { padding: 10px 12px; text-align: left; border-bottom: 1px solid var(--color-border); font-size: 13px; }
th { font-weight: 500; color: var(--color-text); font-size: 11px; text-transform: uppercase; letter-spacing: 0.05em; }

tr.missing { background: var(--color-danger-bg); }

code { font-size: 12px; padding: 2px 6px; background: var(--color-surface-sunken); border-radius: 3px; }
.required-dot { color: var(--color-danger); margin-left: 4px; font-weight: bold; }

.value-cell { font-family: var(--font-mono); font-size: 12px; max-width: 200px; overflow: hidden; text-overflow: ellipsis; }
.secret { color: var(--color-text); }
.val { color: var(--color-accent); }
.empty { color: var(--color-text); opacity: 0.4; }
.desc { color: var(--color-text); font-size: 12px; max-width: 250px; }

/* Feature flags & dep map */
.section-card {
  background: var(--color-surface-sunken);
  border: 1px solid var(--color-border);
  border-radius: 8px;
  padding: 20px;
  margin-bottom: 20px;
}
.section-title { margin: 0 0 14px; font-size: 15px; color: var(--color-text-heading); font-weight: 600; }
.flag-grid { display: flex; flex-wrap: wrap; gap: 8px; }

.dep-table { width: 100%; border-collapse: collapse; }
.dep-table th, .dep-table td { padding: 9px 12px; text-align: left; border-bottom: 1px solid var(--color-border); font-size: 13px; }
.dep-table th { font-weight: 500; color: var(--color-text); font-size: 11px; text-transform: uppercase; letter-spacing: 0.05em; }
tr.dep-warn { background: var(--color-danger-bg); }

.env-tag {
  display: inline-block;
  margin-right: 4px;
  padding: 2px 7px;
  border-radius: 4px;
  font-family: var(--font-mono);
  font-size: 11px;
  background: var(--color-surface);
  border: 1px solid var(--color-border);
  color: var(--color-text-heading);
}
.env-ok   { color: var(--color-success); font-size: 12px; }
.env-missing { color: var(--color-danger); font-size: 12px; font-family: var(--font-mono); }
.warn-icon { margin-left: 4px; font-style: normal; }
</style>
