---
title: fog
description: Hide and reveal a grid for each team.
group: UI & Gameplay
order: 78
---

`game/fog` tracks fog of war for strategy, tactics, stealth, and action games on orthogonal, isometric, staggered, and hexagonal tile grids as well as continuous 2D worlds with arbitrary `lights2d.Occluder` walls. It supports directional field-of-view cones, terrain elevation blocking, hard-edged polygon drawing, soft-edge temporally interpolated fog masks, and versioned JSON snapshots.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/fog"
```

## Teams, sources and states

A `Fog` covers a grid of cells. Each team (`fog.Team`, any `int`) sees through its vision sources: units, buildings or wards, each with a cell and a radius in cells. To each team a cell is one of three `State`s:

| State | Meaning | Drawn as |
| --- | --- | --- |
| `Unseen` | The team has never seen the cell. | `Style.Unseen`, opaque black by default |
| `Explored` | The team saw the cell before but cannot see it now. | `Style.Explored`, half-transparent black by default |
| `Visible` | One of the team's sources sees the cell now. | Uncovered |

```go
f := fog.NewFromTilemap(level, tilemap.TileSolid) // walls block sight
scout := f.AddSource(fog.Source{Team: player, Col: 4, Row: 6, Radius: 7})
f.Update()
```

- `NewFromTilemap(m, mask)` copies the map's size, tile size, and projection (`Orientation`, `StaggerAxis`, `StaggerIndex`, `HexSideLength`), and makes every cell whose tilemap flags include a bit of `mask` opaque. `New(width, height, tileWidth, tileHeight)` starts from an empty orthogonal grid (it panics on a negative size, a grid with exactly one zero size, or more than `MaxCells` cells); set `Orientation` and stagger fields if building a non-orthogonal fog without a tilemap, and use `SetOpaque` to change one cell later, such as when a door opens.
- On orthogonal and isometric grids, a cell `dx` columns and `dy` rows from a source is in range when `dx*dx+dy*dy <= Radius*Radius+Radius`, which rounds the disc (staggered grids evaluate the same rounded disc in their underlying diamond lattice). On hexagonal grids, a cell is in range when its `HexDistance` from the source is at most `Radius`. Radius 0 sees only the source's own cell, and a source outside the grid sees nothing.
- Opaque cells block sight by symmetric shadowcasting with exact integer slopes (4 quadrants on orthogonal/isometric/staggered grids, 6 axial sextants on hexagonal grids): a floor cell A sees a floor cell B exactly when B sees A, and the result never depends on floating-point rounding, so every client in a lockstep match computes the same fog. An opaque cell is itself seen when sight reaches it, so walls show at the edge of vision.
- Sources of the same team share vision; other teams' sources reveal nothing to it.

## Directional cones and terrain elevation

`Source` supports optional directional vision cones and elevation-aware sightlines across orthogonal, isometric, staggered, and hexagonal grids:

```go
f.SetElevationRect(4, 0, 1, 8, 2) // height-2 ridge blocks low ground behind it
guard := f.AddSource(fog.Source{
	Team:      player,
	Col:       2,
	Row:       4,
	Radius:    7,
	Angle:     0,           // facing +X (radians; pi/2 is +Y)
	Spread:    math.Pi / 2, // 90-degree cone; <= 0 or >= 2*pi means 360 degrees
	Elevation: 2,           // height offset added to Fog.Elevation(Col, Row)
})
_ = guard
f.Update()
```

- When `0 < Spread < 2*pi`, only cells inside `[Angle - Spread/2, Angle + Spread/2]` (handling wrap-around across `±pi`) plus the source's own cell are revealed, while preserving symmetric obstacle shadowcasting inside the cone. On isometric, staggered, and hexagonal maps, cone directions match the map's projected world coordinates.
- `SetElevation(col, row, h)` and `SetElevationRect(col, row, w, h, elev)` assign per-cell terrain elevation (default 0; `Elevation(col, row)` reads it). A source's effective sight height is `f.Elevation(s.Col, s.Row) + s.Elevation`: cells strictly higher than that block sight beyond them so high ground sees over lower terrain while low ground is blocked behind cliffs. Like opaque walls, the blocking cliff cell itself is still seen when sight reaches it.

## Updating as units move

Move sources during a fixed step and call `Update` once before reading or drawing the fog:

```go
loop.Update = func(dt time.Duration) {
	moveUnits(dt)
	for _, u := range units {
		f.MoveTo(u.Vision, u.Pos) // or f.Move(id, col, row)
	}
	f.Update()
}
```

- `Update` recomputes only the teams whose sources or opaque cells changed since the last call, adds what they see to what they have explored, and reports whether any team's fog changed.
- `SetSource` changes a source's team, cell or radius at once; `RemoveSource` drops it when a unit dies, and the team keeps what it explored.
- `State`, `Visible` and `Explored` answer for a cell, and `VisibleAt(team, p)` for a world point, such as to hide enemy units in the fog. `CellAt(p)` turns a world point into a cell using the fog's `TileWidth`, `TileHeight`, and projection (`Orientation`, `StaggerAxis`, `StaggerIndex`, `HexSideLength`), matching `tilemap.Tilemap.WorldToTile`.
- `Explore`, `ExploreRect` and `ExploreAll` mark cells explored without making them visible (a scouting report or a revealed landmark), `Forget` clears everything a team explored except what it sees now, and `ExploredCount` counts its explored cells.
- `Revision(team)` grows whenever a team's visible or explored cells change, and every team gets a fresh one when the fog is loaded, so a minimap or a cached fog image redraws only when it differs. Revisions come from one counter shared by every fog in the program, so a fog loaded in place of another, even through `save.Store.Load`, never repeats a revision a cache has already seen.

## Drawing over the map

Draw the fog after the tilemap and the units, under the same camera transform:

```go
d.Save()
cam.Apply(d)
level.Draw(d, cam)
drawUnits(d)
f.Draw(d, player, cam, fog.DefaultStyle())
d.Restore()
```

`Draw` fills one path over the unseen cells and one over the explored cells and leaves visible cells uncovered: horizontal runs of rectangles on orthogonal grids, aligned tile diamonds on isometric and staggered grids, and aligned pointy-top or flat-top hexagons on hexagonal grids matching `tilemap.Tilemap`'s projection. Like `Tilemap.Draw`, it uses the camera only to skip cells outside `cam.VisibleBounds()`, and a nil camera draws the whole grid. A `Style` color with zero alpha leaves those cells uncovered, such as `fog.Style{Unseen: core.RGB(0x000000)}` for a game without remembered terrain.

### Soft-edge feathered and time-interpolated masks

`FogMask` maintains a per-team premultiplied RGBA `core.ImageSource` that smoothly fades between `Unseen`, `Explored`, and `Visible` over `Step(dt)` (exponential `FadeExponential` or linear `FadeLinear`) and optionally feathers edges with a separable Gaussian blur (`BlurRadius`):

```go
mask := fog.NewFogMask(f, fog.MaskOptions{
	FadeMode:   fog.FadeExponential,
	FadeSpeed:  8,
	BlurRadius: 2,
	Scale:      4,
})
mask.Step(dt.Seconds())
f.DrawSoft(d, player, cam, mask)
```

- `Step(dt)` and `StepTeam(team, dt)` ignore non-positive, `NaN`, and infinite `dt` values and snap cleanly on large finite steps; `Snap()` and `SnapTeam(team)` converge immediately (such as after loading a save).
- `FogMask` automatically tracks its attached `Fog`'s grid dimensions and projection fields (resizing and re-baking if `UnmarshalJSON` loads a different grid size or projection fields change). On projected isometric, staggered, and hexagonal maps, mask dimensions are derived from projected world bounds in tile units with at least 4 samples per tile so every tile has interior coverage.
- `ImageSource(team)` exposes the cached texture directly, `SetStyle` updates colors without resetting fade progress, `VisibilityAt` / `ExploredAt` return smoothed `[0, 1]` factors per cell, and `DrawSoft` ignores nil arguments or a mask belonging to a different `Fog`.

## Continuous world-space fog (`WorldFog`)

For non-grid 2D worlds with arbitrary polygon or segment walls, `WorldFog` computes visibility polygons with `lights2d.VisibilityPolygon` against `[]lights2d.Occluder` and maintains explored vs. currently visible regions in a world-aligned mask texture:

```go
wf := fog.NewWorldFog(
	core.Bounds{Size: core.Size{Width: 640, Height: 360}},
	fog.WorldFogOptions{Resolution: 1, BlurRadius: 2},
)
wf.SetOccluders([]lights2d.Occluder{
	lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 200, Y: 100}, Size: core.Size{Width: 20, Height: 120}}),
})
wf.AddSource(fog.WorldSource{Team: player, X: 120, Y: 160, Radius: 180, Angle: 0, Spread: math.Pi / 2})
wf.Update()
wf.Step(dt.Seconds())
wf.Draw(d, player, cam)
```

- `StateAt(team, x, y)`, `VisibleAt`, and `ExploredAt` query world coordinates immediately after `Update()`.
- `ResetExplored(team)` and `ResetAllExplored()` clear remembered terrain except regions currently visible to active sources, matching `Fog.Forget`; `ExploreAll(team)` marks the full bounds explored.
- Invalid or non-positive bounds produce an inactive `WorldFog` whose queries report `Unseen` and whose `Draw` emits nothing; huge bounds or resolutions are automatically capped to `MaxMaskDim` and `MaxMaskPixels`.

## Saving

A `Fog` marshals to versioned JSON text, so it goes into a `save.Store` slot inside the game's own state:

```go
type saved struct {
	Units []unitSave `json:"units"` // each unit keeps its fog.SourceID
	Fog   *fog.Fog   `json:"fog"`
}

store.Save("slot1", saved{Units: units, Fog: f})

var s saved
store.Load("slot1", &s) // s.Fog sees and has explored exactly what f did
```

```json
{"version":2,"width":3,"height":2,"tileWidth":8,"tileHeight":8,"opaque":[".#.","..."],"nextSource":2,"sources":[{"id":1,"team":2,"col":2,"row":1,"radius":1},{"id":2,"team":1,"col":0,"row":0,"radius":0}],"teams":[{"team":1,"explored":["#..","..."]},{"team":2,"explored":[".##",".##"]}]}
```

- The snapshot (`FormatVersion = 2`; version 1 snapshots remain loadable) holds the grid and tile size, optional projection fields (`orientation`, `staggerAxis`, `staggerIndex`, `hexSideLength`, omitted on orthogonal grids), opaque cells, optional per-cell `elevation` rows (omitted when all cells are 0), sources with their IDs and optional `angle`, `spread`, and `elevation` fields, and each team's explored cells as rows of `.` and `#`, one string per grid row. Visible cells are not stored: loading recomputes them from the sources, elevation, and opaque cells.
- The same fog always writes the same bytes: fields in a fixed order, sources by ID, teams in increasing order, and no timestamps. Loading and saving again changes nothing.
- Loading keeps source IDs and the next ID to hand out, so a unit's saved `fog.SourceID` still moves its source.
- Loading refuses unknown fields, a missing version, a newer version (`ErrFutureVersion`), v2 fields (`elevation`, source `angle`/`spread`/`elevation`) in a version 1 snapshot, rows that disagree with the grid size, negative source `spread`, sources or teams out of order or repeated, a source ID of 0 or above `nextSource`, a source whose team has no explored grid, grids larger than `MaxCells`, and grids with exactly one zero size; every other error wraps `ErrInvalidSnapshot`, and a refused snapshot leaves the fog unchanged.
