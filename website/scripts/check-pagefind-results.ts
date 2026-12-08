// Query the same Pagefind bundle as the browser after the site has been indexed.
import assert from 'node:assert/strict'
import { existsSync } from 'node:fs'
import { readFile } from 'node:fs/promises'
import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { copies } from '../src/copy.ts'
import { type Lang, LANGS, htmlLang } from '../src/locales.ts'
import { pagefindRanking, pagefindSearchTerm } from '../src/pagefindSearchTerm.ts'

interface SearchHit {
  url: string
  meta: { kind?: string }
  sub_results: { url: string }[]
}

interface Pagefind {
  search(term: string, options?: { filters: Record<string, string> }): Promise<{ results: { data(): Promise<SearchHit> }[] }>
  filters(): Promise<Record<string, Record<string, number>>>
  options(options: { baseUrl: string; ranking: typeof pagefindRanking }): Promise<void>
  destroy(): Promise<void>
}

const dist = path.resolve(import.meta.dirname, '../dist/client')
const apiFile = path.join(dist, 'api.json')
const hasAPI = existsSync(apiFile)
const apiPackages = hasAPI ? (JSON.parse(await readFile(apiFile, 'utf8')) as { packages: unknown[] }).packages.length : 0
assert(!hasAPI || apiPackages > 0, 'api.json should list at least one package')
let language: Lang = 'en'

// Match the browser's language detection and load bundle assets from the built site.
Object.defineProperty(globalThis, 'document', {
  value: { currentScript: null, querySelector: () => ({ getAttribute: () => htmlLang(language) }) },
})
globalThis.fetch = async (input) => {
  const url = new URL(input instanceof Request ? input.url : input)
  return new Response(await readFile(url))
}

const pagefind = (await import(pathToFileURL(path.join(dist, 'pagefind/pagefind.js')).href)) as Pagefind

async function search(query: string, limit: number, options?: { filters: Record<string, string> }): Promise<SearchHit[]> {
  const { results } = await pagefind.search(query, options)
  return Promise.all(results.slice(0, limit).map((result) => result.data()))
}

for (const lang of LANGS) {
  language = lang
  const prefix = lang === 'en' ? '' : `/${lang}`
  await pagefind.options({ baseUrl: '/', ranking: pagefindRanking })
  try {
    if (apiPackages > 0) {
      const [method] = await search('EffectiveTimeScale', 1)
      assert.equal(method?.sub_results[0]?.url, `${prefix}/docs/api/pkg/gameloop/#Loop.EffectiveTimeScale`, `${lang}: first method hit should link to its declaration`)

      const [qualifiedMethod] = await search(pagefindSearchTerm('Loop.EffectiveTimeScale'), 1)
      assert.equal(qualifiedMethod?.sub_results[0]?.url, `${prefix}/docs/api/pkg/gameloop/#Loop.EffectiveTimeScale`, `${lang}: qualified methods should link to their declarations`)

      const apiLabel = copies[lang].api.title
      const filters = await pagefind.filters()
      assert.equal(filters.kind?.[apiLabel], apiPackages + 1, `${lang}: API filter should include every package and the reference overview`)

      const fieldQuery = pagefindSearchTerm('Loop.Update')
      const fieldAnchor = `${prefix}/docs/api/pkg/gameloop/#Loop.Update`
      const [field] = await search(fieldQuery, 1, { filters: { kind: apiLabel } })
      assert.equal(field?.sub_results[0]?.url, fieldAnchor, `${lang}: the first API field hit should link to its declaration`)

      if (lang === 'en' || lang === 'zh') {
        const fieldHits = await search(fieldQuery, 5)
        assert(fieldHits.some((hit) => hit.sub_results[0]?.url === fieldAnchor), `${lang}: the field anchor should appear on the first page of results`)

        const filtered = await search('datatable', 5, { filters: { kind: apiLabel } })
        assert(filtered.length > 0, `${lang}: datatable should have API results`)
        assert(filtered.every((hit) => hit.meta.kind === 'api' && hit.url.startsWith(`${prefix}/docs/api/`)), `${lang}: API filter returned a non-reference page`)
      }
    }

    if (lang === 'en' || lang === 'zh') {
      const packageHits = await search('datatable', 10)
      assert(packageHits.some((hit) => hit.url === `${prefix}/packages/`), `${lang}: catalog should appear in the first ten results for a package name`)

      const tutorialHits = await search('Star Catcher', 5)
      assert(tutorialHits.some((hit) => hit.url === `${prefix}/tutorial/`), `${lang}: Star Catcher should return the tutorial overview`)

      const [guide] = await search(lang === 'en' ? 'fixed step game loop' : '固定步进', 1)
      assert(guide && guide.meta.kind !== 'api' && guide.url.startsWith(`${prefix}/docs/`), `${lang}: guide should rank first for a prose query`)
    }
  } finally {
    await pagefind.destroy()
  }
}

console.info('[check-pagefind-results] verified API, catalog, tutorial and guide search results')
