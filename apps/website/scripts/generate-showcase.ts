// Generates website/src/content/showcase.templates.generated.ts from every template's template.yaml manifest.
// Run with --check in CI to fail when the committed generated file is stale.

import { readdir, readFile, writeFile } from 'node:fs/promises'
import path from 'node:path'
import * as OpenCC from 'opencc-js'
import type { ShowcaseTarget } from '../src/content/showcase.ts'
import { LANGS, type Lang } from '../src/locales.ts'

const toTraditional: (text: string) => string = OpenCC.Converter({ from: 'cn', to: 'twp' })

const ALL_TARGETS: readonly ShowcaseTarget[] = ['macOS', 'iOS', 'Windows', 'Linux', 'Android', 'Web']

export interface TemplateManifest {
  version: number
  id: string
  title: Record<string, string>
  summary: Record<string, string>
  genre: string
  dimension: '2d' | '3d'
  orientation: 'landscape' | 'portrait' | 'any'
  players: {
    min: number
    max: number
    local?: boolean
    online?: boolean
  }
  inputs?: string[]
  platforms?: string[]
  controls?: Record<string, string>
  tags?: string[]
  cover?: string
  preview?: {
    source: string
    sha256: string
    size: number
    width?: number
    height?: number
  }
  playtest?: string
}

export interface GeneratedShowcaseEntry {
  id: string
  title: Record<Lang, string>
  description: Record<Lang, string>
  author: string
  kind: 'template'
  tags: string[]
  targets: ShowcaseTarget[]
  sourcePath: string
  // cover is the cover template.yaml declares, relative to the template's directory; generateShowcaseSource makes it relative to the repository root, and the generated file imports it so Vite bundles it under the site's base path.
  cover?: string
  // preview is the external HTTPS MP4 URL declared in template.yaml's preview.source, lazy-loaded on hover/focus by Showcase.tsx.
  preview?: string
  license: string
}

const TAG_LABELS: Record<string, string> = {
  'co-op': 'Co-op',
  fps: 'FPS',
  'one-touch': 'One-Touch',
  rpg: 'RPG',
  rts: 'RTS',
  shmup: 'Shooter',
  'tower-defense': 'Tower Defense',
  'visual-novel': 'Visual Novel',
}

function formatTag(tag: string): string {
  const key = tag.trim().toLowerCase()
  if (TAG_LABELS[key]) return TAG_LABELS[key]!
  return key
    .split('-')
    .filter(Boolean)
    .map((part) => part[0]!.toUpperCase() + part.slice(1))
    .join(' ')
}

function normalizeLocaleKey(lang: string): string {
  return lang.trim().toLowerCase().replaceAll('_', '-')
}

function localizeRecord(values: Record<string, string>): Record<Lang, string> {
  const normalized = new Map<string, string>()
  for (const key of Object.keys(values).sort()) {
    const trimmed = values[key]?.trim()
    if (!trimmed) continue
    const norm = normalizeLocaleKey(key)
    if (!normalized.has(norm)) normalized.set(norm, trimmed)
  }
  const en = values.en?.trim() || normalized.get('en') || ''
  const zh = values.zh?.trim() || normalized.get('zh') || ''
  const out = {} as Record<Lang, string>
  for (const lang of LANGS) {
    const exact = values[lang]?.trim() || normalized.get(lang)
    if (exact) {
      out[lang] = exact
    } else if (lang === 'zh-tw' && zh) {
      out[lang] = toTraditional(zh)
    } else {
      out[lang] = en
    }
  }
  return out
}

function targetsForPlatforms(platforms?: readonly string[]): ShowcaseTarget[] {
  if (!platforms || platforms.length === 0) return [...ALL_TARGETS]
  const allowed = new Set<ShowcaseTarget>()
  for (const raw of platforms) {
    switch (raw.trim().toLowerCase()) {
      case 'desktop':
        allowed.add('macOS')
        allowed.add('Windows')
        allowed.add('Linux')
        break
      case 'mobile':
        allowed.add('iOS')
        allowed.add('Android')
        break
      case 'web':
        allowed.add('Web')
        break
      case 'macos':
        allowed.add('macOS')
        break
      case 'ios':
        allowed.add('iOS')
        break
      case 'windows':
        allowed.add('Windows')
        break
      case 'linux':
        allowed.add('Linux')
        break
      case 'android':
        allowed.add('Android')
        break
    }
  }
  const ordered = ALL_TARGETS.filter((target) => allowed.has(target))
  return ordered.length > 0 ? ordered : [...ALL_TARGETS]
}

export function parseTemplateManifest(raw: string, filePath: string): TemplateManifest {
  const bunYAML = (globalThis as { Bun?: { YAML?: { parse(text: string): unknown } } }).Bun?.YAML
  if (!bunYAML) {
    throw new Error('generate-showcase requires Bun runtime with Bun.YAML.parse')
  }
  const parsed = bunYAML.parse(raw) as Partial<TemplateManifest> | null
  if (!parsed || typeof parsed !== 'object') {
    throw new Error(`${filePath}: manifest did not parse to an object`)
  }
  if (parsed.version !== 1) {
    throw new Error(`${filePath}: version is ${String(parsed.version)}, want 1`)
  }
  if (typeof parsed.id !== 'string' || !parsed.id.trim()) {
    throw new Error(`${filePath}: id is required`)
  }
  if (!parsed.title || typeof parsed.title !== 'object' || !parsed.title.en?.trim()) {
    throw new Error(`${filePath}: title.en is required`)
  }
  if (!parsed.summary || typeof parsed.summary !== 'object' || !parsed.summary.en?.trim()) {
    throw new Error(`${filePath}: summary.en is required`)
  }
  if (parsed.dimension !== '2d' && parsed.dimension !== '3d') {
    throw new Error(`${filePath}: dimension must be 2d or 3d`)
  }
  if (parsed.orientation !== 'landscape' && parsed.orientation !== 'portrait' && parsed.orientation !== 'any') {
    throw new Error(`${filePath}: orientation must be landscape, portrait or any`)
  }
  return parsed as TemplateManifest
}

export function manifestToShowcaseEntry(manifest: TemplateManifest, sourcePath: string): GeneratedShowcaseEntry {
  const tags: string[] = []
  const addTag = (label: string) => {
    if (label && !tags.includes(label)) tags.push(label)
  }
  if (manifest.dimension === '3d') addTag('3D')
  for (const tag of manifest.tags ?? []) {
    addTag(formatTag(tag))
  }
  if (tags.length === 0 && manifest.genre) {
    addTag(formatTag(manifest.genre))
  }
  if (manifest.orientation === 'portrait') addTag('Portrait')

  const entry: GeneratedShowcaseEntry = {
    id: `template-${manifest.id}`,
    title: localizeRecord(manifest.title),
    description: localizeRecord(manifest.summary),
    author: 'NSGo',
    kind: 'template',
    tags,
    targets: targetsForPlatforms(manifest.platforms),
    sourcePath,
    license: 'Apache-2.0',
  }
  if (manifest.cover?.trim()) {
    entry.cover = manifest.cover.trim()
  }
  if (manifest.preview?.source?.trim()) {
    entry.preview = manifest.preview.source.trim()
  }
  return entry
}

// dir is the directory of each template's template.yaml relative to the repository root, which its cover is relative to; it differs from sourcePath for the starter, whose files are in template/template.
export async function collectTemplateManifests(repoRoot: string): Promise<Array<{ manifest: TemplateManifest; sourcePath: string; dir: string }>> {
  const templateRoot = path.join(repoRoot, 'template')
  const items: Array<{ manifest: TemplateManifest; sourcePath: string; dir: string }> = []

  // Starter template lives directly in template/template/ and always appears first.
  const starterFile = path.join(templateRoot, 'template', 'template.yaml')
  const starterManifest = parseTemplateManifest(await readFile(starterFile, 'utf8'), starterFile)
  if (starterManifest.id !== 'starter') {
    throw new Error(`${starterFile}: id is ${JSON.stringify(starterManifest.id)}, want "starter"`)
  }
  items.push({
    manifest: starterManifest,
    sourcePath: 'template',
    dir: 'template/template',
  })

  const dirents = await readdir(templateRoot, { withFileTypes: true })
  const names = dirents
    .filter((d) => d.isDirectory() && d.name !== 'template' && !d.name.startsWith('.'))
    .map((d) => d.name)
    .sort((a, b) => a.localeCompare(b))

  for (const name of names) {
    const manifestFile = path.join(templateRoot, name, 'template', 'template.yaml')
    const raw = await readFile(manifestFile, 'utf8')
    const manifest = parseTemplateManifest(raw, manifestFile)
    if (manifest.id !== name) {
      throw new Error(`${manifestFile}: id is ${JSON.stringify(manifest.id)}, want ${JSON.stringify(name)}`)
    }
    items.push({
      manifest,
      sourcePath: `template/${name}/template`,
      dir: `template/${name}/template`,
    })
  }
  return items
}

function formatKey(key: string): string {
  return /^[A-Za-z_$][A-Za-z0-9_$]*$/.test(key) ? key : JSON.stringify(key)
}

function formatString(value: string): string {
  return JSON.stringify(value)
}

function formatLocalizedBlock(record: Record<Lang, string>, indent: string): string {
  const lines = ['{']
  for (const lang of LANGS) {
    lines.push(`${indent}  ${formatKey(lang)}: ${formatString(record[lang])},`)
  }
  lines.push(`${indent}}`)
  return lines.join('\n')
}

export function renderGeneratedShowcase(entries: readonly GeneratedShowcaseEntry[]): string {
  const lines: string[] = [
    '// Code generated by apps/website/scripts/generate-showcase.ts; DO NOT EDIT.',
    '// Source: template/**/template.yaml (run `bun run --cwd apps/website generate:showcase` to refresh).',
    '',
    "import { repoTreeUrl } from '../links.ts'",
    "import type { ShowcaseEntry } from './showcase.ts'",
  ]
  // A cover is imported from the template rather than linked by its path, so the build ships it as an asset under the site's base path; the generated file is in apps/website/src/content/, four levels below the repository root, and entry.cover is relative to that root.
  const covers = new Map<string, string>()
  entries.forEach((entry, i) => {
    if (entry.cover) {
      const name = `cover${i}`
      covers.set(entry.id, name)
      lines.push(`import ${name} from ${formatString(`../../../../${entry.cover}`)}`)
    }
  })
  lines.push('', 'export const GENERATED_TEMPLATE_SHOWCASE_ENTRIES: ShowcaseEntry[] = [')

  for (const entry of entries) {
    lines.push('  {')
    lines.push(`    id: ${formatString(entry.id)},`)
    lines.push(`    title: ${formatLocalizedBlock(entry.title, '    ')},`)
    lines.push(`    description: ${formatLocalizedBlock(entry.description, '    ')},`)
    lines.push(`    author: ${formatString(entry.author)},`)
    lines.push(`    kind: ${formatString(entry.kind)},`)
    lines.push(`    tags: [${entry.tags.map(formatString).join(', ')}],`)
    lines.push(`    targets: [${entry.targets.map(formatString).join(', ')}],`)
    lines.push(`    sourceUrl: repoTreeUrl(${formatString(entry.sourcePath)}),`)
    const cover = covers.get(entry.id)
    if (cover) {
      lines.push(`    cover: ${cover},`)
    }
    if (entry.preview) {
      lines.push(`    preview: ${formatString(entry.preview)},`)
    }
    lines.push(`    license: ${formatString(entry.license)},`)
    lines.push('  },')
  }

  lines.push(']')
  lines.push('')
  return lines.join('\n')
}

export async function generateShowcaseSource(repoRoot: string): Promise<string> {
  const manifests = await collectTemplateManifests(repoRoot)
  const entries = manifests.map(({ manifest, sourcePath, dir }) => {
    const entry = manifestToShowcaseEntry(manifest, sourcePath)
    if (entry.cover) {
      entry.cover = path.posix.join(dir, entry.cover)
    }
    return entry
  })
  return renderGeneratedShowcase(entries)
}

if (import.meta.main) {
  const check = process.argv.includes('--check')
  const repoRoot = path.resolve(import.meta.dirname, '../../..')
  const outFile = path.join(repoRoot, 'apps/website/src/content/showcase.templates.generated.ts')
  const expected = await generateShowcaseSource(repoRoot)

  if (check) {
    let actual = ''
    try {
      actual = await readFile(outFile, 'utf8')
    } catch {
      console.error(`showcase check failed: ${outFile} is missing; run \`bun run --cwd apps/website generate:showcase\``)
      process.exit(1)
    }
    if (actual !== expected) {
      console.error('showcase check failed: apps/website/src/content/showcase.templates.generated.ts is stale; run `bun run --cwd apps/website generate:showcase`')
      process.exit(1)
    }
    console.log('showcase templates are up to date')
  } else {
    await writeFile(outFile, expected, 'utf8')
    console.log(`wrote ${path.relative(repoRoot, outFile)}`)
  }
}
