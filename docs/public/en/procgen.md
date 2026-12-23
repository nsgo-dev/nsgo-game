---
title: procgen
description: Generate dungeons, caves and tile patterns from a seed.
group: 2D Games
order: 57
---

`github.com/nsgo-dev/nsgo-game/pkg/procgen` generates 2D levels on a tile grid with four generators: BSP rooms joined by corridors, cellular-automata caves, wave function collapse over a YAML rule file, and hand-made room templates placed on a dungeon layout graph.

Every generator takes a [`random.Stream`](determinism.md) and draws all of its randomness from it, so the same seed and configuration give the same level, cell for cell, on every operating system and architecture. BSP, Cave and GenerateRooms always leave their walkable cells as one 4-connected region, and so does WFC unless `AllowDisconnected` is set or its rules have no walkable tile.

## Grid

A `Grid` is `Width` by `Height` `uint32` values stored row by row in `Cells`. BSP and Cave write `procgen.Wall` (0) and `procgen.Floor` (1); WFC writes the index of each cell's tile in its rule set.

```go
g.At(x, y)            // Wall outside the grid
g.Set(x, y, procgen.Floor)
g.Fill(procgen.Rect{X: 2, Y: 2, W: 5, H: 3}, procgen.Floor)
fmt.Print(g)          // '#' Wall, '.' Floor, 'a'... for higher values
```

`Regions(passable)` flood-fills the cells that `passable` accepts and returns the 4-connected regions, largest first. `Connected(passable)` reports whether there is at most one. Use `procgen.IsFloor` for BSP and Cave levels and `rules.Walkable` for WFC levels, and run the same check after a game edits a level.

`Paint` copies a grid into a [tilemap](tilemap.md) layer, mapping each value to a tile GID:

```go
m := tilemap.New(g.Width, g.Height, 16, 16, tileset)
m.Layers = append(m.Layers, tilemap.TileLayer{Name: "ground", Visible: true})
g.Paint(m, 0, 0, 0, func(v uint32) uint32 {
	if v == procgen.Floor {
		return floorGID
	}
	return wallGID
})
```

## BSP rooms

`BSP` splits the level into partitions, places one room in each leaf and joins sibling partitions with L-shaped corridors through their closest rooms, so every room is reachable.

```go
streams := random.NewStreams(runSeed)
d, err := procgen.BSP(streams.Stream("floor-3"), procgen.BSPConfig{
	Width:  80,
	Height: 50,
	Loops:  3, // extra corridors so the level has cycles
})
// d.Grid, d.Rooms (rooms as Rects), d.Corridors (From, To, Path)
```

| Field | Default | Meaning |
| --- | --- | --- |
| `MinLeaf` | 10 | Smallest partition side; a partition splits while a side is at least twice this |
| `MinRoom` | 4 | Smallest room side |
| `MaxRoom` | 0 | Largest room side; 0 lets rooms fill their partition |
| `Padding` | 1 | Wall cells between a room and its partition's edges, so rooms never merge |
| `Loops` | 0 | Extra corridors between random rooms |

The outer ring of the level is always wall. Pick a spawn point in `d.Rooms[0]` and an exit in the room farthest from it.

## Cellular-automata caves

`Cave` fills the inside of the level with random wall at `WallChance`, then smooths it `Steps` times: a cell with at least `WallAt` wall neighbours of 8 becomes wall, one with at most `FloorAt` becomes floor. The caves left over are then made into one:

- By default only the largest cave is kept and the others are filled with wall.
- With `Join`, every cave of at least `MinRegion` cells is tunnelled into the largest along the shortest path through rock.

```go
g, err := procgen.Cave(random.New(seed), procgen.CaveConfig{
	Width:     64,
	Height:    40,
	Join:      true,
	MinRegion: 6,
})
if errors.Is(err, procgen.ErrNoFloor) {
	// The noise smoothed into solid rock; try the next seed.
}
```

Defaults are `WallChance` 0.45, `Steps` 5, `WallAt` 5 and `FloorAt` 3. `FloorAt` takes its default only when `WallAt` is unset too; once `WallAt` is set, `FloorAt` 0 means only cells with no wall neighbour become floor.

Every generator refuses a level of more than `procgen.MaxCells` (2^24) cells or a side longer than `procgen.MaxSide` with an error wrapping `ErrInvalidConfig`.

## Wave function collapse

`WFC` fills a grid with the simple tiled model: it collapses the cell with the fewest remaining tiles to one tile picked by weight and propagates the adjacency rules to its neighbours, restarting on a contradiction up to `Attempts` times (20 by default) before it returns `ErrNoSolution`.

The tiles and their rules are a YAML file:

```yaml
version: 1
tiles:
  - name: floor
    weight: 6
    walkable: true
  - name: pillar
    weight: 1
  - name: water
    weight: 2
neighbors:
  - {left: floor, right: floor}
  - {left: floor, right: pillar}
  - {left: pillar, right: floor}
  - {up: floor, down: floor}
  - {up: floor, down: pillar}
  - {up: pillar, down: floor}
  # ...
```

- `version` must be 1, and unknown fields are refused.
- Each tile has a unique `name` and a positive `weight`, its relative frequency, and the weights must sum to a finite number; `walkable` marks the tiles the connectivity constraint joins up.
- Each entry of `neighbors` allows one ordered pair, `left` next to `right` or `up` above `down`. A pair that is not listed is forbidden, so list both orders for a symmetric rule.

```go
rules, err := procgen.ParseRules(data)
g, err := procgen.WFC(random.New(seed), procgen.WFCConfig{Width: 32, Height: 24, Rules: rules})
// g.At(x, y) is an index into rules.Tiles
```

While the wave collapses, a path constraint keeps the walkable tiles connected: cells that can no longer reach the walkable area lose their walkable tiles, and a cell whose loss would split the walkable area loses its other tiles. A level WFC returns therefore has at least one walkable cell and passes `Connected(rules.Walkable)`. Set `AllowDisconnected` to turn the constraint off.

`Fixed` pins cells before the solve: each cell lists the tiles it may take, so `{X: 0, Y: 5}: {"door"}` puts an entrance on the left edge. `Border` restricts every edge cell the same way, so `Border: []string{"wall"}` closes the level; a pin on an edge cell replaces the border tiles there, so the example below opens one door in a walled level. The pins propagate through the rules before the first collapse, so every level WFC returns honours them and follows the rules around them, and pins no level can satisfy return `ErrNoSolution`.

```go
cfg := procgen.WFCConfig{Width: 32, Height: 24, Rules: rules, Border: []string{"wall"}, Fixed: map[procgen.Point][]string{{X: 16, Y: 0}: {"door"}}}
```

Each collapse rescans the grid and, with the constraint on, searches the walkable area again, so a solve costs roughly the square of the cell count: tens of milliseconds for 32 by 24, about a second for 64 by 64, and more than ten for 128 by 128. `WFC` therefore accepts at most `procgen.MaxWFCCells` (64 by 64) cells; build a larger map from smaller pieces or use BSP or Cave for it.

`EncodeRules` writes a rule set back as YAML with a fixed field order and the tiles and neighbors in their given order, so parsing and encoding a file it wrote reproduces it byte for byte.

## Room templates on a dungeon graph

`GenerateRooms` builds roguelike levels from authored room templates placed on a generated `LayoutGraph` with a start room, a goal room, side branches, cycles and lock/key progression pairs.

Room templates are defined in a versioned YAML file:

```yaml
version: 1
rooms:
  - id: entry
    weight: 1
    tags:
      - start
    doors:
      - side: north
        offset: 3
      - side: south
        offset: 3
      - side: east
        offset: 2
      - side: west
        offset: 2
    tiles:
      - '###.###'
      - '#.....#'
      - '.......'
      - '#.....#'
      - '###.###'
  - id: boss_vault
    tags:
      - goal
    width: 7
    height: 5
    source: rooms/boss_vault.tmj
    doors:
      - side: north
        offset: 3
      - side: south
        offset: 3
```

- `version` must be 1 (`RoomTemplatesVersion`), and unknown fields are refused.
- Each room has a unique `id`, an optional positive `weight` (default 1), optional `tags` (such as `start`, `goal`, `key`, `combat`), optional `allowRotate` (enabling 90° clockwise rotations), and one or more `doors` (`side`: `north`/`south`/`east`/`west`, 0-based `offset`, optional `width` defaulting to 1, optional `channel` restricting which sockets can connect).
- Each room defines either inline ASCII `tiles` (`#` for `Wall`, `.` for `Floor`, `a`..`z` for tile values `2..27`) or an external `source` path (such as a `.tmj` tilemap or scene file) together with `width` and `height`.
- `ParseRoomTemplates` and `EncodeRoomTemplates` validate and round-trip canonical 2-space YAML byte for byte.

### Layout graph and lock/key progression

`GenerateGraph` builds a `LayoutGraph` standalone, or `GenerateRooms` builds and embeds it in one call:

| Field (`GraphConfig`) | Default | Meaning |
| --- | --- | --- |
| `CriticalPath` | 5 | Rooms on the main path from `Start` to `Goal` (at least 2) |
| `Branches` | 0 | Side rooms attached off the critical path and earlier branches |
| `BranchMaxDepth` | 2 | Maximum length of a branch chain |
| `Loops` | 0 | Target count of extra cycle edges added within the same lock tier |
| `Locks` | 0 | Lock/key pairs placed along the critical path (strictly less than `CriticalPath`) |
| `MaxDegree` | 4 | Maximum passages per room |

Locks split the graph into progression tiers `0..Locks`. Each lock's key is placed in a room whose tier strictly precedes the lock, and loops only connect rooms in the same tier (and opposite tree parity so cycles have even length). `graph.VerifyLocks()` confirms that every key is reachable from `Start` without crossing its lock and that `Goal` is reachable once keys are collected.

### Stitching and Spelunky-style grid placement

```go
templates, err := procgen.ParseRoomTemplates(data)
lvl, err := procgen.GenerateRooms(random.New(seed), procgen.RoomsConfig{
	Templates: templates,
	Mode:      procgen.PlacementGrid, // or procgen.PlacementStitch (default)
	GridCols:  4,
	GridRows:  4,
	Graph: procgen.GraphConfig{
		CriticalPath: 6,
		Branches:     4,
		Loops:        2,
		Locks:        2,
	},
})
// lvl.Grid (Connected holds), lvl.Rooms (TemplateID, Source, Bounds, GridSlot, Rotation, Role, KeyID),
// lvl.Doors (FromRoom, ToRoom, Cells, LockID), lvl.Graph
```

- `PlacementStitch` (default) places variable-sized room templates freely by aligning matching door sockets without overlap, closing same-tier loops where aligned sockets meet, and retrying deterministically from the `random.Stream` up to `Attempts` times (default 50) before returning `ErrNoLayout`.
- `PlacementGrid` lays out uniform-sized templates on a coarse `GridCols × GridRows` Spelunky-style grid of room slots (auto-sized when both are 0), starting on row 0 and aligning every graph edge with adjacent slots.
- `PlaceRooms` places an already-generated `LayoutGraph` in either mode.
- For templates that reference a `.tmj` or scene via `source`, pass a `ResolveGrid` callback (using `procgen.GridFromTilemap` for Tiled maps loaded with `tilemap.LoadTiled`) to stamp its tiles into `Grid`; when `ResolveGrid` is nil, a walled floor footprint of `Width × Height` is stamped automatically. Unused door sockets are sealed with `Wall` and connected sockets are opened so `Grid.Connected` always holds.

## Procedural placement

A placement file (`*.placement.yaml`) is an ordered list of steps. Each step writes a point set named by its `id`: a sampler step samples the area, shapes or a tilemap layer, and a filter step keeps some of the points of an earlier step named by `input`. Any step may also rotate, scale and jitter its points, and a step with a `prefab` or a weighted `spawn` list adds its points to the result; a step with neither only feeds later steps:

```yaml
version: 1
seed: 42
steps:
  - id: road
    sampler: shape
    count: 10
    minDistance: 3
    shapes:
      - polygon: [[0, 9], [40, 9], [40, 11], [0, 11]]
    prefab: lamp
  - id: scatter
    sampler: poisson
    minDistance: 2.5
  - id: off-road
    filter: distanceTo
    input: scatter
    to: road
    minDistance: 3
  - id: wild
    filter: subtract
    input: off-road
    shapes:
      - circle: {x: 30, "y": 25, radius: 6}
  - id: trees
    filter: density
    input: wild
    density: 0.8
    noiseFrequency: 0.1
    rotation: [0, 360]
    scale: [0.8, 1.2]
    jitter: 0.4
    spawn:
      - prefab: oak
        weight: 3
      - prefab: pine
```

| Step | Reads | Does |
| --- | --- | --- |
| `sampler: grid` | `spacing`, `count` | A point at every cell whose coordinates are multiples of whole-number `spacing` (default 1); a positive `count` keeps that many, chosen at random |
| `sampler: poisson` | `minDistance` | Fills the area with points no closer than `minDistance` to each other |
| `sampler: shape` | `shapes`, `count`, `minDistance` | `count` random points inside the union of `shapes`, optionally no closer than `minDistance`; it stops short when the shapes are full |
| `sampler: tiles` | `layer`, `tiles`, `count` | A point at every cell of the tilemap's tile `layer` that holds one of the global tile IDs in `tiles`, or any tile when `tiles` is empty; flip flags are ignored, and a positive `count` keeps that many, chosen at random |
| `sampler: surface` | `density`, `spacing`, `minDistance`, `count`, `foliageSeed`, `densityMap` | Scatters points across the terrain heightmap's XZ footprint using candidate `density` (per square unit), average world `spacing`, or Poisson `minDistance` (set exactly one), populating each point's `Height` and `Normal`; with `foliageSeed` (density or spacing only, no `rotation`) it places, rotates and scales them, thinned by an optional `densityMap`, exactly as `world3d.Scatter` does for a foliage layer with that seed |
| `sampler: path` | `path`, `spacing`, `offset`, `count` | Samples points at regular arc-length `spacing` along a named `tween.BezierPath` (such as a scene's `path2d` object), shifted laterally by `offset` along the path normal (positive right, negative left) |
| `filter: density` | `input`, `density`, `densityMap`, `noiseFrequency` | Keeps each point with probability `density`, optionally scaled by a named grayscale `densityMap` and by seeded simplex noise mapped to 0–1 when `noiseFrequency` is set |
| `filter: distanceTo` | `input`, `to`, `minDistance`, `maxDistance` | Keeps the points whose nearest point in `to` is at least `minDistance` and at most `maxDistance` away |
| `filter: subtract` | `input`, `shapes` | Drops the points inside any of `shapes` |
| `filter: attribute` | `input`, `layer`, `attribute`, `values` | Keeps the points whose cell in the tilemap's tile `layer` holds a tile whose custom data `attribute` equals one of `values`; numbers compare by value |
| `filter: slope` | `input`, `minSlope`, `maxSlope` | Keeps the points whose terrain surface slope angle in degrees lies between `minSlope` and `maxSlope` (in `[0, 90]`); points outside the heightmap are dropped |
| `filter: height` | `input`, `minHeight`, `maxHeight` | Keeps the points whose terrain elevation lies between `minHeight` and `maxHeight` (may be negative); points outside the heightmap are dropped |

- `version` must be 1 (`PlacementVersion`). Unknown fields, a field the step's sampler or filter does not read, and an `input` or `to` that is not an earlier step are refused.
- A shape is a `circle` (`x`, `y`, `radius`) or a `polygon` of at least three `[x, y]` vertices, inside by the even-odd rule. Coordinates and distances are in cells (2D) or world XZ units (on a terrain heightmap, where `Y` holds world Z and `Height` holds world Y). Grid and poisson steps sample the area passed to `Points`; tiles steps sample their layer (reading a chunked infinite layer from its `StartX` and `StartY`); surface steps sample the terrain heightmap's XZ footprint; path steps sample their named `BezierPath`; shape steps sample their shapes wherever they lie.
- Transform fields work on any step: `rotation` and `scale` are `[min, max]` ranges drawn per point (degrees, and positive factors), `jitter` moves each point by a random offset inside a circle of that radius, `alignToNormal` (in `[0, 1]`) blends each point's up vector from upright `+Y` (0) to the terrain surface normal (1) when a heightmap is given, `tilt` is a `[min, max]` range of degrees in `[0, 180]` that leans each point's up axis about a horizontal axis of random direction (relative to the aligned up vector), and `heightOffset` is a `[min, max]` range of world units added to each point's terrain height (negative sinks it). `PlacementPoint.Euler3D()` converts `Rotation`, `Tilt`, `TiltAxis` and `Normal` into fixed-axis `Rz * Ry * Rx` Euler angles matching `sceneformat.ObjectDoc`, and 3D scene runners stand each object at `Height + HeightOffset`.
- Spawn fields work on any step (at most one of `prefab`, `mesh`, `tile`, or `spawn`): `prefab` spawns a prefab or instanced `*.scene.yaml`, `mesh` spawns a built-in primitive or glTF model path, `tile` spawns a global tile ID without flip flags, and `spawn` is a weighted list where each entry sets one of `prefab`, `mesh` or `tile` (`weight` defaults to 1).
- Each step forks its own `random.Stream` from `seed` by its `id`, samples from that stream and forks children of it for density, noise, transform, tilt, height offset and spawn (per point, by the point's world anchor, in seamless steps), so adding, removing or reordering steps does not move the points of the others, adding a transform or a spawn list does not move a step's points, and all arithmetic avoids fused multiply-add so the same file and inputs give bit-identical points on amd64 and arm64 alike.

### Terrain, paths, foliage and streamed cells

A single file can combine paths, terrain heightmaps, slope/height/density-map filters, surface alignment and mesh or tile spawns:

```yaml
version: 1
seed: 19
steps:
  - id: road-posts
    sampler: path
    path: road
    spacing: 4
    offset: 1.5
    prefab: post
  - id: ground
    sampler: surface
    density: 0.25
  - id: mid-band
    filter: height
    input: ground
    minHeight: 1.5
    maxHeight: 8.5
  - id: gentle
    filter: slope
    input: mid-band
    maxSlope: 30
  - id: trees
    filter: density
    input: gentle
    density: 0.9
    densityMap: forest
    rotation: [0, 360]
    scale: [0.8, 1.3]
    alignToNormal: 0.6
    spawn:
      - mesh: models/pine.glb
        weight: 3
      - mesh: models/oak.glb
```

```go
p, err := procgen.ParsePlacement(data)
points, err := p.Points(procgen.PlacementInput{
	Width:     m.Width,
	Height:    m.Height,
	Tilemap:   m,
	Heightmap: hm,
	Paths:     map[string]*tween.BezierPath{"road": roadPath},
})
```

- **Per-cell runtime streaming**: call `p.PointsForCell(in, procgen.PlacementCell{X, Y, MinX, MinY, MaxX, MaxY})` or `sceneformat.RunPlacementForCell(p, in, part, key, opts)` to evaluate the same placement file deterministically for one streamed partition cell without seam duplicates or dependence on which other cells are loaded. Seamless steps, those whose samplers are `grid`, `poisson`, `tiles`, `surface` (without `foliageSeed`) or `path` without a `count` and the filters reading only such steps, give the same world whatever the cell size: each point is sampled at a world anchor (a lattice or tile cell, a world-aligned poisson tile or 16-unit surface chunk, a path sample index) that names it and seeds its randomness, poisson spacing holds across cell borders, and each step is evaluated beyond the cell as far as the `distanceTo` filters and `jitter` downstream reach. `Points` treats its area as a window onto the same world, so cells that tile the area return its points with the same IDs. `shape` steps and steps with a `count` sample each cell on its own.
- **Scene CLI and editor preview**: run `go tool game placement run <placement.yaml> <scene.yaml>` (or `sceneformat.ApplyPlacement`) to extract scene tilemaps, `path2d` paths and terrains, load each `densityMap` the game does not pass in as a grayscale PNG beside the placement file (`sceneformat.ResolvePlacementDensityMaps`, which `RunPlacementForCell` and the editor preview call too), and write spawned props into a clearly marked generated group (`groups: [placement_generated]`, `properties: {generated: true}`), replacing previous output idempotently while leaving hand-placed objects untouched. In the editor, `OpenPlacementPreview` / `SetPlacementPreview` draws preview markers and normal ticks in the 2D and 3D viewports, reruns automatically when the placement file changes on disk or when scene paths/terrain are edited, and `ApplyPlacementPreview` commits the generated group through the undo stack.
- **Foliage compatibility**: existing `*.foliage.yaml` files keep working through `world3d.ParseFoliage` and `world3d.Scatter`; `procgen.PlacementFromFoliage(doc)` converts a `world3d.FoliageDoc` into an equivalent `Placement` pipeline (a `surface` sampler carrying each layer's own seed as `foliageSeed`, optional `slope`/`height` filters, `alignToNormal`, and mesh spawn) whose points are the instances `world3d.Scatter` places for each layer; supply a layer's density map under the layer's name in `PlacementInput.DensityMaps` or `Heightmap.FoliageDensity`.

`Points` returns the spawning steps' points in step order, each step's ordered by Y and then X, with IDs such as `trees@4,8` (a seamless step's point, named by its world anchor in every run) or `trees-0` (another step's point, `trees@1,2-0` in a `PointsForCell` run for cell (1, 2)). It returns an error naming the step's field when the placement is invalid or a required input (tilemap, layer, attribute, heightmap, density map or path) is missing or does not match the file. `ParsePlacement` and `EncodePlacement` round-trip canonical 2-space YAML byte for byte.

## Seeds

Fork a named stream for each level from the run's seed, so regenerating one floor does not change the others:

```go
streams := random.NewStreams(runSeed)
cave, _ := procgen.Cave(streams.Stream("cave-1"), caveCfg)
```

A generator advances the stream it is given. To regenerate the same level, pass a fresh stream with the same seed, or save the stream's `State()` before generating and restore it with `SetState`.
