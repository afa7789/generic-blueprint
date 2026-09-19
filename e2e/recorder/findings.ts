/**
 * Schema de findings do recorder (FEAT-119).
 *
 * Categorias e severidades são estáveis: relatórios de dias diferentes podem
 * ser comparados por categoria, e o registro versionado de falsos positivos
 * (`scripts/ux/false-positives.json`) indexa por `id` — o fingerprint do achado.
 */
import { createHash } from 'node:crypto'
import { readFile } from 'node:fs/promises'

import type { FlagMap, Role } from './routes'

/** Enum fechado. `action` fica reservado para interações que o recorder venha a dirigir. */
export const FINDING_CATEGORIES = ['console', 'request', 'http', 'empty', 'missing', 'action', 'permission'] as const
export type FindingCategory = (typeof FINDING_CATEGORIES)[number]

export const SEVERITIES = ['critical', 'high', 'medium', 'low'] as const
export type Severity = (typeof SEVERITIES)[number]

export type FindingKind =
  | 'console-error'
  | 'pageerror'
  | 'http-status'
  | 'request-failed'
  | 'navigation-failed'
  | 'blank-screen'
  | 'route-unreachable'
  | 'permission-pass-through'
  | 'interaction-failed'

export interface Finding {
  /** Fingerprint estável: mesma categoria + papel + rota + mensagem ⇒ mesmo id. */
  id: string
  category: FindingCategory
  severity: Severity
  role: Role
  route: string
  kind: FindingKind
  message: string
  url?: string
  status?: number
}

export function fingerprint(parts: string[]): string {
  return createHash('sha256').update(parts.join('\u0000')).digest('hex').slice(0, 16)
}

export function makeFinding(input: Omit<Finding, 'id'>): Finding {
  return {
    ...input,
    id: fingerprint([input.category, input.kind, input.role, input.route, input.message]),
  }
}

/** Severidade derivada do kind (e do status, para HTTP) — nunca escolhida no call site. */
export function severityFor(kind: FindingKind, status?: number): Severity {
  switch (kind) {
    case 'console-error':
      return 'medium'
    case 'http-status':
      return status !== undefined && status >= 500 ? 'high' : 'medium'
    case 'pageerror':
    case 'request-failed':
    case 'navigation-failed':
    case 'blank-screen':
    case 'route-unreachable':
    case 'permission-pass-through':
    case 'interaction-failed':
      return 'high'
  }
}

export interface AllowRule {
  id: string
  reason: string
  match: {
    category?: FindingCategory
    role?: Role
    kind?: FindingKind
    status?: number
    route?: string
    urlIncludes?: string
    messageIncludes?: string
    /**
     * Só vale enquanto esta flag estiver DESLIGADA. Desligada ⇒ o backend
     * responde 404 no endpoint gated (`RequireFeature`); se a flag for ligada e
     * o 404 continuar, a regra deixa de casar e o achado volta a aparecer.
     */
    featureFlagDisabled?: string
  }
}

export interface Allowlist {
  version: number
  rules: AllowRule[]
}

export function matchesAllowRule(finding: Finding, rule: AllowRule, flags: FlagMap): boolean {
  const { match } = rule
  if (match.featureFlagDisabled !== undefined && flags[match.featureFlagDisabled] !== false) return false
  if (match.category !== undefined && match.category !== finding.category) return false
  if (match.role !== undefined && match.role !== finding.role) return false
  if (match.kind !== undefined && match.kind !== finding.kind) return false
  if (match.status !== undefined && match.status !== finding.status) return false
  if (match.route !== undefined && match.route !== finding.route) return false
  if (match.urlIncludes !== undefined && !(finding.url ?? '').includes(match.urlIncludes)) return false
  if (match.messageIncludes !== undefined && !finding.message.includes(match.messageIncludes)) return false
  return true
}

export interface AcceptedFinding {
  id: string
  category: FindingCategory
  severity: Severity
  role: Role
  route: string
  message: string
  reason: string
  acceptedAt: string
}

export interface FalsePositiveRegister {
  version: number
  tool: string
  accepted: AcceptedFinding[]
}

export interface VisitResult {
  path: string
  access: string
  reachable: boolean
  expectedPath: string
  finalPath: string
  ok: boolean
  blank: boolean
  textLength: number
  durationMs: number
}

export interface ReportSummary {
  routes: number
  findings: number
  allowlisted: number
  suppressed: number
  byCategory: Record<string, number>
  bySeverity: Record<string, number>
}

export interface RoleReport {
  schemaVersion: 1
  tool: 'journey-recorder'
  role: Role
  generatedAt: string
  baseURL: string
  video: string | null
  summary: ReportSummary
  visits: VisitResult[]
  findings: Finding[]
  allowlisted: Array<Finding & { allowlistedBy: string; reason: string }>
  suppressed: Array<Finding & { suppressedBy: string }>
}

export async function loadAllowlist(path: string): Promise<Allowlist> {
  const parsed = JSON.parse(await readFile(path, 'utf8')) as Partial<Allowlist>
  return { version: parsed.version ?? 1, rules: parsed.rules ?? [] }
}

export async function loadRegister(path: string): Promise<FalsePositiveRegister> {
  const parsed = JSON.parse(await readFile(path, 'utf8')) as Partial<FalsePositiveRegister>
  return { version: parsed.version ?? 1, tool: parsed.tool ?? 'journey-recorder', accepted: parsed.accepted ?? [] }
}
