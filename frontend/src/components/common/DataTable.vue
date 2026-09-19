// Shared generic table (FEAT-086).
//
// Covers sorting, client-side pagination, loading (skeleton), empty and error
// states, keyboard/ARIA support, and per-user column preferences (order,
// visibility, width) persisted by the caller-provided `tableId`.
<script setup lang="ts" generic="T extends object">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useAuthStore } from '../../stores/auth'
import {
  type ColumnPreference,
  type DataTableColumn,
  loadPreferences,
  mergePreferences,
  savePreferences,
} from './tablePreferences'

const props = withDefaults(
  defineProps<{
    columns: DataTableColumn[]
    rows: T[]
    /** Identifies this table's persisted preferences; must be stable per table. */
    tableId: string
    /** Row property holding a unique key. */
    rowKey?: string
    /** Accessible table caption, rendered visually hidden. */
    caption?: string
    loading?: boolean
    error?: string
    emptyText?: string
    /** Rows per page; 0 disables pagination. */
    pageSize?: number
    minColumnWidth?: number
  }>(),
  {
    rowKey: 'id',
    caption: '',
    loading: false,
    error: '',
    emptyText: 'No records found.',
    pageSize: 10,
    minColumnWidth: 64,
  },
)

defineSlots<{
  cell?: (props: { row: T; column: DataTableColumn }) => unknown
}>()

const emit = defineEmits<{
  'sort-change': [payload: { key: string; direction: 'asc' | 'desc' | null }]
}>()

const auth = useAuthStore()
const userId = computed(() => auth.user?.id ?? null)

const preferences = ref<ColumnPreference[]>(loadPreferences(props.tableId, userId.value, props.columns))

watch([() => props.tableId, userId], () => {
  preferences.value = loadPreferences(props.tableId, userId.value, props.columns)
})

function commit(next: ColumnPreference[]) {
  preferences.value = next
  savePreferences(props.tableId, userId.value, next)
}

const columnsByKey = computed(
  () => new Map(props.columns.map(column => [column.key, column])),
)

const mergedPreferences = computed(() =>
  mergePreferences(props.columns, preferences.value),
)

const visibleColumns = computed(() =>
  mergedPreferences.value
    .filter(preference => !preference.hidden)
    .flatMap(preference => {
      const column = columnsByKey.value.get(preference.key)
      return column ? [{ column, preference }] : []
    }),
)

// ---- sorting --------------------------------------------------------------

const sortKey = ref<string | null>(null)
const sortDirection = ref<'asc' | 'desc' | null>(null)
const announcement = ref('')

function ariaSort(key: string) {
  if (sortKey.value !== key || !sortDirection.value) return 'none'
  return sortDirection.value === 'asc' ? 'ascending' : 'descending'
}

function sortIndicator(key: string) {
  if (sortKey.value !== key || !sortDirection.value) return ''
  return sortDirection.value === 'asc' ? '\u2191' : '\u2193'
}

function toggleSort(key: string) {
  if (sortKey.value !== key) {
    sortKey.value = key
    sortDirection.value = 'asc'
  } else if (sortDirection.value === 'asc') {
    sortDirection.value = 'desc'
  } else {
    sortKey.value = null
    sortDirection.value = null
  }
  page.value = 1
  emit('sort-change', { key, direction: sortDirection.value })
  const label = columnsByKey.value.get(key)?.label ?? key
  announcement.value = sortDirection.value
    ? `Sorted by ${label}, ${sortDirection.value === 'asc' ? 'ascending' : 'descending'}`
    : `Sort cleared`
}

function cellValue(row: T, key: string): unknown {
  return (row as Record<string, unknown>)[key]
}

function compareValues(a: unknown, b: unknown): number {
  if (a == null && b == null) return 0
  if (a == null) return -1
  if (b == null) return 1
  if (typeof a === 'number' && typeof b === 'number') return a - b
  return String(a).localeCompare(String(b), undefined, { numeric: true })
}

const processedRows = computed(() => {
  const rows = [...props.rows]
  const key = sortKey.value
  if (!key || !sortDirection.value) return rows
  const factor = sortDirection.value === 'asc' ? 1 : -1
  return rows.sort((a, b) => compareValues(cellValue(a, key), cellValue(b, key)) * factor)
})

// ---- pagination -----------------------------------------------------------

const page = ref(1)
const totalPages = computed(() =>
  props.pageSize > 0 ? Math.max(1, Math.ceil(processedRows.value.length / props.pageSize)) : 1,
)
const pagedRows = computed(() =>
  props.pageSize > 0
    ? processedRows.value.slice((page.value - 1) * props.pageSize, page.value * props.pageSize)
    : processedRows.value,
)

watch(totalPages, last => {
  if (page.value > last) page.value = last
})

const skeletonRowCount = computed(() => Math.min(Math.max(props.pageSize || 5, 1), 5))

// ---- column preferences ---------------------------------------------------

const menuOpen = ref(false)

function toggleHidden(key: string) {
  const target = mergedPreferences.value.find(preference => preference.key === key)
  if (!target) return
  if (!target.hidden && visibleColumns.value.length <= 1) return
  commit(
    mergedPreferences.value.map(preference =>
      preference.key === key ? { ...preference, hidden: !preference.hidden } : preference,
    ),
  )
}

function moveColumn(key: string, offset: number) {
  const next = mergedPreferences.value.map(preference => ({ ...preference }))
  const from = next.findIndex(preference => preference.key === key)
  const to = from + offset
  if (from < 0 || to < 0 || to >= next.length) return
  const moved = next[from]
  next[from] = next[to]
  next[to] = moved
  commit(next)
}

function setWidth(key: string, width: number) {
  commit(
    mergedPreferences.value.map(preference =>
      preference.key === key ? { ...preference, width } : preference,
    ),
  )
}

function preferredWidth(preference: ColumnPreference, column: DataTableColumn) {
  return preference.width ?? column.width
}

let resizeStart: { key: string; pointerX: number; width: number } | null = null

function onResizeMove(event: PointerEvent) {
  if (!resizeStart) return
  const width = Math.max(props.minColumnWidth, resizeStart.width + (event.clientX - resizeStart.pointerX))
  setWidth(resizeStart.key, width)
}

function stopResize() {
  resizeStart = null
  window.removeEventListener('pointermove', onResizeMove)
  window.removeEventListener('pointerup', stopResize)
}

function startResize(event: PointerEvent, column: DataTableColumn, preference: ColumnPreference) {
  const header = (event.currentTarget as HTMLElement).closest('th')
  resizeStart = {
    key: column.key,
    pointerX: event.clientX,
    width: preferredWidth(preference, column) ?? header?.offsetWidth ?? props.minColumnWidth,
  }
  window.addEventListener('pointermove', onResizeMove)
  window.addEventListener('pointerup', stopResize)
}

function onResizeKeys(event: KeyboardEvent, column: DataTableColumn, preference: ColumnPreference) {
  if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
  event.preventDefault()
  const step = event.shiftKey ? 32 : 8
  const base = preferredWidth(preference, column) ?? props.minColumnWidth
  setWidth(column.key, Math.max(props.minColumnWidth, base + (event.key === 'ArrowRight' ? step : -step)))
}

onBeforeUnmount(stopResize)
</script>

<template>
  <div class="data-table">
    <div class="data-table__toolbar">
      <p class="visually-hidden" aria-live="polite">{{ announcement }}</p>
      <div class="columns-menu">
        <button
          type="button"
          class="button u-focus-ring"
          :aria-expanded="menuOpen"
          aria-haspopup="true"
          @click="menuOpen = !menuOpen"
        >
          Columns
        </button>
        <div v-if="menuOpen" class="columns-panel" role="group" aria-label="Column settings">
          <div
            v-for="(preference, index) in mergedPreferences"
            :key="preference.key"
            class="columns-panel__row"
          >
            <label class="columns-panel__toggle">
              <input
                type="checkbox"
                :checked="!preference.hidden"
                @change="toggleHidden(preference.key)"
              />
              {{ columnsByKey.get(preference.key)?.label ?? preference.key }}
            </label>
            <button
              type="button"
              class="button u-focus-ring"
              :disabled="index === 0"
              :aria-label="`Move ${columnsByKey.get(preference.key)?.label ?? preference.key} left`"
              @click="moveColumn(preference.key, -1)"
            >
              ←
            </button>
            <button
              type="button"
              class="button u-focus-ring"
              :disabled="index === mergedPreferences.length - 1"
              :aria-label="`Move ${columnsByKey.get(preference.key)?.label ?? preference.key} right`"
              @click="moveColumn(preference.key, 1)"
            >
              →
            </button>
          </div>
        </div>
      </div>
    </div>

    <div v-if="error" class="data-table__error" role="alert">{{ error }}</div>

    <table v-else class="data-table__table" :aria-busy="loading">
      <caption v-if="caption" class="visually-hidden">{{ caption }}</caption>
      <thead>
        <tr>
          <th
            v-for="entry in visibleColumns"
            :key="entry.column.key"
            :data-column="entry.column.key"
            :style="{ width: preferredWidth(entry.preference, entry.column) ? `${preferredWidth(entry.preference, entry.column)}px` : undefined }"
            :aria-sort="ariaSort(entry.column.key)"
          >
            <button
              v-if="entry.column.sortable"
              type="button"
              class="sort-button u-focus-ring"
              @click="toggleSort(entry.column.key)"
            >
              {{ entry.column.label }}
              <span aria-hidden="true">{{ sortIndicator(entry.column.key) }}</span>
            </button>
            <span v-else>{{ entry.column.label }}</span>
            <span
              class="resize-handle u-focus-ring"
              role="separator"
              tabindex="0"
              aria-orientation="vertical"
              :aria-label="`Resize ${entry.column.label} column`"
              :aria-valuemin="minColumnWidth"
              :aria-valuenow="preferredWidth(entry.preference, entry.column) ?? 0"
              @pointerdown="startResize($event, entry.column, entry.preference)"
              @keydown="onResizeKeys($event, entry.column, entry.preference)"
            />
          </th>
        </tr>
      </thead>
      <tbody>
        <template v-if="loading">
          <tr v-for="n in skeletonRowCount" :key="`skeleton-${n}`" class="data-table__skeleton">
            <td v-for="entry in visibleColumns" :key="entry.column.key">
              <span class="skeleton-bar" />
            </td>
          </tr>
        </template>
        <tr v-else-if="pagedRows.length === 0">
          <td class="data-table__empty" :colspan="visibleColumns.length">{{ emptyText }}</td>
        </tr>
        <template v-else>
          <tr v-for="row in pagedRows" :key="String(cellValue(row, rowKey))">
            <td
              v-for="entry in visibleColumns"
              :key="entry.column.key"
              :data-column="entry.column.key"
            >
              <slot name="cell" :row="row" :column="entry.column">{{
                cellValue(row, entry.column.key)
              }}</slot>
            </td>
          </tr>
        </template>
      </tbody>
    </table>

    <nav
      v-if="!error && !loading && totalPages > 1"
      class="data-table__pagination"
      aria-label="Pagination"
    >
      <button type="button" class="button u-focus-ring" :disabled="page <= 1" @click="page--">
        Previous
      </button>
      <span>Page {{ page }} of {{ totalPages }}</span>
      <button
        type="button"
        class="button u-focus-ring"
        :disabled="page >= totalPages"
        @click="page++"
      >
        Next
      </button>
    </nav>
  </div>
</template>

<style scoped>
.data-table {
  width: 100%;
  font-size: var(--font-size-sm);
}

.data-table__toolbar {
  display: flex;
  justify-content: flex-end;
  margin-bottom: var(--space-2);
}

.columns-menu {
  position: relative;
}

.columns-panel {
  position: absolute;
  right: 0;
  z-index: 10;
  min-width: 220px;
  padding: var(--space-2);
  background: var(--color-surface-raised);
  border: 1px solid var(--color-border);
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-md);
}

.columns-panel__row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-1) 0;
}

.columns-panel__toggle {
  display: flex;
  flex: 1;
  gap: var(--space-2);
  align-items: center;
  cursor: pointer;
}

.button {
  padding: var(--space-1) var(--space-3);
  min-height: 24px;
  color: var(--color-text-heading);
  background: var(--color-surface-raised);
  border: 1px solid var(--color-border-strong);
  border-radius: var(--radius-sm);
  font: inherit;
  cursor: pointer;
}

.button:disabled {
  opacity: 0.5;
  cursor: default;
}

.data-table__table {
  width: 100%;
  border-collapse: collapse;
  text-align: left;
}

.data-table__table th,
.data-table__table td {
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-border);
}

.data-table__table th {
  position: relative;
  color: var(--color-text);
  font-weight: var(--font-weight-medium);
  background: var(--color-surface-sunken);
}

.sort-button {
  padding: 0;
  color: inherit;
  background: none;
  border: 0;
  font: inherit;
  cursor: pointer;
}

.resize-handle {
  position: absolute;
  inset-block: 0;
  inset-inline-end: 0;
  width: 8px;
  cursor: col-resize;
  background: transparent;
}

.data-table__table tbody tr:hover td {
  background: var(--color-surface-subtle);
}

.data-table__empty,
.data-table__skeleton td {
  text-align: center;
  color: var(--color-text-muted);
  padding: var(--space-8);
}

.data-table__error {
  padding: var(--space-3);
  color: var(--color-danger);
  background: var(--color-danger-bg);
  border: 1px solid var(--color-danger);
  border-radius: var(--radius-md);
}

.skeleton-bar {
  display: block;
  height: 12px;
  background: var(--color-surface-subtle);
  border-radius: var(--radius-sm);
}

.data-table__pagination {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  margin-top: var(--space-4);
  font-size: var(--font-size-sm);
}

.visually-hidden {
  position: absolute;
  width: 1px;
  height: 1px;
  margin: -1px;
  padding: 0;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
  border: 0;
}
</style>
