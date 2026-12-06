import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import { renderToStaticMarkup } from 'react-dom/server'
import { GENERATED_TEMPLATE_SHOWCASE_ENTRIES } from '../content/showcase.templates.generated.ts'
import type { ShowcaseEntry } from '../content/showcase.ts'
import { copies } from '../copy.ts'
import { ShowcaseCard } from './Showcase.tsx'

describe('ShowcaseCard', () => {
  test('every generated template showcase entry has a cover image', () => {
    assert.ok(GENERATED_TEMPLATE_SHOWCASE_ENTRIES.length >= 27)
    for (const entry of GENERATED_TEMPLATE_SHOWCASE_ENTRIES) {
      assert.ok(entry.cover && entry.cover.length > 0, `${entry.id} is missing a cover`)
    }
  })

  test('renders cover image lazily and lazy-loads preview clip with preload="none" and muted', () => {
    const entry: ShowcaseEntry = {
      ...GENERATED_TEMPLATE_SHOWCASE_ENTRIES[0]!,
      cover: '/assets/starter-cover.png',
      preview: 'https://cdn.nsgo.games/previews/starter.mp4',
    }
    const html = renderToStaticMarkup(<ShowcaseCard entry={entry} index={1} lang="en" copy={copies.en.showcase} />)
    assert.ok(html.includes('<img src="/assets/starter-cover.png"'), html)
    assert.ok(html.includes('loading="lazy"'), html)
    assert.ok(html.includes('<video '), html)
    assert.ok(html.includes('src="https://cdn.nsgo.games/previews/starter.mp4"'), html)
    assert.ok(html.includes('preload="none"'), html)
    assert.ok(html.includes('muted=""') || html.includes(' muted'), html)
    assert.ok(html.includes('loop=""') || html.includes(' loop'), html)
  })
})
