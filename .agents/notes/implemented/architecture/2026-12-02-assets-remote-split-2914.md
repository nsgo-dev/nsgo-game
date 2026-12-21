# Agent Note: Decouple pkg/assets from net/http and crypto/tls via pkg/assets/remote

Status: implemented

## Problem

Importing `github.com/nsgo-dev/game/pkg/assets` forced every game — even games that only load bundled or local resources — to link `net/http`, `crypto/tls`, and the HTTP/2 stack into desktop, mobile, and WebAssembly binaries. Three separate dependency chains caused this:

1. `pkg/assets` directly imported `net/http`, `net`, `crypto/ed25519`, `crypto/sha256`, and `archive/zip` in `remote.go`, `retry.go`, `dlc.go`, and `dlc_catalog.go`.
2. `pkg/assets` imported `pkg/tooling/gamedebug` for `*gamedebug.MemoryTracker` (in both debug and release builds), and `pkg/tooling/gamedebug` imported `pkg/online/netplay`, pulling `net/http` and `crypto/tls` into native builds.
3. `pkg/assets/scene.go` imported `pkg/resource` and `pkg/sceneformat`, which imported `pkg/gameui`, whose `consent.go` imported `pkg/online/liveops`, pulling `net/http` and `crypto/tls` into every build (including release WebAssembly builds where `net/http.init` and `crypto/tls.init` cannot be dead-code eliminated).

Because Go runs `init()` of every transitively imported package, moving only the direct `net/http` callers out of `pkg/assets` was insufficient to keep `net/http` and `crypto/tls` out of shipped games.

## Decision

Core `pkg/assets` must never transitively import `net/http`, `crypto/tls`, or `net` on native or `js/wasm` targets. Three focused seams enforce this boundary:

### 1. Move remote loose assets and DLC into `pkg/assets/remote`

- All loose remote origin loading (`remote.go`, `remote_manifest.go`, `remote_cache.go`) and downloadable ZIP pack / signed catalog delivery (`dlc.go`, `dlc_catalog.go`, `packfs.go`, `dlc_open_*.go`) live in `github.com/nsgo-dev/game/pkg/assets/remote` (updating the package locations originally introduced in [Remote loose asset delivery](../feature/2026-11-28-assets-remote-origin-cache.md) and [Signed DLC catalog](../feature/2026-12-02-signed-dlc-catalog.md)).
- Loose-asset identifiers drop the redundant `Remote` prefix once inside `pkg/assets/remote` (`remote.With`, `remote.Options`, `remote.Manifest`, `remote.Entry`, `remote.ParseManifest`, `remote.EncodeManifest`, `remote.Cache`, `remote.DirCache`, `remote.MemoryCache`, `remote.CacheOf`, `remote.URL`), matching the identifier-prefix rule in [Repository layout](2026-11-27-repository-layout-2.md). DLC identifiers keep their names (`DLCManager`, `DLCOptions`, `PackSpec`, `Catalog`, `PackCache`, `CatalogStore`).
- Core `pkg/assets` exposes the minimal `RemoteLoader` interface (`WithRemoteLoader`, `Manager.RemoteLoader`), lifetime hooks (`Manager.Context`, `Manager.Post`), and owned mount lifecycle (`Group.MountFS`, which closes an `io.Closer` file system on `Reset`, `SetFS` with a different FS, a later `MountFS`, or manager disposal, matching the previous `Group.pack` behavior).
- `pkg/assets/retry.go` classifies HTTP status codes (`404`/`410`, `429`/`5xx`), non-retryable integrity errors (`ErrHashMismatch`, `ErrSizeMismatch`), and `net.Error` values through structural interfaces (`HTTPStatus() int`, `Retryable() bool`, and `netError`) rather than importing `net` or `net/http`.

### 2. Decouple `pkg/assets` from `pkg/tooling/gamedebug`

- `pkg/assets` declares an `assets.MemoryTracker` interface (`TrackAsset`, `ReleaseGroup`, `CheckBudget`, `CheckAllBudgets`, `TotalBudget`, `TotalBytes`), following the `sprite.MemoryReporter` pattern.
- `*gamedebug.MemoryTracker` implements `TrackAsset` in both debug (`memory.go`) and release (`memory_release.go`) builds, so `assets.WithMemoryTracker(mem)` remains source-compatible for all callers without `pkg/assets` importing `pkg/tooling/gamedebug`.

### 3. Extract network-free `pkg/online/liveops/consent`

- Per-purpose player privacy consent (`Consent`, `Purpose`, `Regime`, `ConsentChoice`, `ConsentRecord`, `PurposeSpec`, `ConsentStorage`, `ConsentOptions`) lives in `github.com/nsgo-dev/game/pkg/online/liveops/consent`, mirroring `pkg/online/liveops/crashreport`.
- `pkg/online/liveops/consent.go` re-exports every type via Go type aliases (`type Consent = consent.Consent`, etc.) and forwards constructors, preserving 100% API compatibility for both `pkg/online/liveops` and `pkg/gameui`.
- `pkg/gameui/gamewidget/consent.go` imports `pkg/online/liveops/consent` instead of `pkg/online/liveops`, breaking the `assets -> resource/sceneformat -> gameui -> liveops -> net/http` chain on both native and `js/wasm`.

### 4. CI import gate

- Both `pkg/assets/imports_test.go` (`TestCoreDoesNotImportNetHTTPOrTLS`) and `internal/repocheck/headless_deps_test.go` (`TestAssetsDoesNotImportNetHTTP`) run `go list -deps` on `./pkg/assets` for both native and `GOOS=js GOARCH=wasm` (clearing `GOFLAGS=` on the subprocess so `-race` runs do not fail wasm listing) and fail CI if `net/http`, `crypto/tls`, or `net` re-enters the dependency graph.

## Alternatives considered

1. **Move only `remote.go` and `dlc*.go` without fixing the `gamedebug` and `gameui -> liveops` transitive paths**: Rejected because `go list -deps ./pkg/assets` and release WebAssembly builds (such as `examples/caverun`) still linked `net/http.init` and `crypto/tls.init` through `resource -> gameui -> liveops` and `gamedebug -> netplay`, saving only ~328 KiB instead of removing the ~1.6 MiB HTTP/TLS stack.
2. **Use `init()` self-registration in `pkg/assets/remote` (like `image/png`)**: Rejected because `remote.With(remote.Options{...})` and `remote.NewDLCManager(...)` already need explicit configuration arguments from callers, so an explicit `assets.Option` / `RemoteLoader` hook avoids hidden global mutable state while keeping zero-import overhead for games that do not use remote assets.
3. **Keep `Remote*` prefixes on every moved symbol in `pkg/assets/remote`**: Rejected because `remote.WithRemote(remote.RemoteOptions{...})` and `remote.ParseRemoteManifest` stutter against the package name and contravene the repository's identifier-prefix convention for subpackages.

## Consequences

- **Benefits**: `go list -deps ./pkg/assets` has zero `net/http`, `crypto/tls`, and `net` dependencies on both native and `js/wasm`. Release WebAssembly builds of `examples/caverun` drop `net/http` and `crypto/tls` completely, shrinking from 30,427,226 bytes raw (7,313,204 bytes gzip) to 28,769,886 bytes raw (6,942,404 bytes gzip) — a reduction of 1,657,340 bytes raw (-5.45%) and 370,800 bytes gzip (-5.07%). Remote assets, retries, and signed DLC continue working identically once `pkg/assets/remote` is imported. On js/wasm, `pkg/assets/remote` itself no longer imports `net/http` either: [Web builds of pkg/assets/remote download through fetch](2026-12-22-assets-remote-web-fetch-4637.md).
- **Costs**: Callers of remote loose assets and DLC update their imports from `pkg/assets` to `pkg/assets/remote` and drop the redundant `Remote` prefix on loose-asset identifiers (recorded under `### Changed` in `changelog.d/2914-assets-remote-subpackage.md`, allowed for experimental packages by `apidiffcheck`). Format documentation IDs move from `assets` / `assets#catalog` / `assets#remote` / `assets#remote-cache` to `assets/remote` / `assets/remote#catalog` / `assets/remote#manifest` / `assets/remote#cache`.
- **Verification**: `go tool nsgo check` (native and `-target web`), `GOFLAGS=-race go tool nsgo test` across `pkg/assets`, `pkg/assets/remote`, `pkg/online/liveops/consent`, `pkg/online/liveops`, `pkg/gameui`, `pkg/tooling/gamedebug`, `pkg/tooling/assetbuild`, `pkg/tooling/assets`, `pkg/tooling/dlc`, and `internal/gamecli`, `staticcheck`, `go tool nsgo test ./internal/repocheck`, `go -C tools run ./changelog check`, `go -C tools run ./apidiffcheck`, and `bun run verify-notes`.
