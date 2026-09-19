import { describe, it, expect } from 'vitest'
import { FORMAT_TIME_ZONE, formatCurrency, formatDate, formatDateTime, formatRelativeTime } from '../format'

/**
 * FEAT-095: currency and dates read the same on any client.
 *
 * The timezone guard lives in the implementation (every instant is formatted with
 * an explicit `timeZone`), so this suite is expected to pass unchanged under any
 * `TZ` value — that is exactly what the two runs in the verification do.
 */
describe('format', () => {
  describe('formatDate', () => {
    it('renders an instant in the fixed time zone, not the client one', () => {
      expect(formatDate('2026-01-15T02:30:00Z')).toBe('14/01/2026')
      expect(formatDate(new Date('2026-01-15T02:30:00Z'))).toBe('14/01/2026')
      expect(formatDate(Date.parse('2026-07-04T12:00:00Z'))).toBe('04/07/2026')
    })

    it('keeps a date-only value as the calendar date it names', () => {
      expect(formatDate('2026-01-15')).toBe('15/01/2026')
      expect(formatDate('2026-12-31')).toBe('31/12/2026')
    })

    it('decides the calendar day in the fixed zone across the whole UTC range', () => {
      // 00:00Z and 23:59Z are different days in every zone; São Paulo pins them.
      expect(formatDate('2026-03-09T00:00:00Z')).toBe('08/03/2026')
      expect(formatDate('2026-03-09T23:59:00Z')).toBe('09/03/2026')
    })

    it('returns an empty string for missing or unparseable input', () => {
      expect(formatDate(null)).toBe('')
      expect(formatDate(undefined)).toBe('')
      expect(formatDate('')).toBe('')
      expect(formatDate('not-a-date')).toBe('')
    })
  })

  describe('formatDateTime', () => {
    it('pins date and time to the fixed time zone', () => {
      expect(formatDateTime('2026-01-15T02:30:00Z')).toBe('14/01/2026, 23:30')
      expect(formatDateTime(new Date('2026-01-15T02:30:00Z'))).toBe('14/01/2026, 23:30')
    })

    it('renders a date-only value at midnight of that calendar day', () => {
      expect(formatDateTime('2026-01-15')).toBe('15/01/2026, 00:00')
    })

    it('returns an empty string for missing or unparseable input', () => {
      expect(formatDateTime(null)).toBe('')
      expect(formatDateTime('not-a-date')).toBe('')
    })
  })

  describe('formatRelativeTime', () => {
    const now = '2026-01-15T12:00:00Z'

    it('picks the largest unit that fits', () => {
      expect(formatRelativeTime('2026-01-15T12:00:00Z', now)).toBe('agora')
      expect(formatRelativeTime('2026-01-15T11:30:00Z', now)).toBe('há 30 minutos')
      expect(formatRelativeTime('2026-01-15T09:00:00Z', now)).toBe('há 3 horas')
      expect(formatRelativeTime('2026-01-14T12:00:00Z', now)).toBe('ontem')
      expect(formatRelativeTime('2026-01-20T12:00:00Z', now)).toBe('em 5 dias')
      expect(formatRelativeTime('2025-11-15T12:00:00Z', now)).toBe('há 2 meses')
      expect(formatRelativeTime('2024-01-15T12:00:00Z', now)).toBe('há 2 anos')
    })

    it('is symmetric for the present and past minute floor', () => {
      expect(formatRelativeTime('2026-01-15T11:59:30Z', now)).toBe('há 30 segundos')
      expect(formatRelativeTime('2026-01-15T12:00:30Z', now)).toBe('em 30 segundos')
    })

    it('defaults `now` to the current instant', () => {
      expect(formatRelativeTime(Date.now())).toBe('agora')
      expect(formatRelativeTime(Date.now() - 3 * 60 * 60 * 1000)).toBe('há 3 horas')
    })

    it('returns an empty string for missing or unparseable input', () => {
      expect(formatRelativeTime(null, now)).toBe('')
      expect(formatRelativeTime('2026-01-15T12:00:00Z', 'not-a-date')).toBe('')
    })
  })

  describe('formatCurrency', () => {
    // Intl separates the symbol from the value with a non-breaking space (U+00A0).
    const brl = (value: string) => `R$\u00A0${value}`

    it('formats every value in pt-BR/BRL regardless of the client locale', () => {
      expect(formatCurrency(1234.5)).toBe(brl('1.234,50'))
      expect(formatCurrency(0)).toBe(brl('0,00'))
      expect(formatCurrency(1234567.891)).toBe(brl('1.234.567,89'))
    })

    it('treats missing values as zero', () => {
      expect(formatCurrency(null)).toBe(brl('0,00'))
      expect(formatCurrency(undefined)).toBe(brl('0,00'))
    })

    it('declares the fixed time zone the formatters pin to', () => {
      expect(FORMAT_TIME_ZONE).toBe('America/Sao_Paulo')
    })
  })
})
