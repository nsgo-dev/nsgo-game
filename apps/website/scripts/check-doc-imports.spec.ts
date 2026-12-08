// Tests for check-doc-imports.ts, run with `bun test`.

import assert from 'node:assert/strict'
import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import { describe, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { checkDocImports, extractGamePaths } from './check-doc-imports.ts'

const REPO = fileURLToPath(new URL('../../../', import.meta.url))
const DOCS_EN = path.join(REPO, 'docs', 'en')

describe('extractGamePaths', () => {
  test('extracts imports and commands while skipping GitHub web URLs', () => {
    const md = [
      'See [repo](https://github.com/nsgo-dev/game/issues/1557) and [example](https://github.com/nsgo-dev/game/tree/main/examples/caverun).',
      '```go',
      'import "github.com/nsgo-dev/game/pkg/sprite"',
      '```',
      'Run `go run github.com/nsgo-dev/game/cmd/game@latest new mygame`.',
      'Or `go get github.com/nsgo-dev/game@main`.',
    ].join('\n')
    assert.deepEqual(extractGamePaths(md), [
      { path: 'github.com/nsgo-dev/game/pkg/sprite', raw: 'github.com/nsgo-dev/game/pkg/sprite' },
      { path: 'github.com/nsgo-dev/game/cmd/game', version: 'latest', raw: 'github.com/nsgo-dev/game/cmd/game@latest' },
      { path: 'github.com/nsgo-dev/game', version: 'main', raw: 'github.com/nsgo-dev/game@main' },
    ])
  })
})

describe('checkDocImports', () => {
  test('fails on a nonexistent package and on @main in release docs', async () => {
    const tmp = await mkdtemp(path.join(os.tmpdir(), 'nsgo-doc-imports-'))
    try {
      const md = path.join(tmp, 'llms-full.txt')
      await writeFile(
        md,
        '```go\nimport "github.com/nsgo-dev/game/pkg/doesnotexist"\n```\n`go get github.com/nsgo-dev/game@main`\n',
        'utf8',
      )
      const result = await checkDocImports({ markdownPath: md, moduleDir: REPO, version: 'v0.9.0' })
      assert.ok(result.problems.some((p) => p.includes('pkg/doesnotexist')), `expected missing package error, got: ${result.problems}`)
      assert.ok(result.problems.some((p) => p.includes('@main')), `expected @main error, got: ${result.problems}`)
    } finally {
      await rm(tmp, { recursive: true, force: true })
    }
  })

  test('verifies every import path and install command in docs/en against the current module', { timeout: 60_000 }, async () => {
    const result = await checkDocImports({ markdownPath: DOCS_EN, moduleDir: REPO, version: 'main' })
    assert.deepEqual(result.problems, [])
    assert.ok(result.checkedPackages.includes('github.com/nsgo-dev/game/pkg/gameloop'))
    assert.ok(result.checkedPackages.includes('github.com/nsgo-dev/game/cmd/game'))
    assert.ok(result.checkedPackages.includes('github.com/nsgo-dev/game/pkg/vehicle3d'))
    assert.ok(result.checkedTemplates.includes('github.com/nsgo-dev/game/template'))
  })
})
