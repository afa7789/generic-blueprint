import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, it, expect, beforeAll } from 'vitest'
import { CHART_PALETTE, CHART_SERIES_TOKENS, chartColor, readChartPalette } from '../chart'

// happy-dom replaces the global URL, so resolve through node:url instead.
const tokensCss = readFileSync(
  join(dirname(fileURLToPath(import.meta.url)), '../../../styles/tokens.css'),
  'utf8',
)

/**
 * FEAT-096: the chart palette is an export of the design tokens, not a list of
 * hardcoded colors, and it follows the theme.
 */
describe('chart palette', () => {
  it('is built from semantic tokens declared in tokens.css', () => {
    for (const token of CHART_SERIES_TOKENS) {
      expect(tokensCss, `${token} is not declared in tokens.css`).toContain(`${token}:`)
    }
  })

  it('exposes token references, one per series slot', () => {
    expect(CHART_PALETTE).toEqual(CHART_SERIES_TOKENS.map((token) => `var(${token})`))
  })

  it('cycles the palette, including negative indexes', () => {
    expect(chartColor(0)).toBe(CHART_PALETTE[0])
    expect(chartColor(CHART_PALETTE.length)).toBe(CHART_PALETTE[0])
    expect(chartColor(-1)).toBe(CHART_PALETTE[CHART_PALETTE.length - 1])
  })

  describe('against the real tokens', () => {
    beforeAll(() => {
      const style = document.createElement('style')
      style.textContent = tokensCss
      document.head.appendChild(style)
      document.documentElement.removeAttribute('data-theme')
    })

    it('resolves to the values tokens.css declares, one hue per series', () => {
      const colors = readChartPalette()

      expect(colors).toHaveLength(CHART_SERIES_TOKENS.length)
      for (const color of colors) {
        expect(colors.indexOf(color), `${color} is duplicated`).toBe(colors.lastIndexOf(color))
        expect(tokensCss, `${color} does not come from tokens.css`).toContain(color)
      }
    })

    it('changes every color when the theme changes', () => {
      const light = readChartPalette()

      document.documentElement.setAttribute('data-theme', 'dark')
      const dark = readChartPalette()

      for (const [index, color] of dark.entries()) {
        expect(color, `${CHART_SERIES_TOKENS[index]} kept its light value`).not.toBe(light[index])
      }

      document.documentElement.removeAttribute('data-theme')
    })

    it('falls back to token references outside a themed document', () => {
      expect(readChartPalette(document.createElement('div'))).toEqual([...CHART_PALETTE])
    })
  })
})
