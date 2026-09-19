// Automated per-page audit: contrast, target size, overflow/clipping and the
// a11y subset WCAG asks for and the repo has no checker for (FEAT-115).
//
// The whole audit runs in the page, on the same document the screenshot is
// taken from, so a finding and its PNG always describe the same render. The
// WCAG thresholds come from .ux-review/budget.yaml (norms), never from a
// constant buried here.

/**
 * Single source of the colour math: serialized into the page by
 * `installContrastHelpers` and used directly by the unit tests.
 */
export function contrastHelpers() {
  function parseRgb(value) {
    const match = /rgba?\(\s*([\d.]+)[,\s]+([\d.]+)[,\s]+([\d.]+)(?:[,\s/]+([\d.]+))?\s*\)/.exec(value ?? '')
    if (!match) return null
    return {
      r: Number(match[1]),
      g: Number(match[2]),
      b: Number(match[3]),
      a: match[4] === undefined ? 1 : Number(match[4]),
    }
  }

  // WCAG 2.x relative luminance.
  function relativeLuminance({ r, g, b }) {
    const channel = (raw) => {
      const c = raw / 255
      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
    }
    return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)
  }

  function contrastRatio(foreground, background) {
    const l1 = relativeLuminance(foreground)
    const l2 = relativeLuminance(background)
    const [light, dark] = l1 >= l2 ? [l1, l2] : [l2, l1]
    return Math.round(((light + 0.05) / (dark + 0.05)) * 100) / 100
  }

  function blend(top, bottom) {
    const a = top.a
    return {
      r: Math.round(top.r * a + bottom.r * (1 - a)),
      g: Math.round(top.g * a + bottom.g * (1 - a)),
      b: Math.round(top.b * a + bottom.b * (1 - a)),
      a: 1,
    }
  }

  return { parseRgb, relativeLuminance, contrastRatio, blend }
}

/** Installs window.__uxContrast in the page (one implementation, two callers). */
export async function installContrastHelpers(page) {
  await page.evaluate(`window.__uxContrast = (${contrastHelpers.toString()})()`)
}

/** Runs the in-page audit and returns { findings, caveats, stats }. */
export async function auditPage(page, { norms, viewportWidth }) {
  return page.evaluate(inPageAudit, { norms, viewportWidth })
}

function inPageAudit({ norms, viewportWidth }) {
  const { parseRgb, contrastRatio, blend } = window.__uxContrast
  const MAX_PER_RULE = 25
  const findings = []
  const caveats = []
  const truncatedRules = new Set()
  const perRule = new Map()
  const seen = new Set()

  const visible = (el) => {
    if (typeof el.checkVisibility === 'function') {
      if (!el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true })) return false
    }
    const rect = el.getBoundingClientRect()
    return rect.width >= 3 && rect.height >= 3
  }

  const cssPath = (el) => {
    const parts = []
    let node = el
    let depth = 0
    while (node && node.nodeType === 1 && depth < 4) {
      let part = node.tagName.toLowerCase()
      if (node.id) {
        parts.unshift(`${part}#${node.id}`)
        break
      }
      const classes = (node.getAttribute('class') ?? '').split(/\s+/).filter(Boolean).slice(0, 2)
      if (classes.length > 0) part += `.${classes.join('.')}`
      const parent = node.parentElement
      if (parent) {
        const siblings = [...parent.children].filter(child => child.tagName === node.tagName)
        if (siblings.length > 1) part += `:nth-of-type(${siblings.indexOf(node) + 1})`
      }
      parts.unshift(part)
      node = node.parentElement
      depth += 1
    }
    return parts.join(' > ')
  }

  const push = (finding) => {
    const key = `${finding.rule}|${finding.selector}|${finding.measured?.text ?? ''}`
    if (seen.has(key)) return
    const count = perRule.get(finding.rule) ?? 0
    perRule.set(finding.rule, count + 1)
    if (count >= MAX_PER_RULE) {
      truncatedRules.add(finding.rule)
      return
    }
    seen.add(key)
    findings.push(finding)
  }

  const textPreview = el => (el.textContent ?? '').trim().replace(/\s+/g, ' ').slice(0, 60)

  // --- contrast (WCAG 2.1 AA 1.4.3) ---
  let textNodes = 0
  let unmeasurableText = 0
  for (const el of document.querySelectorAll('body *')) {
    const own = [...el.childNodes]
      .filter(node => node.nodeType === 3)
      .map(node => node.textContent.trim())
      .join(' ')
      .trim()
    if (own.length < 2) continue
    if (['SCRIPT', 'STYLE', 'NOSCRIPT'].includes(el.tagName)) continue
    if (el.getAttribute('aria-hidden') === 'true') continue
    if (!visible(el)) continue
    textNodes += 1

    const style = getComputedStyle(el)
    const fg = parseRgb(style.color)
    if (!fg) continue
    if (fg.a < 1) {
      unmeasurableText += 1
      continue
    }

    let background = null
    let hasImage = false
    let composited = false
    for (let node = el; node && node.nodeType === 1; node = node.parentElement) {
      const nodeStyle = getComputedStyle(node)
      if (nodeStyle.backgroundImage !== 'none') hasImage = true
      const bg = parseRgb(nodeStyle.backgroundColor)
      if (bg && bg.a > 0) {
        if (bg.a < 1) composited = true
        background = bg.a < 1 ? blend(bg, { r: 255, g: 255, b: 255, a: 1 }) : bg
        break
      }
    }
    if (composited) {
      caveats.push({ kind: 'contrast-composited', selector: cssPath(el), reason: 'translucent background approximated over white' })
    }
    if (hasImage && !background) {
      unmeasurableText += 1
      caveats.push({ kind: 'contrast-unmeasurable', selector: cssPath(el), reason: 'text sits on a background image' })
      continue
    }
    if (!background) background = { r: 255, g: 255, b: 255, a: 1 }

    const size = Number.parseFloat(style.fontSize)
    const weight = Number.parseInt(style.fontWeight, 10) || 400
    const bold = weight >= 600
    const large =
      size >= numsafe(norms.large_text_px, 24) || (bold && size >= numsafe(norms.large_text_bold_px, 18.66))
    const required = large ? numsafe(norms.contrast_aa_large, 3) : numsafe(norms.contrast_aa, 4.5)
    const ratio = contrastRatio(fg, background)
    if (ratio < required) {
      push({
        rule: 'contrast',
        category: 'contrast',
        norm: 'WCAG 2.1 AA 1.4.3',
        severity: ratio < numsafe(norms.contrast_aa_large, 3) ? 'serious' : 'moderate',
        selector: cssPath(el),
        message: `contrast ${ratio}:1 is below the required ${required}:1 for ${large ? 'large' : 'normal'} text`,
        measured: {
          ratio,
          required,
          color: style.color,
          background: `rgb(${background.r}, ${background.g}, ${background.b})`,
          font_size_px: size,
          bold,
          text: textPreview(el),
        },
      })
    }
  }

  // --- target size (WCAG 2.2 AA 2.5.8) ---
  const interactive = document.querySelectorAll(
    'a[href], button, input:not([type="hidden"]), select, textarea, summary, [role="button"], [role="link"], [role="tab"], [role="checkbox"], [role="radio"]',
  )
  let interactiveCount = 0
  for (const el of interactive) {
    if (!visible(el)) continue
    interactiveCount += 1
    const style = getComputedStyle(el)
    // 2.5.8 exempts targets rendered inline inside a sentence.
    if (el.tagName === 'A' && style.display === 'inline') continue
    const rect = el.getBoundingClientRect()
    const min = numsafe(norms.target_size_px, 24)
    if (rect.width >= min && rect.height >= min) continue
    push({
      rule: 'target-size',
      category: 'target',
      norm: 'WCAG 2.2 AA 2.5.8',
      severity: Math.min(rect.width, rect.height) < 16 ? 'serious' : 'moderate',
      selector: cssPath(el),
      message: `interactive target is ${Math.round(rect.width)}×${Math.round(rect.height)}px, below the ${min}px minimum`,
      measured: { width: Math.round(rect.width), height: Math.round(rect.height), required: min, text: textPreview(el) },
    })
  }

  // --- reflow (WCAG 2.1 AA 1.4.10) ---
  const doc = document.documentElement
  const overflowPx = doc.scrollWidth - doc.clientWidth
  if (overflowPx > numsafe(norms.reflow_overflow_px, 0)) {
    push({
      rule: 'reflow',
      category: 'overflow',
      norm: 'WCAG 2.1 AA 1.4.10',
      severity: viewportWidth <= 400 ? 'serious' : 'moderate',
      selector: 'html',
      message: `page overflows horizontally by ${overflowPx}px at a ${viewportWidth}px viewport`,
      measured: { overflow_px: overflowPx, scroll_width: doc.scrollWidth, client_width: doc.clientWidth, viewport: viewportWidth },
    })
  }

  // --- clipped text ---
  for (const el of document.querySelectorAll('body *')) {
    if (el.children.length > 0) continue
    const own = (el.textContent ?? '').trim()
    if (own.length < 4 || !visible(el) || el.hasAttribute('title')) continue
    const style = getComputedStyle(el)
    const clips = ['hidden', 'clip'].includes(style.overflow) || style.textOverflow === 'ellipsis'
    if (!clips || el.scrollWidth <= el.clientWidth + 1) continue
    push({
      rule: 'text-clip',
      category: 'overflow',
      norm: 'WCAG 2.1 AA 1.4.10',
      severity: 'minor',
      selector: cssPath(el),
      message: `text is clipped: ${el.scrollWidth}px of content in a ${el.clientWidth}px box and no title/expansion`,
      measured: { scroll_width: el.scrollWidth, client_width: el.clientWidth, text: textPreview(el) },
    })
  }

  // --- accessible names for controls (WCAG 4.1.2) ---
  for (const el of document.querySelectorAll('a[href], button, [role="button"], [role="link"]')) {
    if (!visible(el)) continue
    const labelledBy = el.getAttribute('aria-labelledby')
    const candidates = [
      el.getAttribute('aria-label'),
      labelledBy ? document.getElementById(labelledBy)?.textContent : null,
      el.textContent,
      el.querySelector('img[alt]')?.getAttribute('alt'),
      el.querySelector('svg title')?.textContent,
      el.getAttribute('title'),
    ]
    if (candidates.some(candidate => (candidate ?? '').trim().length > 0)) continue
    push({
      rule: 'control-name',
      category: 'a11y',
      norm: 'WCAG 2.1 A 4.1.2 / 2.4.4',
      severity: 'serious',
      selector: cssPath(el),
      message: `${el.tagName.toLowerCase()} has no accessible name (no text, aria-label, img alt or title)`,
      measured: { tag: el.tagName.toLowerCase(), html: el.outerHTML.slice(0, 120) },
    })
  }

  // --- form controls without a label (WCAG 3.3.2 / 1.3.1) ---
  for (const el of document.querySelectorAll('input:not([type="hidden"]), select, textarea')) {
    if (!visible(el)) continue
    const labelled =
      el.getAttribute('aria-label') ||
      el.getAttribute('aria-labelledby') ||
      el.closest('label') ||
      (el.id && document.querySelector(`label[for="${CSS.escape(el.id)}"]`)) ||
      el.getAttribute('title')
    if (labelled) continue
    push({
      rule: 'input-label',
      category: 'a11y',
      norm: 'WCAG 2.1 A 1.3.1 / 3.3.2',
      severity: 'serious',
      selector: cssPath(el),
      message: 'form control has no label, aria-label or title',
      measured: { tag: el.tagName.toLowerCase(), type: el.getAttribute('type') ?? null, name: el.getAttribute('name') ?? null },
    })
  }

  // --- images without a text alternative (WCAG 1.1.1) ---
  let images = 0
  for (const el of document.querySelectorAll('img')) {
    if (!visible(el)) continue
    images += 1
    if (el.hasAttribute('alt')) continue
    push({
      rule: 'img-alt',
      category: 'a11y',
      norm: 'WCAG 2.1 A 1.1.1',
      severity: 'serious',
      selector: cssPath(el),
      message: 'img has no alt attribute',
      measured: { src: (el.getAttribute('src') ?? '').slice(0, 120) },
    })
  }

  // --- heading structure (WCAG 1.3.1) ---
  const headings = [...document.querySelectorAll('h1, h2, h3, h4, h5, h6')].filter(visible)
  if (headings.length > 0) {
    let previous = 0
    for (const heading of headings) {
      const level = Number(heading.tagName[1])
      if (previous > 0 && level > previous + 1) {
        push({
          rule: 'heading-order',
          category: 'a11y',
          norm: 'WCAG 2.1 A 1.3.1',
          severity: 'minor',
          selector: cssPath(heading),
          message: `heading level jumps from h${previous} to h${level}`,
          measured: { from: previous, to: level, text: textPreview(heading) },
        })
      }
      previous = level
    }
  } else {
    push({
      rule: 'heading-order',
      category: 'a11y',
      norm: 'WCAG 2.1 A 1.3.1',
      severity: 'minor',
      selector: 'main',
      message: 'screen has no headings at all',
      measured: { headings: 0 },
    })
  }

  // --- document level (WCAG 3.1.1 / 2.4.2) ---
  if (!document.documentElement.getAttribute('lang')) {
    push({
      rule: 'document-lang',
      category: 'a11y',
      norm: 'WCAG 2.1 A 3.1.1',
      severity: 'serious',
      selector: 'html',
      message: 'html element has no lang attribute',
      measured: { lang: null },
    })
  }
  if (document.title.trim().length === 0) {
    push({
      rule: 'document-title',
      category: 'a11y',
      norm: 'WCAG 2.1 A 2.4.2',
      severity: 'serious',
      selector: 'html',
      message: 'document has no title',
      measured: { title: '' },
    })
  }

  const bySeverity = { critical: 0, serious: 0, moderate: 0, minor: 0 }
  const byCategory = {}
  for (const finding of findings) {
    bySeverity[finding.severity] += 1
    byCategory[finding.category] = (byCategory[finding.category] ?? 0) + 1
  }

  return {
    findings,
    caveats,
    stats: {
      text_nodes: textNodes,
      unmeasurable_text: unmeasurableText,
      interactive: interactiveCount,
      images,
      truncated_rules: [...truncatedRules],
      by_severity: bySeverity,
      by_category: byCategory,
    },
  }

  function numsafe(value, fallback) {
    return typeof value === 'number' && Number.isFinite(value) ? value : fallback
  }
}
