// The library's index, library/index.yaml, for the plugins page. It is read and checked at build time as pkg/tooling/library's ParseIndex reads it: version 1 holds packs, version 2 adds Go plugins and the optional authors, homepage, icon and screenshots, and an unknown field, a duplicate key, a second document or a value ParseIndex refuses fails the build, so a broken index is never published.

import { readFile } from 'node:fs/promises'
import path from 'node:path'
import { CORE_SCHEMA, load } from 'js-yaml'
import type { LibraryIndex, LibraryPack, LibraryPlugin, PackKind } from '../src/content/types'

// LIBRARY_INDEX is the index's path below the repository's root.
export const LIBRARY_INDEX = 'library/index.yaml'

const PACK_KINDS: readonly PackKind[] = ['asset', 'plugin', 'template']
const PACK_FIELDS = ['name', 'kind', 'packVersion', 'description', 'tags', 'license', 'authors', 'homepage', 'icon', 'screenshots', 'source', 'sha256'] as const
const PLUGIN_FIELDS = ['name', 'module', 'version', 'engine', 'description', 'tags', 'license', 'authors', 'homepage', 'icon', 'screenshots', 'manifestSHA256'] as const
// The fields of a pack that version 2 added, which a version 1 index refuses.
const V2_PACK_FIELDS = ['authors', 'homepage', 'icon', 'screenshots'] as const

// loadLibraryIndex reads and checks the index in the repository at repoDir.
export async function loadLibraryIndex(repoDir: string): Promise<LibraryIndex> {
  return parseLibraryIndex(await readFile(path.join(repoDir, LIBRARY_INDEX), 'utf8'))
}

// parseLibraryIndex decodes and checks an index's YAML, throwing an error that names the file and the field at fault.
export function parseLibraryIndex(source: string): LibraryIndex {
  let doc: unknown
  try {
    // The core schema reads what Go's YAML decoder reads: no timestamps or other JavaScript-only types. load refuses duplicate keys and a second document.
    doc = load(source, { schema: CORE_SCHEMA, filename: LIBRARY_INDEX })
  } catch (error) {
    throw new Error(`${LIBRARY_INDEX}: ${error instanceof Error ? error.message : String(error)}`)
  }
  try {
    return checkIndex(doc)
  } catch (error) {
    throw new Error(`${LIBRARY_INDEX}: ${error instanceof Error ? error.message : String(error)}`)
  }
}

function checkIndex(doc: unknown): LibraryIndex {
  if (doc === undefined || doc === null) throw new Error('the index is empty')
  const top = record(doc, '')
  refuseUnknown(top, ['version', 'packs', 'plugins'], '')
  const version = top.version
  if (version !== 1 && version !== 2) throw new Error(`version: unsupported version ${JSON.stringify(version)} (want 1 or 2)`)
  // The checks run in ValidateIndex's order, so an index with several faults names the field the Go package names.
  const packNames = new Set<string>()
  const packs = list(top.packs, 'packs').map((value, i) => {
    const pack = checkPack(value, `packs[${i}]`, version)
    if (packNames.has(pack.name)) throw new Error(`packs[${i}].name: pack ${JSON.stringify(pack.name)} is listed twice`)
    packNames.add(pack.name)
    return pack
  })
  if (version === 1 && top.plugins !== undefined && list(top.plugins, 'plugins').length > 0) throw new Error('plugins: needs index version 2')
  const pluginNames = new Set<string>()
  const modules = new Set<string>()
  const plugins = list(top.plugins, 'plugins').map((value, i) => {
    const plugin = checkPlugin(value, `plugins[${i}]`)
    if (pluginNames.has(plugin.name)) throw new Error(`plugins[${i}].name: plugin ${JSON.stringify(plugin.name)} is listed twice`)
    pluginNames.add(plugin.name)
    if (modules.has(plugin.module)) throw new Error(`plugins[${i}].module: module ${JSON.stringify(plugin.module)} is listed twice`)
    modules.add(plugin.module)
    return plugin
  })
  return { version, packs, plugins }
}

function checkPack(value: unknown, at: string, version: 1 | 2): LibraryPack {
  const e = record(value, at)
  refuseUnknown(e, PACK_FIELDS, at)
  const packName = name(e, at)
  const kind = text(e, 'kind', at)
  if (!PACK_KINDS.includes(kind as PackKind)) throw new Error(`${at}.kind: ${JSON.stringify(kind)} must be one of ${PACK_KINDS.join(', ')}`)
  const packVersion = semver(e, 'packVersion', at)
  const description = line(e, 'description', at)
  const packLicense = license(e, at)
  const meta = metadata(e, at)
  const source = text(e, 'source', at)
  if (!isPackSource(source)) throw new Error(`${at}.source: ${JSON.stringify(source)} must be a slash-separated directory inside the library, or an https URL`)
  const digest = sha256(e, 'sha256', at)
  if (version === 1) {
    const field = V2_PACK_FIELDS.find((f) => e[f] !== undefined)
    if (field) throw new Error(`${at}.${field}: needs index version 2`)
  }
  return { name: packName, kind: kind as PackKind, packVersion, description, license: packLicense, source, sha256: digest, ...meta }
}

function checkPlugin(value: unknown, at: string): LibraryPlugin {
  const e = record(value, at)
  refuseUnknown(e, PLUGIN_FIELDS, at)
  const pluginName = name(e, at)
  const module = text(e, 'module', at)
  if (!isModulePath(module)) throw new Error(`${at}.module: ${JSON.stringify(module)} must be a Go module path, such as example.com/healthkit`)
  const version = semver(e, 'version', at)
  const majorError = pathMajorError(version, module)
  if (majorError !== undefined) throw new Error(`${at}.version: version ${version} does not belong to module ${module}: ${majorError}`)
  const engine = line(e, 'engine', at)
  const engineError = constraintError(engine)
  if (engineError !== undefined) throw new Error(`${at}.engine: ${engineError}`)
  const description = line(e, 'description', at)
  const pluginLicense = license(e, at)
  const meta = metadata(e, at)
  const manifestSHA256 = sha256(e, 'manifestSHA256', at)
  return { name: pluginName, module, version, engine, description, license: pluginLicense, manifestSHA256, ...meta }
}

// metadata checks what packs and plugins share for a listing: tags, authors, homepage, icon and screenshots.
function metadata(e: Record<string, unknown>, at: string): Pick<LibraryPack, 'tags' | 'authors' | 'homepage' | 'icon' | 'screenshots'> {
  // Each value is checked and then compared with the ones before it, as ValidateIndex does, so a list with several faults names the same index in both.
  const tags = strings(e, 'tags', at)
  const seenTags = new Set<string>()
  tags.forEach((tag, i) => {
    if (tag === '' || GO_SPACE.test(tag) || /[\p{Cc}\p{Lu}]/u.test(tag)) throw new Error(`${at}.tags[${i}]: tag ${JSON.stringify(tag)} must be a lower-case word without spaces`)
    once(seenTags, tag, `${at}.tags[${i}]`, 'tag')
  })
  const authors = strings(e, 'authors', at)
  const seenAuthors = new Set<string>()
  authors.forEach((author, i) => {
    checkLine(author, `${at}.authors[${i}]`)
    once(seenAuthors, author, `${at}.authors[${i}]`, 'author')
  })
  const homepage = optionalText(e, 'homepage', at)
  if (homepage !== undefined && !isUrl(homepage, ['http:', 'https:'])) throw new Error(`${at}.homepage: ${JSON.stringify(homepage)} must be an http or https URL with a host and without credentials`)
  const icon = optionalText(e, 'icon', at)
  if (icon !== undefined && !isImageUrl(icon)) throw new Error(`${at}.icon: ${JSON.stringify(icon)} must be an https URL without credentials or fragment`)
  const screenshots = strings(e, 'screenshots', at)
  const seenShots = new Set<string>()
  screenshots.forEach((shot, i) => {
    if (!isImageUrl(shot)) throw new Error(`${at}.screenshots[${i}]: ${JSON.stringify(shot)} must be an https URL without credentials or fragment`)
    once(seenShots, shot, `${at}.screenshots[${i}]`, 'screenshot')
  })
  return { tags, authors, ...(homepage !== undefined ? { homepage } : {}), ...(icon !== undefined ? { icon } : {}), screenshots }
}

// ---- Values ----

function record(value: unknown, at: string): Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`${at || 'the index'}: must be a mapping`)
  return value as Record<string, unknown>
}

function refuseUnknown(e: Record<string, unknown>, known: readonly string[], at: string) {
  const field = Object.keys(e).find((key) => !known.includes(key))
  if (field !== undefined) throw new Error(`${at ? `${at}.` : ''}${field}: unknown field`)
}

function list(value: unknown, at: string): unknown[] {
  if (value === undefined || value === null) return []
  if (!Array.isArray(value)) throw new Error(`${at}: must be a list`)
  return value
}

function text(e: Record<string, unknown>, field: string, at: string): string {
  const value = e[field]
  if (value === undefined || value === null || value === '') throw new Error(`${at}.${field}: is required`)
  if (typeof value !== 'string') throw new Error(`${at}.${field}: must be a string`)
  return value
}

function optionalText(e: Record<string, unknown>, field: string, at: string): string | undefined {
  return e[field] === undefined || e[field] === null || e[field] === '' ? undefined : text(e, field, at)
}

function strings(e: Record<string, unknown>, field: string, at: string): string[] {
  return list(e[field], `${at}.${field}`).map((value, i) => {
    if (typeof value !== 'string') throw new Error(`${at}.${field}[${i}]: must be a string`)
    return value
  })
}

// line is a required single line without surrounding spaces or control characters.
function line(e: Record<string, unknown>, field: string, at: string): string {
  const value = text(e, field, at)
  checkLine(value, `${at}.${field}`)
  return value
}

// GO_SPACE matches what Go's unicode.IsSpace, and so strings.TrimSpace and strings.Fields, take as space. JavaScript's \s and trim also take U+FEFF, which Go does not.
const GO_SPACE = /[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]/

// goTrim mirrors Go's strings.TrimSpace.
function goTrim(s: string): string {
  return s.replace(new RegExp(`^${GO_SPACE.source}+|${GO_SPACE.source}+$`, 'g'), '')
}

function checkLine(value: string, at: string) {
  if (value === '') throw new Error(`${at}: is required`)
  if (goTrim(value) !== value || /\p{Cc}/u.test(value)) throw new Error(`${at}: ${JSON.stringify(value)} must have no surrounding spaces or control characters`)
}

// name is a pack's or plugin's name: 1 to 64 lower-case ASCII letters, digits and '-', starting with a letter or digit.
function name(e: Record<string, unknown>, at: string): string {
  const value = text(e, 'name', at)
  if (!/^[a-z0-9][a-z0-9-]{0,63}$/.test(value)) throw new Error(`${at}.name: ${JSON.stringify(value)} must be 1 to 64 lower-case letters, digits and '-', starting with a letter or digit`)
  return value
}

function semver(e: Record<string, unknown>, field: string, at: string): string {
  const value = text(e, field, at)
  if (value.startsWith('v') || versionError(value, false) !== undefined) throw new Error(`${at}.${field}: ${JSON.stringify(value)} must be a semantic version without a leading "v", such as 1.2.0`)
  return value
}

// MAX_INT is Go's largest int on the 64-bit platforms the tools run on, above which internal/semver refuses a version's number.
const MAX_INT = 9223372036854775807n

// versionError mirrors internal/semver's parseVersion: MAJOR.MINOR.PATCH (or MAJOR or MAJOR.MINOR when partial is set) with an optional leading "v", a prerelease and build metadata, numbers without leading zeros that fit in an int. It returns why raw is not a version, or undefined.
function versionError(raw: string, partial: boolean): string | undefined {
  let s = raw.startsWith('v') ? raw.slice(1) : raw
  if (s === '') return `empty version in ${JSON.stringify(raw)}`
  let meta = false
  const plus = s.indexOf('+')
  if (plus >= 0) {
    meta = true
    if (!s.slice(plus + 1).split('.').every((id) => /^[0-9A-Za-z-]+$/.test(id))) return `invalid build metadata in ${JSON.stringify(raw)}`
    s = s.slice(0, plus)
  }
  const dash = s.indexOf('-')
  if (dash >= 0) {
    meta = true
    if (!s.slice(dash + 1).split('.').every((id) => /^[0-9A-Za-z-]+$/.test(id) && !/^0\d+$/.test(id))) return `invalid prerelease in ${JSON.stringify(raw)}`
    s = s.slice(0, dash)
  }
  const parts = s.split('.')
  if (partial ? parts.length > 3 || (meta && parts.length !== 3) : parts.length !== 3) return `expected MAJOR.MINOR.PATCH, got ${JSON.stringify(raw)}`
  if (!parts.every((p) => /^(0|[1-9][0-9]*)$/.test(p) && BigInt(p) <= MAX_INT)) return `invalid numeric segment in ${JSON.stringify(raw)}`
  return undefined
}

// CONSTRAINT_OPERATORS are internal/semver's operators, longest first, as ParseConstraint tries them.
const CONSTRAINT_OPERATORS = ['>=', '<=', '>', '<', '=', '^', '~']

// constraintError mirrors internal/semver's ParseConstraint: "*" or clauses of an operator and a whole or partial version, separated by spaces or commas. It returns why s is not a constraint, or undefined.
function constraintError(s: string): string | undefined {
  const trimmed = goTrim(s)
  if (trimmed === '' || trimmed === '*') return undefined
  for (const group of trimmed.split(',')) {
    if (goTrim(group) === '') return `invalid constraint ${JSON.stringify(s)}: empty clause`
    for (const token of goTrim(group).split(new RegExp(`${GO_SPACE.source}+`))) {
      if (token === '*') continue
      const op = CONSTRAINT_OPERATORS.find((prefix) => token.startsWith(prefix)) ?? ''
      const rest = token.slice(op.length)
      const err = rest === '' ? 'empty version' : versionError(rest, true)
      if (err !== undefined) return `invalid constraint clause ${JSON.stringify(token)}: ${err}`
    }
  }
  return undefined
}

function license(e: Record<string, unknown>, at: string): string {
  const value = text(e, 'license', at)
  if (!value.split(' ').every((word) => /^[A-Za-z0-9.\-+():]+$/.test(word))) throw new Error(`${at}.license: ${JSON.stringify(value)} must be an SPDX license expression such as CC0-1.0`)
  return value
}

function sha256(e: Record<string, unknown>, field: string, at: string): string {
  const value = text(e, field, at)
  if (!/^[0-9a-f]{64}$/.test(value)) throw new Error(`${at}.${field}: ${JSON.stringify(value)} must be 64 lower-case hexadecimal digits`)
  return value
}

// once refuses a value already in seen, and adds it.
function once(seen: Set<string>, value: string, at: string, what: string) {
  if (seen.has(value)) throw new Error(`${at}: ${what} ${JSON.stringify(value)} is listed twice`)
  seen.add(value)
}

// isModulePath accepts a Go module path as the plugin manifest's ValidateModulePath does: slash-separated elements of letters, digits and -._~, lower-case in the first, none empty, starting or ending with '.', a name Windows reserves or a Windows short name (a '~' and digits ending the part before the first '.'), and no last element v0, v1 or a major version with a leading zero.
function isModulePath(module: string): boolean {
  const elems = module.split('/')
  const valid = elems.every((elem, i) => {
    if (!(i === 0 ? /^[a-z0-9._~-]+$/ : /^[A-Za-z0-9._~-]+$/).test(elem)) return false
    if (elem.startsWith('.') || elem.endsWith('.') || (i === 0 && elem.startsWith('-'))) return false
    const base = elem.split('.')[0]!
    return !/^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$/.test(base.toUpperCase()) && !/~\d+$/.test(base)
  })
  return valid && !(elems.length > 1 && /^v(0|1|0\d+)$/.test(elems.at(-1)!))
}

// pathMajor mirrors golang.org/x/mod/module's SplitPathVersion: the major version a module path ends in (/v2, or .v3 for gopkg.in), '' for none, or undefined when the path's end is not a major version the check applies to.
function pathMajor(module: string): string | undefined {
  const digit = (c: string | undefined) => c !== undefined && c >= '0' && c <= '9'
  let i = module.length
  if (module.startsWith('gopkg.in/')) {
    if (module.endsWith('-unstable')) i -= '-unstable'.length
    while (i > 0 && digit(module[i - 1])) i--
    if (i <= 1 || module[i - 1] !== 'v' || module[i - 2] !== '.') return undefined
    const major = module.slice(i - 2)
    return major.length <= 2 || (major[2] === '0' && major !== '.v0') ? undefined : major
  }
  let dot = false
  while (i > 0 && (digit(module[i - 1]) || module[i - 1] === '.')) {
    if (module[i - 1] === '.') dot = true
    i--
  }
  if (i <= 1 || i === module.length || module[i - 1] !== 'v' || module[i - 2] !== '/') return ''
  const major = module.slice(i - 2)
  return dot || major.length <= 2 || major[2] === '0' || major === '/v1' ? undefined : major
}

// pathMajorError mirrors golang.org/x/mod/module's CheckPathMajor, which ValidateIndex applies to a plugin's version: Go ties a module's major version to its path, v0 or v1 (or a +incompatible build) for a path without a major version, N for one ending in /vN or .vN. It returns why version (without its v) cannot be a version of module, or undefined.
function pathMajorError(version: string, module: string): string | undefined {
  let major = pathMajor(module)
  if (major === undefined) return undefined
  if (major.startsWith('.v') && major.endsWith('-unstable')) major = major.slice(0, -'-unstable'.length)
  if (version.startsWith('0.0.0-') && major === '.v1') return undefined
  const m = `v${version.split('.')[0]}`
  const plus = version.indexOf('+')
  if (major === '') return m === 'v0' || m === 'v1' || (plus >= 0 && version.slice(plus) === '+incompatible') ? undefined : `should be v0 or v1, not ${m}`
  return m === major.slice(1) ? undefined : `should be ${major.slice(1)}, not ${m}`
}

// isPackSource accepts what a pack's source may be: a URL the library would fetch, without query or fragment, or a slash-separated path that stays inside the index's directory.
function isPackSource(source: string): boolean {
  if (source.startsWith('https://') || source.startsWith('http://')) {
    const u = fetchUrl(source)
    return u !== undefined && u.search === '' && u.hash === ''
  }
  return source !== '.' && !source.includes('\\') && source.split('/').every((elem) => elem !== '' && elem !== '.' && elem !== '..')
}

// isImageUrl accepts a URL a tool may fetch an image from, as the Go package does: https, or http to a loopback host, without credentials or fragment.
function isImageUrl(raw: string): boolean {
  const u = fetchUrl(raw)
  return u !== undefined && u.hash === ''
}

function fetchUrl(raw: string): URL | undefined {
  if (/[\s\p{Cc}]/u.test(raw) || !URL.canParse(raw)) return undefined
  const u = new URL(raw)
  if (u.username !== '' || u.password !== '') return undefined
  if (u.protocol === 'https:' && u.hostname !== '') return u
  if (u.protocol === 'http:' && ['localhost', '127.0.0.1', '[::1]'].includes(u.hostname)) return u
  return undefined
}

function isUrl(raw: string, protocols: string[]): boolean {
  if (/[\s\p{Cc}]/u.test(raw) || !URL.canParse(raw)) return false
  const u = new URL(raw)
  return protocols.includes(u.protocol) && u.hostname !== '' && u.username === '' && u.password === ''
}
