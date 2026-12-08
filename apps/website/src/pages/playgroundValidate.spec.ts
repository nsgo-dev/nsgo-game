import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import path from 'node:path'
import { describe, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { PLAYGROUND_IDS } from '../content/playground.ts'
import type { PlaygroundSchemaId } from '../content/types.ts'
import { formatLoadError, MAX_YAML_BYTES, validatePlaygroundYAML } from './playgroundValidate.ts'

const examplesRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../../examples')

describe('playground YAML validator against published schemas', () => {
  test('accepts every real editable YAML file across all playground examples', () => {
    const schemaFiles: [string, PlaygroundSchemaId][] = [
      ['vars.yaml', 'vars.v1'],
      ['game.yaml', 'game.v2'],
      ['controls.touch.yaml', 'touchlayout.v1'],
    ]
    let checked = 0
    for (const id of PLAYGROUND_IDS) {
      for (const [name, schema] of schemaFiles) {
        const full = path.join(examplesRoot, id, name)
        if (!existsSync(full)) continue
        const text = readFileSync(full, 'utf8')
        const errs = validatePlaygroundYAML(name, schema, text)
        assert.deepEqual(errs, [], `${id}/${name} failed validation: ${errs.map(formatLoadError).join('\n')}`)
        checked++
      }
    }
    assert.ok(checked >= 11, `expected at least 11 real YAML files checked, got ${checked}`)
  })

  test('reports file, line, column, and fix for YAML syntax errors', () => {
    const tabErrs = validatePlaygroundYAML('vars.yaml', 'vars.v1', 'version: 1\n\tvars: []\n')
    assert.equal(tabErrs.length, 1)
    assert.equal(tabErrs[0]!.file, 'vars.yaml')
    assert.equal(tabErrs[0]!.line, 2)
    assert.match(tabErrs[0]!.fix, /spaces/)

    const quoteErrs = validatePlaygroundYAML('game.yaml', 'game.v2', 'version: 2\nname: "unterminated\n')
    assert.equal(quoteErrs.length, 1)
    assert.equal(quoteErrs[0]!.line, 2)
    assert.match(formatLoadError(quoteErrs[0]!), /^game\.yaml:2:\d+: .+; fix: .+/)
  })

  test('refuses duplicate keys, merge keys, second YAML documents, and oversized files', () => {
    const dupErrs = validatePlaygroundYAML('vars.yaml', 'vars.v1', 'version: 1\nversion: 1\n')
    assert.equal(dupErrs[0]!.line, 2)
    assert.match(dupErrs[0]!.problem, /duplicate key/)

    const mergeErrs = validatePlaygroundYAML('vars.yaml', 'vars.v1', 'version: 1\n<<: {}\n')
    assert.equal(mergeErrs[0]!.line, 2)
    assert.match(mergeErrs[0]!.problem, /merge/)

    const multiDocErrs = validatePlaygroundYAML('vars.yaml', 'vars.v1', 'version: 1\n---\nversion: 1\n')
    assert.equal(multiDocErrs[0]!.line, 2)
    assert.match(multiDocErrs[0]!.problem, /second YAML document/)

    const hugeErrs = validatePlaygroundYAML('vars.yaml', 'vars.v1', 'x'.repeat(MAX_YAML_BYTES + 1))
    assert.equal(hugeErrs.length, 1)
    assert.match(hugeErrs[0]!.problem, /limit/)

    // Deep same-line nested block sequences must hit MAX_YAML_DEPTH cleanly.
    const deepSeqErrs = validatePlaygroundYAML('vars.yaml', 'vars.v1', `${'- '.repeat(64)}x\n`)
    assert.equal(deepSeqErrs.length, 1)
    assert.match(deepSeqErrs[0]!.problem, /maximum depth/)
  })

  test('refuses unknown fields, wrong version, and out-of-range vars defaults with exact lines and fixes', () => {
    const unknownField = validatePlaygroundYAML('vars.yaml', 'vars.v1', 'version: 1\nbogusKey: 123\n')
    assert.equal(unknownField.length, 1)
    assert.equal(unknownField[0]!.file, 'vars.yaml')
    assert.equal(unknownField[0]!.line, 2)
    assert.equal(unknownField[0]!.field, 'bogusKey')
    assert.match(unknownField[0]!.fix, /remove/)

    const wrongVersion = validatePlaygroundYAML('vars.yaml', 'vars.v1', 'version: 99\nvars: []\n')
    assert.equal(wrongVersion.length, 1)
    assert.equal(wrongVersion[0]!.line, 1)
    assert.equal(wrongVersion[0]!.field, 'version')
    assert.equal(wrongVersion[0]!.expected, '1')

    const outOfRange = validatePlaygroundYAML(
      'vars.yaml',
      'vars.v1',
      'version: 1\nvars:\n  - name: max_hearts\n    kind: int\n    default: 99\n    min: 1\n    max: 9\n',
    )
    assert.equal(outOfRange.length, 1)
    assert.equal(outOfRange[0]!.line, 5)
    assert.equal(outOfRange[0]!.field, 'vars[0].default')
    assert.match(outOfRange[0]!.problem, /exceeds max 9/)
    assert.match(outOfRange[0]!.fix, /at most 9/)

    const wrongType = validatePlaygroundYAML(
      'vars.yaml',
      'vars.v1',
      'version: 1\nvars:\n  - name: player_move_speed\n    kind: float\n    default: fast\n',
    )
    assert.equal(wrongType.length, 1)
    assert.equal(wrongType[0]!.line, 5)
    assert.equal(wrongType[0]!.field, 'vars[0].default')

    const dupVar = validatePlaygroundYAML(
      'vars.yaml',
      'vars.v1',
      'version: 1\nvars:\n  - name: speed\n    kind: float\n    default: 10\n  - name: speed\n    kind: float\n    default: 20\n',
    )
    assert.equal(dupVar.length, 1)
    assert.equal(dupVar[0]!.line, 6)
    assert.match(dupVar[0]!.problem, /duplicate variable/)
  })
})
