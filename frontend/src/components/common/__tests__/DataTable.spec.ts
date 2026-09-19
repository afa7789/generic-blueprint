import { describe, it, expect, beforeEach, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { h } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import DataTable from '../DataTable.vue'
import { useAuthStore } from '../../../stores/auth'
import { mergePreferences, preferencesKey, type DataTableColumn } from '../tablePreferences'

// happy-dom exposes no Storage here; the component reads localStorage on mount.
const storage: Record<string, string> = {}
vi.stubGlobal('localStorage', {
  getItem: (key: string) => storage[key] ?? null,
  setItem: (key: string, value: string) => {
    storage[key] = value
  },
  removeItem: (key: string) => {
    delete storage[key]
  },
  clear: () => {
    Object.keys(storage).forEach(key => delete storage[key])
  },
})

interface Row {
  id: string
  name: string
  total: number
  status: string
}

const columns: DataTableColumn[] = [
  { key: 'name', label: 'Name', sortable: true },
  { key: 'total', label: 'Total', sortable: true },
  { key: 'status', label: 'Status' },
]

const rows: Row[] = [
  { id: '1', name: 'Carol', total: 30, status: 'paid' },
  { id: '2', name: 'Ana', total: 10, status: 'pending' },
  { id: '3', name: 'Bruno', total: 20, status: 'paid' },
  { id: '4', name: 'Dora', total: 40, status: 'pending' },
  { id: '5', name: 'Eve', total: 50, status: 'paid' },
]

function mountTable(
  props: Record<string, unknown> = {},
  userId: string | null = 'user-1',
  options: Record<string, unknown> = {},
) {
  useAuthStore().user = userId
    ? { id: userId, email: `${userId}@blueprint.dev`, name: userId, role: 'admin' }
    : null
  return mount(DataTable, {
    props: { tableId: 'orders', columns, rows, pageSize: 0, ...props },
    ...options,
  })
}

const headerKeys = (wrapper: VueWrapper) =>
  wrapper.findAll('thead th[data-column]').map(th => th.attributes('data-column'))

const columnValues = (wrapper: VueWrapper, key: string) =>
  wrapper.findAll(`tbody td[data-column="${key}"]`).map(td => td.text())

const storedColumns = (userId: string) => {
  const raw = localStorage.getItem(preferencesKey('orders', userId))
  return raw ? (JSON.parse(raw) as { key: string; hidden: boolean; width?: number }[]) : null
}

function chooseStatusColumn(wrapper: VueWrapper) {
  return wrapper.findAll('.columns-panel input')[2]
}

describe('DataTable', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('renders the given columns and rows with the default cell renderer', () => {
    const wrapper = mountTable()

    expect(headerKeys(wrapper)).toEqual(['name', 'total', 'status'])
    expect(columnValues(wrapper, 'name')).toEqual(['Carol', 'Ana', 'Bruno', 'Dora', 'Eve'])
    expect(columnValues(wrapper, 'total')).toEqual(['30', '10', '20', '40', '50'])
  })

  it('renders cells through the cell slot with row and column', () => {
    const wrapper = mountTable({}, 'user-1', {
      slots: {
        cell: (params: { row: Row; column: DataTableColumn }) =>
          h('em', { class: 'custom' }, `${params.column.key}:${params.row.name}`),
      },
    })

    const cells = wrapper.findAll('em.custom')
    expect(cells).toHaveLength(15)
    expect(cells.map(node => node.text())).toContain('name:Carol')
    expect(cells.map(node => node.text())).toContain('status:Ana')
  })

  it('sorts descending then clears, announcing every step', async () => {
    const wrapper = mountTable()
    const nameHeader = () => wrapper.find('thead th[data-column="name"]')
    const sortButton = wrapper.findAll('thead th[data-column="name"] button')[0]

    await sortButton.trigger('click')
    expect(columnValues(wrapper, 'name')).toEqual(['Ana', 'Bruno', 'Carol', 'Dora', 'Eve'])
    expect(nameHeader().attributes('aria-sort')).toBe('ascending')
    expect(wrapper.find('[aria-live]').text()).toBe('Sorted by Name, ascending')

    await sortButton.trigger('click')
    expect(columnValues(wrapper, 'name')).toEqual(['Eve', 'Dora', 'Carol', 'Bruno', 'Ana'])
    expect(nameHeader().attributes('aria-sort')).toBe('descending')
    expect(wrapper.find('[aria-live]').text()).toBe('Sorted by Name, descending')

    await sortButton.trigger('click')
    expect(columnValues(wrapper, 'name')).toEqual(['Carol', 'Ana', 'Bruno', 'Dora', 'Eve'])
    expect(nameHeader().attributes('aria-sort')).toBe('none')
  })

  it('sorts numbers numerically, not lexically', async () => {
    const wrapper = mountTable()
    await wrapper.findAll('thead th[data-column="total"] button')[0].trigger('click')

    expect(columnValues(wrapper, 'total')).toEqual(['10', '20', '30', '40', '50'])
  })

  it('paginates with native, keyboard-focusable buttons', async () => {
    const wrapper = mountTable({ pageSize: 2 }, 'user-1', { attachTo: document.body })

    expect(columnValues(wrapper, 'name')).toEqual(['Carol', 'Ana'])
    const nav = wrapper.find('nav[aria-label="Pagination"]')
    const [previous, next] = nav.findAll('button')

    expect(previous.element.tagName).toBe('BUTTON')
    expect(next.element.tagName).toBe('BUTTON')
    expect(previous.attributes('disabled')).toBeDefined()
    expect(nav.text()).toContain('Page 1 of 3')

    next.element.focus()
    expect(document.activeElement).toBe(next.element)

    await next.trigger('click')
    expect(nav.text()).toContain('Page 2 of 3')
    expect(columnValues(wrapper, 'name')).toEqual(['Bruno', 'Dora'])

    await next.trigger('click')
    expect(next.attributes('disabled')).toBeDefined()
    expect(columnValues(wrapper, 'name')).toEqual(['Eve'])
  })

  it('renders skeleton rows while loading', () => {
    const wrapper = mountTable({ loading: true, pageSize: 3 })

    expect(wrapper.find('table').attributes('aria-busy')).toBe('true')
    expect(wrapper.findAll('tr.data-table__skeleton')).toHaveLength(3)
    expect(wrapper.findAll('tbody td[data-column="name"]')).toHaveLength(0)
    expect(wrapper.find('nav[aria-label="Pagination"]').exists()).toBe(false)
  })

  it('renders the error state instead of the table', () => {
    const wrapper = mountTable({ error: 'Failed to load orders' })

    expect(wrapper.find('[role="alert"]').text()).toBe('Failed to load orders')
    expect(wrapper.find('table').exists()).toBe(false)
  })

  it('renders the empty state with a custom message', () => {
    const wrapper = mountTable({ rows: [], emptyText: 'No orders found.' })

    expect(wrapper.find('td.data-table__empty').text()).toBe('No orders found.')
    expect(columnValues(wrapper, 'name')).toHaveLength(0)
  })

  it('hides a column from the settings menu and keeps one column visible', async () => {
    const wrapper = mountTable()

    await wrapper.find('.columns-menu button').trigger('click')
    await chooseStatusColumn(wrapper).setValue(false)

    expect(headerKeys(wrapper)).toEqual(['name', 'total'])
    expect(storedColumns('user-1')?.find(column => column.key === 'status')?.hidden).toBe(true)

    await chooseStatusColumn(wrapper).setValue(true)
    expect(headerKeys(wrapper)).toEqual(['name', 'total', 'status'])
  })

  it('reorders columns from the settings menu', async () => {
    const wrapper = mountTable()

    await wrapper.find('.columns-menu button').trigger('click')
    await wrapper.find('[aria-label="Move Name right"]').trigger('click')

    expect(headerKeys(wrapper)).toEqual(['total', 'name', 'status'])
    expect(storedColumns('user-1')?.map(column => column.key)).toEqual(['total', 'name', 'status'])
  })

  it('remembers column order, visibility and width for the same user after a remount', async () => {
    const first = mountTable()
    await first.find('.columns-menu button').trigger('click')
    await chooseStatusColumn(first).setValue(false)
    await first.find('[aria-label="Move Total left"]').trigger('click')
    await first.findAll('[role="separator"]')[0].trigger('keydown', { key: 'ArrowRight' })
    first.unmount()

    const second = mountTable()

    expect(headerKeys(second)).toEqual(['total', 'name'])
    expect(second.find('thead th[data-column="total"]').attributes('style')).toContain('72px')
    expect(second.find('thead th[data-column="total"] [role="separator"]').attributes('aria-valuenow')).toBe('72')
  })

  it('does not leak column preferences between two users', async () => {
    const first = mountTable({}, 'user-1')
    await first.find('.columns-menu button').trigger('click')
    await chooseStatusColumn(first).setValue(false)
    first.unmount()

    const second = mountTable({}, 'user-2')

    expect(headerKeys(second)).toEqual(['name', 'total', 'status'])
    expect(storedColumns('user-1')).not.toBeNull()
    expect(storedColumns('user-2')).toBeNull()
  })

  it('resizes a column by keyboard, clamped to the minimum width', async () => {
    const wrapper = mountTable()
    const separator = wrapper.findAll('[role="separator"]')[0]

    await separator.trigger('keydown', { key: 'ArrowLeft' })
    await separator.trigger('keydown', { key: 'ArrowLeft' })

    expect(wrapper.find('thead th[data-column="name"]').attributes('style')).toContain('64px')
    expect(separator.attributes('aria-valuemin')).toBe('64')
  })
})

describe('mergePreferences', () => {
  it('drops unknown columns, applies stored order and appends new columns', () => {
    const merged = mergePreferences(columns, [
      { key: 'status', hidden: true },
      { key: 'gone', hidden: false },
      { key: 'name', hidden: false, width: 200 },
    ])

    expect(merged).toEqual([
      { key: 'status', hidden: true, width: undefined },
      { key: 'name', hidden: false, width: 200 },
      { key: 'total', hidden: false, width: undefined },
    ])
  })
})
