import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import {
  buildPlaygroundShareURL,
  decodePlaygroundShareHash,
  diffEditableFiles,
  encodePlaygroundShareHash,
  MAX_SHARE_HASH_CHARS,
} from './playgroundShare.ts'

const ALLOWED = new Set(['vars.yaml', 'game.yaml', 'controls.touch.yaml'])

describe('playground share link codec', () => {
  test('round-trips edited YAML files through compressed URL fragments without server state', async () => {
    const editedVars = 'version: 1\nvars:\n  - name: initial_moves\n    kind: int\n    default: 42\n'
    const url = await buildPlaygroundShareURL('https://nsgo.games/playground/slidegem/', 'vars.yaml', {
      'vars.yaml': editedVars,
    })
    assert.ok(url.startsWith('https://nsgo.games/playground/slidegem/#'))
    const hash = new URL(url).hash
    assert.ok(hash.includes('edit=v1.'))

    const decoded = await decodePlaygroundShareHash(hash, ALLOWED)
    assert.equal(decoded.ok, true)
    assert.equal(decoded.file, 'vars.yaml')
    assert.deepEqual(decoded.edits, { 'vars.yaml': editedVars })
  })

  test('stays backwards-compatible with plain file-selection fragments', async () => {
    const hash = await encodePlaygroundShareHash('game.go', {})
    assert.equal(hash, '#game.go')

    const decoded = await decodePlaygroundShareHash('#game.go', ALLOWED)
    assert.deepEqual(decoded, { ok: true, file: 'game.go', edits: {} })
  })

  test('diffEditableFiles only includes modified editable files', () => {
    const defaults = { 'vars.yaml': 'a', 'game.yaml': 'b' }
    assert.deepEqual(diffEditableFiles(defaults, { 'vars.yaml': 'a', 'game.yaml': 'b' }), {})
    assert.deepEqual(diffEditableFiles(defaults, { 'vars.yaml': 'edited', 'game.yaml': 'b' }), { 'vars.yaml': 'edited' })
  })

  test('rejects oversized hashes, malformed payloads, unknown filenames, and deflate bombs safely', async () => {
    const huge = `#edit=v1.${'A'.repeat(MAX_SHARE_HASH_CHARS + 10)}`
    const hugeRes = await decodePlaygroundShareHash(huge, ALLOWED)
    assert.equal(hugeRes.ok, false)
    if (!hugeRes.ok) assert.equal(hugeRes.error, 'too-large')

    const badBase64 = await decodePlaygroundShareHash('#edit=v1.!!!not-base64!!!', ALLOWED)
    assert.equal(badBase64.ok, false)

    const badPrefix = await decodePlaygroundShareHash('#edit=v99.AAAA', ALLOWED)
    assert.equal(badPrefix.ok, false)

    // Unknown/disallowed filename (including prototype pollution keys) must be refused.
    const evilHash = await encodePlaygroundShareHash('vars.yaml', { '../../evil.yaml': 'version: 1\n' })
    const evilRes = await decodePlaygroundShareHash(evilHash, ALLOWED)
    assert.equal(evilRes.ok, false)

    // Deflate bomb (>128 KiB decompressed from tiny compressed stream) must abort safely.
    const cs = new CompressionStream('deflate-raw')
    const w = cs.writable.getWriter()
    const payload = JSON.stringify({ v: 1, f: { 'vars.yaml': 'A'.repeat(200_000) } })
    const writeDone = w.write(new TextEncoder().encode(payload)).then(() => w.close())
    const reader = cs.readable.getReader()
    const chunks: Uint8Array[] = []
    let len = 0
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      if (value) {
        chunks.push(value)
        len += value.byteLength
      }
    }
    await writeDone
    const bytes = new Uint8Array(len)
    let off = 0
    for (const c of chunks) {
      bytes.set(c, off)
      off += c.byteLength
    }
    let bin = ''
    for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]!)
    const b64 = btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '')
    const bombRes = await decodePlaygroundShareHash(`#edit=v1.${b64}`, ALLOWED)
    assert.equal(bombRes.ok, false)
  })
})
