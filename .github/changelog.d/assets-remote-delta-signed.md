### Added

- `pkg/assets/remote`, `pkg/tooling/dlc`: add incremental entry-level DLC delta patching (`PackDelta`, `BuildPackDelta`, `ApplyPackDelta`, `InspectPackDelta`, `dlc.BuildDelta`, `game dlc diff`) with automatic local-base reconstruction and full-pack fallback (#4418).
- `pkg/assets/remote`: add shared `BytesPerSecond` token-bucket download throttling and exponential transient HTTP retry/backoff (`429`/`5xx`/network errors, honoring `Retry-After`) across `DLCOptions` and `remote.Options` (#4418).
- `pkg/assets/remote`: add optional Ed25519 signature (`SignManifest`, `VerifyManifest`) and monotonic `Serial` rollback protection (`ManifestStore`, `AcceptManifest`, `ErrManifestRollback`) for `remote.yaml` manifests (#4418).

### Changed

- `pkg/assets/remote`: add `Deltas` to `PackSpec` (making `PackSpec` non-comparable) and cover delta metadata in `Catalog.CanonicalBytes()` (#4418).
- `pkg/tooling/dlc`: store pre-compressed media extensions (`.ktx2`, `.png`, `.aac`, `.mp3`, `.glb`, and related media formats) with `zip.Store` instead of `zip.Deflate` in `Build` (#4418).
