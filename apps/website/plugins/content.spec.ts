// Tests for how the docs' Markdown links and images are pointed at the site and the repository, run with `bun test`.

import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import { rewriteImage, rewriteLink } from './content.ts'

describe('rewriteImage', () => {
  test('points a screenshot beside the docs at its raw bytes at the documented version', () => {
    assert.equal(rewriteImage('../screenshots/performance/startup.png', 'en', 'v0.4.0'), 'https://raw.githubusercontent.com/nsgo-dev/game/v0.4.0/docs/screenshots/performance/startup.png')
    assert.equal(rewriteImage('../screenshots/x.png', 'zh'), 'https://raw.githubusercontent.com/nsgo-dev/game/main/docs/screenshots/x.png')
  })

  test('keeps absolute and site-rooted addresses', () => {
    for (const url of ['https://example.com/a.png', '//cdn.example.com/a.png', '/favicon.svg', 'data:image/png;base64,AAAA']) {
      assert.equal(rewriteImage(url, 'en'), url)
    }
  })
})

describe('rewriteLink', () => {
  test('still points a link to a file at its page on GitHub, not its raw bytes', () => {
    assert.equal(rewriteLink('../screenshots/x.png', 'en', 'en', '/'), 'https://github.com/nsgo-dev/game/blob/main/docs/screenshots/x.png')
  })
})
