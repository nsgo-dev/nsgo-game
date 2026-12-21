# Agent Note: Versioned YAML RTS Map Document and Grid Adapters

Status: implemented

## Problem

`pkg/rts` steers crowds with `FlowField`, `SectorFlowField`, and `Crowd` over any `pathfind.Grid`, and serializes named formations in `pkg/rts/format.go`, but it lacked a versioned level document for RTS map state: per-cell walkability, buildability, vision blockers, cliff faces, ramps, integer cliff levels, named start locations, and resource sites anchored to a world origin and cell size. Games either had to invent ad-hoc map formats or wire separate boolean grids for pathfinding, fog of war, and building placement.

## Decision

`pkg/rts` defines a versioned (`MapVersion = 1`) plain-text YAML map document (`Map` and wire representation `MapDoc`, JSON Schema published at `https://nsgo.games/schemas/rts-map.v1.json`) with deterministic, byte-for-byte round-trip encoding and strict `*loaderr.Error` field-path validation:

- **Plain-text RLE grid encoding**: Per-cell `CellFlags` (`CellWalkable`, `CellBuildable`, `CellVisionBlocker`, `CellCliff`, `CellRamp`) serialize as row-major symbolic run-length tokens in `flagRuns` (`.` for empty, or canonical `wbvcr` flag letters with optional `*<count>`). Integer `CliffLevel` values (`-128..127`) serialize in optional `cliffRuns` (`<level>` or `<level>*<count>`) and are omitted when every cell is level 0.
- **Explicit cliff and ramp traversal contract**: `Map.Walkable` is false on both unwalkable cells and `CellCliff` faces. `Map.Grid()` returns `*MapGrid`, implementing both `pathfind.Grid` and `pathfind.EdgeCostGrid` via `Map.CanStep`: same-level moves are open, level differences of 1 require `CellRamp` on at least one side, level differences of 2+ are forbidden, and diagonal moves require valid orthogonal corner transitions so units cannot squeeze diagonally between cliffs.
- **Edge-cost support in `FlowField`, `SectorFlowField`, and `Crowd`**: `FlowField.Build` and `SectorFlowField.BuildSectors` detect `pathfind.EdgeCostGrid` (recording an 8-bit outgoing passability mask per cell only for `EdgeCostGrid` builds so `Sample` never blends across forbidden seams while keeping non-`EdgeCostGrid` fast paths and memory untouched). `Crowd` enforces forbidden `EdgeCostGrid` seams in `Step`, `stepORCA`, `pushOut`, `clearLine`, and `nearestToUnits` (reversing `EdgeCost` for forward reachability on asymmetric grids). All floating-point products feeding additions stay wrapped in `float32(...)` to satisfy `internal/detmath`'s arm64 no-FMA determinism invariant.
- **First-class engine adapters**: `Map.Fog()` constructs a `*fog.Fog` with matching dimensions, tile size, origin, and opaque vision-blocker cells; `Map.CanBuildRect` enforces uniform `CliffLevel` and `Buildable` across rectangular footprints; `Map.BuildableGrid()` returns a `*pathfind.BoolGrid`; `Map.PlacementTerrain()` implements `placement.Terrain` and `placement.LatticeTerrain` with flag and `cliff:<level>` tags; and `NewTilemapGrid` adapts any `*tilemap.Tilemap` to `pathfind.Grid`.

## Alternatives considered

- **2D ASCII character grid rows in YAML (one character per cell)**: Readable for tiny maps, but cannot encode arbitrary combinations of 5 independent cell flags (`walkable`, `buildable`, `vision_blocker`, `cliff`, `ramp`) without a custom palette indirection, and balloons to megabytes on 512×512+ RTS maps. Symbolic RLE tokens (`wb*16`, `cv*3`, `wr*2`) remain human-readable and diff-friendly while keeping large uniform regions to a few lines.
- **Numeric bitmask RLE tokens (e.g., `3*16`, `12*3`)**: Compact and unambiguous, but opaque to designers and reviewers reading YAML diffs; symbolic `wbvcr` tokens carry the same information while staying self-explanatory.
- **Enforcing cliffs solely via `CellCliff` unwalkable cells without `EdgeCostGrid`**: Simpler, and matches `BoolGrid` when authors paint explicit cliff rims, but fails when adjacent walkable cells sit at different `CliffLevel` elevations without a 1-tile cliff rim between them. Implementing `pathfind.EdgeCostGrid` on `MapGrid` handles both explicit `CellCliff` walls (matching `BoolGrid` cell-for-cell) and direct elevation seams seamlessly across `FlowField`, `SectorFlowField`, `Crowd`, and `pathfind.AStar`.

## Consequences

- **Benefits**: RTS games get a single validated YAML source of truth for pathfinding, fog of war, building placement, spawns, and resources; schema tooling (`tools/gameschema`), `formattest`, and `loaderrtest` enforce canonical round-trips and precise field-path diagnostics automatically.
- **Costs**: `pkg/rts` now directly imports `pkg/fog`, `pkg/placement`, and `pkg/tilemap` (`pkg/tilemap` was already linked transitively via `pkg/pathfind`, and `pkg/fog` / `pkg/placement` have no cycles back to `pkg/rts`). Flow fields built over `EdgeCostGrid` implementations take the general edge-checking loop rather than the unrolled interior fast path, while `BoolGrid` and `CostMap` retain the fast path unchanged.
