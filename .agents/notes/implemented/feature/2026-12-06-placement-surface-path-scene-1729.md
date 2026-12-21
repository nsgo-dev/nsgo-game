# Agent Note: Placement surface/path steps, per-cell streaming, foliage bridge, CLI and editor preview

Status: implemented

## Problem

After the point-set pipeline (`2026-12-03-placement-point-set-pipeline-1729.md`) and tilemap steps (`2026-12-04-placement-tilemap-steps-1729.md`), issue #1729 still lacked 3D terrain placement (`surface` sampler, `slope`/`height` filters, `densityMap` support, `alignToNormal`), Bezier `path` sampling (#1372), `mesh` and `tile` spawns, per-cell runtime execution for streamed worlds (#1728), conversion of existing `*.foliage.yaml` files into placement steps, `game placement run` writing a clearly marked generated group into a scene, and live editor preview with rerun on change.

## Decision

### Schema and package layering (additive version 1)

- `pkg/procgen` imports `pkg/world3d`, `pkg/math3d`, and `pkg/tween` (all lower in the DAG, with zero cycles), while `pkg/sceneformat` imports `pkg/procgen` so scene extraction, generated-group writing, and streamed-cell execution live in one place shared by `cmd/game`, `pkg/editor`, and runtime games.
- The `*.placement.yaml` schema stays at version 1 and grows additively:
  - Samplers: `surface` (`density`, `spacing`, or `minDistance`, mutually exclusive; optional `count`) and `path` (`path` name, positive `spacing`, optional signed `offset`, optional `count`).
  - Filters: `slope` (`minSlope`/`maxSlope` pointers in `[0, 90]` degrees), `height` (`minHeight`/`maxHeight` pointers, finite and signed so sea level 0 and negative elevations stay unambiguous), and optional `densityMap` on `filter: density` (resolved from `PlacementInput.DensityMaps` with fallback to `Heightmap.FoliageDensity`).
  - Transforms and spawns on any step: `alignToNormal` in `[0, 1]` blending upright `+Y` to the terrain surface normal, `PlacementPoint.Euler3D()` converting `Normal` and `Rotation` into fixed-axis `Rz * Ry * Rx` radians matching `sceneformat.ObjectDoc`, and mutually exclusive `prefab`, `mesh`, `tile`, or weighted `spawn` entries (each entry setting exactly one of `prefab`, `mesh`, or `tile`).
  - `PlacementStep.Spacing` widens from `int` to `float64` so `path` and `surface` accept fractional world-space intervals; `grid` still requires a whole number of at least 1, and YAML round-trips integer values like `3` unchanged.

### Cross-architecture determinism (amd64 and arm64)

- Heightmap triangulation (`sampleHeightmap64`), normal blending (`blendNormal64`), density-map bilinear sampling (`sampleDensityMap64`), and cubic Bezier arc-length sampling (`samplePath`, straight segments linear-evaluated and curved segments integrated with explicit `float64(...)` conversions and `detmath.MulAdd64`) all avoid fused multiply-add instructions.
- `pkg/procgen/testdata/hillside.points.txt` pins every float32 bit (`X`, `Y`, `Height`, `Rotation`, `Scale`, `Normal`) of `testdata/canonical/hillside.placement.yaml` and passes identically on `darwin/arm64` and `darwin/amd64`.

### Per-cell runtime streaming, foliage bridge, CLI and editor

- `Placement.PointsForCell(in, cell)` evaluates any placement over half-open bounds `[MinX, MaxX) × [MinY, MaxY)` keyed by `(cell.X, cell.Y)`, prefixing point IDs with `step@x,y-idx` so streamed cells never duplicate border points or collide on IDs. Surface density/spacing scatter chunks on world-aligned 16-unit tiles keyed by `(cx, cz)` so per-cell runs reproduce the exact positions of a full-terrain run.
- `procgen.PlacementFromFoliage(*world3d.FoliageDoc)` converts existing foliage layers into `surface` (with the layer's seed as `foliageSeed`, its scale range and density map) + optional `slope`/`height` + `alignToNormal` + `mesh` steps that place the instances `world3d.Scatter` places, while leaving `world3d.ParseFoliage` and `world3d.Scatter` intact ([foliage parity](../bug-fix/2026-12-21-foliage-procgen-scatter-parity-4175.md)).
- `sceneformat.ApplyPlacement` writes spawned objects under a clearly marked container object (`groups: [placement_generated]`, `properties: {generated: true, placement: <source>, seed: <seed>}`), replacing prior output for the same group/source idempotently while leaving hand-placed objects untouched, and paints spawned tiles onto inline tilemap layers when present.
- `game placement run <placement.yaml> <scene.yaml>` exposes this from the CLI, and `pkg/editor` (`OpenPlacementPreview`, `SetPlacementPreview`, `ApplyPlacementPreview`) draws 2D/3D preview markers and normal ticks, reruns automatically on disk changes (`PollDiskChanges` / `DiskFilePlacement`) and scene or terrain edits (`afterMutate`), and commits generated groups through the undo stack (`replaceSceneCmd`).

## Alternatives considered

- **Call `world3d.Heightmap.HeightAt` and `tween.BezierPath.PointAtDistance` directly from `pkg/procgen`**: simpler, but both use unfenced multiply-add expressions that Go's arm64 compiler fuses into FMADD/FMADDS, producing 1-ULP divergences against amd64. Rejected in favor of FMA-safe float64 evaluation inside `pkg/procgen/placement_surface.go`.
- **Add a separate `interval` field for `path` instead of widening `Spacing` to `float64`**: avoids a Go API type change on `PlacementStep.Spacing`, but forces authors to remember two names (`spacing` vs `interval`) for the same concept across `grid`, `surface`, and `path`. Rejected because `pkg/procgen` is Experimental and `spacing` matches both issue #1729 and `world3d.FoliageLayerDoc`.
- **Put `ToPlacement()` directly on `world3d.FoliageDoc`**: ergonomic method placement, but would create an import cycle because `pkg/procgen` imports `pkg/world3d` for `Heightmap` and `DensityMap`. Rejected in favor of `procgen.PlacementFromFoliage(doc)`.

## Consequences

- **Benefits**: every requirement of #1729 is now implemented in one cohesive, acyclic pipeline with bit-identical amd64/arm64 output, idempotent scene generation, live editor preview, per-cell streaming, and foliage compatibility.
- **Costs**: `PlacementStep.Spacing` changed from `int` to `float64` (recorded under `### Changed` in `changelog.d/1729-placement-pipeline-complete.md`); `pkg/procgen` now depends on `pkg/world3d`, `pkg/math3d`, and `pkg/tween`.
- **Verification**: `pkg/procgen/placement_surface_test.go` (including `testdata/hillside.points.txt` verified bit-for-bit on both `darwin/arm64` and `darwin/amd64`), `pkg/sceneformat/placement_test.go`, `internal/gamecli/placement_test.go`, `pkg/editor/placement_test.go` (plus before/after 2D and 3D screenshots in `docs/screenshots/placement-pipeline/`), `internal/repocheck`, `go tool nsgo check`, `go run ./tools/changelog check`, and `bun run verify-notes`.
