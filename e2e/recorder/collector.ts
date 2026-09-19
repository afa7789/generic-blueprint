/**
 * Coletor de uma jornada: acumula findings enquanto o recorder percorre as
 * rotas de um papel e monta o relatório (FEAT-118).
 */
import type { Page, Response } from '@playwright/test'

import { resetRateLimits } from '../helpers/seed'
import type {
  Allowlist,
  FalsePositiveRegister,
  Finding,
  FindingCategory,
  FindingKind,
  RoleReport,
  VisitResult,
} from './findings'
import { makeFinding, matchesAllowRule, severityFor } from './findings'
import type { Expectation, FlagMap, Role, RouteEntry } from './routes'
import { pathOfUrl } from './routes'

/** `networkidle` nunca fecha em telas com SSE (AdminLogs): espera limitada. */
const NETWORK_IDLE_MS = 5_000
const SETTLE_MS = 300
/** Abaixo disso a tela é considerada em branco. */
const BLANK_TEXT_MIN = 40
/**
 * O Chromium ecoa toda resposta >=400 como `console.error`. O listener de
 * `response` já registra a mesma falha com status e URL, então o eco vira
 * duplicata — descartado aqui, não mascarado: a categoria `http` continua.
 */
const RESOURCE_LOAD_ECHO = /^Failed to load resource: the server responded with a status of \d+/
/** O limite global do backend é por IP (60 req/min): zera os contadores antes de estourar. */
const RATE_LIMIT_RESET_EVERY = 20

export class JourneyCollector {
  readonly findings: Finding[] = []
  readonly visits: VisitResult[] = []

  private readonly role: Role
  private readonly allow: Allowlist
  private readonly register: FalsePositiveRegister
  private readonly flags: FlagMap
  private route = '/'
  private apiRequests = 0
  private readonly seenIds = new Set<string>()

  constructor(role: Role, allow: Allowlist, register: FalsePositiveRegister, flags: FlagMap) {
    this.role = role
    this.allow = allow
    this.register = register
    this.flags = flags
  }

  attach(page: Page): void {
    page.on('console', (message) => {
      if (message.type() !== 'error') return
      const text = message.text()
      if (RESOURCE_LOAD_ECHO.test(text)) return
      this.record('console', 'console-error', text, { url: pathOfUrl(message.location().url) })
    })

    page.on('pageerror', (error) => {
      this.record('console', 'pageerror', error.message)
    })

    page.on('response', (response) => {
      this.onResponse(response)
    })

    page.on('requestfailed', (request) => {
      const errorText = request.failure()?.errorText ?? 'unknown'
      // Navegação cancelada por redirect do guard é ruído conhecido, não falha.
      if (errorText.includes('ERR_ABORTED')) return
      const url = pathOfUrl(request.url())
      this.record('request', 'request-failed', `request failed: ${errorText} ${url}`, { url })
    })
  }

  private onResponse(response: Response): void {
    const url = pathOfUrl(response.url())
    if (url.startsWith('/api/')) this.apiRequests++
    if (response.status() < 400) return
    this.record('http', 'http-status', `HTTP ${response.status()} ${url}`, { url, status: response.status() })
  }

  private record(category: FindingCategory, kind: FindingKind, message: string, extra: { url?: string; status?: number } = {}): void {
    const finding = makeFinding({
      category,
      kind,
      severity: severityFor(kind, extra.status),
      role: this.role,
      route: this.route,
      message,
      url: extra.url,
      status: extra.status,
    })
    if (this.seenIds.has(finding.id)) return
    this.seenIds.add(finding.id)
    this.findings.push(finding)
  }

  /** Zera os contadores `rl:*` do Redis quando o papel já consumiu a cota por IP. */
  async maybeResetRateLimits(): Promise<void> {
    if (this.apiRequests < RATE_LIMIT_RESET_EVERY) return
    await resetRateLimits()
    this.apiRequests = 0
  }

  async visit(page: Page, entry: RouteEntry, expectation: Expectation): Promise<void> {
    this.route = entry.path
    const startedAt = Date.now()

    try {
      await page.goto(entry.path, { waitUntil: 'domcontentloaded' })
      await page.waitForLoadState('networkidle', { timeout: NETWORK_IDLE_MS }).catch(() => undefined)
      await page.waitForTimeout(SETTLE_MS)
    } catch (error) {
      const detail = error instanceof Error ? error.message : String(error)
      this.record('request', 'navigation-failed', `navigation to ${entry.path} failed: ${detail}`)
    }

    const finalPath = pathOfUrl(page.url())
    const textLength = await page.evaluate(() => document.body.innerText.trim().length).catch(() => 0)
    const blank = textLength < BLANK_TEXT_MIN
    if (blank) {
      this.record('empty', 'blank-screen', `no visible content at ${finalPath} (text length ${textLength})`)
    }

    const ok = finalPath === expectation.path
    if (expectation.reachable && !ok) {
      this.record('missing', 'route-unreachable', `expected ${expectation.path} for ${this.role} but landed on ${finalPath}`)
    }
    if (!expectation.reachable && finalPath === entry.path) {
      this.record('permission', 'permission-pass-through', `${this.role} reached ${entry.path}, which requires ${entry.access}`)
    }

    this.visits.push({
      path: entry.path,
      access: entry.access,
      reachable: expectation.reachable,
      expectedPath: expectation.path,
      finalPath,
      ok,
      blank,
      textLength,
      durationMs: Date.now() - startedAt,
    })
  }

  report(video: string | null, baseURL: string): RoleReport {
    const findings: Finding[] = []
    const allowlisted: Array<Finding & { allowlistedBy: string; reason: string }> = []
    const suppressed: Array<Finding & { suppressedBy: string }> = []

    for (const finding of this.findings) {
      const rule = this.allow.rules.find((candidate) => matchesAllowRule(finding, candidate, this.flags))
      if (rule !== undefined) {
        allowlisted.push({ ...finding, allowlistedBy: rule.id, reason: rule.reason })
        continue
      }
      const accepted = this.register.accepted.find((entry) => entry.id === finding.id)
      if (accepted !== undefined) {
        suppressed.push({ ...finding, suppressedBy: accepted.reason })
        continue
      }
      findings.push(finding)
    }

    const byCategory: Record<string, number> = {}
    const bySeverity: Record<string, number> = {}
    for (const finding of findings) {
      byCategory[finding.category] = (byCategory[finding.category] ?? 0) + 1
      bySeverity[finding.severity] = (bySeverity[finding.severity] ?? 0) + 1
    }

    return {
      schemaVersion: 1,
      tool: 'journey-recorder',
      role: this.role,
      generatedAt: new Date().toISOString(),
      baseURL,
      video,
      summary: {
        routes: this.visits.length,
        findings: findings.length,
        allowlisted: allowlisted.length,
        suppressed: suppressed.length,
        byCategory,
        bySeverity,
      },
      visits: this.visits,
      findings,
      allowlisted,
      suppressed,
    }
  }
}
