# Agent Note: Preserve Playground YAML overlays across new tabs

Status: implemented

## Problem

Opening a Playground web build in a new tab with `<a target="_blank" rel="noopener">` lost applied YAML edits (#3955). `assets.WebOverlay` only checked `window.__nsgoPlaygroundOverlay`, `window.parent.__nsgoPlaygroundOverlays[token]`, and `sessionStorage`. Modern browsers isolate `sessionStorage` per top-level browsing context and clear `window.opener` for `rel="noopener"` tabs, leaving the new tab with an empty overlay and `applied: []`. Opening a run URL in a fresh browser profile had no storage entry either.

## Decision

Extend `pkg/assets`'s web overlay resolution (`resolveWebOverlay` in `pkg/assets/overlay.go`, wired in `pkg/assets/overlay_js.go`) to check cross-tab sources in strict precedence order:

1. `window.__nsgoPlaygroundOverlay` (direct injection, fails closed if invalid).
2. For a valid `?overlay=<token>`: `window.parent.__nsgoPlaygroundOverlays[token]`, `window.opener.__nsgoPlaygroundOverlays[token]` (when same-origin and not closed), `sessionStorage`, and `localStorage` under `nsgo-playground-overlay:<token>`. A non-empty token entry (including an explicit empty `files: {}` map) stops resolution without falling through.
3. Self-contained `#edit=v1.<base64url>` URL fragment carrying raw-deflated `{ "v": 1, "f": { ... } }` JSON (matching the Playground share-link codec) with strict caps (32 KiB hash, 24 KiB compressed, bounded 128 KiB inflation via `io.LimitReader`, UTF-8 check, optional `example` match, and `NewOverlayFS` path and size validation).

Update both `docs/public/en/playground.md` and `docs/public/zh/playground.md` to document `window.opener`, `localStorage`, and the `#edit=v1.<payload>` fragment contract.

## Alternatives considered

- **Rely solely on `window.opener` by dropping `rel="noopener"` on host links**: Leaves standalone or `noopener` links broken and weakens tab isolation. Supporting `localStorage` alongside `window.opener` keeps `rel="noopener"` safe while still covering private browsing via `opener` when storage is blocked.
- **Accept raw uncompressed JSON in the URL query string**: Sends user edits to web servers in access logs and hits URL query limits quickly. Using the `#edit=v1.` fragment keeps edits client-side and reuses the existing share-link codec.

## Consequences

- `WebOverlay` preserves its public signature while supporting same-origin `rel="noopener"` tabs (`localStorage`), opener-linked tabs (`window.opener`), and self-contained `#edit=v1.` URLs in fresh profiles.
- Pure-Go `resolveWebOverlay` and `parseWebOverlayHash` unit tests in `pkg/assets/overlay_internal_test.go` cover precedence, new-tab fallback paths, explicit empty overlays, malformed encodings, and deflate bombs without requiring a browser runtime.
- Any hosted Playground page that previously wrote only to `sessionStorage` should also mirror overlays to `localStorage` or append `#edit=v1.<payload>` on its new-tab link to take advantage of the expanded contract.
