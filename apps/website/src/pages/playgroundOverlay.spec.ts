import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import {
  OVERLAY_PROTOCOL_VERSION,
  OVERLAY_STATUS_TYPE,
  OVERLAY_STORAGE_PREFIX,
  type OverlayHostWindow,
  parsePlaygroundStatusMessage,
  playgroundOverlayUrl,
  registerPlaygroundOverlay,
  statusErrorToLoadError,
} from './playgroundOverlay.ts'

describe('playground overlay host contract', () => {
  test('registers overlay in parent registry and sessionStorage and builds overlay URL', () => {
    const store = new Map<string, string>()
    const host: OverlayHostWindow = {
      sessionStorage: {
        setItem: (k, v) => {
          store.set(k, v)
        },
        removeItem: (k) => {
          store.delete(k)
        },
      },
    }
    const { token, payload } = registerPlaygroundOverlay(host, 'caverun', 1, { 'vars.yaml': 'version: 1\n' })
    assert.ok(token.startsWith('ov-1-'))
    assert.equal(payload.version, OVERLAY_PROTOCOL_VERSION)
    assert.equal(payload.example, 'caverun')
    assert.deepEqual(host.__nsgoPlaygroundOverlays?.[token], payload)
    assert.equal(store.get(`${OVERLAY_STORAGE_PREFIX}${token}`), JSON.stringify(payload))
    assert.equal(playgroundOverlayUrl('/play/caverun/', token), `/play/caverun/?overlay=${token}`)
    assert.equal(playgroundOverlayUrl('/play/caverun/', null), '/play/caverun/')
  })

  test('prunes old overlay tokens to keep storage bounded', () => {
    const store = new Map<string, string>()
    const host: OverlayHostWindow = {
      sessionStorage: {
        setItem: (k, v) => {
          store.set(k, v)
        },
        removeItem: (k) => {
          store.delete(k)
        },
      },
    }
    const tokens: string[] = []
    for (let i = 1; i <= 12; i++) {
      tokens.push(registerPlaygroundOverlay(host, 'slidegem', i, { 'vars.yaml': `v${i}` }).token)
    }
    assert.equal(host.__nsgoPlaygroundOverlays?.[tokens[0]!], undefined)
    assert.ok(host.__nsgoPlaygroundOverlays?.[tokens[tokens.length - 1]!])
  })

  test('parses valid status messages and rejects mismatched example or token', () => {
    const valid = parsePlaygroundStatusMessage(
      {
        type: OVERLAY_STATUS_TYPE,
        version: OVERLAY_PROTOCOL_VERSION,
        example: 'slidegem',
        token: 'ov-1-1',
        applied: ['vars.yaml'],
      },
      'slidegem',
      'ov-1-1',
    )
    assert.deepEqual(valid?.applied, ['vars.yaml'])

    assert.equal(
      parsePlaygroundStatusMessage({ type: OVERLAY_STATUS_TYPE, version: 1, example: 'caverun', token: 'ov-1-1', applied: [] }, 'slidegem', 'ov-1-1'),
      null,
    )
    assert.equal(
      parsePlaygroundStatusMessage({ type: OVERLAY_STATUS_TYPE, version: 1, example: 'slidegem', token: 'ov-other', applied: [] }, 'slidegem', 'ov-1-1'),
      null,
    )
    assert.equal(
      parsePlaygroundStatusMessage({ type: OVERLAY_STATUS_TYPE, version: 1, example: 'slidegem', applied: [] }, 'slidegem', 'ov-1-1'),
      null,
    )

    const withErr = parsePlaygroundStatusMessage(
      {
        type: OVERLAY_STATUS_TYPE,
        version: 1,
        example: 'caverun',
        token: 'ov-2-2',
        applied: [],
        error: { message: 'vars.yaml:3: bad', file: 'vars.yaml', line: 3, column: 5, field: 'vars[0]', problem: 'bad', fix: 'fix it' },
      },
      'caverun',
      'ov-2-2',
    )
    assert.ok(withErr?.error)
    const le = statusErrorToLoadError(withErr!.error!)
    assert.equal(le.file, 'vars.yaml')
    assert.equal(le.line, 3)
    assert.equal(le.fix, 'fix it')
  })
})
