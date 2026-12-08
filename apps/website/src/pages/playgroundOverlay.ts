// Host-side overlay contract between the playground page and each prebuilt web example iframe.
// Before mounting the iframe, the page registers edited YAML files under a unique opaque token
// on window.__nsgoPlaygroundOverlays (and mirrors to sessionStorage so "Open in a new tab" works
// too), then loads /play/<id>/?overlay=<token>. The Go WASM reads the overlay synchronously on
// startup via pkg/assets.WebOverlay and reports status back via window.parent.postMessage.

import type { PlaygroundId } from '../content/playground'
import type { PlaygroundLoadError } from './playgroundValidate'

export const OVERLAY_PROTOCOL_VERSION = 1
export const OVERLAY_STORAGE_PREFIX = 'nsgo-playground-overlay:'
export const OVERLAY_STATUS_TYPE = 'nsgo:playground-status'
export const OVERLAY_POST_TYPE = 'nsgo:playground-overlay'

const MAX_RETAINED_TOKENS = 8

export interface PlaygroundOverlayPayload {
  version: number
  example: PlaygroundId
  files: Record<string, string>
}

export interface PlaygroundStatusMessage {
  type: typeof OVERLAY_STATUS_TYPE
  version: number
  example: PlaygroundId
  token?: string
  applied: string[]
  error?: {
    message: string
    file?: string
    line?: number
    column?: number
    field?: string
    problem?: string
    expected?: string
    fix?: string
  }
}

export interface OverlayHostWindow {
  __nsgoPlaygroundOverlays?: Record<string, PlaygroundOverlayPayload>
  sessionStorage?: Pick<Storage, 'setItem' | 'removeItem'>
}

const recentTokens: string[] = []
let tokenSeq = 0

export function makeOverlayToken(run: number): string {
  tokenSeq++
  return `ov-${run}-${tokenSeq}`
}

const FORBIDDEN_KEYS = new Set(['__proto__', 'constructor', 'prototype'])

export function registerPlaygroundOverlay(
  host: OverlayHostWindow | undefined,
  example: PlaygroundId,
  run: number,
  files: Record<string, string>,
): { token: string; payload: PlaygroundOverlayPayload } {
  const token = makeOverlayToken(run)
  const cleanFiles: Record<string, string> = Object.create(null) as Record<string, string>
  for (const [k, v] of Object.entries(files)) {
    if (FORBIDDEN_KEYS.has(k)) continue
    cleanFiles[k] = v
  }
  const payload: PlaygroundOverlayPayload = {
    version: OVERLAY_PROTOCOL_VERSION,
    example,
    files: cleanFiles,
  }

  if (host) {
    if (!host.__nsgoPlaygroundOverlays) {
      host.__nsgoPlaygroundOverlays = Object.create(null) as Record<string, PlaygroundOverlayPayload>
    }
    host.__nsgoPlaygroundOverlays[token] = payload
    try {
      host.sessionStorage?.setItem(`${OVERLAY_STORAGE_PREFIX}${token}`, JSON.stringify(payload))
    } catch {
      // Safari private browsing or full storage quota: parent memory registry still works for the iframe.
    }
    recentTokens.push(token)
    while (recentTokens.length > MAX_RETAINED_TOKENS) {
      const old = recentTokens.shift()
      if (!old) break
      delete host.__nsgoPlaygroundOverlays[old]
      try {
        host.sessionStorage?.removeItem(`${OVERLAY_STORAGE_PREFIX}${old}`)
      } catch {
        // Ignore storage cleanup errors.
      }
    }
  }
  return { token, payload }
}

export function playgroundOverlayUrl(baseBuildUrl: string, token: string | null): string {
  if (!token) return baseBuildUrl
  const sep = baseBuildUrl.includes('?') ? '&' : '?'
  return `${baseBuildUrl}${sep}overlay=${encodeURIComponent(token)}`
}

export function parsePlaygroundStatusMessage(data: unknown, expectedExample: PlaygroundId, expectedToken: string | null): PlaygroundStatusMessage | null {
  if (!data || typeof data !== 'object' || Array.isArray(data)) return null
  const msg = data as Record<string, unknown>
  if (msg.type !== OVERLAY_STATUS_TYPE || msg.version !== OVERLAY_PROTOCOL_VERSION) return null
  if (msg.example !== expectedExample) return null
  if (expectedToken && msg.token !== expectedToken) return null
  const applied = Array.isArray(msg.applied) ? msg.applied.filter((x): x is string => typeof x === 'string') : []
  let error: PlaygroundStatusMessage['error']
  if (msg.error && typeof msg.error === 'object' && !Array.isArray(msg.error)) {
    const e = msg.error as Record<string, unknown>
    if (typeof e.message === 'string') {
      error = {
        message: e.message,
        ...(typeof e.file === 'string' ? { file: e.file } : {}),
        ...(typeof e.line === 'number' && Number.isFinite(e.line) && e.line >= 0 ? { line: Math.trunc(e.line) } : {}),
        ...(typeof e.column === 'number' && Number.isFinite(e.column) && e.column >= 0 ? { column: Math.trunc(e.column) } : {}),
        ...(typeof e.field === 'string' ? { field: e.field } : {}),
        ...(typeof e.problem === 'string' ? { problem: e.problem } : {}),
        ...(typeof e.expected === 'string' ? { expected: e.expected } : {}),
        ...(typeof e.fix === 'string' ? { fix: e.fix } : {}),
      }
    }
  }
  return {
    type: OVERLAY_STATUS_TYPE,
    version: OVERLAY_PROTOCOL_VERSION,
    example: expectedExample,
    ...(typeof msg.token === 'string' ? { token: msg.token } : {}),
    applied,
    ...(error ? { error } : {}),
  }
}

export function statusErrorToLoadError(error: NonNullable<PlaygroundStatusMessage['error']>): PlaygroundLoadError {
  return {
    file: error.file || 'vars.yaml',
    line: error.line ?? 0,
    column: error.column ?? 0,
    field: error.field || '',
    problem: error.problem || error.message,
    ...(error.expected ? { expected: error.expected } : {}),
    fix: error.fix || 'fix the YAML file and press Run again',
  }
}
