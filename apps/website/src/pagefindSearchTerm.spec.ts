import assert from 'node:assert/strict'
import { test } from 'node:test'
import { pagefindSearchTerm } from './pagefindSearchTerm.ts'

test('qualified Go names keep one Pagefind term', () => {
  assert.equal(pagefindSearchTerm('Loop.Update'), 'LoopUpdate')
  assert.equal(pagefindSearchTerm('  Tile2D.Draw_Debug  '), '  Tile2DDraw_Debug  ')
  assert.equal(pagefindSearchTerm('game.yaml'), 'game.yaml')
  assert.equal(pagefindSearchTerm('using Loop.Update'), 'using Loop.Update')
})
