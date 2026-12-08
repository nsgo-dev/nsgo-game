import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import { initialPlaygroundRunState, playgroundShareURL, restartPlaygroundRun, startPlaygroundRun } from './playgroundState.ts'

describe('playground reload contract', () => {
  test('starts once and restarts by changing the iframe run key', () => {
    const initial = initialPlaygroundRunState()
    assert.deepEqual(startPlaygroundRun(initial), { run: 1 })
    const started = startPlaygroundRun(initial)
    assert.deepEqual(restartPlaygroundRun(started), { run: 2 })
    assert.deepEqual(restartPlaygroundRun({ run: 7 }), { run: 8 })
  })

  test('share URL preserves the page and encodes the selected source file', () => {
    assert.equal(playgroundShareURL('https://game.example/playground/caverun/', 'game.go'), 'https://game.example/playground/caverun/#game.go')
    assert.equal(playgroundShareURL('https://game.example/playground/caverun/?lang=zh', 'main.go'), 'https://game.example/playground/caverun/?lang=zh#main.go')
    assert.equal(playgroundShareURL('https://game.example/playground/caverun/#old'), 'https://game.example/playground/caverun/')
  })
})
