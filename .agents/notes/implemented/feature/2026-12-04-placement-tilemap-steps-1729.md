# Agent Note: Placement steps that read a tilemap

Status: implemented

## Problem

Issue #1729 asks the placement pipeline to place on 2D tilemaps: sample the cells that hold given tiles, and keep only points on tiles with some attribute, such as shells on sand. After the point-set pipeline (`2026-12-03-placement-point-set-pipeline-1729.md`), `Placement.Points(width, height)` took only an area and panicked on an invalid placement, so there was no way to hand it a map, and no way to report that a file names a layer or attribute the map lacks.

## Decision

Two step kinds read a tilemap, both naming its tile layer with `layer`:

- `sampler: tiles` puts a point at every cell of the layer whose GID, with flip flags masked off, is in `tiles` (any non-empty cell when `tiles` is absent), at the cell's integer coordinates as `grid` does (a chunked layer from its `StartX` and `StartY`, which a Tiled infinite map sets to its first chunk and may be negative, since its tiles sit at absolute coordinates), and keeps a random `count` of them with `random.Shuffle` on the step's stream, as `grid` does.
- `filter: attribute` keeps the points whose cell, the point's coordinates rounded down, holds a tile whose custom data `attribute` (`tilemap.Tilemap.TileDataAt`, so alternatives and declared defaults apply) equals one of `values`. Empty cells, cells off the map and tiles with no value drop the point.

`Points` now takes `PlacementInput{Width, Height, Tilemap}` and returns `([]PlacementPoint, error)`. The error is `Validate`'s for an invalid placement, or a `loaderr.Error` whose `Field` is the step's `layer` or `attribute` when the tilemap is missing, the layer does not exist or has no bounded size (an unbounded chunked layer on a map with no width or height), or no tileset declares the attribute. The last check exists because a misspelt attribute would otherwise silently drop every point.

`values` is `[]any` restricted by `Validate` to strings, booleans, integers and finite floats, the scalars YAML decodes into an `any` and the types tileset custom data holds (`int`, `float64`, `bool`, `string`). Numbers compare by value across `int` and `float64`, because YAML writes `2.0` back as `2` and a `float` custom data layer holds whichever the tileset file wrote; a string never equals a number.

The schema stays at version 1: the new fields are additive and `kindReads` refuses them on other steps.

## Alternatives considered

- **Keep `Points(width, height)` and add a second entry point for maps**: rejected; two ways to run a placement, and the old one still had no way to report an input that does not match the file except a panic.
- **Match custom data in the tiles sampler as well**: rejected; sampling every tile and then filtering by `attribute` gives the same set, so one spelling is enough.
- **Points at cell centers**: rejected for consistency with `grid` and with `procgen.Point`, whose coordinates are the cell's column and row; `jitter` moves points off the corner when a game wants that.
- **A single `equals` value**: rejected; keeping several biomes would need chained filters that cannot express a union.

## Consequences

- **Benefits**: a 2D level can place props on its tiles by ID or by tileset data from the same readable file, deterministically (integers only, no floating-point steps added), and a file that does not match the map fails with the field to fix.
- **Costs**: `Points` changed signature (recorded under `### Changed` in `changelog.d/1729-placement-tilemap-steps.md`). The tiles sampler scans the whole layer, which is fine for level-sized maps; per-chunk runs over streamed worlds come with #1728.
- **Follow-up (#1729)**: the `surface` and `path` samplers, `slope`/`height`/`densityMap` filters, `alignToNormal`, `mesh`/`tile` spawns, per-cell streaming, foliage bridge, `game placement run`, editor preview/rerun, and 2D/3D screenshots landed in `2026-12-06-placement-surface-path-scene-1729.md`.
- **Verification**: `pkg/procgen/placement_tiles_test.go` (tile ID matching with a flipped tile, `count`, a chunked layer starting at negative coordinates, an empty layer, attribute matching of strings, several values and numbers across int and float, points between cells and off the map, every run error's field, and the `testdata/meadow.points.txt` golden of `testdata/canonical/meadow.placement.yaml`), the conformance round trip of that fixture, and the new validation cases in `placement_pipeline_test.go`.
