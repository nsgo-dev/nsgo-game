// Tests for reading the library's index and filtering the plugins page, run with `bun test`.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { describe, test } from 'node:test'
import { CORE_SCHEMA, load } from 'js-yaml'
import type { ResolvedConfig } from 'vite'
import { filterEntries, libraryEntries, matchesQuery } from '../src/content/library.ts'
import { siteContent } from './content.ts'
import { loadLibraryIndex, parseLibraryIndex } from './library.ts'

const repo = new URL('../../../', import.meta.url).pathname
const SHA = 'aaa9271d22c54e124f688fba0a77ca40c277f590af2d2d539ad5a58e3cca1493'

const PACK_V1 = `  - name: dungeon-tiles
    kind: asset
    packVersion: 1.0.0
    description: A 16x16 stone floor tile and brick wall tile with a TexturePacker atlas.
    tags: [2d, tiles, dungeon, pixel-art]
    license: CC0-1.0
    source: packs/dungeon-tiles
    sha256: ${SHA}
`

// The version 2 example of docs/en/library.md, as PR #3059 defines it, with a pack that sets the metadata version 2 added.
const V2 = `# yaml-language-server: $schema=https://nsgo.games/schemas/library.v2.json
version: 2
packs:
${PACK_V1}  - name: hero-kit
    kind: template
    packVersion: 0.2.0-beta.1
    description: A hero prefab and its scene.
    license: MIT OR Apache-2.0
    authors: [Jane Doe]
    homepage: http://example.com/hero-kit
    icon: https://example.com/hero-kit/icon.png
    screenshots: [https://example.com/hero-kit/1.png]
    source: https://example.com/packs/hero-kit
    sha256: ${SHA}
plugins:
  - name: healthkit
    module: example.com/healthkit
    version: 1.2.0
    engine: '>=0.4.0 <0.5.0'
    description: Health component, ward panel and admit tool.
    tags: [gameplay, editor]
    license: MIT
    authors: [Jane Doe]
    homepage: https://github.com/example/healthkit
    icon: https://example.com/healthkit/icon.png
    screenshots:
      - https://example.com/healthkit/ward.png
    manifestSHA256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
`

const v1 = (packs = PACK_V1) => `version: 1\npacks:\n${packs}`

describe('parseLibraryIndex', () => {
  test('reads the repository index', async () => {
    const index = await loadLibraryIndex(repo)
    assert.equal(index.version, 1)
    assert.ok(index.packs.length > 0)
    assert.deepEqual(index.plugins, [])
  })

  test('reads a version 1 index', () => {
    const index = parseLibraryIndex(v1())
    assert.deepEqual(index.packs[0], {
      name: 'dungeon-tiles',
      kind: 'asset',
      packVersion: '1.0.0',
      description: 'A 16x16 stone floor tile and brick wall tile with a TexturePacker atlas.',
      license: 'CC0-1.0',
      source: 'packs/dungeon-tiles',
      sha256: SHA,
      tags: ['2d', 'tiles', 'dungeon', 'pixel-art'],
      authors: [],
      screenshots: [],
    })
  })

  test('reads a version 2 index with plugins and metadata', () => {
    const index = parseLibraryIndex(V2)
    assert.equal(index.version, 2)
    assert.equal(index.packs[1]?.icon, 'https://example.com/hero-kit/icon.png')
    assert.deepEqual(index.plugins[0]?.screenshots, ['https://example.com/healthkit/ward.png'])
    assert.equal(index.plugins[0]?.engine, '>=0.4.0 <0.5.0')
  })

  const invalid: [string, string, RegExp][] = [
    ['an empty file', '', /empty/],
    ['an unknown top-level field', `${v1()}extra: 1\n`, /extra: unknown field/],
    ['an unknown pack field', v1(PACK_V1.replace('    license:', '    licence: x\n    license:')), /packs\[0\]\.licence: unknown field/],
    ['a duplicate key', v1(PACK_V1.replace('    license: CC0-1.0', '    license: CC0-1.0\n    license: MIT')), /duplicated mapping key/],
    ['a second document', `${v1()}---\nversion: 1\n`, /single document/],
    ['an unsupported version', 'version: 3\n', /unsupported version 3/],
    ['a version written as a string', "version: '1'\n", /unsupported version "1"/],
    ['plugins in a version 1 index', `${v1()}plugins:\n${V2.split('plugins:\n')[1]}`, /plugins: needs index version 2/],
    ['version 2 metadata in a version 1 index', v1(PACK_V1.replace('    license: CC0-1.0', '    license: CC0-1.0\n    authors: [Jane]')), /packs\[0\]\.authors: needs index version 2/],
    ['a missing field', v1(PACK_V1.replace(/ {4}sha256: .*\n/, '')), /packs\[0\]\.sha256: is required/],
    ['an unknown kind', v1(PACK_V1.replace('kind: asset', 'kind: music')), /kind: "music" must be one of/],
    ['a name with capitals', v1(PACK_V1.replace('name: dungeon-tiles', 'name: Dungeon')), /name: "Dungeon"/],
    ['a version with a leading v', v1(PACK_V1.replace('packVersion: 1.0.0', 'packVersion: v1.0.0')), /packVersion: "v1\.0\.0"/],
    ['a short digest', v1(PACK_V1.replace(SHA, 'abc')), /sha256: "abc"/],
    ['an upper-case tag', v1(PACK_V1.replace('[2d,', '[2D,')), /tags\[0\]/],
    ['a duplicate tag', v1(PACK_V1.replace('[2d,', '[tiles,')), /tag "tiles" is listed twice/],
    ['a source outside the library', v1(PACK_V1.replace('packs/dungeon-tiles', '../elsewhere')), /source: "\.\.\/elsewhere"/],
    ['a duplicate pack', v1(PACK_V1 + PACK_V1), /packs\[1\]\.name: pack "dungeon-tiles" is listed twice/],
    ['an icon over http', V2.replace('icon: https://example.com/healthkit/icon.png', 'icon: http://example.com/icon.png'), /plugins\[0\]\.icon/],
    ['a javascript homepage', V2.replace('homepage: https://github.com/example/healthkit', 'homepage: javascript:alert(1)'), /plugins\[0\]\.homepage/],
    ['a module that is not a module path', V2.replace('module: example.com/healthkit', 'module: Example.com/x'), /plugins\[0\]\.module/],
    ['a duplicate plugin module', V2.replace('plugins:\n', `plugins:\n${V2.split('plugins:\n')[1]!.replace('name: healthkit', 'name: other')}`), /module "example\.com\/healthkit" is listed twice/],
  ]
  for (const [name, source, message] of invalid) {
    test(`refuses ${name}`, () => {
      assert.throws(() => parseLibraryIndex(source), message)
    })
  }
})

// The cases pkg/tooling/library's TestParseIndexSharedChecks runs through ParseIndex: the loader accepts an index when field is empty and refuses it at field otherwise, as the Go package does.
describe('the checks shared with pkg/tooling/library', () => {
  const { cases } = load(readFileSync(path.join(repo, 'pkg/tooling/library/testdata/index-checks.yaml'), 'utf8'), { schema: CORE_SCHEMA }) as { cases: { name: string; field?: string; index: string }[] }
  assert.ok(cases.length > 0)
  for (const c of cases) {
    test(c.field ? `refuses ${c.name} at ${c.field}` : `accepts ${c.name}`, () => {
      if (!c.field) {
        parseLibraryIndex(c.index)
        return
      }
      assert.throws(
        () => parseLibraryIndex(c.index),
        (error: Error) => error.message.startsWith(`library/index.yaml: ${c.field}: `),
      )
    })
  }
})

describe('virtual:library', () => {
  // build loads virtual:library through the site's Vite plugin from a repository whose index is source, as a build does.
  async function build(source: string): Promise<string> {
    const root = await mkdtemp(path.join(tmpdir(), 'library-'))
    try {
      await mkdir(path.join(root, 'library'))
      await mkdir(path.join(root, 'apps', 'website'), { recursive: true })
      await writeFile(path.join(root, 'library', 'index.yaml'), source)
      const plugin = siteContent()
      const config = { root: path.join(root, 'apps', 'website'), base: '/', publicDir: path.join(root, 'apps', 'website', 'public'), command: 'serve' } as ResolvedConfig
      ;(plugin.configResolved as (config: ResolvedConfig) => void)(config)
      const id = (plugin.resolveId as (id: string) => string | undefined)('virtual:library')
      assert.equal(id, '\0virtual:library')
      return await (plugin.load as (this: unknown, id: string) => Promise<string>).call({ addWatchFile() {} }, id!)
    } finally {
      await rm(root, { recursive: true, force: true })
    }
  }

  test('exports the index', async () => {
    const code = await build(V2)
    assert.match(code, /^export const library = /)
    assert.match(code, /"module":"example\.com\/healthkit"/)
  })

  test('fails the build on an invalid index', async () => {
    await assert.rejects(build(v1(PACK_V1.replace('kind: asset', 'kind: music'))), /library\/index\.yaml: packs\[0\]\.kind/)
  })
})

describe('the plugins page', () => {
  const entries = libraryEntries(parseLibraryIndex(V2))

  test('lists plugins and packs by name with their install commands', () => {
    assert.deepEqual(
      entries.map((e) => [e.name, e.kind, e.install]),
      [
        ['dungeon-tiles', 'asset', 'go tool game library install dungeon-tiles'],
        ['healthkit', 'plugin', 'go tool game plugin add example.com/healthkit'],
        ['hero-kit', 'template', 'go tool game library install hero-kit'],
      ],
    )
    assert.equal(entries[0]?.source, 'https://github.com/nsgo-dev/game/tree/main/library/packs/dungeon-tiles')
    assert.equal(entries[2]?.source, 'https://example.com/packs/hero-kit')
  })

  test('matches every word of a query over name, module, description and tags', () => {
    const healthkit = entries[1]!
    assert.ok(matchesQuery(healthkit, ''))
    assert.ok(matchesQuery(healthkit, 'WARD editor'))
    assert.ok(matchesQuery(healthkit, 'example.com'))
    assert.ok(!matchesQuery(healthkit, 'ward tiles'))
  })

  test('filters by kind and query', () => {
    assert.deepEqual(
      filterEntries(entries, 'plugin', '').map((e) => e.name),
      ['healthkit'],
    )
    assert.deepEqual(
      filterEntries(entries, 'all', 'tile').map((e) => e.name),
      ['dungeon-tiles'],
    )
    assert.deepEqual(filterEntries(entries, 'template', 'tile'), [])
  })
})
