// check-pagefind-body makes sure the pages that are part of the site's public search have a single Pagefind body.

import { existsSync } from 'node:fs'
import { readFile } from 'node:fs/promises'
import path from 'node:path'
import { LANGS } from '../src/locales.ts'

const dist = path.resolve(import.meta.dirname, '../dist/client')

export function pagefindBodyCount(html: string): number {
  return [...html.matchAll(/\bdata-pagefind-body(?:\s|=|>)/g)].length
}

export async function checkPagefindBodies(root: string, langs: readonly string[], apiPages: readonly string[] = []): Promise<string[]> {
  const relativePages = ['packages/index.html', 'tutorial/index.html', 'docs/api/index.html', ...apiPages.map((page) => `docs/api/${page}/index.html`)]
  const problems: string[] = []
  for (const lang of langs) {
    const prefix = lang === 'en' ? '' : `${lang}/`
    for (const relative of relativePages) {
      const file = path.join(root, prefix, relative)
      if (!existsSync(file)) {
        problems.push(`${path.relative(root, file)} is missing`)
        continue
      }
      const count = pagefindBodyCount(await readFile(file, 'utf8'))
      if (count !== 1) problems.push(`${path.relative(root, file)} has ${count} data-pagefind-body markers, want 1`)
    }
  }
  return problems
}

if (import.meta.main) {
  const apiJSON = path.join(dist, 'api.json')
  const apiPages = existsSync(apiJSON) ? ((JSON.parse(await readFile(apiJSON, 'utf8')) as { packages?: { page: string }[] }).packages ?? []).map((pkg) => pkg.page) : []
  const problems = await checkPagefindBodies(dist, LANGS, apiPages)
  if (problems.length) throw new Error(`check-pagefind-body:\n${problems.join('\n')}`)
  console.info(`[check-pagefind-body] checked ${LANGS.length * (3 + apiPages.length)} pages`)
}
