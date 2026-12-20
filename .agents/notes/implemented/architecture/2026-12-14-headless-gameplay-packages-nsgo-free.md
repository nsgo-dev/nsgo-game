# Agent Note: Headless gameplay packages decoupled from NSGo (`world3d`, `physics3d`, `qualitylevel`, `stats`, `inventory`, `ability`, `flashcolor`)

Status: implemented

## Problem

Dedicated servers and headless simulations that imported gameplay and 3D packages (`pkg/world3d`, `pkg/physics3d`, `pkg/stats`, `pkg/inventory`, `pkg/ability`, `internal/flashcolor`) transitively linked `github.com/nsgo-dev/nsgo/core`, `nsgo/gpu`, and `nsgo/audio` (issue #3932):

- `pkg/world3d` imported `pkg/quality` solely for `quality.Level` (`Low`, `Medium`, `High`), pulling in `nsgo/core` and `nsgo/gpu` via `DeviceFromEnv`/`DeviceFromView`, `ScaleSize`, and `core.ImageSampling`, plus `pkg/physics3d` (which imported `nsgo/core` for debug draw and `Project`) and `pkg/tilemap` (only in `tilemap_stream.go`, pulling `pkg/sprite` and `nsgo/core`).
- `pkg/stats`, `pkg/inventory`, and `pkg/ability` imported `pkg/save` solely for `save.Part` and `save.StagedFuncPart`, pulling `nsgo/core` and `pkg/sound` (`nsgo/audio`) into every server binary using them.
- `internal/flashcolor` imported `nsgo/core` only for `core.Color` (an RGBA8888 `uint32`).

Meanwhile, `pkg/save`, `pkg/math2d`, `pkg/physics`, and `pkg/tilemap` are marked `Stable` in `docs/public/en/stability.md` and CI's `apidiffcheck` rejects incompatible removals on stable packages unless every removed symbol carried a `Deprecated:` notice in the previous release tag. In addition, all 18 2D project templates under `template/` pin the released `github.com/nsgo-dev/game` version (`v0.5.4`) in `go.mod.tmpl` and CI builds every template both against the workspace (`go.work`) and against its pinned module (`GOWORK=off`).

## Decision

Decouple every experimental gameplay/3D package and internal helper without breaking any stable package's exported API or breaking pinned-module template builds:

- **`pkg/quality/qualitylevel` (re-exported by `pkg/quality`)**: Following the `gameui`/`gamewidget` split pattern, `pkg/quality/qualitylevel` holds the NSGo-free `Level` tier enum (`Low`, `Medium`, `High`, `Levels`, `ParseLevel`, `SettingAuto`, `NormalizeSetting`). `pkg/quality` re-exports `Level` as a type alias (`type Level = qualitylevel.Level`) and forwards its constants and helpers, keeping `DeviceFromEnv`, `DeviceFromView`, `ScaleSize`, `CanvasSampling`, and `OnCanvasChange` intact so all 18 templates compile unchanged against both the workspace and their pinned `v0.5.4` module. `pkg/world3d` imports `pkg/quality/qualitylevel`, so callers passing `quality.Low` or `quality.Level` need zero changes.
- **`pkg/physics3d` → `pkg/physics3d/physics3ddebug`**: `pkg/physics3d` keeps all 3D collision, rigid/soft-body simulation, and pure geometry edge builders (`BoxEdges`, `SphereEdges`, `CapsuleEdges`, `ConvexHullEdges`, `CylinderEdges`). `pkg/physics3d/physics3ddebug` holds `DebugStyle`, `DefaultDebugStyle`, `Project`, and all `Draw*` functions (plus `-tags release` no-op stubs), which take `math3d.Mat4` view-projections since `physics3d.Mat4` was removed (#4190).
- **`pkg/world3d` → `pkg/world3d/tilemapstream`**: `TilemapStreamer`, `TilemapStreamerConfig`, and `NewTilemapStreamer` move to `tilemapstream.Streamer`, `Config`, and `New`, removing `pkg/world3d`'s dependency on `pkg/tilemap`. Together with `pkg/quality/qualitylevel` and NSGo-free `pkg/physics3d`, `pkg/world3d` becomes NSGo-free.
- **`pkg/save/savepart` for `pkg/stats`, `pkg/inventory`, `pkg/ability`**: `pkg/save/savepart` provides NSGo-free `Part`, `StagedPart`, `Resetter`, `FuncPart`, and `StagedFuncPart` whose interface method sets match `pkg/save`'s verbatim. Because Go interfaces are structural, `SavePart()` returning `savepart.Part` continues to register directly on `save.Game` and satisfy `save.StagedPart`/`save.Resetter` assertions with no caller changes.
- **`internal/flashcolor`**: generic `DesaturateRed` constrained to `~uint32` drops `nsgo/core` while accepting `core.Color` or raw `uint32` RGBA8888 directly at every existing call site.
- **CI guardrail**: `internal/repocheck/headless_deps_test.go` (`TestHeadlessPackagesDoNotDependOnNSGo`) now guards `./internal/flashcolor`, `./pkg/ability`, `./pkg/inventory`, `./pkg/physics3d`, `./pkg/quality/qualitylevel`, `./pkg/save/savepart`, `./pkg/stats`, and `./pkg/world3d`.

## Alternatives considered

- **Move `DeviceFromEnv`, `DeviceFromView`, `ScaleSize`, and `core.ImageSampling` out of `pkg/quality` into `pkg/quality/qualityview`** — Rejected because all 18 2D templates call `quality.DeviceFromEnv`, `qual.CanvasSampling()`, and `qual.OnCanvasChange` and assert `TestCanvasResolutionScaleFollowsDeviceQuality`. CI tests every template both against `go.work` and with `GOWORK=off` against the released `v0.5.4` pin in `go.mod.tmpl`, which does not contain `pkg/quality/qualityview`; breaking `pkg/quality` makes it impossible for the templates to compile against both. Splitting `qualitylevel` out and re-exporting it in `pkg/quality` matches the `gameui`/`gamewidget` precedent, keeps all templates green, and still decouples `pkg/world3d` completely from NSGo.
- **Remove `core.Storage`, `core.Env`, `sound.Mixer`, `core.Point`, and debug draw directly from Stable `pkg/save`, `pkg/math2d`, `pkg/physics`, and `pkg/tilemap`** — Rejected because all four packages are `Stable` in `docs/public/en/stability.md` and none of those symbols were deprecated in `v0.5.4`; `tools/apidiffcheck` fails CI on un-deprecated stable breaks. Keeping stable signatures intact and providing NSGo-free peers (`pkg/save/savepart`, `pkg/spatial/index`, `pkg/physics3d`, `pkg/world3d`) satisfies both API stability and dedicated-server isolation.
- **Hide NSGo conversions behind a build tag** — Rejected because `go list -deps` and `apidiffcheck` run with default build tags; build-tagged removals either still link NSGo by default or break default-tag `apidiffcheck`.

## Consequences

- **Benefits**: `go list -deps` for `pkg/stats`, `pkg/inventory`, `pkg/ability`, `pkg/save/savepart`, `pkg/quality/qualitylevel`, `pkg/physics3d`, `pkg/world3d`, and `internal/flashcolor` lists zero `github.com/nsgo-dev/nsgo/...` packages, enforced permanently by `TestHeadlessPackagesDoNotDependOnNSGo`, while all 18 templates and existing `pkg/quality` callers compile unchanged against both workspace HEAD and pinned `v0.5.4`.
- **Costs and known limits**: Experimental callers of `physics3d.Draw*`/`DebugStyle`/`Project` and `world3d.TilemapStreamer` must import the companion subpackages (`physics3ddebug`, `tilemapstream`). `pkg/quality` itself still links `nsgo/core` and `nsgo/gpu` for client device/canvas selection; headless callers only need `pkg/quality/qualitylevel`. Stable packages `pkg/save`, `pkg/math2d`, `pkg/physics`, and `pkg/tilemap` remain coupled to NSGo until a future deprecation cycle or dedicated core-free successor packages. The stable `flow` and `dialogue` and the experimental `quest` and `battle` above them get NSGo-free save parts through the deprecation cycle in [flow, dialogue and quest save parts](2026-12-20-flow-dialogue-quest-savepart.md).

## Verification

`go list -deps` for all eight newly guarded packages reports zero `github.com/nsgo-dev/nsgo` imports; `go tool nsgo test ./internal/repocheck/...` passes `TestHeadlessPackagesDoNotDependOnNSGo`, `TestStabilityTable`, `TestPackageCatalogsComplete`, and skill/docs checks; `go tool nsgo test` passes across all modified packages; the pinned-module template CI check (`GOWORK=off go tool nsgo test ./...` and `TestGalleryCover`) passes; `go run ./tools/gameschema -check`, `go run ./tools/changelog check`, `tools/apidiffcheck`, and agent note verification pass cleanly.
