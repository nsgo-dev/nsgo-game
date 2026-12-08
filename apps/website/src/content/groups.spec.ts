import assert from 'node:assert/strict'
import { readdirSync } from 'node:fs'
import path from 'node:path'
import { describe, test } from 'node:test'
import { groupDocs } from './groups.ts'

describe('groupDocs', () => {
  test('lists every English docs page exactly once', () => {
    const dir = path.resolve(import.meta.dirname, '../../../../docs/en')
    const pages = readdirSync(dir)
      .filter((name) => name.endsWith('.md'))
      .map((name) => ({ slug: name.slice(0, -'.md'.length) }))
    const listed = groupDocs(pages).flatMap(({ items }) => items.map((p) => p.slug))
    const repeated = listed.filter((slug, i) => listed.indexOf(slug) !== i)
    assert.deepEqual(repeated, [], 'a slug appears in more than one place in SIDEBAR_GROUPS')
    assert.equal(listed.length, pages.length)
  })
})
