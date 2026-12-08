import assert from 'node:assert/strict'
import { mkdtemp, mkdir, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { afterEach, describe, test } from 'node:test'
import { checkPagefindBodies, pagefindBodyCount } from './check-pagefind-body.ts'

const temporaryDirectories: string[] = []

afterEach(async () => {
  await Promise.all(temporaryDirectories.splice(0).map((dir) => rm(dir, { recursive: true, force: true })))
})

describe('checkPagefindBodies', () => {
  test('counts the marker exactly once', () => {
    assert.equal(pagefindBodyCount('<main data-pagefind-body>text</main>'), 1)
    assert.equal(pagefindBodyCount('<main>text</main>'), 0)
    assert.equal(pagefindBodyCount('<main data-pagefind-body><div data-pagefind-body=""></div></main>'), 2)
  })

  test('checks the shared pages and API package pages for each language', async () => {
    const root = await mkdtemp(path.join(tmpdir(), 'pagefind-body-'))
    temporaryDirectories.push(root)
    for (const lang of ['', 'zh/']) {
      for (const relative of ['packages/index.html', 'tutorial/index.html', 'docs/api/index.html', 'docs/api/pkg/sprite/index.html']) {
        const file = path.join(root, lang, relative)
        await mkdir(path.dirname(file), { recursive: true })
        await writeFile(file, '<article data-pagefind-body>content</article>')
      }
    }
    assert.deepEqual(await checkPagefindBodies(root, ['en', 'zh'], ['pkg/sprite']), [])
    await writeFile(path.join(root, 'zh', 'tutorial/index.html'), '<article>missing marker</article>')
    assert.deepEqual(await checkPagefindBodies(root, ['en', 'zh'], ['pkg/sprite']), ['zh/tutorial/index.html has 0 data-pagefind-body markers, want 1'])
  })
})
