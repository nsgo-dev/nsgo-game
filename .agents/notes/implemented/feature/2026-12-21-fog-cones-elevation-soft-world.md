# Agent Note: Grid FOV cones, terrain elevation blocking, soft-edge fog masks, and continuous world-space fog

Status: implemented

## Problem

`pkg/fog` supported deterministic multi-team 3-state (`Unseen`, `Explored`, `Visible`) grid shadowcasting across orthogonal, isometric, staggered, and hexagonal tilemaps (see [hex, isometric and staggered pathfinding, movement range and fog of war](2026-11-25-tilemap-hex-iso-path-fog.md)), but left four gaps for 2D stealth, tactics, ARPG, and RTS games (#4336):

1. `fog.Source` only modeled 360-degree circular discs with no directional facing `Angle`/`Spread` FOV cones.
2. Obstacle blocking used a flat binary `opaque` bitset with no terrain elevation heightmap so high ground could not see over lower terrain while blocking low ground behind cliffs.
3. `Fog.Draw` filled hard-edged tile runs and polygons that popped abruptly on cell boundaries without temporal fade or edge feathering.
4. Non-grid 2D games using arbitrary `lights2d.Occluder` walls had no continuous world-space visibility-polygon fog of war with an explored-region memory mask.

## Decision

Extend `pkg/fog` in place (`pkg/fog` and `pkg/lights2d` are both Experimental; `pkg/lights2d` depends only on `nsgo/core` and the standard library, introducing no import cycles):

- **Directional FOV cones (`pkg/fog/fog.go`, `shadowcast.go`, `hex.go`)**:
  - `Source.Angle` and `Source.Spread` (radians; `Spread <= 0`, `>= 2*pi`, or non-finite means 360 degrees) filter revealed cells while preserving exact integer-slope shadowcasting inside the cone.
  - Cone membership uses unit-vector dot product `dx*cos(Angle) + dy*sin(Angle) >= cos(min(Spread/2 + 1e-5, pi)) * hypot(dx, dy)`, eliminating `±pi` seam discontinuities and per-cell `atan2` calls; the source's own cell is always revealed.
  - On orthogonal grids, offsets are evaluated in cell space `(col-ox, row-oy)`; on isometric, staggered, and hexagonal grids, offsets are projected through `tilemap.Tilemap.TileToWorld` so `Angle = 0` (+X) and `Angle = pi/2` (+Y) align with world coordinates.
- **Terrain elevation blocking and v2 snapshots (`pkg/fog/fog.go`, `snapshot.go`)**:
  - `Fog.SetElevation(col, row, h)`, `Fog.Elevation(col, row)`, and `Fog.SetElevationRect` maintain a lazily allocated `[]int` elevation grid (zero overhead when unused).
  - Each source's effective sight height is `f.Elevation(s.Col, s.Row) + s.Elevation`, so ground units (`Elevation: 0`) automatically inherit standing terrain height (including negative trench depths) while tall towers or flying units add positive offsets.
  - Any cell with `elevation > effectiveSourceElevation` blocks sight beyond it in all four orientations; matching `SetOpaque`, the blocking cliff cell itself remains visible when sight reaches it so cliff edges show at the boundary of vision.
  - `FormatVersion` is bumped to `2` to persist optional `elevation` rows and source `angle`/`spread`/`elevation` fields; `UnmarshalJSON` continues to load version `1` snapshots cleanly while rejecting v2 fields (including explicit zero-valued `angle`/`spread`/`elevation` via pointer fields on `sourceJSON`) on v1 snapshots, mismatched elevation dimensions, and negative `spread`.
- **Soft-edge temporally interpolated masks (`pkg/fog/mask.go`)**:
  - `FogMask` and `Fog.DrawSoft` (which verifies `mask.fog == f`) maintain per-team `[0, 1]` smoothed exploration and visibility arrays (`expSmooth`, `visSmooth`) stepped via `Step(dt)` / `StepTeam(team, dt)` using `FadeExponential` (default) or `FadeLinear`, snapping once within `1e-3` so idle teams stop re-baking textures and bumping `core.ImageSource.Version`.
  - `FogMask` tracks its attached `Fog`'s grid dimensions and projection fields via `syncFog()`, resizing and resetting buffers if `UnmarshalJSON` loads a different grid size and re-baking if projection fields change at runtime. On projected isometric, staggered, and hexagonal maps, mask dimensions derive from projected world bounds in tile units with a minimum 4× per-tile scale so every diamond and hexagon receives interior coverage without aspect distortion.
  - Non-positive, `NaN`, and infinite `dt` values are ignored as no-ops; large finite `dt` values converge cleanly without overflow.
  - Premultiplied RGBA textures are optionally feathered with a 2-pass separable Gaussian blur (`BlurRadius`, clamped to `MaxBlurRadius = 32`) using clamp-to-edge boundaries and reusable scratch buffers. Mask dimensions are capped to `MaxMaskDim = 2048` and `MaxMaskPixels = 2048*2048`.
- **Continuous world-space fog (`pkg/fog/world.go`)**:
  - `WorldFog` computes visibility polygons per `WorldSource` via `lights2d.VisibilityPolygon` against defensively copied `[]lights2d.Occluder` walls, clamping polygon bounding radius to `min(r, maxCornerDist+1, math.MaxFloat32)` and clamping float64 pixel bounds before `int` conversion (`clampFloatToInt`) so huge radii or bounds never trigger x86_64 float-to-int overflow UB or `+Inf` `float32` conversion.
  - Visibility polygons are scanline-rasterized with the same half-open even-odd edge rule as `lights2d.PointInPolygon`, intersected with the circular radius and optional directional cone, into per-team `visible` and `explored` bitsets queried immediately via `StateAt`, `VisibleAt`, and `ExploredAt` and rendered smoothly through the shared fade + separable Gaussian blur pipeline.
  - `ResetExplored` clears remembered regions while keeping currently visible regions (matching `Fog.Forget`), and invalid/non-positive bounds return an inactive `WorldFog` rather than panicking or allocating unbounded buffers.

## Alternatives considered

### Override `Fog.Elevation` when `Source.Elevation != 0` instead of adding an offset

Treating non-zero `Source.Elevation` as an absolute height override would make it impossible to represent an explicit absolute height of `0` on a raised tile (since `0` is Go's zero value) and would cause a unit with `Elevation: 1` (such as a watchtower bonus) to lose elevation when placed on a height-2 plateau. Making `Source.Elevation` an additive offset over `f.Elevation(s.Col, s.Row)` keeps ground units (`Elevation: 0`) terrain-following, supports negative trenches cleanly, and stacks naturally on hills.

### Hide blocking cliff cells instead of revealing cliff faces

Hiding cells with `elevation > srcElev` would stop vision one tile short of cliffs and hide terrain ridges in blackness. Treating elevated blockers identically to `SetOpaque` cells in shadowcasting reveals the cliff face at the edge of vision while blocking every cell behind it, matching `pkg/fog`'s existing documented contract.

### Clip shadowcasting quadrant slopes to the directional cone instead of post-filtering revealed cells

Clipping quadrant slopes directly for arbitrary angles across orthogonal, staggered, and 6-sextant hexagonal grids complicates exact integer slope arithmetic and risks breaking obstacle symmetry near cone edges. Running the exact integer-slope shadowcast and filtering revealed cells with the dot-product cone predicate guarantees identical symmetric obstacle shadows inside the cone across all four tilemap orientations.

### Point-in-polygon per mask pixel for `WorldFog` instead of scanline rasterization

Calling `lights2d.PointInPolygon` for every mask pixel inside a source's bounding box is `O(W * H * E)` per source. Scanline intersection sorting over the clipped pixel rows runs in `O(H * E + visiblePixels)` with a reusable scratch slice and zero per-frame heap allocations.

## Consequences

- **Benefits**: Strategy, tactics, stealth, and top-down action games gain directional guard cones, high-ground LOS rules, smooth feathered fog rendering without cell-boundary popping, and continuous `lights2d.Occluder` fog of war in one package with zero new external dependencies and 100% v1 snapshot backward compatibility.
- **Costs**: `pkg/fog` now imports `pkg/lights2d` (both Experimental); `FormatVersion` advances from `1` to `2`; `FogMask` and `WorldFog` maintain per-team CPU pixel and float smoothing buffers bounded by `MaxMaskDim`/`MaxMaskPixels`.

## Verification

- `gofmt -l ./pkg/fog`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo check ./pkg/fog/...`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./pkg/fog/... -- -race`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./pkg/fog/...`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go run ./tools/gameschema -check`
- `GOCACHE="$HOME/Library/Caches/go-build" go run ./tools/changelog check`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./internal/repocheck -- -run 'TestAgentSkillValid|TestNoPrivateFindings|TestStabilityTable|TestPackageCatalog|TestFormatPackagesRunConformance|TestDocGoSamples|TestCLI'`
- `bun .agents/skills/write-notes-like-deepseek/scripts/verify-{agent-note-tree,agent-note-format,archived-agent-notes}.ts`
