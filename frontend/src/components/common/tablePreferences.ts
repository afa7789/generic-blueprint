// Column preferences for the shared DataTable (FEAT-086).
//
// The preference blob (order, visibility, width) is keyed by table id plus the
// signed-in user id, so two users on the same browser never share column state.
// Storage is best effort: a private-mode or quota failure degrades to defaults,
// it never breaks rendering.

export interface DataTableColumn {
  key: string
  label: string
  sortable?: boolean
  /** Initial width in px; resizing overwrites it for the current user. */
  width?: number
}

export interface ColumnPreference {
  key: string
  hidden: boolean
  width?: number
}

const STORAGE_PREFIX = 'blueprint:datatable'

export function preferencesKey(tableId: string, userId: string | null): string {
  return `${STORAGE_PREFIX}:${tableId}:${userId ?? 'anonymous'}`
}

export function defaultPreferences(columns: DataTableColumn[]): ColumnPreference[] {
  return columns.map(column => ({ key: column.key, hidden: false, width: column.width }))
}

/**
 * Folds stored preferences onto the columns the component was given:
 * unknown keys are dropped, new columns are appended in declaration order.
 */
export function mergePreferences(
  columns: DataTableColumn[],
  stored: ColumnPreference[],
): ColumnPreference[] {
  const storedByKey = new Map(stored.map(preference => [preference.key, preference]))
  const merged = columns.map((column): ColumnPreference => {
    const preference = storedByKey.get(column.key)
    return {
      key: column.key,
      hidden: preference?.hidden ?? false,
      width: preference?.width ?? column.width,
    }
  })

  const storedOrder = new Map(
    stored
      .map(preference => preference.key)
      .filter(key => columns.some(column => column.key === key))
      .map((key, index) => [key, index]),
  )
  return merged.sort(
    (a, b) => (storedOrder.get(a.key) ?? Infinity) - (storedOrder.get(b.key) ?? Infinity),
  )
}

function isColumnPreference(value: unknown): value is ColumnPreference {
  if (typeof value !== 'object' || value === null) return false
  const candidate = value as Partial<ColumnPreference>
  return typeof candidate.key === 'string' && typeof candidate.hidden === 'boolean'
}

export function loadPreferences(
  tableId: string,
  userId: string | null,
  columns: DataTableColumn[],
): ColumnPreference[] {
  try {
    const raw = localStorage.getItem(preferencesKey(tableId, userId))
    if (!raw) return defaultPreferences(columns)
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return defaultPreferences(columns)
    return mergePreferences(columns, parsed.filter(isColumnPreference))
  } catch {
    return defaultPreferences(columns)
  }
}

export function savePreferences(
  tableId: string,
  userId: string | null,
  columns: ColumnPreference[],
): void {
  try {
    localStorage.setItem(preferencesKey(tableId, userId), JSON.stringify(columns))
  } catch {
    // ponytail: no fallback store; add when a user-scoped server preference API exists
  }
}
