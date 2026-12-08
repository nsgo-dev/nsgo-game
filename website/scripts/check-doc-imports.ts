// check-doc-imports verifies that every github.com/nsgo-dev/game/... import path and install command in a build's Markdown (such as dist/client/llms-full.txt or docs/en/) resolves against the target Go module checkout with `go list`.
//
// Usage:
//   bun scripts/check-doc-imports.ts --markdown dist/client/llms-full.txt --module-dir ../release-tag [--version v0.3.0]

import { execFileSync } from 'node:child_process'
import { existsSync } from 'node:fs'
import { readdir, readFile, stat } from 'node:fs/promises'
import path from 'node:path'
import { RELEASE_TAG } from '../plugins/release.ts'

const MODULE = 'github.com/nsgo-dev/game'

// NON_PACKAGE_PATHS are prose mentions of github.com/nsgo-dev/game/... that are intentionally not Go packages of the root module:
// - module root (github.com/nsgo-dev/game): module path referenced in `go get github.com/nsgo-dev/game@main` and prose; the fixed-step Loop lives in pkg/gameloop.
// - packages/game: legacy pre-migration module path mentioned in docs/en/cli.md when explaining NSGo v0.3.4's built-in command.
// - examples: parent directory prefix of the separate example Go modules mentioned in docs/en/templates.md.
// - examples/fieldmedic: the separate Field Medic example module, named as a plugin's `module:` in docs/en/editor.md's game.yaml snippet.
const NON_PACKAGE_PATHS = new Set<string>([MODULE, `${MODULE}/packages/game`, `${MODULE}/examples`, `${MODULE}/examples/fieldmedic`])

// KNOWN_TAG_TYPOS holds broken import paths already baked into immutable historical release tags before this check existed.
// v0.3.0:docs/en/vehicle3d.md wrote pkg/vehicle instead of pkg/vehicle3d (fixed on main; newer tags have zero exemptions).
const KNOWN_TAG_TYPOS = new Map<string, ReadonlySet<string>>([['v0.3.0', new Set([`${MODULE}/pkg/vehicle`])]])

export interface ExtractedPath {
  path: string
  version?: string
  raw: string
}

// extractGamePaths returns every non-URL github.com/nsgo-dev/game/... package or module reference in markdown.
// HTTP(S) URLs (such as https://github.com/nsgo-dev/game/issues/...) are skipped.
export function extractGamePaths(markdown: string): ExtractedPath[] {
  const results: ExtractedPath[] = []
  const pattern = /(?<![A-Za-z0-9_./:-])github\.com\/nsgo-dev\/game(?:\/[A-Za-z0-9._-]+)*(?:@[A-Za-z0-9._-]+)?/g
  for (const match of markdown.matchAll(pattern)) {
    const raw = match[0]
    const index = match.index ?? 0
    // Skip web URLs like https://github.com/nsgo-dev/game/... or //github.com/nsgo-dev/game/...
    const prefix = markdown.slice(Math.max(0, index - 10), index)
    if (/(?:https?:)?\/\/$/i.test(prefix)) continue
    const at = raw.indexOf('@')
    const pkgPath = at >= 0 ? raw.slice(0, at) : raw
    const version = at >= 0 ? raw.slice(at + 1) : undefined
    // Strip trailing punctuation that Markdown prose can attach to a bare path.
    const cleanPath = pkgPath.replace(/[.,;:!?]+$/, '')
    const cleanVersion = version?.replace(/[.,;:!?]+$/, '')
    results.push({ path: cleanPath, ...(cleanVersion ? { version: cleanVersion } : {}), raw })
  }
  return results
}

export interface CheckDocImportsOptions {
  markdownPath: string
  moduleDir: string
  version?: string
}

export interface CheckDocImportsResult {
  checkedPackages: string[]
  checkedTemplates: string[]
  problems: string[]
}

async function readMarkdownInput(target: string): Promise<string> {
  const info = await stat(target)
  if (info.isFile()) return readFile(target, 'utf8')
  const entries = (await readdir(target)).filter((name) => name.endsWith('.md')).sort()
  const chunks = await Promise.all(entries.map((name) => readFile(path.join(target, name), 'utf8')))
  return chunks.join('\n\n')
}

// checkDocImports validates every github.com/nsgo-dev/game/... reference in markdownPath against moduleDir via `go list`.
export async function checkDocImports({ markdownPath, moduleDir, version }: CheckDocImportsOptions): Promise<CheckDocImportsResult> {
  const markdown = await readMarkdownInput(markdownPath)
  const extracted = extractGamePaths(markdown)
  const problems: string[] = []

  const isRelease = Boolean(version && RELEASE_TAG.test(version))
  const tagTypos = version ? KNOWN_TAG_TYPOS.get(version) : undefined

  const pkgPaths = new Set<string>()
  const templatePaths = new Set<string>()

  for (const item of extracted) {
    if (isRelease && item.version === 'main') {
      problems.push(`release docs (${version}) contain unreleased @main command: ${item.raw}`)
    }
    if (NON_PACKAGE_PATHS.has(item.path)) continue
    if (tagTypos?.has(item.path)) continue
    if (item.path === `${MODULE}/template` || item.path.startsWith(`${MODULE}/template/`)) {
      templatePaths.add(item.path)
      continue
    }
    pkgPaths.add(item.path)
  }

  const checkedTemplates = [...templatePaths].sort()
  for (const tmpl of checkedTemplates) {
    const rel = tmpl.slice(MODULE.length + 1)
    const dir = path.join(moduleDir, rel)
    const hasGoMod = existsSync(path.join(dir, 'go.mod')) || existsSync(path.join(dir, 'template', 'go.mod.tmpl'))
    if (!hasGoMod) {
      problems.push(`${tmpl}: template module not found in ${moduleDir}`)
    }
  }

  const checkedPackages = [...pkgPaths].sort()
  if (checkedPackages.length > 0) {
    const stdout = execFileSync('go', ['list', '-e', '-f', '{{.ImportPath}}\t{{if .Error}}{{.Error.Err}}{{end}}', ...checkedPackages], {
      cwd: moduleDir,
      encoding: 'utf8',
      env: { ...process.env, GOWORK: 'off' },
      maxBuffer: 32 << 20,
    })
    for (const line of stdout.split('\n')) {
      if (!line.trim()) continue
      const tab = line.indexOf('\t')
      const importPath = tab >= 0 ? line.slice(0, tab) : line
      const errMsg = tab >= 0 ? line.slice(tab + 1).trim() : ''
      if (errMsg) {
        problems.push(`${importPath}: go list failed in ${version ?? moduleDir}: ${errMsg}`)
      }
    }
  }

  return { checkedPackages, checkedTemplates, problems }
}

function parseArgs(argv: string[]): CheckDocImportsOptions {
  let markdownPath = ''
  let moduleDir = ''
  let version = ''
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]
    if (arg === '--markdown') markdownPath = argv[++i] ?? ''
    else if (arg === '--module-dir') moduleDir = argv[++i] ?? ''
    else if (arg === '--version') version = argv[++i] ?? ''
    else throw new Error(`unknown argument: ${arg}`)
  }
  if (!markdownPath || !moduleDir) {
    throw new Error('usage: bun scripts/check-doc-imports.ts --markdown <file-or-dir> --module-dir <dir> [--version <ver>]')
  }
  return { markdownPath: path.resolve(markdownPath), moduleDir: path.resolve(moduleDir), ...(version ? { version } : {}) }
}

if (import.meta.main) {
  const opts = parseArgs(process.argv.slice(2))
  const result = await checkDocImports(opts)
  if (result.problems.length > 0) {
    console.error(result.problems.join('\n'))
    throw new Error(`check-doc-imports: ${result.problems.length} invalid path(s)`)
  }
  console.info(
    `[check-doc-imports] verified ${result.checkedPackages.length} Go packages and ${result.checkedTemplates.length} templates against ${opts.version ?? opts.moduleDir}`,
  )
}
