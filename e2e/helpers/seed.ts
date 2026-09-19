import { execFile } from 'node:child_process'
import { promisify } from 'node:util'

import type { APIRequestContext } from '@playwright/test'

import { E2E_PASSWORD, login, registerUser } from './api'

const execFileAsync = promisify(execFile)

const PROJECT_ROOT = process.env.E2E_PROJECT_ROOT ?? process.cwd()

const COMPOSE_FILE = process.env.E2E_COMPOSE_FILE
const DB_SERVICE = process.env.E2E_DB_SERVICE ?? 'postgres'
const DB_USER = process.env.E2E_DB_USER ?? 'blueprint'
const DB_NAME = process.env.E2E_DB_NAME ?? 'blueprint'
const REDIS_SERVICE = process.env.E2E_REDIS_SERVICE ?? 'redis'

export interface CanonicalUser {
  email: string
  role: string
}

/** Fixtures every role-based spec can rely on, whatever the run order. */
export const CANONICAL_USERS: CanonicalUser[] = [
  { email: 'e2e.admin@e2e.blueprint.test', role: 'admin' },
  { email: 'e2e.operator@e2e.blueprint.test', role: 'operator' },
  { email: 'e2e.user@e2e.blueprint.test', role: 'user' },
]

export const CANONICAL_PRODUCT = 'Plano E2E'

async function composeExec(service: string, args: string[]): Promise<string> {
  const composeArgs = ['compose', ...(COMPOSE_FILE ? ['-f', COMPOSE_FILE] : []), 'exec', '-T', service, ...args]
  try {
    const { stdout } = await execFileAsync('docker', composeArgs, { cwd: PROJECT_ROOT, maxBuffer: 8 * 1024 * 1024 })
    return stdout
  } catch (error) {
    const detail = error as { stderr?: string; message: string }
    throw new Error(`docker ${composeArgs.join(' ')} failed: ${detail.stderr?.trim() || detail.message}`)
  }
}

/** Runs SQL against the stack database — for state the HTTP API cannot express. */
export async function runSql(sql: string): Promise<string> {
  return composeExec(DB_SERVICE, ['psql', '-v', 'ON_ERROR_STOP=1', '-U', DB_USER, '-d', DB_NAME, '-c', sql])
}

/**
 * Runs a `SELECT` against the stack database and returns its rows as objects,
 * so a spec can assert the effect a flow had on the database instead of
 * trusting the HTTP response.
 *
 * The query is wrapped in `json_agg`: psql's unaligned text output would
 * mangle values containing tabs or newlines. Pass the query without a trailing
 * semicolon; column names come from the SELECT aliases.
 */
export async function queryRows<Row>(sql: string): Promise<Row[]> {
  const wrapped = `SELECT COALESCE(json_agg(q), '[]'::json)::text FROM (${sql}) q`
  const output = await composeExec(DB_SERVICE, [
    'psql',
    '-v',
    'ON_ERROR_STOP=1',
    '-U',
    DB_USER,
    '-d',
    DB_NAME,
    '-A',
    '-t',
    '-c',
    wrapped,
  ])
  return JSON.parse(output.trim() || '[]') as Row[]
}

/** Clears every rate-limit counter so auth scenarios start from a clean window. */
export async function resetRateLimits(): Promise<number> {
  const scanned = await composeExec(REDIS_SERVICE, ['redis-cli', '--scan', '--pattern', 'rl:*'])
  const keys = scanned
    .split('\n')
    .map((key) => key.trim())
    .filter(Boolean)
  if (keys.length > 0) await composeExec(REDIS_SERVICE, ['redis-cli', 'DEL', ...keys])
  return keys.length
}

async function ensureCanonicalUser(api: APIRequestContext, user: CanonicalUser): Promise<void> {
  const credentials = { email: user.email, password: E2E_PASSWORD, name: `E2E ${user.role}` }
  try {
    await login(api, credentials)
  } catch {
    // Not provisioned yet (or its password predates this harness): recreate it.
    await registerUser(api, credentials)
  }
}

/**
 * Reprovisions the canonical fixtures: users, their roles, the email
 * verification flag and the catalog entry specs can point at. Idempotent, so a
 * clean suite can run two days in a row without manual intervention.
 */
export async function provisionCanonicalState(api: APIRequestContext): Promise<void> {
  await runSql(
    `UPDATE feature_flags SET enabled = false, updated_at = NOW() WHERE key = 'email_verification_required';`,
  )

  for (const user of CANONICAL_USERS) await ensureCanonicalUser(api, user)

  const roles = CANONICAL_USERS.map((user) => `('${user.email}', '${user.role}')`).join(', ')
  await runSql(`
UPDATE users SET role = v.role, email_verified = true, email_verified_at = COALESCE(email_verified_at, NOW())
FROM (VALUES ${roles}) AS v(email, role)
WHERE users.email = v.email;

INSERT INTO products (name, description, price, stock, is_active)
SELECT '${CANONICAL_PRODUCT}', 'Canonical catalog entry seeded by the e2e globalSetup', 49.90, 100, true
WHERE NOT EXISTS (SELECT 1 FROM products WHERE name = '${CANONICAL_PRODUCT}');
`)
}
