// check-api reads the built site's api.json and checks that:
// - api.json uses format version 2, names moduleVersion, and gives every package a stable/experimental status;
// - every API index and package page in every language displays the module version, each package's status chip, Pagefind markers, and every exported identifier's anchor;
// - an unreleased /next/ build (SITE_UNRELEASED=1) carries the localized unreleased banner in every language, while a release build does not.

import { existsSync } from 'node:fs'
import { readFile } from 'node:fs/promises'
import path from 'node:path'
import { isUnreleasedEnv } from '../plugins/release.ts'
import type { ApiFunc, ApiReference, ApiValue } from '../src/content/types'
import { copies } from '../src/copy.ts'
import { LANGS } from '../src/locales.ts'

const langs = LANGS
const EXPECTED_APIREF_VERSION = 2

const dist = path.resolve(import.meta.dirname, '../dist/client')
const json = path.join(dist, 'api.json')

if (!existsSync(json)) {
  if (process.env.CI) throw new Error(`check-api: ${json} is missing`)
  console.warn('[check-api] skipped: the build has no api.json')
  process.exit(0)
}

const ref = JSON.parse(await readFile(json, 'utf8')) as ApiReference
const anchorsOf = (values: ApiValue[], funcs: ApiFunc[]) => [...values.flatMap((v) => v.idents.map((i) => i.anchor)), ...funcs.map((f) => f.anchor)]
const problems: string[] = []
let checked = 0

if (ref.version !== EXPECTED_APIREF_VERSION) {
  problems.push(`api.json: version is ${ref.version}, want ${EXPECTED_APIREF_VERSION}`)
}
if (!ref.moduleVersion || !ref.moduleVersion.trim()) {
  problems.push('api.json: moduleVersion is missing or empty')
}

const moduleVersion = ref.moduleVersion ?? ''
const unreleased = isUnreleasedEnv()

for (const lang of langs) {
  const prefix = lang === 'en' ? '' : lang
  const apiIndex = path.join(dist, prefix, 'docs/api/index.html')
  if (!existsSync(apiIndex)) {
    problems.push(`no API index page ${path.relative(dist, apiIndex)}`)
  } else {
    const html = await readFile(apiIndex, 'utf8')
    if (moduleVersion && (!html.includes('data-api-version') || !html.includes(moduleVersion))) {
      problems.push(`${path.relative(dist, apiIndex)} does not show moduleVersion ${moduleVersion}`)
    }
  }

  for (const rel of ['index.html', 'docs/index.html', 'docs/api/index.html']) {
    const page = path.join(dist, prefix, rel)
    if (!existsSync(page)) continue
    const html = await readFile(page, 'utf8')
    if (unreleased) {
      if (!html.includes('data-unreleased-banner') || !html.includes('go get github.com/nsgo-dev/game@main')) {
        problems.push(`${path.relative(dist, page)} is missing the unreleased banner`)
      }
      if (!html.includes(copies[lang].unreleased.prefix.trim())) {
        problems.push(`${path.relative(dist, page)} is missing the ${lang} unreleased banner text`)
      }
    } else if (html.includes('data-unreleased-banner')) {
      problems.push(`${path.relative(dist, page)} unexpectedly renders the unreleased banner in a release build`)
    }
  }
}

for (const pkg of ref.packages) {
  if (pkg.status !== 'stable' && pkg.status !== 'experimental') {
    problems.push(`${pkg.importPath}: invalid or missing status ${JSON.stringify(pkg.status)} in api.json`)
  }
  const anchors = [
    ...anchorsOf([...pkg.consts, ...pkg.vars], pkg.funcs),
    ...pkg.types.flatMap((t) => [t.anchor, ...t.members.map((m) => m.anchor), ...anchorsOf([...t.consts, ...t.vars], [...t.funcs, ...t.methods])]),
  ]
  for (const lang of langs) {
    const page = path.join(dist, lang === 'en' ? '' : lang, 'docs/api', pkg.page, 'index.html')
    if (!existsSync(page)) {
      problems.push(`${pkg.importPath}: no page ${path.relative(dist, page)}`)
      continue
    }
    const html = await readFile(page, 'utf8')
    if (!html.includes('data-pagefind-body') || !html.includes('data-pagefind-meta="kind:api"')) {
      problems.push(`${pkg.importPath}: ${path.relative(dist, page)} is not marked as a Pagefind API body`)
    }
    if (moduleVersion && (!html.includes('data-api-version') || !html.includes(moduleVersion))) {
      problems.push(`${pkg.importPath}: ${path.relative(dist, page)} does not show moduleVersion ${moduleVersion}`)
    }
    if (pkg.status === 'stable' || pkg.status === 'experimental') {
      const label = copies[lang].docs.status[pkg.status]
      if (!html.includes(`data-api-status="${pkg.status}"`) || !html.includes(label)) {
        problems.push(`${pkg.importPath}: ${path.relative(dist, page)} is missing the ${pkg.status} status chip (${label})`)
      }
    }
    const ids = new Set([...html.matchAll(/\sid="([^"]*)"/g)].map((m) => m[1]))
    for (const anchor of anchors) {
      checked++
      if (!ids.has(anchor)) problems.push(`${pkg.importPath}: ${path.relative(dist, page)} has no #${anchor}`)
    }
  }
}
if (problems.length) {
  console.error(problems.join('\n'))
  throw new Error(`check-api: ${problems.length} problem(s) found`)
}
console.info(`[check-api] ${checked} anchors, version ${moduleVersion}, and status chips verified on ${ref.packages.length * langs.length} pages${unreleased ? ' (unreleased banner verified)' : ''}`)
