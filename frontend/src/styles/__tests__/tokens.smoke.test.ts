import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, it, expect } from 'vitest'

// happy-dom replaces the global URL, so resolve through node:url instead.
const tokensCss = readFileSync(
  join(dirname(fileURLToPath(import.meta.url)), '../tokens.css'),
  'utf8',
)

/**
 * Guards the design-token contract in src/styles/DESIGN.md:
 * every required semantic token must resolve to a concrete value in both themes,
 * and the semantic layer must stay bound to the brand-kit runtime inputs written
 * by frontend/src/composables/useTheme.ts.
 */

const LIGHT_BLOCK = /(?:^|\})\s*:root\s*\{([^}]*)\}/
const DARK_BLOCK = /(?:^|\})\s*\[data-theme='dark'\]\s*\{([^}]*)\}/
const DARK_MEDIA_BLOCK =
  /@media\s*\(prefers-color-scheme:\s*dark\)\s*\{\s*:root:not\(\[data-theme='light'\]\)\s*\{([^}]*)\}/

function declarations(css: string, block: RegExp): Record<string, string> {
  const match = css.replace(/\/\*[\s\S]*?\*\//g, '').match(block)
  if (!match) throw new Error(`token block not found: ${block}`)
  const map: Record<string, string> = Object.create(null)
  for (const raw of match[1].split(';')) {
    const declaration = raw.trim()
    if (!declaration) continue
    const separator = declaration.indexOf(':')
    if (separator === -1) throw new Error(`malformed declaration: ${declaration}`)
    map[declaration.slice(0, separator).trim()] = declaration.slice(separator + 1).trim()
  }
  return map
}

const light = declarations(tokensCss, LIGHT_BLOCK)
const dark = declarations(tokensCss, DARK_BLOCK)

/** Follows one level of `var(--token)` aliases; falls back to the light theme. */
function resolve(
  map: Record<string, string>,
  name: string,
  fallback: Record<string, string>,
  seen: string[] = [],
): string | undefined {
  const value = map[name] ?? fallback[name]
  if (value === undefined) return undefined
  const alias = value.match(/^var\(\s*(--[a-z0-9-]+)\s*\)$/)
  if (!alias) return value
  if (seen.includes(name)) throw new Error(`circular token alias: ${name}`)
  return resolve(map, alias[1], fallback, [...seen, name])
}

/** Expands `#rgb` to `#rrggbb`; returns null for anything not opaque hex. */
function opaqueHex(value: string | undefined): string | null {
  const short = value?.match(/^#([0-9a-f])([0-9a-f])([0-9a-f])$/i)
  if (short) return `#${short[1]}${short[1]}${short[2]}${short[2]}${short[3]}${short[3]}`

  return value && /^#[0-9a-f]{6}$/i.test(value) ? value.toLowerCase() : null
}

function mustOpaqueHex(value: string | undefined, label: string): string {
  const hex = opaqueHex(value)
  if (hex === null) throw new Error(`${label} is not an opaque hex color: ${value}`)
  return hex
}

/** WCAG 2.x relative luminance of an opaque `#rrggbb` color. */
function luminance(hex: string): number {
  const linear = [1, 3, 5]
    .map((offset) => parseInt(hex.slice(offset, offset + 2), 16) / 255)
    .map((channel) => (channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4))
  return 0.2126 * linear[0] + 0.7152 * linear[1] + 0.0722 * linear[2]
}

/** WCAG 2.x contrast ratio between two opaque colors, always >= 1. */
function contrastRatio(foreground: string, background: string): number {
  const [lighter, darker] = [luminance(foreground), luminance(background)].sort((a, b) => b - a)
  return (lighter + 0.05) / (darker + 0.05)
}

/**
 * Opaque text surfaces a normal-text token can sit on (DESIGN.md §3). The
 * `--color-surface-subtle` layer is alpha-composited at runtime over whatever is
 * behind it, so its effective background is not derivable from the token alone.
 */
const OPAQUE_TEXT_SURFACES = [
  '--color-surface',
  '--color-surface-raised',
  '--color-surface-sunken',
]

const MIN_TEXT_CONTRAST = 4.5

const REQUIRED_COLOR_TOKENS = [
  '--color-surface',
  '--color-surface-raised',
  '--color-surface-subtle',
  '--color-surface-sunken',
  '--color-text',
  '--color-text-heading',
  '--color-text-muted',
  '--color-text-on-accent',
  '--color-border',
  '--color-border-strong',
  '--color-accent',
  '--color-accent-bg',
  '--color-accent-border',
  '--color-success',
  '--color-success-bg',
  '--color-warning',
  '--color-warning-bg',
  '--color-danger',
  '--color-danger-bg',
  '--color-info',
  '--color-info-bg',
]

const REQUIRED_SCALE_TOKENS = [
  '--font-sans',
  '--font-heading',
  '--font-mono',
  '--font-size-xs',
  '--font-size-sm',
  '--font-size-md',
  '--font-size-lg',
  '--font-size-xl',
  '--font-size-2xl',
  '--font-size-3xl',
  '--font-size-4xl',
  '--font-weight-regular',
  '--font-weight-medium',
  '--font-weight-semibold',
  '--font-weight-bold',
  '--line-height-tight',
  '--line-height-snug',
  '--line-height-normal',
  '--line-height-relaxed',
  '--letter-spacing-tight',
  '--letter-spacing-snug',
  '--letter-spacing-normal',
  '--letter-spacing-wide',
  '--space-0',
  '--space-1',
  '--space-2',
  '--space-3',
  '--space-4',
  '--space-5',
  '--space-6',
  '--space-7',
  '--space-8',
  '--space-9',
  '--space-10',
  '--space-11',
  '--space-12',
  '--radius-xs',
  '--radius-sm',
  '--radius-md',
  '--radius-lg',
  '--radius-xl',
  '--radius-full',
  '--focus-ring-width',
  '--focus-ring-offset',
  '--focus-ring-color',
]

/** Semantic token -> brand-kit input that the runtime overrides. */
const BRIDGE: Array<[string, string]> = [
  ['--color-surface', '--bg'],
  ['--color-surface-subtle', '--social-bg'],
  ['--color-surface-sunken', '--code-bg'],
  ['--color-text', '--text'],
  ['--color-text-heading', '--text-h'],
  ['--color-border', '--border'],
  ['--color-accent', '--accent'],
  ['--color-accent-bg', '--accent-bg'],
  ['--color-accent-border', '--accent-border'],
  ['--shadow-md', '--shadow'],
  ['--font-sans', '--sans'],
  ['--font-heading', '--heading'],
  ['--font-mono', '--mono'],
]

describe('design tokens', () => {
  it('resolves every required semantic color token in both themes', () => {
    for (const token of REQUIRED_COLOR_TOKENS) {
      const lightValue = resolve(light, token, light)
      const darkValue = resolve(dark, token, light)

      expect(lightValue, `${token} is missing in the light theme`).toBeTruthy()
      expect(darkValue, `${token} is missing in the dark theme`).toBeTruthy()
      expect(lightValue, `${token} does not resolve to a value in light`).not.toMatch(/^var\(/)
      expect(darkValue, `${token} does not resolve to a value in dark`).not.toMatch(/^var\(/)
      expect(lightValue, `${token} has the same value in both themes`).not.toBe(darkValue)
    }
  })

  it('keeps --color-text-muted at WCAG AA on every opaque text surface, both themes', () => {
    const themes: Array<[string, Record<string, string>]> = [
      ['light', light],
      ['dark', dark],
    ]

    for (const [theme, tokens] of themes) {
      const muted = mustOpaqueHex(
        resolve(tokens, '--color-text-muted', light),
        `--color-text-muted in the ${theme} theme`,
      )

      for (const surface of OPAQUE_TEXT_SURFACES) {
        const background = mustOpaqueHex(
          resolve(tokens, surface, light),
          `${surface} in the ${theme} theme`,
        )
        const ratio = contrastRatio(muted, background)

        expect(
          ratio,
          `${theme}: --color-text-muted ${muted} on ${surface} ${background}`,
        ).toBeGreaterThanOrEqual(MIN_TEXT_CONTRAST)
      }
    }
  })

  it('declares every scale token', () => {
    for (const token of REQUIRED_SCALE_TOKENS) {
      expect(resolve(light, token, light), `${token} is missing`).toBeTruthy()
    }
  })

  it('declares an elevation per theme', () => {
    for (const token of ['--shadow-sm', '--shadow-md', '--shadow-lg']) {
      const lightValue = resolve(light, token, light)
      const darkValue = resolve(dark, token, light)

      expect(lightValue, `${token} is missing in the light theme`).toBeTruthy()
      expect(darkValue, `${token} is missing in the dark theme`).toBeTruthy()
      expect(lightValue, `${token} has the same value in both themes`).not.toBe(darkValue)
    }
  })

  it('keeps the semantic layer bound to the brand-kit runtime inputs', () => {
    for (const [semantic, legacy] of BRIDGE) {
      expect(resolve(light, semantic, light), `${semantic} != var(${legacy}) in light`).toBe(
        resolve(light, legacy, light),
      )
      expect(resolve(dark, semantic, light), `${semantic} != var(${legacy}) in dark`).toBe(
        resolve(dark, legacy, light),
      )
    }
  })

  it('keeps the media-query and attribute dark blocks identical', () => {
    expect(declarations(tokensCss, DARK_MEDIA_BLOCK)).toEqual(dark)
  })

  it('switches colors through the semantic layer and follows the brand-kit runtime', () => {
    const style = document.createElement('style')
    style.textContent = tokensCss
    document.head.appendChild(style)

    const root = document.documentElement
    const computedToken = (name: string) => getComputedStyle(root).getPropertyValue(name)

    const lightSurface = computedToken('--color-surface')
    const lightText = computedToken('--color-text')
    expect(lightSurface).not.toBe('')

    root.setAttribute('data-theme', 'dark')
    expect(computedToken('--color-surface')).not.toBe(lightSurface)
    expect(computedToken('--color-text')).not.toBe(lightText)

    // useTheme.applyTheme() writes the legacy brand-kit names inline.
    root.style.setProperty('--bg', '#123456')
    root.style.setProperty('--accent', '#ff0000')
    expect(computedToken('--color-surface')).toBe('#123456')
    expect(computedToken('--color-accent')).toBe('#ff0000')
    expect(computedToken('--focus-ring-color')).toBe('#ff0000')

    root.removeAttribute('data-theme')
    root.style.removeProperty('--bg')
    root.style.removeProperty('--accent')
  })
})
