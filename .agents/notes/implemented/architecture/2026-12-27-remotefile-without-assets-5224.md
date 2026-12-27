# Agent Note: Remote downloads without the asset manager live in pkg/assets/remotefile

Status: implemented

## Problem

[pkg/assets/remote](2026-12-02-assets-remote-split-2914.md) attaches its loader to an `assets.Manager`, so importing it links `pkg/assets`, and with it the scene, tilemap and particle code the Manager loads. A web client that decodes and shows its files itself wants only the manifest, the verified download and the cache, but had to pay for all of that (#5224). `pkg/hostbridge` had the same dependency for one method, `WatchGroup(*assets.Group)`, so removing the first import alone changed nothing for a game that embeds in a portal.

## Decision

- `pkg/assets/remotefile` holds the loader (`NewLoader`, `Loader`), `Options`, the manifest and its stores, the caches and the errors. It imports nothing of the module but `pkg/loaderr` and `pkg/assets/internal/remotecore`.
- `pkg/assets/internal/remotecore` holds what the loader and DLC share: the GET seam with its js/wasm `fetch` side described in [the web fetch note](2026-12-22-assets-remote-web-fetch-4637.md), retries, throttling and signature decoding.
- `pkg/assets/remote` keeps `With`, `CacheOf` and DLC, and declares every moved name as a type alias, a constant, a variable holding the same error value, or a forwarding function, so `errors.Is`, `errors.As`, type assertions and struct literals work across both packages (`alias_test.go`).
- `hostbridge.WatchGroup` takes the interface `LoadingGroup` (`Loaded`, `Total`, `Done`). A nil `*assets.Group` in it is not a nil interface, so the method checks for a nil pointer too.
- The status error `remotecore` returns names its method `Transient`, not `Retryable`: `pkg/assets` looks for `Retryable() bool` on errors and would otherwise retry loads it did not retry before.

`TestDoesNotLinkTheAssetManager` in `remotefile` and in `hostbridge` runs `GOOS=js GOARCH=wasm go list -deps` and fails when either reaches `pkg/assets` again.

## Alternatives considered

- **Leave the loader in `pkg/assets/remote` and move `With` and DLC out**: the clean import path for the small half. Rejected because every game that calls `remote.With` would have to change its import.
- **Make `pkg/assets` itself lighter**: helps every importer. Rejected here because the Manager's loaders for scenes, tilemaps and particles are its API; making them pluggable is a much larger break.
- **`WatchGroup(any)` or a second method**: keeps the `func(*assets.Group)` signature. Rejected because a second method in `hostbridge` that names `*assets.Group` keeps the dependency, and `any` loses the compile-time check.

## Consequences

- **Benefits**: a program that needs only downloads, or only the bridge, no longer links about 85 packages of the module it does not use. Existing imports of `pkg/assets/remote` compile unchanged.
- **Costs**: code that stores `bridge.WatchGroup` as a `func(*assets.Group)` no longer compiles (allowed for the experimental package, recorded in the changelog). Two public packages document the same types; new loader API goes into `remotefile` and needs an alias in `remote`.
