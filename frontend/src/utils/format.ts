/**
 * Centralized pt-BR formatting (FEAT-095).
 *
 * Contract: every user-visible currency/date value goes through this module.
 * Two guards make the output independent from the client machine:
 *
 *   - the locale is fixed (`pt-BR`), never the browser locale;
 *   - every instant is rendered in the fixed `FORMAT_TIME_ZONE`, never in the
 *     client's own zone, so the same instant reads the same on any machine.
 *
 * Date-only strings (`YYYY-MM-DD`) are calendar dates, not instants: they are
 * rendered exactly as written instead of being shifted into `FORMAT_TIME_ZONE`.
 *
 * Currency is re-exported from `./currency` on purpose: one formatter, one
 * source of truth.
 */
export { formatCurrency } from './currency'

const FORMAT_LOCALE = 'pt-BR'

/** Display zone for every instant rendered by this module. */
export const FORMAT_TIME_ZONE = 'America/Sao_Paulo'

export type DateInput = string | number | Date

const DATE_ONLY_RE = /^\d{4}-\d{2}-\d{2}$/

const instantDate = new Intl.DateTimeFormat(FORMAT_LOCALE, {
  day: '2-digit',
  month: '2-digit',
  year: 'numeric',
  timeZone: FORMAT_TIME_ZONE,
})

const instantDateTime = new Intl.DateTimeFormat(FORMAT_LOCALE, {
  day: '2-digit',
  month: '2-digit',
  year: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hour12: false,
  timeZone: FORMAT_TIME_ZONE,
})

const calendarDate = new Intl.DateTimeFormat(FORMAT_LOCALE, {
  day: '2-digit',
  month: '2-digit',
  year: 'numeric',
  timeZone: 'UTC',
})

const calendarDateTime = new Intl.DateTimeFormat(FORMAT_LOCALE, {
  day: '2-digit',
  month: '2-digit',
  year: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hour12: false,
  timeZone: 'UTC',
})

const relativeTime = new Intl.RelativeTimeFormat(FORMAT_LOCALE, { numeric: 'auto' })

const MINUTE = 60_000
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

/** Largest unit first; the last entry is the floor for anything below a minute. */
const RELATIVE_UNITS: ReadonlyArray<readonly [Intl.RelativeTimeFormatUnit, number]> = [
  ['year', 365 * DAY],
  ['month', 30 * DAY],
  ['day', DAY],
  ['hour', HOUR],
  ['minute', MINUTE],
  ['second', 1_000],
]

function toDate(value: DateInput | null | undefined): Date | null {
  if (value === null || value === undefined || value === '') return null
  const date = value instanceof Date ? value : new Date(value)
  return Number.isNaN(date.getTime()) ? null : date
}

/** `14/01/2026` for an instant, `15/01/2026` for the calendar date `2026-01-15`. */
export function formatDate(value: DateInput | null | undefined): string {
  const date = toDate(value)
  if (!date) return ''
  const calendarOnly = typeof value === 'string' && DATE_ONLY_RE.test(value)
  return (calendarOnly ? calendarDate : instantDate).format(date)
}

/** `14/01/2026, 23:30` — always with the time, always in `FORMAT_TIME_ZONE`. */
export function formatDateTime(value: DateInput | null | undefined): string {
  const date = toDate(value)
  if (!date) return ''
  const calendarOnly = typeof value === 'string' && DATE_ONLY_RE.test(value)
  return (calendarOnly ? calendarDateTime : instantDateTime).format(date)
}

/**
 * `há 3 horas` / `em 5 dias` / `ontem` / `agora`.
 *
 * `now` is injectable so tests and snapshots stay deterministic; production
 * callers use the default.
 */
export function formatRelativeTime(
  value: DateInput | null | undefined,
  now: DateInput = Date.now(),
): string {
  const date = toDate(value)
  const reference = toDate(now)
  if (!date || !reference) return ''

  const delta = date.getTime() - reference.getTime()
  for (const [unit, ms] of RELATIVE_UNITS) {
    if (unit === 'second' || Math.abs(delta) >= ms) {
      return relativeTime.format(Math.round(delta / ms), unit)
    }
  }
  return ''
}
