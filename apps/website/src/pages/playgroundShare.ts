// Compressed URL fragment codec for sharing edited playground YAML files.
// Everything stays in the URL hash (#...); nothing is sent to a server.
// Backwards-compatible with plain file-selection fragments like "#game.go".

import { MAX_YAML_BYTES } from './playgroundValidate'

export const MAX_SHARE_HASH_CHARS = 32_768
export const MAX_COMPRESSED_BYTES = 24_576
export const MAX_DECOMPRESSED_BYTES = 131_072

const SHARE_VERSION = 1
const EDIT_PREFIX = 'v1.'
const BASE64URL_RE = /^[A-Za-z0-9_-]+$/
const FORBIDDEN_KEYS = new Set(['__proto__', 'constructor', 'prototype'])

function setSafeOwnProperty(target: Record<string, string>, key: string, value: string): void {
  Object.defineProperty(target, key, { value, writable: true, enumerable: true, configurable: true })
}

export type PlaygroundShareDecodeResult =
  | { ok: true; file?: string; edits: Record<string, string> }
  | { ok: false; file?: string; edits: Record<string, string>; error: 'too-large' | 'invalid' }

function bytesToBase64Url(bytes: Uint8Array): string {
  let binary = ''
  for (let i = 0; i < bytes.length; i++) binary += String.fromCharCode(bytes[i]!)
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '')
}

function base64UrlToBytes(input: string): Uint8Array | null {
  if (!input || !BASE64URL_RE.test(input)) return null
  const padded = input.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (input.length % 4)) % 4)
  try {
    const binary = atob(padded)
    const out = new Uint8Array(binary.length)
    for (let i = 0; i < binary.length; i++) out[i] = binary.charCodeAt(i)
    return out
  } catch {
    return null
  }
}

async function deflateRaw(input: Uint8Array): Promise<Uint8Array> {
  if (typeof CompressionStream !== 'function') {
    throw new Error('CompressionStream is not available')
  }
  const stream = new CompressionStream('deflate-raw')
  const writer = stream.writable.getWriter()
  const writePromise = writer.write(new Uint8Array(input)).then(() => writer.close())
  const reader = stream.readable.getReader()
  const chunks: Uint8Array[] = []
  let total = 0
  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    if (value) {
      chunks.push(value)
      total += value.byteLength
    }
  }
  await writePromise
  const out = new Uint8Array(total)
  let offset = 0
  for (const chunk of chunks) {
    out.set(chunk, offset)
    offset += chunk.byteLength
  }
  return out
}

// inflateRawBounded decompresses raw deflate while strictly capping decompressed output
// so crafted deflate bombs cannot allocate unbounded memory.
async function inflateRawBounded(input: Uint8Array, maxBytes: number): Promise<Uint8Array | null> {
  if (input.byteLength === 0 || input.byteLength > MAX_COMPRESSED_BYTES) return null
  if (typeof DecompressionStream !== 'function') return null
  const stream = new DecompressionStream('deflate-raw')
  const writer = stream.writable.getWriter()
  const reader = stream.readable.getReader()

  // Feed input without letting unhandled rejection crash if reader cancels early.
  const writePromise = writer
    .write(new Uint8Array(input))
    .then(() => writer.close())
    .catch(() => {})

  const chunks: Uint8Array[] = []
  let total = 0
  try {
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      if (!value) continue
      total += value.byteLength
      if (total > maxBytes) {
        await reader.cancel().catch(() => {})
        await writer.abort().catch(() => {})
        return null
      }
      chunks.push(value)
    }
    await writePromise
  } catch {
    return null
  }

  const out = new Uint8Array(total)
  let offset = 0
  for (const chunk of chunks) {
    out.set(chunk, offset)
    offset += chunk.byteLength
  }
  return out
}

export function diffEditableFiles(defaults: Record<string, string>, current: Record<string, string>): Record<string, string> {
  const diff: Record<string, string> = {}
  const keys = Object.keys(defaults).sort()
  for (const name of keys) {
    if (FORBIDDEN_KEYS.has(name) || !Object.hasOwn(current, name)) continue
    const val = current[name]!
    if (val !== defaults[name]) setSafeOwnProperty(diff, name, val)
  }
  return diff
}

export async function encodePlaygroundShareHash(file: string | undefined, edits: Record<string, string>): Promise<string> {
  const keys = Object.keys(edits).filter((k) => !FORBIDDEN_KEYS.has(k)).sort()
  if (keys.length === 0) {
    return file ? `#${encodeURIComponent(file)}` : ''
  }
  const canonical: Record<string, string> = Object.create(null) as Record<string, string>
  for (const k of keys) canonical[k] = edits[k]!
  const payload = JSON.stringify({ v: SHARE_VERSION, f: canonical })
  const compressed = await deflateRaw(new TextEncoder().encode(payload))
  const token = `${EDIT_PREFIX}${bytesToBase64Url(compressed)}`
  const params = new URLSearchParams()
  if (file) params.set('file', file)
  params.set('edit', token)
  const hash = `#${params.toString()}`
  if (hash.length > MAX_SHARE_HASH_CHARS) {
    throw new Error('edited files are too large to encode in a share link')
  }
  return hash
}

export async function buildPlaygroundShareURL(pageURL: string, file: string | undefined, edits: Record<string, string>): Promise<string> {
  const url = new URL(pageURL)
  const hash = await encodePlaygroundShareHash(file, edits)
  url.hash = hash.startsWith('#') ? hash.slice(1) : hash
  return url.toString()
}

function safeDecodeURIComponent(raw: string): string {
  try {
    return decodeURIComponent(raw)
  } catch {
    return raw
  }
}

export async function decodePlaygroundShareHash(hash: string, allowedEditableFiles: ReadonlySet<string>): Promise<PlaygroundShareDecodeResult> {
  if (!hash || hash === '#') return { ok: true, edits: {} }
  if (hash.length > MAX_SHARE_HASH_CHARS) {
    return { ok: false, edits: {}, error: 'too-large' }
  }
  const raw = hash.startsWith('#') ? hash.slice(1) : hash
  // Backwards-compatible legacy format: "#game.go" or "#vars.yaml" (no "edit=" or "file=" key-value pairs).
  if (!raw.includes('=')) {
    const file = safeDecodeURIComponent(raw)
    return { ok: true, ...(file ? { file } : {}), edits: {} }
  }

  const params = new URLSearchParams(raw)
  const fileParam = params.get('file') ?? undefined
  const editParam = params.get('edit')
  if (!editParam) {
    return { ok: true, ...(fileParam ? { file: fileParam } : {}), edits: {} }
  }

  if (!editParam.startsWith(EDIT_PREFIX)) {
    return { ok: false, ...(fileParam ? { file: fileParam } : {}), edits: {}, error: 'invalid' }
  }
  const encoded = editParam.slice(EDIT_PREFIX.length)
  const compressed = base64UrlToBytes(encoded)
  if (!compressed || compressed.byteLength > MAX_COMPRESSED_BYTES) {
    return { ok: false, ...(fileParam ? { file: fileParam } : {}), edits: {}, error: compressed ? 'too-large' : 'invalid' }
  }

  const inflated = await inflateRawBounded(compressed, MAX_DECOMPRESSED_BYTES)
  if (!inflated) {
    return { ok: false, ...(fileParam ? { file: fileParam } : {}), edits: {}, error: 'invalid' }
  }

  let parsed: unknown
  try {
    parsed = JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(inflated))
  } catch {
    return { ok: false, ...(fileParam ? { file: fileParam } : {}), edits: {}, error: 'invalid' }
  }

  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return { ok: false, ...(fileParam ? { file: fileParam } : {}), edits: {}, error: 'invalid' }
  }
  const obj = parsed as Record<string, unknown>
  if (obj.v !== SHARE_VERSION || !obj.f || typeof obj.f !== 'object' || Array.isArray(obj.f)) {
    return { ok: false, ...(fileParam ? { file: fileParam } : {}), edits: {}, error: 'invalid' }
  }

  const edits: Record<string, string> = Object.create(null) as Record<string, string>
  const encoder = new TextEncoder()
  for (const [name, content] of Object.entries(obj.f as Record<string, unknown>)) {
    if (FORBIDDEN_KEYS.has(name) || !allowedEditableFiles.has(name)) {
      return { ok: false, ...(fileParam ? { file: fileParam } : {}), edits: {}, error: 'invalid' }
    }
    if (typeof content !== 'string' || encoder.encode(content).byteLength > MAX_YAML_BYTES) {
      return { ok: false, ...(fileParam ? { file: fileParam } : {}), edits: {}, error: 'invalid' }
    }
    edits[name] = content
  }

  // Copy into a normal plain object with safe own keys.
  const plainEdits: Record<string, string> = {}
  for (const key of Object.keys(edits)) setSafeOwnProperty(plainEdits, key, edits[key]!)
  return { ok: true, ...(fileParam ? { file: fileParam } : {}), edits: plainEdits }
}
