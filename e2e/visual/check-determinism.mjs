#!/usr/bin/env node
// FEAT-112 — determinism check for the visual baselines.
//
// Runs the visual suite twice into two screenshot directories and compares
// them byte by byte. Identical hashes prove the baseline is reproducible;
// any divergence is printed per file and the process exits non-zero.
//
//   node e2e/visual/check-determinism.mjs              # capture twice, compare
//   node e2e/visual/check-determinism.mjs <dirA> <dirB>  # compare existing captures
import { createHash } from 'node:crypto'
import { spawnSync } from 'node:child_process'
import { readFileSync, readdirSync, statSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const REPO_ROOT = path.resolve(HERE, '..', '..')
const CONFIG = path.join(HERE, 'playwright.config.ts')

/** Relative path -> sha256 of every file under `dir`. */
function hashDir(dir) {
  const hashes = new Map()
  const walk = (current) => {
    for (const entry of readdirSync(current, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
      const absolute = path.join(current, entry.name)
      if (entry.isDirectory()) walk(absolute)
      else if (entry.isFile()) {
        hashes.set(path.relative(dir, absolute), createHash('sha256').update(readFileSync(absolute)).digest('hex'))
      }
    }
  }
  walk(dir)
  return hashes
}

function captureSuite(runDir) {
  const binary = path.join(REPO_ROOT, 'node_modules', '.bin', process.platform === 'win32' ? 'playwright.cmd' : 'playwright')
  process.stdout.write(`\n### capture -> ${path.relative(REPO_ROOT, runDir)}\n`)
  const result = spawnSync(binary, ['test', '--config', CONFIG], {
    cwd: REPO_ROOT,
    env: { ...process.env, E2E_VISUAL_RUN_DIR: runDir },
    stdio: 'inherit',
  })
  if (result.status !== 0) {
    console.error(`capture failed with exit code ${result.status ?? 'signal ' + result.signal}`)
    process.exit(result.status ?? 1)
  }
}

function compare(dirA, dirB) {
  const a = hashDir(dirA)
  const b = hashDir(dirB)
  const names = [...new Set([...a.keys(), ...b.keys()])].sort()
  if (names.length === 0) {
    console.error(`no screenshots found in ${dirA} / ${dirB}`)
    process.exit(1)
  }

  const width = Math.max(...names.map((name) => name.length))
  const diverged = []
  console.log(`\n${'file'.padEnd(width)}  verdict    sha256(run1)                                                        sha256(run2)`)
  for (const name of names) {
    const first = a.get(name)
    const second = b.get(name)
    const verdict = first === undefined ? 'missing-1' : second === undefined ? 'missing-2' : first === second ? 'identical' : 'DIVERGED'
    if (verdict !== 'identical') diverged.push(name)
    console.log(
      `${name.padEnd(width)}  ${verdict.padEnd(9)}  ${(first ?? '<absent>').padEnd(64)}  ${second ?? '<absent>'}`,
    )
  }

  if (diverged.length > 0) {
    console.error(`\nFAIL: ${diverged.length}/${names.length} screenshot(s) diverged between the two runs: ${diverged.join(', ')}`)
    process.exit(1)
  }
  console.log(`\nOK: ${names.length}/${names.length} screenshots byte-identical between the two runs — baselines are reproducible.`)
}

const [dirA, dirB] = process.argv.slice(2)
if (dirA && dirB) {
  compare(path.resolve(dirA), path.resolve(dirB))
} else if (dirA || dirB) {
  console.error('usage: node e2e/visual/check-determinism.mjs [dirA dirB]')
  process.exit(2)
} else {
  const run1 = path.join(HERE, 'run-output', 'run1')
  const run2 = path.join(HERE, 'run-output', 'run2')
  captureSuite(run1)
  captureSuite(run2)
  compare(run1, run2)
}
