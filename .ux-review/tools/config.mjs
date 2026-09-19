// Kit configuration (FEAT-164).
//
// The review pipeline is a kit, not a repo-local script: it must not encode the
// layout of the repository it was extracted from. Every path it reads belongs
// to the consuming project and is supplied through UX_* environment variables;
// `resolveConfig` also takes an explicit env map, so a caller (a test, another
// tool) can resolve the config without mutating process.env.
//
// Defaults reproduce the blueprint layout, which is what the shipped pipeline
// and its tests run against. A consumer that installs the kit by version sets
// UX_PROJECT_ROOT (or the narrower overrides below) and supplies its own
// catalogue, budget, fixtures and router.

import path from 'node:path'
import process from 'node:process'

/**
 * Resolves the project paths the pipeline reads and writes.
 *
 * | Env var | Default | Meaning |
 * | --- | --- | --- |
 * | `UX_PROJECT_ROOT` | `process.cwd()` | Consuming project root |
 * | `UX_FRONTEND_SRC` | `<root>/frontend/src` | Source tree whose component paths the catalogue validates |
 * | `UX_ROUTER` | `<UX_FRONTEND_SRC>/router/index.ts` | Module declaring the `const routes` table |
 * | `UX_CATALOGUE` | `<root>/.ux-review/screens.yaml` | Screen catalogue |
 * | `UX_BUDGET` | `<root>/.ux-review/budget.yaml` | Quality budget |
 * | `UX_FIXTURES` | `<root>/.ux-review/fixtures` | Deterministic API fixtures |
 * | `UX_OUT` | `<root>/.ux-review/out` | Generated report, inventory and shots |
 * | `UX_BASE_URL` | `http://localhost` | App under review |
 */
export function resolveConfig(env = process.env) {
  const root = path.resolve(env.UX_PROJECT_ROOT ?? process.cwd())
  const frontendSrc = path.resolve(env.UX_FRONTEND_SRC ?? path.join(root, 'frontend', 'src'))
  return {
    root,
    frontendSrc,
    routerSource: path.resolve(env.UX_ROUTER ?? path.join(frontendSrc, 'router', 'index.ts')),
    catalogue: path.resolve(env.UX_CATALOGUE ?? path.join(root, '.ux-review', 'screens.yaml')),
    budget: path.resolve(env.UX_BUDGET ?? path.join(root, '.ux-review', 'budget.yaml')),
    fixturesDir: path.resolve(env.UX_FIXTURES ?? path.join(root, '.ux-review', 'fixtures')),
    outDir: path.resolve(env.UX_OUT ?? path.join(root, '.ux-review', 'out')),
    baseUrl: env.UX_BASE_URL ?? 'http://localhost',
  }
}

/** The config of the current process. */
export const config = resolveConfig()
