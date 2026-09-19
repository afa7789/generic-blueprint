/**
 * Chart primitives shared module (FEAT-096).
 *
 * The palette is *derived* from `src/styles/tokens.css`: this module only names
 * the semantic color tokens, so a theme switch (brand-kit runtime override or
 * `data-theme`) changes the colors without touching any component.
 *
 * Two exports for the two kinds of consumer:
 *   - `CHART_PALETTE` holds token references (`var(--color-...)`), which the CSS
 *     cascade resolves at paint time - what the SVG primitives render;
 *   - `readChartPalette()` resolves the values of the active theme, for consumers
 *     that need a literal color (canvas, exported images).
 */

/** Semantic tokens the chart palette is made of. Order is the series order. */
export const CHART_SERIES_TOKENS = [
  '--color-accent',
  '--color-info',
  '--color-success',
  '--color-warning',
  '--color-danger',
] as const

export interface ChartDatum {
  label: string
  value: number
}

/** Palette as token references, in series order. */
export const CHART_PALETTE: readonly string[] = CHART_SERIES_TOKENS.map((token) => `var(${token})`)

/** Color for series `index`, cycling the palette. */
export function chartColor(index: number): string {
  const slot = ((index % CHART_PALETTE.length) + CHART_PALETTE.length) % CHART_PALETTE.length
  return CHART_PALETTE[slot]
}

/**
 * Value of every palette token in the theme currently applied to `root`.
 * Falls back to the token references when there is no document (SSR/prerender).
 */
export function readChartPalette(root?: Element): string[] {
  const host = root ?? (typeof document === 'undefined' ? undefined : document.documentElement)
  if (!host) return [...CHART_PALETTE]
  const style = getComputedStyle(host)
  return CHART_SERIES_TOKENS.map(
    (token) => style.getPropertyValue(token).trim() || `var(${token})`,
  )
}
