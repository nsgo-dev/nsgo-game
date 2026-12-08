import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import path from 'node:path'
import { describe, test } from 'node:test'
import { LANGS } from '../src/locales.ts'
import { generateShowcaseSource, manifestToShowcaseEntry, parseTemplateManifest, renderGeneratedShowcase } from './generate-showcase.ts'

describe('generate-showcase', () => {
  test('parses a manifest, derives zh-tw via OpenCC, falls back to en, and maps platforms to targets', () => {
    const raw = `# yaml-language-server: $schema=https://nsgo.games/schemas/template.v1.json
version: 1
id: puzzle2d
title:
  en: Puzzle
  zh: 网格解谜
summary:
  en: A 2D grid puzzle
  zh: 2D 网格解谜
genre: puzzle
dimension: 2d
orientation: portrait
players:
  min: 1
  max: 1
  local: true
inputs: [keyboard, touch]
platforms: [desktop, web]
tags: [puzzle, one-touch]
cover: store/media/gallery-720x1280.png
preview:
  source: https://cdn.nsgo.games/previews/puzzle2d.mp4
  sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
  size: 245760
  width: 486
  height: 864
`
    const manifest = parseTemplateManifest(raw, 'puzzle2d/template.yaml')
    const entry = manifestToShowcaseEntry(manifest, 'template/puzzle2d/template')
    assert.equal(entry.id, 'template-puzzle2d')
    assert.equal(entry.title.en, 'Puzzle')
    assert.equal(entry.title.zh, '网格解谜')
    assert.equal(entry.title['zh-tw'], '網格解謎')
    assert.equal(entry.title.ja, 'Puzzle')
    assert.equal(entry.description.zh, '2D 网格解谜')
    assert.equal(entry.description['zh-tw'], '2D 網格解謎')
    assert.deepEqual(entry.tags, ['Puzzle', 'One-Touch', 'Portrait'])
    assert.deepEqual(entry.targets, ['macOS', 'Windows', 'Linux', 'Web'])
    assert.equal(entry.cover, 'store/media/gallery-720x1280.png')
    assert.equal(entry.preview, 'https://cdn.nsgo.games/previews/puzzle2d.mp4')
    for (const lang of LANGS) {
      assert.ok(entry.title[lang].length > 0, `missing title.${lang}`)
      assert.ok(entry.description[lang].length > 0, `missing description.${lang}`)
    }
    const rendered = renderGeneratedShowcase([entry])
    assert.ok(rendered.includes('GENERATED_TEMPLATE_SHOWCASE_ENTRIES'))
    assert.ok(rendered.includes('repoTreeUrl("template/puzzle2d/template")'))
    assert.ok(rendered.includes('    preview: "https://cdn.nsgo.games/previews/puzzle2d.mp4",'))
    // A cover relative to the repository root is imported, so Vite bundles it, rather than written as a path the site does not serve.
    const withCover = renderGeneratedShowcase([{ ...entry, cover: 'template/puzzle2d/template/store/media/gallery-720x1280.png' }])
    assert.ok(withCover.includes('import cover0 from "../../../../template/puzzle2d/template/store/media/gallery-720x1280.png"'))
    assert.ok(withCover.includes('    cover: cover0,'))
  })

  test('preserves explicit mixed-case BCP-47 locale entries like zh-TW over OpenCC fallback', () => {
    const raw = `version: 1
id: custom
title:
  en: Custom
  zh: 网格解谜
  zh-TW: 自訂繁體標題
summary:
  en: Custom summary
  zh: 简体简介
  zh-TW: 自訂繁體簡介
genre: puzzle
dimension: 2d
orientation: any
players:
  min: 1
  max: 1
`
    const manifest = parseTemplateManifest(raw, 'custom/template.yaml')
    const entry = manifestToShowcaseEntry(manifest, 'template/custom/template')
    assert.equal(entry.title['zh-tw'], '自訂繁體標題')
    assert.equal(entry.description['zh-tw'], '自訂繁體簡介')
  })

  test('rejects manifests missing required fields', () => {
    assert.throws(() => parseTemplateManifest('version: 2\nid: x\n', 'bad.yaml'), /version is 2/)
    assert.throws(() => parseTemplateManifest('version: 1\nid: x\ntitle: {}\nsummary: {en: ok}\ndimension: 2d\norientation: any\n', 'bad.yaml'), /title\.en is required/)
  })

  test('committed showcase.templates.generated.ts matches template/**/template.yaml', async () => {
    const repoRoot = path.resolve(import.meta.dirname, '../../..')
    const generatedPath = path.join(repoRoot, 'apps/website/src/content/showcase.templates.generated.ts')
    const [expected, actual] = await Promise.all([generateShowcaseSource(repoRoot), readFile(generatedPath, 'utf8')])
    assert.equal(actual, expected, 'apps/website/src/content/showcase.templates.generated.ts is stale; run `bun run --cwd apps/website generate:showcase`')
  })
})
