# Agent Note: Headless gameplay packages decoupled from NSGo (`world3d`, `physics3d`, `quality`, `stats`, `inventory`, `ability`, `flashcolor`)

Status: implemented

## Problem

Dedicated servers and headless simulations that imported gameplay and 3D packages (`pkg/world3d`, `pkg/physics3d`, `pkg/quality`, `pkg/stats`, `pkg/inventory`, `pkg/ability`, `internal/flashcolor`) transitively linked `github.com/nsgo-dev/nsgo/core`, `nsgo/gpu`, and `nsgo/audio` (issue #3932):

- `pkg/world3d` imported `pkg/quality` (which imported `nsgo/core` and `nsgo/gpu` for `DeviceFromEnv`/`DeviceFromView`, `ScaleSize`, and `core.ImageSampling`), `pkg/physics3d` (which imported `nsgo/core` for debug draw and `Project`), and `pkg/tilemap` (only in `tilemap_stream.go`, pulling `pkg/sprite` and `nsgo/core`).
- `pkg/stats`, `pkg/inventory`, and `pkg/ability` imported `pkg/save` solely for `save.Part` and `save.StagedFuncPart`, pulling `nsgo/core` and `pkg/sound` (`nsgo/audio`) into every server binary using them.
- `internal/flashcolor` imported `nsgo/core` only for `core.Color` (an RGBA8888 `uint32`).

Meanwhile, `pkg/save`, `pkg/math2d`, `pkg/physics`, and `pkg/tilemap` are marked `Stable` in `docs/public/en/stability.md` and CI's `apidiffcheck` rejects incompatible removals on stable packages unless every removed symbol carried a `Deprecated:` notice in the previous release tag.

## Decision

Decouple every experimental gameplay/3D package and internal helper without breaking any stable package's exported API:

- **`pkg/quality` → `pkg/quality/qualityview`**: `pkg/quality` defines plain `OS`, `OSVersion`, `GPUCapabilities`, and `Sampling` types (reusing its existing `Idiom`) with zero NSGo imports. `pkg/quality/qualityview` holds `DeviceFromEnv`, `DeviceFromView`, `ScaleSize`, `ImageSampling`, and `CanvasSampling`.
- **`pkg/physics3d` → `pkg/physics3d/physics3ddebug`**: `pkg/physics3d` keeps all 3D collision, rigid/soft-body simulation, `Mat4`, and pure geometry edge builders (`BoxEdges`, `SphereEdges`, `CapsuleEdges`, `ConvexHullEdges`, `CylinderEdges`). `pkg/physics3d/physics3ddebug` holds `DebugStyle`, `DefaultDebugStyle`, `Project`, and all `Draw*` functions (plus `-tags release` no-op stubs).
- **`pkg/world3d` → `pkg/world3d/tilemapstream`**: `TilemapStreamer`, `TilemapStreamerConfig`, and `NewTilemapStreamer` move to `tilemapstream.Streamer`, `Config`, and `New`, removing `pkg/world3d`'s dependency on `pkg/tilemap`. Together with NSGo-free `pkg/quality` and `pkg/physics3d`, `pkg/world3d` becomes NSGo-free.
- **`pkg/save/savepart` for `pkg/stats`, `pkg/inventory`, `pkg/ability`**: `pkg/save/savepart` provides NSGo-free `Part`, `StagedPart`, `Resetter`, `FuncPart`, and `StagedFuncPart` whose interface method sets match `pkg/save`'s verbatim. Because Go interfaces are structural, `SavePart()` returning `savepart.Part` continues to register directly on `save.Game` and satisfy `save.StagedPart`/`save.Resetter` assertions with no caller changes.
- **`internal/flashcolor`**: generic `DesaturateRed` constrained to `~uint32` drops `nsgo/core` while accepting `core.Color` or raw `uint32` RGBA8888 directly at every existing call site.
- **CI guardrail**: `internal/repocheck/headless_deps_test.go` (`TestHeadlessPackagesDoNotDependOnNSGo`) now guards `./internal/flashcolor`, `./pkg/ability`, `./pkg/inventory`, `./pkg/physics3d`, `./pkg/quality`, `./pkg/save/savepart`, `./pkg/stats`, and `./pkg/world3d`.

## Alternatives considered

- **Remove `core.Storage`, `core.Env`, `sound.Mixer`, `core.Point`, and debug draw directly from Stable `pkg/save`, `pkg/math2d`, `pkg/physics`, and `pkg/tilemap`** — Rejected because all four packages are `Stable` in `docs/public/en/stability.md` and none of those symbols were deprecated in `v0.5.4`; `tools/apidiffcheck` fails CI on un-deprecated stable breaks. Keeping stable signatures intact and providing NSGo-free peers (`pkg/save/savepart`, `pkg/spatial/index`, `pkg/physics3d`, `pkg/world3d`) satisfies both API stability and dedicated-server isolation.
- **Hide NSGo conversions behind a build tag** — Rejected because `go list -deps` and `apidiffcheck` run with default build tags; build-tagged removals either still link NSGo by default or break default-tag `apidiffcheck`.

## Consequences

- **Benefits**: `go list -deps` for `pkg/stats`, `pkg/inventory`, `pkg/ability`, `pkg/save/savepart`, `pkg/quality`, `pkg/physics3d`, `pkg/world3d`, and `internal/flashcolor` lists zero `github.com/nsgo-dev/nsgo/...` packages, enforced permanently by `TestHeadlessPackagesDoNotDependOnNSGo`.
- **Costs and known limits**: Experimental callers of `quality.DeviceFromEnv`/`DeviceFromView`/`ScaleSize`, `physics3d.Draw*`/`DebugStyle`/`Project`, and `world3d.TilemapStreamer` must import the companion subpackages (`qualityview`, `physics3ddebug`, `tilemapstream`). Stable packages `pkg/save`, `pkg/math2d`, `pkg/physics`, and `pkg/tilemap` remain coupled to NSGo until a future deprecation cycle or dedicated core-free successor packages.

## Verification

`go list -deps` for all eight newly guarded packages reports zero `github.com/nsgo-dev/nsgo` imports; `go tool nsgo test ./internal/repocheck` passes `TestHeadlessPackagesDoNotDependOnNSGo`, `TestStabilityTable`, `TestPackageCatalogsComplete`, and skill/docs checks; `go tool nsgo test` passes across all modified packages, templates, and examples; `go tool nsgo check`, `go run ./tools/changelog check`, and agent note verification pass cleanly.
