// Browser-side YAML parser and JSON Schema validator for editable playground files.
// Validates against the exact published schemas in website/public/schemas/ and formats
// errors identically to pkg/loaderr ("file:line:column: field: problem; expected E; fix: F").

import gameSchema from '../../public/schemas/game.v2.json'
import touchLayoutSchema from '../../public/schemas/touchlayout.v1.json'
import varsSchema from '../../public/schemas/vars.v1.json'
import type { PlaygroundSchemaId } from '../content/types'

export const MAX_YAML_BYTES = 65_536
const MAX_YAML_DEPTH = 32
const MAX_YAML_NODES = 4_000

export interface PlaygroundLoadError {
  file: string
  line: number
  column: number
  field: string
  problem: string
  expected?: string
  fix: string
}

export function formatLoadError(err: PlaygroundLoadError): string {
  let out = ''
  if (err.file || err.line > 0) {
    out += err.file || '<input>'
    if (err.line > 0) {
      out += `:${err.line}`
      if (err.column > 0) out += `:${err.column}`
    }
    out += ': '
  }
  if (err.field) out += `${err.field}: `
  out += err.problem || 'invalid value'
  if (err.expected) out += `; expected ${err.expected}`
  if (err.fix) out += `; fix: ${err.fix}`
  return out
}

// ---- YAML AST with 1-based line & column ----

type YamlNode = YamlScalar | YamlMapping | YamlSequence

interface YamlScalar {
  kind: 'scalar'
  value: string | number | boolean | null
  quoted: boolean
  line: number
  column: number
}

interface YamlEntry {
  key: string
  keyLine: number
  keyColumn: number
  value: YamlNode
}

interface YamlMapping {
  kind: 'mapping'
  entries: YamlEntry[]
  line: number
  column: number
}

interface YamlSequence {
  kind: 'sequence'
  items: YamlNode[]
  line: number
  column: number
}

interface RawLine {
  lineNo: number
  indent: number
  text: string
  raw: string
}

class ParseFailure extends Error {
  readonly loadErr: PlaygroundLoadError
  constructor(loadErr: PlaygroundLoadError) {
    super(formatLoadError(loadErr))
    this.loadErr = loadErr
  }
}

function fail(file: string, line: number, column: number, field: string, problem: string, fix: string, expected?: string): never {
  throw new ParseFailure({ file, line, column, field, problem, ...(expected ? { expected } : {}), fix })
}

// stripInlineComment removes a YAML comment (# preceded by start-of-text or whitespace) outside quotes.
function stripInlineComment(text: string): string {
  let inSingle = false
  let inDouble = false
  for (let i = 0; i < text.length; i++) {
    const ch = text[i]!
    if (inSingle) {
      if (ch === "'") {
        if (text[i + 1] === "'") {
          i++
        } else {
          inSingle = false
        }
      }
      continue
    }
    if (inDouble) {
      if (ch === '\\') {
        i++
      } else if (ch === '"') {
        inDouble = false
      }
      continue
    }
    if (ch === "'") {
      inSingle = true
    } else if (ch === '"') {
      inDouble = true
    } else if (ch === '#' && (i === 0 || text[i - 1] === ' ' || text[i - 1] === '\t')) {
      return text.slice(0, i).trimEnd()
    }
  }
  return text.trimEnd()
}

function parseQuotedString(text: string, start: number, file: string, line: number, baseCol: number): { value: string; end: number } {
  const quote = text[start]!
  if (quote === "'") {
    let out = ''
    for (let i = start + 1; i < text.length; i++) {
      const ch = text[i]!
      if (ch === "'") {
        if (text[i + 1] === "'") {
          out += "'"
          i++
          continue
        }
        return { value: out, end: i + 1 }
      }
      out += ch
    }
    fail(file, line, baseCol + start, '', 'unterminated single-quoted string', "close the string with a matching '")
  }
  // Double-quoted string.
  let out = ''
  for (let i = start + 1; i < text.length; i++) {
    const ch = text[i]!
    if (ch === '"') return { value: out, end: i + 1 }
    if (ch === '\\') {
      i++
      if (i >= text.length) fail(file, line, baseCol + i, '', 'unterminated escape sequence in string', 'complete the escape sequence and close the string with "')
      const esc = text[i]!
      switch (esc) {
        case '"':
          out += '"'
          break
        case '\\':
          out += '\\'
          break
        case '/':
          out += '/'
          break
        case 'n':
          out += '\n'
          break
        case 'r':
          out += '\r'
          break
        case 't':
          out += '\t'
          break
        case '0':
          out += '\0'
          break
        case 'u': {
          const hex = text.slice(i + 1, i + 5)
          if (!/^[0-9a-fA-F]{4}$/.test(hex)) fail(file, line, baseCol + i, '', `invalid unicode escape \\u${hex}`, 'use four hexadecimal digits after \\u')
          out += String.fromCharCode(parseInt(hex, 16))
          i += 4
          break
        }
        default:
          out += esc
      }
      continue
    }
    out += ch
  }
  fail(file, line, baseCol + start, '', 'unterminated double-quoted string', 'close the string with a matching "')
}

function parsePlainScalar(raw: string): string | number | boolean | null {
  if (raw === '' || raw === 'null' || raw === 'Null' || raw === 'NULL' || raw === '~') return null
  if (raw === 'true' || raw === 'True' || raw === 'TRUE') return true
  if (raw === 'false' || raw === 'False' || raw === 'FALSE') return false
  if (/^-?(?:0|[1-9][0-9]*)$/.test(raw)) {
    const n = Number(raw)
    if (Number.isSafeInteger(n)) return n
  }
  if (/^-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?$/.test(raw) && (raw.includes('.') || raw.includes('e') || raw.includes('E'))) {
    const n = Number(raw)
    if (Number.isFinite(n)) return n
  }
  return raw
}

function findMappingColon(text: string): number {
  let inSingle = false
  let inDouble = false
  let braceDepth = 0
  let bracketDepth = 0
  for (let i = 0; i < text.length; i++) {
    const ch = text[i]!
    if (inSingle) {
      if (ch === "'") {
        if (text[i + 1] === "'") i++
        else inSingle = false
      }
      continue
    }
    if (inDouble) {
      if (ch === '\\') i++
      else if (ch === '"') inDouble = false
      continue
    }
    if (ch === "'") inSingle = true
    else if (ch === '"') inDouble = true
    else if (ch === '{') braceDepth++
    else if (ch === '}') braceDepth = Math.max(0, braceDepth - 1)
    else if (ch === '[') bracketDepth++
    else if (ch === ']') bracketDepth = Math.max(0, bracketDepth - 1)
    else if (ch === ':' && braceDepth === 0 && bracketDepth === 0) {
      const next = text[i + 1]
      if (next === undefined || next === ' ' || next === '\t') return i
    }
  }
  return -1
}

function parseKeyToken(rawKey: string, file: string, line: number, col: number): string {
  const trimmed = rawKey.trim()
  if (trimmed === '') fail(file, line, col, '', 'empty mapping key', 'write a key name before ":"')
  if (trimmed === '<<') fail(file, line, col, '', 'merge keys (<<) are not supported', 'write each field directly in the mapping')
  if (trimmed[0] === "'" || trimmed[0] === '"') {
    const parsed = parseQuotedString(trimmed, 0, file, line, col)
    if (trimmed.slice(parsed.end).trim() !== '') {
      fail(file, line, col + parsed.end, '', 'unexpected text after quoted key', 'follow the closing quote immediately with ":"')
    }
    return parsed.value
  }
  return trimmed
}

class YamlParser {
  private readonly file: string
  private readonly lines: RawLine[]
  private index = 0
  private nodes = 0

  constructor(file: string, source: string) {
    this.file = file
    if (source.length > MAX_YAML_BYTES || new TextEncoder().encode(source).byteLength > MAX_YAML_BYTES) {
      fail(file, 1, 1, '', `file exceeds ${MAX_YAML_BYTES} byte playground limit`, 'shorten the YAML file so it fits within 64 KiB')
    }
    const clean = source.startsWith('\uFEFF') ? source.slice(1) : source
    const split = clean.replace(/\r\n?/g, '\n').split('\n')
    const out: RawLine[] = []
    let seenDocStart = false
    for (let i = 0; i < split.length; i++) {
      const raw = split[i]!
      const lineNo = i + 1
      let indent = 0
      while (indent < raw.length && raw[indent] === ' ') indent++
      if (indent < raw.length && raw[indent] === '\t') {
        fail(file, lineNo, indent + 1, '', 'tabs cannot be used for YAML indentation', 'replace leading tabs with spaces (2 spaces per level)')
      }
      const trimmed = stripInlineComment(raw.slice(indent))
      if (trimmed === '') continue
      if (indent === 0 && (trimmed === '---' || trimmed.startsWith('--- '))) {
        if (out.length > 0 || seenDocStart) {
          fail(file, lineNo, 1, '', 'unexpected second YAML document', 'keep one YAML document in the file and remove the extra ---')
        }
        seenDocStart = true
        const rest = trimmed.slice(3).trim()
        if (rest !== '') out.push({ lineNo, indent: 0, text: rest, raw })
        continue
      }
      if (indent === 0 && trimmed === '...') {
        // Check no non-empty lines follow document end.
        for (let j = i + 1; j < split.length; j++) {
          if (stripInlineComment(split[j]!.trim()) !== '') {
            fail(file, j + 1, 1, '', 'unexpected content after YAML document end (...)', 'remove content after ... or keep one document')
          }
        }
        break
      }
      out.push({ lineNo, indent, text: trimmed, raw })
    }
    this.lines = out
  }

  private bumpNode(line: number, column: number): void {
    this.nodes++
    if (this.nodes > MAX_YAML_NODES) {
      fail(this.file, line, column, '', 'YAML document has too many nodes', 'keep the file smaller for browser validation')
    }
  }

  parse(): YamlNode {
    if (this.lines.length === 0) {
      fail(this.file, 1, 1, '', 'empty YAML document', 'write a YAML mapping starting with version: 1')
    }
    const root = this.parseBlock(this.lines[0]!.indent, 0)
    if (this.index < this.lines.length) {
      const extra = this.lines[this.index]!
      fail(this.file, extra.lineNo, extra.indent + 1, '', 'unexpected trailing content or bad indentation', 'align keys and list items consistently with 2-space indentation')
    }
    return root
  }

  private parseBlock(expectedIndent: number, depth: number): YamlNode {
    if (depth > MAX_YAML_DEPTH) {
      const cur = this.lines[this.index]!
      fail(this.file, cur.lineNo, cur.indent + 1, '', 'YAML nesting exceeds maximum depth', 'reduce nesting depth')
    }
    const first = this.lines[this.index]!
    if (first.text === '-' || first.text.startsWith('- ')) {
      return this.parseSequence(expectedIndent, depth)
    }
    if (first.text.startsWith('{') || first.text.startsWith('[')) {
      this.index++
      return this.parseFlowValue(first.text, first.lineNo, first.indent + 1, depth)
    }
    if (findMappingColon(first.text) >= 0) {
      return this.parseMapping(expectedIndent, depth)
    }
    this.index++
    return this.parseInlineValue(first.text, first.lineNo, first.indent + 1, depth)
  }

  private parseSequence(seqIndent: number, depth: number): YamlSequence {
    const first = this.lines[this.index]!
    if (depth > MAX_YAML_DEPTH) {
      fail(this.file, first.lineNo, first.indent + 1, '', 'YAML nesting exceeds maximum depth', 'reduce nesting depth')
    }
    this.bumpNode(first.lineNo, seqIndent + 1)
    const items: YamlNode[] = []
    while (this.index < this.lines.length) {
      const cur = this.lines[this.index]!
      if (cur.indent < seqIndent) break
      if (cur.indent > seqIndent) {
        fail(this.file, cur.lineNo, cur.indent + 1, '', 'unexpected indentation inside list', `align list items at column ${seqIndent + 1}`)
      }
      if (!(cur.text === '-' || cur.text.startsWith('- '))) break
      const afterDash = cur.text.length === 1 ? '' : cur.text.slice(1)
      const leadSpaces = afterDash.length - afterDash.trimStart().length
      const rest = afterDash.trimStart()
      const itemCol = cur.indent + 1 + 1 + leadSpaces
      this.index++

      if (rest === '') {
        if (this.index < this.lines.length && this.lines[this.index]!.indent > seqIndent) {
          items.push(this.parseBlock(this.lines[this.index]!.indent, depth + 1))
        } else {
          items.push({ kind: 'scalar', value: null, quoted: false, line: cur.lineNo, column: cur.indent + 1 })
        }
        continue
      }

      // Check inline mapping on the "- key: val" line.
      const colon = findMappingColon(rest)
      if (!rest.startsWith('{') && !rest.startsWith('[') && !rest.startsWith('- ') && rest !== '-' && colon >= 0) {
        const inlineIndent = cur.indent + 1 + leadSpaces
        const map = this.parseInlineSequenceMapping(cur.lineNo, itemCol, inlineIndent, rest, colon, depth + 1)
        items.push(map)
        continue
      }

      if (rest === '-' || rest.startsWith('- ')) {
        // Nested sequence starting on the same line: inject virtual line.
        const nestedIndent = cur.indent + 1 + leadSpaces
        this.lines.splice(this.index, 0, { lineNo: cur.lineNo, indent: nestedIndent, text: rest, raw: cur.raw })
        items.push(this.parseSequence(nestedIndent, depth + 1))
        continue
      }

      items.push(this.parseInlineValue(rest, cur.lineNo, itemCol, depth + 1))
    }
    return { kind: 'sequence', items, line: first.lineNo, column: seqIndent + 1 }
  }

  private parseInlineSequenceMapping(firstLine: number, firstCol: number, mapIndent: number, firstText: string, firstColon: number, depth: number): YamlMapping {
    this.bumpNode(firstLine, firstCol)
    const entries: YamlEntry[] = []
    const seen = new Set<string>()

    const addEntry = (lineNo: number, keyCol: number, text: string, colon: number) => {
      const key = parseKeyToken(text.slice(0, colon), this.file, lineNo, keyCol)
      if (seen.has(key)) {
        fail(this.file, lineNo, keyCol, key, `duplicate key "${key}"`, 'remove the duplicate key so each field appears once')
      }
      seen.add(key)
      const afterColon = text.slice(colon + 1)
      const trimmedVal = afterColon.trimStart()
      const valCol = keyCol + colon + 1 + (afterColon.length - trimmedVal.length)
      const value = this.readMappingValue(lineNo, mapIndent, trimmedVal, valCol, depth)
      entries.push({ key, keyLine: lineNo, keyColumn: keyCol, value })
    }

    addEntry(firstLine, firstCol, firstText, firstColon)

    while (this.index < this.lines.length) {
      const cur = this.lines[this.index]!
      if (cur.indent < mapIndent) break
      if (cur.indent > mapIndent) {
        fail(this.file, cur.lineNo, cur.indent + 1, '', 'unexpected indentation in list item mapping', `align mapping keys at column ${mapIndent + 1}`)
      }
      const colon = findMappingColon(cur.text)
      if (colon < 0) {
        fail(this.file, cur.lineNo, cur.indent + 1, '', 'expected "key: value" entry in mapping', 'add ":" after the key name or fix indentation')
      }
      this.index++
      addEntry(cur.lineNo, cur.indent + 1, cur.text, colon)
    }

    return { kind: 'mapping', entries, line: firstLine, column: firstCol }
  }

  private parseMapping(mapIndent: number, depth: number): YamlMapping {
    const first = this.lines[this.index]!
    this.bumpNode(first.lineNo, mapIndent + 1)
    const entries: YamlEntry[] = []
    const seen = new Set<string>()
    while (this.index < this.lines.length) {
      const cur = this.lines[this.index]!
      if (cur.indent < mapIndent) break
      if (cur.indent > mapIndent) {
        fail(this.file, cur.lineNo, cur.indent + 1, '', 'unexpected indentation in mapping', `align sibling keys at column ${mapIndent + 1}`)
      }
      if (cur.text === '-' || cur.text.startsWith('- ')) break
      const colon = findMappingColon(cur.text)
      if (colon < 0) {
        fail(this.file, cur.lineNo, cur.indent + 1, '', 'expected "key: value" entry in mapping', 'add ":" after the key name or fix indentation')
      }
      const keyCol = cur.indent + 1
      const key = parseKeyToken(cur.text.slice(0, colon), this.file, cur.lineNo, keyCol)
      if (seen.has(key)) {
        fail(this.file, cur.lineNo, keyCol, key, `duplicate key "${key}"`, 'remove one of the duplicate keys')
      }
      seen.add(key)
      const afterColon = cur.text.slice(colon + 1)
      const trimmedVal = afterColon.trimStart()
      const valCol = keyCol + colon + 1 + (afterColon.length - trimmedVal.length)
      this.index++
      const value = this.readMappingValue(cur.lineNo, mapIndent, trimmedVal, valCol, depth)
      entries.push({ key, keyLine: cur.lineNo, keyColumn: keyCol, value })
    }
    return { kind: 'mapping', entries, line: first.lineNo, column: mapIndent + 1 }
  }

  private readMappingValue(lineNo: number, mapIndent: number, trimmedVal: string, valCol: number, depth: number): YamlNode {
    if (trimmedVal !== '') {
      return this.parseInlineValue(trimmedVal, lineNo, valCol, depth + 1)
    }
    if (this.index < this.lines.length) {
      const next = this.lines[this.index]!
      // YAML allows block sequences at the same indent as the mapping key (e.g. "vars:\n- name: foo").
      if (next.indent > mapIndent || (next.indent === mapIndent && (next.text === '-' || next.text.startsWith('- ')))) {
        return this.parseBlock(next.indent, depth + 1)
      }
    }
    this.bumpNode(lineNo, valCol)
    return { kind: 'scalar', value: null, quoted: false, line: lineNo, column: valCol }
  }

  private parseInlineValue(text: string, line: number, col: number, depth: number): YamlNode {
    if (text.startsWith('{') || text.startsWith('[')) {
      return this.parseFlowValue(text, line, col, depth)
    }
    if (text[0] === '&' || text[0] === '*') {
      fail(this.file, line, col, '', 'YAML anchors and aliases are not supported in playground files', 'write the value directly instead of using an anchor or alias')
    }
    if (text[0] === '|' || text[0] === '>') {
      fail(this.file, line, col, '', 'multiline block scalars are not supported here', 'write the string on one line (quoted if it contains special characters)')
    }
    this.bumpNode(line, col)
    if (text[0] === "'" || text[0] === '"') {
      const parsed = parseQuotedString(text, 0, this.file, line, col)
      const trailing = text.slice(parsed.end).trim()
      if (trailing !== '') {
        fail(this.file, line, col + parsed.end, '', `unexpected trailing characters "${trailing}" after quoted string`, 'remove extra characters after the closing quote')
      }
      return { kind: 'scalar', value: parsed.value, quoted: true, line, column: col }
    }
    return { kind: 'scalar', value: parsePlainScalar(text), quoted: false, line, column: col }
  }

  private parseFlowValue(text: string, line: number, baseCol: number, depth: number): YamlNode {
    const cursor = { pos: 0 }
    const node = this.parseFlowAt(text, cursor, line, baseCol, depth)
    this.skipFlowWS(text, cursor)
    if (cursor.pos < text.length) {
      fail(this.file, line, baseCol + cursor.pos, '', `unexpected trailing "${text.slice(cursor.pos)}"`, 'remove extra characters after the closing bracket or brace')
    }
    return node
  }

  private skipFlowWS(text: string, cursor: { pos: number }): void {
    while (cursor.pos < text.length && (text[cursor.pos] === ' ' || text[cursor.pos] === '\t')) cursor.pos++
  }

  private parseFlowAt(text: string, cursor: { pos: number }, line: number, baseCol: number, depth: number): YamlNode {
    if (depth > MAX_YAML_DEPTH) fail(this.file, line, baseCol + cursor.pos, '', 'YAML nesting exceeds maximum depth', 'reduce nesting depth')
    this.skipFlowWS(text, cursor)
    if (cursor.pos >= text.length) fail(this.file, line, baseCol + cursor.pos, '', 'unexpected end of flow collection', 'provide a value before the closing delimiter')
    const ch = text[cursor.pos]!
    if (ch === '{') return this.parseFlowMapping(text, cursor, line, baseCol, depth)
    if (ch === '[') return this.parseFlowSequence(text, cursor, line, baseCol, depth)
    const startCol = baseCol + cursor.pos
    this.bumpNode(line, startCol)
    if (ch === "'" || ch === '"') {
      const parsed = parseQuotedString(text, cursor.pos, this.file, line, baseCol)
      cursor.pos = parsed.end
      return { kind: 'scalar', value: parsed.value, quoted: true, line, column: startCol }
    }
    const start = cursor.pos
    while (cursor.pos < text.length && !',}]'.includes(text[cursor.pos]!)) cursor.pos++
    const raw = text.slice(start, cursor.pos).trim()
    return { kind: 'scalar', value: parsePlainScalar(raw), quoted: false, line, column: startCol }
  }

  private parseFlowMapping(text: string, cursor: { pos: number }, line: number, baseCol: number, depth: number): YamlMapping {
    const startCol = baseCol + cursor.pos
    this.bumpNode(line, startCol)
    cursor.pos++ // skip '{'
    const entries: YamlEntry[] = []
    const seen = new Set<string>()
    this.skipFlowWS(text, cursor)
    if (text[cursor.pos] === '}') {
      cursor.pos++
      return { kind: 'mapping', entries, line, column: startCol }
    }
    while (cursor.pos < text.length) {
      this.skipFlowWS(text, cursor)
      if (text[cursor.pos] === '}') {
        cursor.pos++
        return { kind: 'mapping', entries, line, column: startCol }
      }
      const keyCol = baseCol + cursor.pos
      let key: string
      if (text[cursor.pos] === "'" || text[cursor.pos] === '"') {
        const parsed = parseQuotedString(text, cursor.pos, this.file, line, baseCol)
        key = parsed.value
        cursor.pos = parsed.end
      } else {
        const start = cursor.pos
        while (cursor.pos < text.length && !':,}]'.includes(text[cursor.pos]!)) cursor.pos++
        key = text.slice(start, cursor.pos).trim()
        if (key === '') fail(this.file, line, keyCol, '', 'missing key in inline mapping', 'write key: value inside { ... }')
        if (key === '<<') fail(this.file, line, keyCol, '', 'merge keys (<<) are not supported', 'write each field directly')
      }
      if (seen.has(key)) fail(this.file, line, keyCol, key, `duplicate key "${key}"`, 'remove the duplicate key')
      seen.add(key)
      this.skipFlowWS(text, cursor)
      if (text[cursor.pos] !== ':') {
        fail(this.file, line, baseCol + cursor.pos, key, 'expected ":" after key in inline mapping', 'add ":" between the key and its value')
      }
      cursor.pos++ // skip ':'
      const value = this.parseFlowAt(text, cursor, line, baseCol, depth + 1)
      entries.push({ key, keyLine: line, keyColumn: keyCol, value })
      this.skipFlowWS(text, cursor)
      if (text[cursor.pos] === ',') {
        cursor.pos++
        continue
      }
      if (text[cursor.pos] === '}') {
        cursor.pos++
        return { kind: 'mapping', entries, line, column: startCol }
      }
      fail(this.file, line, baseCol + cursor.pos, '', 'expected "," or "}" in inline mapping', 'separate entries with "," and close with "}"')
    }
    fail(this.file, line, startCol, '', 'unclosed inline mapping "{"', 'add a matching "}"')
  }

  private parseFlowSequence(text: string, cursor: { pos: number }, line: number, baseCol: number, depth: number): YamlSequence {
    const startCol = baseCol + cursor.pos
    this.bumpNode(line, startCol)
    cursor.pos++ // skip '['
    const items: YamlNode[] = []
    this.skipFlowWS(text, cursor)
    if (text[cursor.pos] === ']') {
      cursor.pos++
      return { kind: 'sequence', items, line, column: startCol }
    }
    while (cursor.pos < text.length) {
      this.skipFlowWS(text, cursor)
      if (text[cursor.pos] === ']') {
        cursor.pos++
        return { kind: 'sequence', items, line, column: startCol }
      }
      items.push(this.parseFlowAt(text, cursor, line, baseCol, depth + 1))
      this.skipFlowWS(text, cursor)
      if (text[cursor.pos] === ',') {
        cursor.pos++
        continue
      }
      if (text[cursor.pos] === ']') {
        cursor.pos++
        return { kind: 'sequence', items, line, column: startCol }
      }
      fail(this.file, line, baseCol + cursor.pos, '', 'expected "," or "]" in inline list', 'separate list items with "," and close with "]"')
    }
    fail(this.file, line, startCol, '', 'unclosed inline list "["', 'add a matching "]"')
  }
}

// ---- Published JSON Schema Validator ----

interface JsonSchema {
  $ref?: string
  type?: string | string[]
  const?: unknown
  enum?: unknown[]
  properties?: Record<string, JsonSchema>
  required?: string[]
  additionalProperties?: boolean | JsonSchema
  items?: JsonSchema
  allOf?: JsonSchema[]
  minimum?: number
  maximum?: number
  exclusiveMinimum?: number
  exclusiveMaximum?: number
  minLength?: number
  minItems?: number
  definitions?: Record<string, JsonSchema>
}

const PUBLISHED_SCHEMAS: Record<PlaygroundSchemaId, JsonSchema> = {
  'vars.v1': varsSchema as unknown as JsonSchema,
  'game.v2': gameSchema as unknown as JsonSchema,
  'touchlayout.v1': touchLayoutSchema as unknown as JsonSchema,
}

function joinFieldPath(base: string, part: string | number): string {
  if (typeof part === 'number') return `${base}[${part}]`
  if (part === '' || /[.[\]"]/.test(part)) return `${base}[${JSON.stringify(part)}]`
  return base ? `${base}.${part}` : part
}

function resolveRef(root: JsonSchema, ref: string): JsonSchema | undefined {
  const prefix = '#/definitions/'
  if (!ref.startsWith(prefix)) return undefined
  const key = ref.slice(prefix.length)
  return root.definitions && Object.hasOwn(root.definitions, key) ? root.definitions[key] : undefined
}

function nodeTypeName(node: YamlNode): string {
  if (node.kind === 'mapping') return 'object'
  if (node.kind === 'sequence') return 'array'
  if (node.value === null) return 'null'
  if (typeof node.value === 'boolean') return 'boolean'
  if (typeof node.value === 'number') return Number.isInteger(node.value) ? 'integer' : 'number'
  return 'string'
}

function validateSchemaNode(file: string, rootSchema: JsonSchema, schema: JsonSchema, node: YamlNode, field: string, errors: PlaygroundLoadError[]): void {
  if (schema.$ref) {
    const target = resolveRef(rootSchema, schema.$ref)
    if (target) validateSchemaNode(file, rootSchema, target, node, field, errors)
    return
  }
  if (schema.allOf) {
    for (const sub of schema.allOf) validateSchemaNode(file, rootSchema, sub, node, field, errors)
  }

  // Type check (supports both single string and draft-07 type arrays such as ["integer", "null"]).
  if (schema.type) {
    const allowed = Array.isArray(schema.type) ? schema.type : [schema.type]
    const actual = nodeTypeName(node)
    const ok = allowed.some(
      (want) =>
        want === actual ||
        (want === 'number' && actual === 'integer') ||
        (want === 'integer' && node.kind === 'scalar' && typeof node.value === 'number' && Number.isInteger(node.value)),
    )
    if (!ok) {
      const expected = allowed.join(' or ')
      errors.push({
        file,
        line: node.line,
        column: node.column,
        field,
        problem: `got ${actual}`,
        expected,
        fix: `set ${field || 'this value'} to a ${expected}`,
      })
      return
    }
  }

  // Const check.
  if (schema.const !== undefined) {
    const val = node.kind === 'scalar' ? node.value : undefined
    if (val !== schema.const) {
      errors.push({
        file,
        line: node.line,
        column: node.column,
        field,
        problem: `unsupported value ${JSON.stringify(val)}`,
        expected: JSON.stringify(schema.const),
        fix: `set ${field || 'this field'} to ${JSON.stringify(schema.const)}`,
      })
      return
    }
  }

  // Enum check.
  if (schema.enum) {
    const val = node.kind === 'scalar' ? node.value : undefined
    if (!schema.enum.includes(val)) {
      const allowed = schema.enum.map((v) => JSON.stringify(v)).join(', ')
      errors.push({
        file,
        line: node.line,
        column: node.column,
        field,
        problem: `unknown value ${JSON.stringify(val)}`,
        expected: `one of ${allowed}`,
        fix: `change ${field || 'this value'} to one of ${allowed}`,
      })
    }
  }

  // Scalar numeric and string constraints.
  if (node.kind === 'scalar') {
    if (typeof node.value === 'number') {
      if (schema.minimum !== undefined && node.value < schema.minimum) {
        errors.push({
          file,
          line: node.line,
          column: node.column,
          field,
          problem: `value ${node.value} is below minimum ${schema.minimum}`,
          expected: `>= ${schema.minimum}`,
          fix: `set ${field} to at least ${schema.minimum}`,
        })
      }
      if (schema.maximum !== undefined && node.value > schema.maximum) {
        errors.push({
          file,
          line: node.line,
          column: node.column,
          field,
          problem: `value ${node.value} exceeds maximum ${schema.maximum}`,
          expected: `<= ${schema.maximum}`,
          fix: `set ${field} to at most ${schema.maximum}`,
        })
      }
      if (schema.exclusiveMinimum !== undefined && node.value <= schema.exclusiveMinimum) {
        errors.push({
          file,
          line: node.line,
          column: node.column,
          field,
          problem: `value ${node.value} must be greater than ${schema.exclusiveMinimum}`,
          expected: `> ${schema.exclusiveMinimum}`,
          fix: `set ${field} to a number greater than ${schema.exclusiveMinimum}`,
        })
      }
      if (schema.exclusiveMaximum !== undefined && node.value >= schema.exclusiveMaximum) {
        errors.push({
          file,
          line: node.line,
          column: node.column,
          field,
          problem: `value ${node.value} must be less than ${schema.exclusiveMaximum}`,
          expected: `< ${schema.exclusiveMaximum}`,
          fix: `set ${field} to a number less than ${schema.exclusiveMaximum}`,
        })
      }
    }
    if (typeof node.value === 'string' && schema.minLength !== undefined && node.value.length < schema.minLength) {
      errors.push({
        file,
        line: node.line,
        column: node.column,
        field,
        problem: 'value cannot be empty',
        expected: `at least ${schema.minLength} character(s)`,
        fix: `provide a non-empty string for ${field}`,
      })
    }
    return
  }

  // Mapping checks.
  if (node.kind === 'mapping') {
    const present = new Map<string, YamlEntry>()
    for (const entry of node.entries) present.set(entry.key, entry)

    if (schema.required) {
      for (const req of schema.required) {
        if (!present.has(req)) {
          const reqPath = joinFieldPath(field, req)
          errors.push({
            file,
            line: node.line,
            column: node.column,
            field: reqPath,
            problem: `missing required field "${req}"`,
            fix: `add "${req}:" to ${field || 'the document'}`,
          })
        }
      }
    }

    const props = schema.properties ?? {}
    for (const entry of node.entries) {
      const entryPath = joinFieldPath(field, entry.key)
      if (Object.hasOwn(props, entry.key)) {
        validateSchemaNode(file, rootSchema, props[entry.key]!, entry.value, entryPath, errors)
      } else if (schema.additionalProperties === false) {
        const known = Object.keys(props)
        const hint = known.length > 0 ? `remove "${entry.key}" (allowed keys: ${known.slice(0, 6).join(', ')}${known.length > 6 ? ', …' : ''})` : `remove unknown field "${entry.key}"`
        errors.push({
          file,
          line: entry.keyLine,
          column: entry.keyColumn,
          field: entryPath,
          problem: `unknown field "${entry.key}"`,
          fix: hint,
        })
      } else if (schema.additionalProperties && typeof schema.additionalProperties === 'object') {
        validateSchemaNode(file, rootSchema, schema.additionalProperties, entry.value, entryPath, errors)
      }
    }
    return
  }

  // Sequence checks.
  if (node.kind === 'sequence') {
    if (schema.minItems !== undefined && node.items.length < schema.minItems) {
      errors.push({
        file,
        line: node.line,
        column: node.column,
        field,
        problem: `list has ${node.items.length} item(s)`,
        expected: `at least ${schema.minItems} item(s)`,
        fix: `add at least ${schema.minItems} item(s) to ${field}`,
      })
    }
    if (schema.items) {
      for (let i = 0; i < node.items.length; i++) {
        validateSchemaNode(file, rootSchema, schema.items, node.items[i]!, joinFieldPath(field, i), errors)
      }
    }
  }
}

// Semantic checks matching pkg/flow.ParseVars (kind/default/min/max/duplicate-name/identifier).
const VAR_IDENT_RE = /^[A-Za-z_][A-Za-z0-9_]*$/

function validateVarsSemantics(file: string, root: YamlNode, errors: PlaygroundLoadError[]): void {
  if (root.kind !== 'mapping') return
  const varsEntry = root.entries.find((e) => e.key === 'vars')
  if (!varsEntry || varsEntry.value.kind !== 'sequence') return

  const seenNames = new Set<string>()
  for (let i = 0; i < varsEntry.value.items.length; i++) {
    const item = varsEntry.value.items[i]!
    if (item.kind !== 'mapping') continue
    const base = `vars[${i}]`
    const byKey = new Map(item.entries.map((e) => [e.key, e]))
    const nameEntry = byKey.get('name')
    const kindEntry = byKey.get('kind')
    const defEntry = byKey.get('default')
    const minEntry = byKey.get('min')
    const maxEntry = byKey.get('max')

    if (nameEntry && nameEntry.value.kind === 'scalar' && typeof nameEntry.value.value === 'string') {
      const name = nameEntry.value.value
      if (!VAR_IDENT_RE.test(name)) {
        errors.push({
          file,
          line: nameEntry.value.line,
          column: nameEntry.value.column,
          field: `${base}.name`,
          problem: `invalid variable name "${name}"`,
          expected: 'a letter or "_" followed by letters, digits, or "_"',
          fix: 'rename the variable using only letters, digits, and underscores',
        })
      } else if (seenNames.has(name)) {
        errors.push({
          file,
          line: nameEntry.value.line,
          column: nameEntry.value.column,
          field: `${base}.name`,
          problem: `duplicate variable name "${name}"`,
          fix: 'give each variable in vars a unique name',
        })
      } else {
        seenNames.add(name)
      }
    }

    const kind = kindEntry?.value.kind === 'scalar' ? kindEntry.value.value : undefined
    if (kind !== 'bool' && kind !== 'int' && kind !== 'float' && kind !== 'string') continue

    const minVal = minEntry?.value.kind === 'scalar' && typeof minEntry.value.value === 'number' ? minEntry.value.value : undefined
    const maxVal = maxEntry?.value.kind === 'scalar' && typeof maxEntry.value.value === 'number' ? maxEntry.value.value : undefined

    if ((minEntry || maxEntry) && kind !== 'int' && kind !== 'float') {
      const target = minEntry ?? maxEntry!
      errors.push({
        file,
        line: target.keyLine,
        column: target.keyColumn,
        field: `${base}.${target.key}`,
        problem: `bounds are only valid for int or float variables, not "${kind}"`,
        fix: 'remove min/max or change kind to int or float',
      })
    }

    if (minVal !== undefined && maxVal !== undefined && minVal > maxVal) {
      errors.push({
        file,
        line: maxEntry!.value.line,
        column: maxEntry!.value.column,
        field: `${base}.max`,
        problem: `max (${maxVal}) is less than min (${minVal})`,
        expected: `>= ${minVal}`,
        fix: `set max to at least ${minVal}`,
      })
    }

    if (defEntry && defEntry.value.kind === 'scalar' && defEntry.value.value !== null) {
      const v = defEntry.value.value
      const dLine = defEntry.value.line
      const dCol = defEntry.value.column
      if (kind === 'bool' && typeof v !== 'boolean') {
        errors.push({ file, line: dLine, column: dCol, field: `${base}.default`, problem: `default ${JSON.stringify(v)} does not match kind "bool"`, expected: 'true or false', fix: 'set default to true or false' })
      } else if (kind === 'string' && typeof v !== 'string') {
        errors.push({ file, line: dLine, column: dCol, field: `${base}.default`, problem: `default ${JSON.stringify(v)} does not match kind "string"`, expected: 'string', fix: 'quote the default value as a string' })
      } else if (kind === 'int' && (typeof v !== 'number' || !Number.isInteger(v))) {
        errors.push({ file, line: dLine, column: dCol, field: `${base}.default`, problem: `default ${JSON.stringify(v)} does not match kind "int"`, expected: 'integer', fix: 'set default to a whole number' })
      } else if (kind === 'float' && typeof v !== 'number') {
        errors.push({ file, line: dLine, column: dCol, field: `${base}.default`, problem: `default ${JSON.stringify(v)} does not match kind "float"`, expected: 'number', fix: 'set default to a number' })
      } else if (typeof v === 'number') {
        if (minVal !== undefined && v < minVal) {
          errors.push({ file, line: dLine, column: dCol, field: `${base}.default`, problem: `default ${v} is below min ${minVal}`, expected: `>= ${minVal}`, fix: `set default to at least ${minVal}` })
        }
        if (maxVal !== undefined && v > maxVal) {
          errors.push({ file, line: dLine, column: dCol, field: `${base}.default`, problem: `default ${v} exceeds max ${maxVal}`, expected: `<= ${maxVal}`, fix: `set default to at most ${maxVal}` })
        }
      }
    } else if (defEntry && defEntry.value.kind !== 'scalar') {
      errors.push({
        file,
        line: defEntry.value.line,
        column: defEntry.value.column,
        field: `${base}.default`,
        problem: `default must be a scalar ${kind}`,
        expected: kind,
        fix: `set default to a ${kind} value`,
      })
    }
  }
}

export function validatePlaygroundYAML(file: string, schemaId: PlaygroundSchemaId, source: string): PlaygroundLoadError[] {
  const schema = PUBLISHED_SCHEMAS[schemaId]
  let root: YamlNode
  try {
    root = new YamlParser(file, source).parse()
  } catch (err) {
    if (err instanceof ParseFailure) return [err.loadErr]
    return [{ file, line: 1, column: 1, field: '', problem: err instanceof Error ? err.message : String(err), fix: 'check the YAML syntax' }]
  }

  const errors: PlaygroundLoadError[] = []
  validateSchemaNode(file, schema, schema, root, '', errors)
  if (schemaId === 'vars.v1' && errors.length === 0) {
    validateVarsSemantics(file, root, errors)
  }
  return errors
}
