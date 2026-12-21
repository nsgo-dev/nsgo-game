# Agent Note: Incremental DLC delta patching, throttling, retries, and signed remote manifests

Status: implemented

## Problem

`pkg/assets/remote` and `pkg/tooling/dlc` previously shipped Ed25519-signed DLC catalogs and loose remote manifests ([signed DLC catalog](2026-12-02-signed-dlc-catalog.md), [remote loose asset delivery](2026-11-28-assets-remote-origin-cache.md), [deterministic DLC pack builder](2026-11-29-dlc-pack-builder.md)), but four production content-delivery gaps remained:

1. `DLCManager` and `dlc.Build` only produced and downloaded full ZIP packs, forcing players to re-download entire archives for small asset updates, and `dlc.Build` ran `zip.Deflate` unconditionally on already-compressed media files.
2. Neither `DLCOptions` nor `remote.Options` bounded download bandwidth, letting background asset transfers saturate active netplay sessions.
3. `DLCManager.downloadPart` and `FetchCatalog` lacked transient retry/backoff loops for network drops and HTTP `429`/`5xx` responses.
4. `remote.Manifest` (`remote.yaml`) had no optional Ed25519 signature or monotonic `Serial` rollback protection.

## Decision

All four capabilities are implemented in pure Go stdlib inside `pkg/assets/remote`, `pkg/tooling/dlc`, and `internal/gamecli/dlc.go` while keeping `GOOS=js GOARCH=wasm` builds green and core `pkg/assets` untouched.

### Entry-level ZIP delta patching and `zip.Store` media packing

- `pkg/tooling/dlc.Build` selects `zip.Store` for pre-compressed media extensions (`.ktx2`, `.png`, `.jpg`, `.jpeg`, `.webp`, `.avif`, `.dds`, `.gif`, `.aac`, `.m4a`, `.mp3`, `.ogg`, `.opus`, `.flac`, `.mp4`, `.webm`, `.glb`, `.gz`, `.zst`, `.br`, `.zip`) and keeps `zip.Deflate` for compressible formats.
- `pkg/assets/remote/dlc_delta.go` defines `PackDelta` on `PackSpec` (`base_version`, `base_sha256`, `url`, `size`, `sha256`) and a deterministic ZIP delta container holding `delta.json` (version 1, strict JSON) plus raw compressed payloads under `entries/<name>` for added or modified files only.
- `BuildPackDelta` compares base and target ZIP entries by full header metadata and raw compressed stream bytes (`OpenRaw`), emitting `"copy"` ops for unchanged entries and `"put"` ops (copied via `CreateRaw`) for changed or added entries. `ApplyPackDelta` verifies the base pack's SHA-256 first, reconstructs the target ZIP via `zip.Writer.Copy` and `CreateRaw` (preserving exact local headers, data descriptors, and raw compressed streams across Go versions without recompressing), enforces `PackLimits`, and verifies the reconstructed archive's exact size and SHA-256.
- `Catalog.CanonicalBytes()` includes sorted `Deltas` on every pack entry (omitted when empty, keeping existing unsigned-delta catalog signatures identical).
- `DLCManager.Fetch` checks for a locally cached base pack matching a `PackDelta` (`BaseVersion` and verified `BaseSHA256`) whenever no partial full-pack download is in progress, downloads only the smaller `.delta.zip` patch (with Range resume, throttling, and retries), reconstructs into the target `.part` staging entry, and runs the full `verifyPack` (size, SHA-256, Ed25519 signature, ZIP limits) before atomic commit. Any missing/corrupt base or failed/corrupt delta cleans up staging state and falls back cleanly to full-pack download; context cancellation is never swallowed into a fallback. `DLCManager.Updates` reports the matching `Delta` and remaining delta bytes.
- `dlc.BuildDelta` (exposed via `go tool game dlc diff`) builds a delta archive, self-verifies byte-for-byte reconstruction against the target pack, attaches `PackDelta` to matching packs in `catalog.json` and `manifest.json`, increments/signs `catalog.json`, and `dlc.Verify` checks referenced delta archives alongside full packs.

### Bandwidth throttling and transient retries

- `pkg/assets/remote/throttle.go` provides a shared mutex-protected token bucket (`rateLimiter`) configured by `BytesPerSecond` on both `DLCOptions` and `remote.Options`. Burst is capped at `clamp(rate/10, 1, 16 KiB)` and each read slice is bounded to burst size so low caps pace smoothly and react promptly to context cancellation.
- `DLCManager.downloadToPart` and `FetchCatalog` retry transient transport errors, mid-stream disconnects, and HTTP `429`/`5xx` up to `DLCOptions.Retries` times with capped exponential backoff (`RetryBackoff`, defaulting to `DefaultRetryBackoff`, honoring `Retry-After`). Mid-stream disconnects preserve `.part` bytes and automatically resume via `Range: bytes=<offset>-` on the next attempt. Integrity mismatches (`ErrHashMismatch`, `ErrSizeMismatch`, `ErrPackTooLarge`, `ErrInvalidSignature`) and non-429 `4xx` responses are never retried.

### Signed `remote.yaml` manifests and rollback protection

- `remote.Manifest` gains optional `serial` (`uint64`) and `signature` (`string`) YAML fields (`omitempty`, preserving existing `remote.yaml` round-trips).
- `Manifest.CanonicalBytes()` encodes deterministic compact JSON covering `version`, `serial`, `base`, and `files` sorted by `uri`. `SignManifest` and `VerifyManifest` sign and verify those canonical bytes with Ed25519.
- `ManifestStore` (`CoreManifestStore`, `MemoryManifestStore`, `FileManifestStore`) and `AcceptManifest` enforce monotonic `Serial` rollback protection (refusing lower serials, serial `0` when a store is enabled, and equivocating manifests at the same serial with `ErrManifestRollback`). `remote.Options` exposes `PublicKey`, `MinSerial`, `ManifestStore`, `Storage`, and `ManifestKey`, enforcing checks in `newRemoteLoader` and surfacing failures through `InitErr()`.

## Alternatives considered

- **Binary byte-level diff (bsdiff/VCDIFF) over entire ZIP archives**: Rejected because arbitrary byte diffs require a custom binary patch format (conflicting with the repository's plain-text/standard-archive rules), inflate memory usage when patching large archives on mobile/WASM, and break down when deflated streams shift. Raw-entry ZIP delta patching achieves byte-identical reconstruction with zero recompression and minimal memory overhead using Go's standard `archive/zip`.
- **Single `Delta *PackDelta` field on `PackSpec` to keep `PackSpec` comparable**: Rejected because live-service DLC catalogs commonly serve patches from multiple recent base versions (`1.0.0 -> 1.2.0` and `1.1.0 -> 1.2.0`). `pkg/assets/remote` is experimental, so making `PackSpec` hold `Deltas []PackDelta` is documented under `### Changed` in the changelog fragment.
- **Require Ed25519 signatures unconditionally on `remote.yaml`**: Rejected to preserve backward compatibility for existing unsigned `remote.yaml` workflows (`game assets` and `testdata/remote.yaml`); signature and rollback checks activate cleanly when `PublicKey`, `MinSerial`, or `ManifestStore`/`Storage` are configured.

## Consequences

- **Benefits**: Single-file updates inside large DLC packs download only the changed entries and reconstruct byte-identical verified archives; pre-compressed media assets pack faster without deflate overhead; background downloads respect player bandwidth caps and survive transient HTTP `429`/`5xx` and mid-stream drops; `remote.yaml` gains optional cryptographic authenticity and rollback resistance matching DLC catalogs.
- **Costs**: Adding `Deltas []PackDelta` makes `PackSpec` non-comparable (`reflect.DeepEqual` or field comparisons must be used instead of `==`). Entry-level delta patching still transfers the full updated file when a single large file changes internally rather than sub-file binary chunks.
