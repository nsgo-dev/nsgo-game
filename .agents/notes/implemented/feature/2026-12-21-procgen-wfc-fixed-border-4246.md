# Agent Note: WFC pins cells and closes the border before solving

Status: implemented

## Problem

`procgen.WFCConfig` took only the size, the rules, the attempt count and `AllowDisconnected`, so a game could not place a tile at a chosen cell (an entrance on an edge, a boss door, a landmark) or require every edge cell to be a wall or empty tile (#4246). Kiln's `wfc -fixed`/`-border` and `tilemap` bake with both and now export their rules for this runtime solver, which left the game to retry or patch a collapsed grid, and patching breaks the adjacency rules around the changed cell.

## Decision

- `WFCConfig.Fixed map[Point][]string` restricts each listed cell to the named tiles, so one name pins that tile and several leave the solver a choice among them. `WFCConfig.Border []string` restricts every cell with `x == 0`, `y == 0`, `x == Width-1` or `y == Height-1` the same way, except that a pinned edge cell takes its `Fixed` tiles instead of the border's. The common case is a walled level with one entrance: with an intersection the border would have to list the door too, and every other edge cell could then become a door.
- `initialWave` (`pkg/procgen/wfc.go`) compiles both into one starting wave once per `WFC` call. Every attempt copies it in `resetFromInitial`, which recomputes per cell the tile counts, the min-count buckets and, with the connectivity constraint, the walk flags and counters, then seeds propagation from every cell exactly as an unconstrained attempt does. The restrictions therefore propagate before the first collapse, and a pinned walkable tile is simply a cell that must be walkable for the path constraint.
- Errors split by cause: a pin outside the level, a pin with no names, or an unknown tile name wraps `ErrInvalidConfig`; pins that contradict through the rules (two doors side by side, a door that needs floor above it under a wall border) fail every attempt's first propagation and return `ErrNoSolution` after the attempts, as any contradiction does.
- With `Fixed` and `Border` both empty, `initialWave` returns nil and `solve` takes the unchanged full-wave path, so existing configs draw the same random numbers and return the same level per seed; `TestWFCGolden` still holds its hash.
- Pins are checked in row-major order, so a config with several bad pins always reports the same one even though Go randomizes map order. Map order cannot reach the solve, since each pin writes only its own cell.

## Alternatives considered

- **`func(x, y int) []string` allow-list instead of a map**, as the issue also offered: it covers patterns a map cannot list cheaply, but it cannot be validated up front (out-of-range pins do not exist and unknown names surface only cell by cell), it is called for every cell on every `WFC` call, and it cannot be printed or compared. A map of a few landmarks is what Kiln exports and what designers write; a pattern can still be expanded into a map by the caller.
- **Intersecting a pinned edge cell with the border**: it lets `Border` hold on every edge cell without exception, but an entrance then needs its tile in `Border`, which lets the solver place that tile on any other edge cell too.
- **Applying pins after the initial settle, or collapsing pinned cells as the first steps**: either draws different random numbers or runs propagation twice, and collapsing a multi-tile pin would make the choice by weight before the rest of the level constrains it. Intersecting into the starting wave keeps one propagation pass and leaves unconstrained configs byte-identical.
- **Rotations on `TileRule`**, the issue's optional third part, is not in this change. It changes the rules file schema and the meaning of a Grid cell (an index into an expanded tile list rather than into `Rules.Tiles`), needs a naming scheme for turned variants and a rule for turning tiles that declare no rotation, and is independent of pinning; it belongs in its own issue and note.

## Consequences

- Designers get closed levels and fixed entrances from the solver itself, and the result always satisfies the rules and, unless disabled, connectivity.
- A constrained attempt pays one extra pass over the cells to fill counts, buckets and walk flags; unconstrained attempts pay nothing.
- `TestWFCConstraintsWithoutEffectKeepOutput` pins a cell and the border to every tile, which restricts nothing, and requires the same level as no constraint, with and without the connectivity constraint, so any drift between `resetFromInitial` and the full-wave start shows up as a different level.

## Verification

- `go tool nsgo test -run WFC ./pkg/procgen/`: the new `TestWFCFixedPinsCells`, `TestWFCFixedAllowsAnyListedTile`, `TestWFCBorderClosesTheLevel`, `TestWFCBorderAndFixedTogether`, `TestWFCImpossibleConstraints`, `TestWFCConstraintsInvalidConfig`, `TestWFCEmptyConstraintsKeepOutput`, `TestWFCConstraintsWithoutEffectKeepOutput` and `TestWFCFixedManyTiles` (two bitset words) pass, as do the existing golden, determinism and connectivity tests.
- `go tool nsgo test ./pkg/procgen/ ./pkg/sceneformat/ ./pkg/editor/ ./internal/gamecli/` and `go tool nsgo check ./pkg/procgen/`.
