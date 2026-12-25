---
title: tilemap
description: Load Tiled and LDtk maps, follow the player with a camera and query tiles.
group: 2D Games
order: 41
---

`game/tilemap` draws orthogonal, isometric, staggered, and hexagonal tiled worlds with camera frustum culling, loads Tiled `.tmx`/`.tmj` maps (with embedded or external `.tsx`/`.tsj` tilesets and animated tiles) and YAML tilesets (`*.tileset.yaml`), queries tile collision flags and rays, and drives a 2D camera with smoothing, clamping, and screen shake.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/tilemap"
```

## Camera

`Camera` maps world coordinates onto a view of `Width` by `Height` points centered on `(X, Y)`, scaled by `Zoom` (`<= 0` behaves as `1`), and rotated clockwise by `Rotation` radians:

```go
bounds := m.WorldBounds()
cam := &tilemap.Camera{
	Width:  320,
	Height: 180,
	Zoom:   1,
	Bounds: &bounds,
}
```

### Following, clamping, and shaking

Advance camera follow and shake inside `gameloop.Loop.Update`:

```go
// Exponentially smooth toward player (smoothing <= 0 snaps immediately)
cam.Follow(playerPos, 8, dt)

// Advance active screen shake
cam.Update(dt)

// Trigger a deterministic shake on impact
if tookDamage {
	cam.Shake(6, 250*time.Millisecond)
}
```

- `Clamp()` keeps `VisibleBounds()` inside `Bounds` when set; if the world is smaller than the view on an axis, the camera centers on `Bounds` along that axis. `Follow` calls `Clamp` automatically.
- `Shake(intensity, duration)` applies a deterministic displacement seeded by `ShakeSeed` (decays quadratically to zero over `duration`; non-positive arguments cancel any active shake). Inspect the current offset with `ShakeOffset()`.
- **Trauma shake**: call `cam.AddTrauma(amount)` (clamped to `[0, 1]`, additive across multiple hits) to drive smooth, deterministic noise-based translation and roll proportional to `trauma²` seeded by `ShakeSeed`, configured with `Camera.ShakeProfile` (`MaxOffset`, `MaxRoll`, `Frequency`, `Decay`; zero uses `DefaultShakeProfile()`). `cam.Update(dt)` decays trauma linearly to exact zero; inspect with `Trauma()`, `ShakeOffset()`, and `ShakeRoll()`, or reset immediately with `SetTrauma(0)`.
- Convert coordinates with `WorldToView(p)` and `ViewToWorld(p)`, and inspect the axis-aligned visible world box with `VisibleBounds()`.
- **Cursor-anchored zoom, zoom interpolation, and pixel snapping**: call `cam.ZoomAt(viewPoint, newZoom)` or `cam.ZoomBy(viewPoint, factor)` to keep the world point beneath `viewPoint` invariant across zoom and rotation (clamping to `Bounds` when set). Pair `cam.BeginStep()` / `cam.ResetInterpolation()` with `cam.InterpolatedPose(alpha)` and `cam.InterpolatedZoom(alpha)` for smooth fixed-step camera interpolation. Set `cam.PixelSnap = true` to snap view-space translation in `Apply`, `WorldToView`, `ViewToWorld`, and `VisibleBounds` to integer points, and read the fractional remainder in `[-0.5, 0.5]` via `cam.SubpixelOffset()`.

### Follow rig (`CameraRig`)

For platformers and top-down cameras that need drag margins, velocity look-ahead, target offset, separate position/rotation/zoom smoothing, or smoothed room-bounds transitions, wrap a `*Camera` in a `CameraRig`:

```go
rig := &tilemap.CameraRig{
	Camera:        cam,
	Offset:        core.Point{Y: -16},
	DeadZone:      tilemap.DragMargins(0.1, 0.15, 0.1, 0.2), // or centered core.Bounds{Size: core.Size{Width: 0.2, Height: 0.2}}
	LookAhead:     core.Point{X: 0.25},
	MaxLookAhead:  48,
	PositionSpeed: 8,
	ZoomSpeed:     4,
	LimitSpeed:    6,
}

// On spawn or room cut:
rig.Snap(playerPos, 0)

// Each fixed step in gameloop.Loop.Update (zero heap allocations):
rig.Step(playerPos, playerVel, playerRot, dt)
cam.Update(dt)
```

- `DeadZone` defines a view-fraction dead zone (centered when `Origin` is zero, or asymmetric via `DragMargins(left, right, top, bottom)`): small target movements inside the dead zone leave the camera still.
- `LookAhead` leads ahead of `targetVel` (capped to Euclidean length `MaxLookAhead`) and smoothly settles back to zero when the target stops.
- `PositionSpeed`, `RotationSpeed` (when `FollowRotation` is true, turning along the shortest arc across `±π`), `ZoomSpeed` (easing toward `rig.SetZoom(z)`), and `LimitSpeed` (easing smoothly whenever `cam.Bounds` changes) use frame-rate-independent exponential smoothing (`<= 0` snaps immediately). `Camera.Follow` remains unchanged for simple exponential chasing.

### Two-finger pan and pinch

`ApplyPinchPan` applies an `input.GestureRecognizer`'s two-finger state in one step: it zooms by the change in the fingers' spacing and moves the camera so the world point under their midpoint stays under it.

```go
g.Update(dt) // the game's input.GestureRecognizer
if cam.ApplyPinchPan(g) && cam.Bounds != nil {
	cam.Clamp() // ApplyPinchPan does not clamp
}
```

It reports whether two fingers were down and does nothing otherwise. The `TwoFingerGesture` interface it takes needs only `Pan`, `PinchCenter` and `PinchStepScale`, so a replay or a test can drive the camera without real touches. The shake offset does not affect the calculation.

### Applying the camera during draw

Wrap world-space drawing in `d.Save()` / `d.Restore()` and call `cam.Apply(d)` before drawing tilemaps and world sprites:

```go
d.Save()
cam.Apply(d)
m.Draw(d, cam)
actorsBatch.Draw(d)
d.Restore()
```

Passing `cam` to `m.Draw(d, cam)` or `m.DrawLayer(d, layer, cam)` visits only the columns and rows intersecting `cam.VisibleBounds()`.

## Loading Tiled maps

`LoadTiled` parses Tiled XML (`.tmx`) and JSON (`.tmj`) maps into the same `*Tilemap`, auto-detecting the format from the input bytes. It supports embedded and external `.tsx`/`.tsj` grid and image-collection tilesets (including per-tile images, optional sub-rectangles, `tileoffset`, `objectalignment`, and cross-format references such as a `.tmx` map using a `.tsj` tileset or a `.tmj` map using a `.tsx` tileset), CSV, legacy XML `<tile>`, and base64 tile data (uncompressed, `zlib`, and `gzip`) on both finite layers and infinite-map chunks, map `backgroundcolor`, `renderorder` (honored across orthogonal dense, chunked, and statically cached tile layers), and `parallaxoriginx`/`parallaxoriginy`, image layers, nested group layers, layer `tintcolor` (multiplied across nested groups), Tiled Wang sets (`wangsets` in `.tmj`/`.tsj` and `.tmx`/`.tsx`) and per-tile probabilities, GID flip bits (`FlipHorizontal`, `FlipVertical`, `FlipDiagonal`), object layers (including drawn tile objects with `draworder`, text objects as data, and external `.tx`/`.tj` object templates), typed custom properties, animated tiles, and the collision shapes drawn on tiles in Tiled's collision editor. `zstd` compression is refused with a `*loaderr.Error` pointing at the file, line, and fix hint.

```go
//go:embed resources/maps/*.tmx resources/maps/*.tsx resources/maps/*.tx
var mapFS embed.FS

raw, err := mapFS.ReadFile("resources/maps/level1.tmx")
if err != nil {
	return err
}

m, err := tilemap.LoadTiled(raw, tilemap.TilesetLoader{
	LoadTileset: func(source string) ([]byte, error) {
		return mapFS.ReadFile("resources/maps/" + source)
	},
	LoadTemplate: func(source string) ([]byte, error) {
		return mapFS.ReadFile("resources/maps/" + source)
	},
	LoadImage: func(imagePath string) (core.ImageSource, error) {
		return core.Src("asset:maps/" + path.Base(imagePath)), nil
	},
})
if err != nil {
	return err
}
```

Existing callers that set `TilesetLoader.LoadJSON` continue to work for both `.tsj` and `.tsx` tilesets when `LoadTileset` is nil.

### Image-collection tilesets, tile objects, templates, and text objects

- **Image-collection tilesets**: tilesets with per-tile `<image>` entries load into `Tileset.TileImages` (`map[uint32]TileImage`, keyed by 0-based local tile ID), preserving each tile's own width, height, and optional sub-rectangle (`X`, `Y`, `Width`, `Height`) with paths resolved relative to external tilesets. `Tileset.TileOffsetX`/`TileOffsetY` shift rendered tiles on both tile layers and tile objects, and `Tileset.ObjectAlignment` (`ObjectAlignmentUnspecified`, `TopLeft`, `Top`, `TopRight`, `Left`, `Center`, `Right`, `BottomLeft`, `Bottom`, `BottomRight`) controls tile-object anchoring (`BottomLeft` by default on orthogonal/staggered/hex maps, `Bottom` on isometric maps).
- **Drawing tile objects and layer tints**: `m.Draw(d, cam)` interleaves `ObjectLayer`s with tile and image layers in Tiled's layer order, drawing every visible `ObjectTile` via `m.DrawObjectLayer(d, layer, cam)` with layer visibility, opacity, `TintColor`, offset, parallax, `DrawOrder` (`"topdown"` default stable-sorts by ascending `Y` without mutating `Objects`; `"index"` preserves slice order), object size, clockwise `Rotation`, GID flip bits, `tileoffset`, `objectalignment`, and camera frustum culling. `TileLayer.TintColor`, `ImageLayer.TintColor`, and `ObjectLayer.TintColor` multiply each layer's pixels when set (set `Tinted: true` alongside `TintColor: 0` to distinguish transparent `#00000000` from untinted).
- **Layer parallax**: `ParallaxX` and `ParallaxY` on `TileLayer`, `ImageLayer`, and `ObjectLayer` default to `1` (scroll with the world camera); `0` fixes the layer to the screen against camera translation, values between `0` and `1` scroll slower for distant backdrops, and values above `1` scroll faster for foregrounds. Group-layer parallax factors multiply into child layers (so `0` on either parent or child fixes the child), and `EncodeTiled` writes every non-`1` factor including `0`. `LoadTiled`, `LoadLDtk`, `NewTileLayer`, `NewChunkedTileLayer`, `NewImageLayer`, and `NewObjectLayer` initialize `ParallaxX: 1, ParallaxY: 1, HasParallax: true`; on hand-built struct literals with `HasParallax: false`, a zero factor defaults to `1` (set `HasParallax: true` to fix an axis at `0`). `LoadTiled` reads a map's `parallaxoriginx`/`parallaxoriginy` into `Tilemap.ParallaxOrigin`, the point where parallax layers line up with the map, and `EncodeTiled` writes it back.
- **Object templates (`.tx` / `.tj`)**: when an object references a template, `LoadTiled` loads it through `TilesetLoader.LoadTemplate` (caching each template once per map), merges the template's fields, shape, and custom properties with the instance's overrides, and remaps any template tileset GIDs into the map's tilesets (reusing an already-loaded external tileset when the canonical path matches).
- **Text objects**: Tiled `<text>` / `"text"` objects load with `Shape == ObjectText` and `Object.Text` (`*TextObject`: `Text`, `FontFamily`, `PixelSize`, `Wrap`, `Color`, `Bold`, `Italic`, `Underline`, `Strikeout`, `Kerning`, `HAlign`, `VAlign`) as structured data for game-side rendering.
- **Typed tile collision objects**: collision objects drawn in Tiled's tile collision editor that carry a `type` / `class` name (in `.tmj`/`.tsj` or `.tmx`/`.tsx`) also populate `Tileset.PhysicsLayers` and `Tileset.TilePhysics` under that layer name (honoring optional object properties `oneWay`, `velocityX`, `velocityY`, `angularVelocity`, `friction`, `restitution`, and `material`), while remaining available in `Tileset.Shapes` for untyped callers.

### Building tilemaps in code

For procedural maps or tests, build a tileset with `NewGridTileset` or `NewAtlasTileset` and populate a `Tilemap` directly:

```go
ts := tilemap.NewGridTileset(1, core.Src("asset:tiles.png"), 16, 16, 8, 64)
m := tilemap.New(40, 20, 16, 16, ts)
ground := tilemap.NewTileLayer("ground", 40, 20, nil)
m.Layers = append(m.Layers, ground)
m.SetTile(0, 5, 19, 1) // layer 0, col 5, row 19 -> GID 1
```

Look up layers and objects by name with `m.Layer("ground")` and `m.ObjectLayer("spawns")`. Read typed custom properties on maps, layers, tilesets, tiles (`m.TileProperties(gid)`), and objects via `Properties` helpers (`Bool`, `Int`, `Float`, `String`, `Color`, `File`, `ObjectID`, `Has`). `m.TileClass(gid)` returns a tile's Tiled class (`class`, or `type` from Tiled 1.10 and before 1.9), which `EncodeTiled` writes back; `m.TileTags(gid)` returns a tile's LDtk enum tags, sorted, or its Tiled class as the only tag; and `m.TileRawData(gid)` returns a tile's LDtk `customData` string. For polygon/polyline objects, `obj.WorldPoints()` returns vertices translated by `(obj.X, obj.Y)`.

Objects drawn as collision geometry become [physics](physics.md) shapes with `obj.PhysicsShape()`, and `layer.PhysicsBodies()` returns a static `physics.Body` per object, moved by the layer's offset, with the object's ID, its type as `Tag` and the object itself as `UserData`. Hidden objects count, since collision layers are often hidden:

| Tiled object | Shape |
| --- | --- |
| Rectangle | `Box`, or a `Polygon` when rotated |
| Ellipse | `Circle` when round, otherwise an 8-vertex `Polygon` inscribed in it |
| Polygon | `Polygon` when convex with at most 8 vertices, otherwise a closed `Chain` along its outline |
| Polyline | `Segment` for two points, otherwise an open `Chain` |
| Point, tile | none |

```go
for _, ground := range m.ObjectLayer("collision").PhysicsBodies() {
	rigid.AddBody(physics.NewStaticRigidBody(ground.Shape))
}
```

A missing layer returns no bodies. Like the objects themselves, the bodies are in the map's local coordinates; for a map placed by `Origin`, move each shape with `ground.Shape.Translated(float32(m.Origin.X), float32(m.Origin.Y))`.

## Tiled Wang sets and multi-terrain autotiling

`LoadTiled` parses Tiled `wangsets` (`corner`, `edge`, and `mixed`) from embedded `.tmj`/`.tmx` and external `.tsj`/`.tsx` tilesets into `Tileset.WangSets`, together with each terrain color (`WangColor`: `Name`, `Color`, `Tile`, `Probability`, `Class`, `Properties`), each tile's 8-slot clockwise `WangID` (`[Top, TopRight, Right, BottomRight, Bottom, BottomLeft, Left, TopLeft]`), and per-tile selection weights (`Tileset.TileProbabilities` / `Tileset.TileProbability`).

Use `m.SetTerrain` and `m.SetTerrainRect` to paint multi-terrain transitions (such as grass, dirt, water, and cliffs) with Tiled's terrain brush semantics across orthogonal and isometric maps as well as dense and sparse chunked layers:

```go
ws := m.WangSet("Terrains") // or ts.WangSet("Terrains") / ts.WangSetAt(0)
grass, _ := ws.ColorIndex("Grass")
dirt, _ := ws.ColorIndex("Dirt")
water, _ := ws.ColorIndex("Water")

rng := random.New(42)
m.SetTerrainRect(0, 0, 0, m.Width, m.Height, ws, grass, rng)
m.SetTerrain(0, 4, 3, ws, dirt, rng)
m.SetTerrainRect(0, 6, 2, 3, 3, ws, water, rng)
```

- **Corner, edge, and mixed sets**: `WangCorner` matches the four tile corners, `WangEdge` matches the four tile edges, and `WangMixed` matches all eight slots. Existing neighbors whose shared corners or edges change are updated automatically, including multi-hop transitions (for example creating a dirt shoreline ring when painting water onto grass in a tileset without direct grass-to-water tiles).
- **Deterministic probability selection**: when multiple tiles tie for the best match, `SetTerrain` and `SetTerrainRect` choose weighted by tile probability from `*random.Stream` (or any `TerrainRand`, so the same seed always picks the same variants). Pass `rng == nil` for deterministic lowest-`TileID` selection.
- **Code-defined blobs**: `AutotileSet`, `ApplyAutotile`, `SetAutotile`, `ApplyAutotileRect`, and `ReconcileChunkAutotile` (with terrain wrappers `ApplyTerrainRect` and `ReconcileChunkTerrain`) handle 4-bit (16-tile), 8-bit corner-gated (47-tile) and 4-bit corner (16-tile, `AutotileCorner`) single-terrain blobs, including O(chunkSize) cross-chunk seam reconciliation when chunks stream in or out. `AutotileSet.Edge = AutotileEdgeExtend` counts cells beyond a bounded layer's edge as the terrain. On staggered and hexagonal maps the masks use the neighbors Tiled's terrain brush does, which `Tilemap.AutotileNeighbors` lists; `Tilemap.AutotileMask` computes the mask for such a map. `ApplyCornerAutotile` (`ApplyTerrainCorners` for a named terrain) paints a corner terrain from a function that tells which corners hold it, as Tiled's corner Wang brush does, so a lone corner or a line one corner thick keeps its shape; `TerrainCorner` reads the corners back from the painted tiles. `ApplyAutotile` instead derives them from the cells that hold terrain.

## YAML tilesets

A YAML tileset (`*.tileset.yaml`, `TilesetDoc`) says once what each tile is, and the maps that use it only place tiles. Scene files place its tiles in layered grids or single-grid inline tilemaps ([Editor & Scene Format](editor.md#tilemaps)). It cuts its tiles from a grid image (`image`, `columns`, `tileCount`, optional `spacing` and `margin`) or takes them from frames of a sprite atlas (`atlas`, `frames` in local ID order). A tile's local ID is its index in the grid, row by row from the top left, or in `frames`, from 0.

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/tileset.v1.json
version: 1
name: cave
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 4
tileCount: 8
terrains:
  - name: rock
    mode: cardinal
tiles:
  - id: 0
    solid: true
    terrain: rock
  - id: 1
    solid: true
    properties:
      friction: 0.5
    terrain: rock
    neighbors: [east]
  - id: 2
    shapes:
      - kind: polygon
        points: [[0, 16], [16, 0], [16, 16]]
  - id: 4
    animation:
      - tile: 4
        duration: 200ms
      - tile: 5
        duration: 200ms
```

`tiles` lists the tiles that carry more than their picture, in ascending ID order:

| Field | Meaning |
| --- | --- |
| `name` | Optional human-readable tile name shown in inspectors and tools |
| `solid`, `oneWay`, `flags` | `TileSolid`, `TileOneWay` and any further `TileFlags` bits the game defines, set on the tile with `SetFlags`; `*Tilemap` implements `physics.TileGrid` and `physics.TileGridOrigin`, so a tile marked `solid` collides through `physics.MoveAndSlide` directly |
| `weight` | Optional non-negative variant weight loaded into `Tileset.TileProbabilities` |
| `properties` | Custom properties, each a bool, an integer, a number or a string, as `TileProperties` returns them; the tileset has its own `properties` too |
| `data` (`version: 2`) | Typed custom data map keyed by names declared in top-level `customData` (`int`, `float`, `bool`, `string` with optional `enum` and `default`); validated on load with located `*loaderr.Error` field paths |
| `ySortOriginY` (`version: 2`) | Optional vertical Y-sort origin offset in points relative to the cell's bottom edge when Y-sorting is enabled |
| `alternatives` (`version: 2`) | Alternative variants of the tile in ascending `alt` (>= 1) order, each with optional `flipH`, `flipV`, `flipD`, `tint` (`#rrggbb` or `#rrggbbaa`), `z`, `ySortOriginY`, `textureOriginX`/`textureOriginY`, `weight` (non-negative, omitted defaults to 1, `0` excluded from weighted picks), `data` overrides, and `shapes` overrides |
| `shapes` | Collision shapes in the tile's coordinates: `rect` and `ellipse` by `x`, `y`, `width` and `height`, `polygon` (3 points or more) and `polyline` (2 or more) by `points`, each with optional `name`, `type` and `properties`; they load into `Tileset.Shapes` as Tiled's collision editor's do, for [tileshape](tileshape.md) |
| `physics` (`version: 2`) | Per-physics-layer collision map keyed by a name declared in top-level `physicsLayers`: each entry holds `shapes`, optional `oneWay`, constant surface velocity (`velocityX`, `velocityY`, `angularVelocity`) for conveyor or spinning tiles, and an optional `material` path overriding the layer default |
| `navigation` (`version: 2`) | Per-navigation-layer walkable `polygon` (in tile coordinates, 3+ points), or `polygons`, a list of separate ones such as the two walkways of a bridge with rails, with optional `area` and `flags` overrides, keyed by a name declared in top-level `navigationLayers`, consumed by [`navbake.FromTilemapLayers`](navbake.md#baking-from-a-tilemap) |
| `animation` | Frames of `tile` and positive `duration` (such as `150ms`) that `Update` cycles through |
| `animationSpeed` (`version: 2`) | Optional non-negative playback speed multiplier for `animation` (omitted defaults to `1.0`, `0` starts paused) |
| `animationMode` (`version: 2`) | Optional phase mode for `animation`: `default` (lockstep across cells) or `random_start` (deterministic per-cell `(col, row)` phase offset) |
| `terrain`, `neighbors` | The terrain set from `terrains` the tile belongs to, and the directions (`north`, `east`, `south`, `west`, and for a `blob` terrain also `northeast`, `southeast`, `southwest`, `northwest`) in which a cell of the same terrain lies next to it; a corner is listed only with both edges beside it (`northeast` with `north` and `east`), since it matches only when they do. A `corner` terrain lists only the corners inside the terrain |

Version 2 tilesets (`version: 2`, schema `https://nsgo.games/schemas/tileset.v2.json`) add top-level `physicsLayers` (`name`, `layer`, `mask`, default `material`), `navigationLayers` (`name`, `flags`), typed `customData` (`name`, `type`, optional `enum`, optional `default`), and `scenes` (`id`, `scene`, optional `displayFrame`, `align`, `offsetX`/`offsetY`, `overrides`) alongside per-tile `data`, `ySortOriginY`, and `alternatives`. Existing version 1 tilesets stay valid unchanged and refuse version 2 keys. A version 2 tileset that defines only `scenes` may omit `image` and `atlas`.

- **Typed custom data**: `m.CustomDataLayers()`, `m.CustomDataLayer(name)`, `m.TileData(gid, name)` (plus typed `TileDataInt`, `TileDataFloat`, `TileDataBool`, `TileDataString`), `m.TileCellData(cell, name)`, and `m.TileDataAt(layerIndex, col, row, name)` resolve alternative overrides first, then the base tile's `data`, then the layer's declared `default`. Untyped `properties` stay available for free-form extras.
- **Alternative tiles**: place cells with `m.SetTileAlt(layerIndex, col, row, gid, alt)` or `m.SetTileCell` (or `12a1` / `12hva1` cell text in scene tile layers), or pick weighted variants deterministically with `ts.PickWeightedAlt(localID, rng)` and `ts.PickWeightedTile(localID, rng)` (honoring base `TileProbability` and alternative `Probability`, excluding weight `0`, and working with `*random.Stream` / `TerrainRand`). Rendering composes alternative flips with cell flips in D4, multiplies alternative `tint` with layer tint and scene modulate, shifts placement by `textureOriginX`/`textureOriginY`, sorts by `z` (and interleaves with layer objects in `sceneformat` via `m.HasAltZ()` / `m.DistinctZs()` / `m.DrawZ`), and applies `ySortOriginY` during Y-sorting (`m.TileCellSortOriginY`, `m.TileCellShapes`).
- **Scene tiles**: `m.SceneTile(gid)` and `m.HasSceneTiles()` inspect declared scene tiles (including optional `align`: `topLeft`, `center`, or `bottomCenter`, `offsetX`/`offsetY`, and per-object `overrides`); `m.OnTileChange(fn)` notifies listeners when `SetTile`, `SetTileAlt`, `SetTileCell`, `SetPattern`, `FillRect`, `PutChunk`, or `RemoveChunk` updates cells. When built through `sceneformat.Build` or `BuildWithPersistence`, scene tiles are instanced as `<layer>/<col>_<row>` child objects with alignment, offsets, overrides, `TileAlternative` tint/Z/flip/offset, working components, lights, and connections; `Tilemap.SetTile`/`SetTileAlt` update them dynamically at run time, and setting `BuiltScene.Persistence` (plus `BuiltScene.CaptureSceneTileState`) preserves `save.ObjectState` across `RemoveChunk`/`PutChunk` streaming cycles.
- **Physics and navigation layers**: when building a tileset with `m.AddTilesetDoc(doc, firstGID, assets)`, supply `TilesetAssets.LayerMask` to resolve named physics layer/mask strings into `physics.LayerMask` bitmasks and `TilesetAssets.PhysicsMaterial` to resolve material paths into `TileMaterial` friction/restitution values. At runtime, `m.PhysicsLayers()`, `m.PhysicsLayer(name)`, `m.TilePhysics(gid, layer)`, `m.NavigationLayers()`, `m.NavigationLayer(name)`, and `m.TileNavigation(gid, layer)` query these layers with GID flip bits already applied to shapes, polygons, and surface velocities.

A terrain's `mode` is `cardinal`, which matches the four edge neighbours (16 tiles, `Autotile4`), `blob`, which also matches a corner when both edges beside it match (47 tiles, `Autotile8`), or `corner` (`version: 2`), which matches the four corners of the cell like Tiled's corner Wang set and Godot's match-corners mode (16 tiles, `AutotileCorner`); a corner lies inside the terrain when the three other cells sharing it hold the terrain too. `edge: extend` (`version: 2`) counts cells beyond the map's edge as the terrain, so terrain running to the border keeps its interior tiles there; the default, `empty`, gives it edge tiles. Optional `default` names the local tile ID used when a cell's neighbour mask has no mapped tile; when omitted, the tile of the terrain that lists no neighbours (mask `0`) is the default. No two tiles of a terrain may list the same neighbours.

`ParseTileset` refuses unknown keys and every rule above with a `*loaderr.Error` at the line at fault, and `EncodeTileset` writes the canonical form, so loading and saving a tileset changes no byte; `LoadTilesetFS` reads one from an `fs.FS`. `m.AddTilesetDoc(doc, firstGID, assets)` builds it into a `Tileset` of `m` whose GIDs start at `firstGID`, resolving its image through `TilesetAssets.Image` (a `core.ImageSource{URI: path}` when nil) or its atlas through `TilesetAssets.Atlas`, and sets its tiles' flags on the map:

```go
doc, err := tilemap.LoadTilesetFS(os.DirFS(projectDir), "tilesets/cave.tileset.yaml")
if err != nil {
	return err
}
m := tilemap.New(40, 23, 16, 16)
if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{}); err != nil {
	return err
}
// Autotile a layer with the rock terrain, or paint a single terrain cell with neighbor updates.
m.ApplyTerrain(0, "rock")
m.SetTerrainTile(0, 4, 3, "rock", true)
```

Each terrain becomes a `Terrain` in `Tileset.Terrains` (also buildable directly from a `TilesetDoc` via `doc.Terrain(name, firstGID)`), whose `Autotile` maps neighbour masks to GIDs for `ApplyAutotile` and `SetAutotile` and whose `Contains` tells its tiles apart. `ApplyTerrain` and `SetTerrainTile` look up the named terrain on the map and run `ApplyAutotile` / `SetAutotile` directly. `ValidTerrainMask`, `ToggleTerrainMask`, `TerrainMaskNeighbors` and `TerrainNeighborsMask` convert and edit neighbour bitmasks while preserving 4-bit and 8-bit corner-gating rules. `TilesetFrame(doc, atlas, id)` gives where a tile lies in its image, as an editor's palette shows it.

## Tile patterns

`TilePattern` is a reusable sparse multi-cell stamp (`Width`, `Height`, `Cells`) that preserves raw GIDs, D4 flip bits, and `Alt` IDs across both dense and sparse chunked layers:

- **Capture and stamp**: `m.CopyRect(layerIndex, col, row, w, h)` copies a rectangular region keeping its exact `w × h` frame, `m.CopyPattern(layerIndex, cells)` copies arbitrary `[col, row]` coordinates normalized to `(0, 0)`, and `m.SetPattern(layerIndex, originCol, originRow, pat)` stamps every cell in `pat` while leaving sparse gaps untouched, firing `OnTileChange`, updating `TileRevision`, and invalidating affected static caches.
- **D4 transforms**: `pat.FlipH()`, `pat.FlipV()`, `pat.RotateCW()`, and `pat.RotateCCW()` return new transformed patterns composing both cell offsets `(X, Y)` and per-tile D4 `FlipMask` flags (`FlipHorizontal`, `FlipVertical`, `FlipDiagonal`).
- **Deterministic YAML**: `EncodePatternYAML` and `DecodePatternYAML` persist patterns as versioned (`PatternFormatVersion = 1`), schema-validated `*.pattern.yaml` documents (`TilePatternDoc`, schema `https://nsgo.games/schemas/tilepattern.v1.json`) with canonical row-major `(y, x)` cell ordering.

```go
pat := m.CopyRect(0, 2, 1, 3, 2)
m.SetPattern(0, 8, 4, pat.RotateCW().FlipH())
```

## Animated tiles

Tiled and YAML tile animations load into `Tileset.Animations`, keyed by 0-based local tile ID. Call `m.Update(dt)` on every `gameloop.Loop.Update` step to advance all animated tiles cleanly across cycles:

```go
m.Update(dt)
```

You can also attach or control a `TileAnimation` directly:

- `SpeedScale` scales `dt` (`0` plays at `1.0×` for zero-value struct compatibility), `Paused` halts advancement without resetting position, and `RandomStart` staggers each grid cell's phase deterministically from its `(col, row)` coordinates in `[0, Duration())` with zero steady-state allocations across orthogonal, chunked, projected, and Y-sorted drawing.
- `Duration()` returns one cycle's total length, `Seek(t)` jumps to any wrapped position (even while paused), and `TileIDAt(offset)` resolves the local tile ID at the current position shifted by `offset`.
- In `version: 2` YAML tilesets, set optional `animationSpeed` (`0` starts paused) and `animationMode` (`default` or `random_start`) alongside `animation`.

## Y-sorting tiles with sprites

Enable per-layer Y-sorting on any `TileLayer` (`layer.YSort = true` or `m.SetLayerYSort(index, true)`, or via a boolean Tiled layer custom property named `y_sort`, `ysort`, `ySort`, or `y-sort`) so tall tiles such as trees, walls, and pillars interleave with scene sprites and custom drawables by depth:

```go
m.Layer("trees").YSort = true

// Optional: shift a tree tile's sort line upward from its bottom edge to its trunk base.
// Equivalent to setting a float/int tile custom property "sort_origin_y" = -8 in Tiled.
m.SetTileSortOriginY(treeGID, -8)

world := sc.AddLayer(scene.NewLayer("world", scene.SpaceWorld, 0))
world.DepthSort = scene.SortY
world.AddTilemap(m)
world.AddBatch(actorsBatch)
```

- **Default sort line**: each visible tile sorts by its world-space bottom edge (`offY + tileOriginY + TileHeight`), which works across orthogonal, isometric, staggered, and hexagonal orientations and matches bottom-pivoted character sprites (`OriginY = height`).
- **Per-tile sort origin**: attach the custom tile property `sort_origin_y` (`tilemap.PropSortOriginY`, aliases `y_sort_origin` and `ysort_origin`) in Tiled or call `m.SetTileSortOriginY(gid, offsetY)` to offset a tile's sort line vertically (negative moves it up into a tree trunk or isometric diamond center; positive moves it down). Inspect it with `m.TileSortOriginY(gid)`.
- **Layer ordering & culling**: inside a `scene.SortY` layer, non-Y-sorted layers before the first Y-sorted layer draw behind sprites (keeping any `CacheStaticLayer` fast path), Y-sorted layers interleave individual visible tiles with sprites and drawables, and trailing non-Y-sorted layers (such as roofs or canopies) draw above them. Camera frustum culling (including tall tiles and atlas frames), animated tiles, flip flags, and layer opacity are all respected.
- **Custom draw loops**: use `m.AppendYSortTiles(dst[:0], layer, cam)`, `tilemap.SortYSortTiles(tiles)`, and `tilemap.YSortDrawer` (or `YSortTile.Draw(d)`) to collect, sort, and draw Y-sorted tiles with reusable scratch buffers and zero allocations in `tilemap` once warmed up.

## Tile flags, overlap queries, and raycasts

Associate collision or gameplay `TileFlags` (`TileSolid`, `TileOneWay`, or custom bitflags) with global tile IDs or individual map cells:

```go
m.SetFlags(1, tilemap.TileSolid)
m.SetFlags(2, tilemap.TileOneWay)

// Override a single cell (e.g. a breakable wall cleared at runtime)
m.SetCellFlags(10, 6, 0)
// Restore tile-ID flags later
m.ClearCellFlags(10, 6)
```

Query the grid without allocating unnecessary geometry:

- `FlagsAt(col, row)` returns the combined `TileFlags` across all layers (or the cell override if set).
- `TilesInRect(r, mask)` returns every cell overlapping `r` matching `mask` (or any non-empty cell when `mask == 0`) in row-major order as `[]TileHit`, honoring `Orientation` and `Origin` (half-open rectangles on orthogonal maps, diamonds on isometric and staggered maps, and hexagons on hexagonal maps).
- `Raycast(from, to, mask)` traces the segment `from -> to` and returns the first matching `RaycastHit` (`Col`, `Row`, `TileID`, `Flags`, `Point`, `Normal`, and fraction `T` in `[0, 1]`), honoring `Orientation` and `Origin`.

```go
if hit, ok := m.Raycast(enemyEye, playerPos, tilemap.TileSolid); ok {
	// Line of sight blocked at hit.Point with surface normal hit.Normal
	_ = hit
}
```

## Isometric, staggered, and hexagonal maps

Set `Orientation` (`OrientationOrthogonal`, `OrientationIsometric`, `OrientationStaggered`, or `OrientationHexagonal`) together with `StaggerAxis` (`StaggerY` / `StaggerX`), `StaggerIndex` (`StaggerOdd` / `StaggerEven`), and `HexSideLength` to project and draw diamond isometric, staggered isometric, and pointy-top or flat-top hexagonal maps:

- `TileOrigin(col, row)` and `TileToWorld(col, row)` return each cell's bounding-box origin and center in world coordinates, `WorldToTile(p)` round-trips any interior world point back to `(col, row)`, and `TilesInRect`, `Raycast`, `ChunkStream`, and `world3d/tilemapstream.Streamer` honor the active projection and `Origin`.
- `HexNeighbors(col, row)` and `HexDistance(c1, r1, c2, r2)` compute exact 6-neighbor adjacency and cube distance for both stagger axes and indices, and `OffsetToAxial(col, row)` and `AxialToOffset(q, r)` convert a cell between the offset coordinates tiles are indexed by and axial coordinates, such as [placement](placement.md)'s hex cells.
- For pathfinding and tactics movement ranges on these projections, pass `pathfind.TopologyFromTilemap(m)` to [`game/pathfind`](pathfind.md#hexagonal-and-staggered-topologies) (`AStar.Topology`, `AStar.MovementRange`, `ReachableCells`), or wrap a hex map directly with `pathfind.NewHexGrid(m)` for [`pathfind.GraphSearch`](pathfind.md#generic-graph-search-hex-adapters-and-waypoint-graphs) (including reconstructed paths to every cell in range).
- For line-of-sight visibility and tile-aligned fog rendering over isometric, staggered, and hex maps, build a [`game/fog`](fog.md) with `fog.NewFromTilemap(m, tilemap.TileSolid)`.

## Sparse chunked layers and streaming

For unbounded 2D sandbox or open-world maps (negative and arbitrarily large coordinates), use a sparse chunked `TileLayer` created with `NewChunkedTileLayer(name, chunkSize)` inside `NewInfinite(tileWidth, tileHeight, tilesets...)`. Chunk sizes are fixed powers of two in `[MinChunkSize, MaxChunkSize]` (default `DefaultChunkSize = 16`), allowing branch-free shift/mask coordinate lookup (`TileToChunk`) across negative and positive coordinates:

```go
m := tilemap.NewInfinite(16, 16, ts)
m.Layers = []tilemap.TileLayer{
	tilemap.NewChunkedTileLayer("world", tilemap.DefaultChunkSize),
}
m.SetFlags(1, tilemap.TileSolid)

// Arbitrary negative and positive coordinates work through the exact same APIs:
m.SetTile(0, -17, -16, 1)
gid := m.TileAt(0, -17, -16)
hits := m.TilesInRect(rect, tilemap.TileSolid)
rayHit, ok := m.Raycast(from, to, tilemap.TileSolid)
```

- **Infinite Tiled maps**: `LoadTiled` loads infinite `.tmj` layers (`"infinite": true` or layers carrying `"chunks"`) directly into sparse chunked `TileLayer`s, preserving negative chunk coordinates instead of flattening into a giant dense array.
- **Per-chunk static caches and dirty tracking**: editing a tile with `SetTile` or `FillRect` marks only the affected chunk `Dirty` and `Modified` without invalidating other chunks. Bake static chunks with `m.CacheStaticChunk(layerIndex, coord, images)` or rebake only dirty chunks with `m.CacheDirtyChunks(layerIndex, images)`; inspect and invalidate individual chunks via `ChunkCache`, `InvalidateChunkCache`, `ClearChunkCache`, `layer.DirtyChunks()`, and `layer.ModifiedChunks()`.
- **Deterministic plain-text chunk persistence**: `Chunk.ToDoc()` / `ChunkFromDoc` and `EncodeChunkYAML` / `DecodeChunkYAML` (or `EncodeChunkJSON` / `DecodeChunkJSON`) encode chunks as versioned (`ChunkFormatVersion = 1`) run-length encoded YAML or JSON that preserves all 32-bit GIDs (including flip flags) and sparse per-chunk alternative IDs (`Chunk.Alts` / optional `ChunkDoc.Alts`) and round-trips byte for byte. Built-in stores include `NewMemoryChunkStore()` and `NewDirChunkStore(dir, format)` (writing `chunk_<x>_<y>.yaml` or `.json`, the name `ChunkFileName(coord, format)` returns).
- **Bounded streaming**:
  - Use `tilemap.NewChunkStream(tilemap.ChunkStreamConfig{...})` for synchronous 2D streaming with a `Generator`, `LoadRadius`/`UnloadRadius` hysteresis (changed later with `SetRadius`), `MaxLoadsPerUpdate`, and automatic save/restore of modified chunks through a `ChunkStore`.
  - A YAML scene streams one folder of chunk files per tile layer with no Go code: give a layered tilemap a `chunks` block ([streamed grid](editor.md#tilemaps)).
  - For multi-threaded background chunk loading on top of `world3d.ChunkStreamer`, use `tilemapstream.New(tilemapstream.Config{...})` (in `game/pkg/world3d/tilemapstream`), which streams `*tilemap.Chunk` values with background workers, cancellation, per-frame integration budgets, and modified-chunk YAML/JSON persistence without linking `tilemap` into `pkg/world3d`.

```go
store := tilemap.NewDirChunkStore(saveDir, tilemap.ChunkFormatYAML)
stream := tilemap.NewChunkStream(tilemap.ChunkStreamConfig{
	Map:          m,
	LayerIndex:   0,
	LoadRadius:   2,
	UnloadRadius: 3,
	Format:       tilemap.ChunkFormatYAML,
	Store:        store,
	Generator: func(coord tilemap.ChunkCoord, ch *tilemap.Chunk) error {
		// Populate procedural terrain for coord...
		return nil
	},
})
defer stream.Close()

// Inside your update loop:
stream.Update(playerPos)
```

## Multi-level worlds (LDtk and Tiled `.world`)

Place multiple tilemaps into one shared world coordinate space using `Tilemap.Origin`, LDtk world layouts, Tiled `.world` files, and region-based streaming with `WorldStream`:

- **World origin (`Tilemap.Origin`)**: every `Tilemap` carries `Origin core.Point` (defaulting to `(0, 0)` with zero overhead). `Draw`, `DrawLayer`, `DrawImageLayer`, `CacheStaticLayer`, `AppendYSortTiles`, `WorldBounds`, `TileOrigin`, `TileToWorld`, `WorldToTile`, `TilesInRect`, and `Raycast` all honor `Origin`, as do `fog.NewFromTilemap` (`fog.Fog.Origin`) and `physics.TileGridOrigin`: both `*Tilemap` and `*WorldStream` implement `physics.TileGrid` (`TileSize`, `GridSize`, `TileFlagsAt`) and `physics.TileGridOrigin` (`GridOrigin`) directly via `TileFlags.PhysicsFlags()`.
- **LDtk multi-level worlds, external levels, backgrounds, parallax, entity IIDs, and IntGrid flags**: `LoadLDtk` and `LoadLDtkAll` populate each level's `Origin` from `(worldX, worldY)` (for `Free` and `GridVania` layouts; `LinearHorizontal` and `LinearVertical` levels keep `(0, 0)`), populate `Tilemap.BackgroundColor` from `bgColor`/`__bgColor`/`defaultLevelBgColor`, emit a bottom `ImageLayer` from `bgRelPath` and `__bgPos` (honoring `ImageLayer.SourceX`/`SourceY`/`SourceWidth`/`SourceHeight` crop rectangles, scale, and offset), propagate `defs.layers` `parallaxFactorX`/`parallaxFactorY` onto layer `ParallaxX`/`ParallaxY` (`1 - factor`, measured from the level center through `Tilemap.ParallaxOrigin`; `parallaxScaling` stays in the layer's `Properties` and is not applied), preserve per-tile alpha (`a`) in `TileLayer.TileAlphas` (`TileLayer.TileAlphaAt`), copy entity `iid` onto `Object.IID`, decode typed `EntityRef` / `Array<EntityRef>` fields (`Properties.EntityRef` / `Properties.EntityRefs`, resolved via `Tilemap.ObjectByIID`, `LevelWorld.LevelByIID`, and `WorldStream.ObjectByIID`), populate `Neighbours` (`[]LevelNeighbour`, resolving `Identifier`, `IID`, `UID`, and direction `n`/`s`/`e`/`w`/`ne`/`nw`/`se`/`sw`/`o`/`<`/`>`), and honor LDtk's `intGridValuesGroups` when mapping IntGrid values to `TileFlags`. Use `LoadLDtkWith`, `LoadLDtkAllWith`, and `LoadLDtkWorldWith` with `LDtkOptions` (including `LoadExternalLevel` for projects with `externalLevels: true` and `.ldtkl` files, automatically wired by `sceneformat.Build` through `FileResolver`, and `IntGridFlags`/`IntGridValueFlags` such as `project.File.LDtkOptions` from `physics.ldtkIntGrid` in [`game.yaml`](project.md)) to load separate level files and map IntGrid identifiers, group names, or numeric values to `TileFlags` (including mapping decorative values to `0`). Each IntGrid layer is also kept in `Tilemap.IntGrids` as an `IntGridLayer` on its own grid size and offset, with per-cell `Values` and `Defs` giving each value's identifier, group, and color, including values that set no flag; read it with `Tilemap.IntGrid(name)`, `Tilemap.IntGridAt(layer, col, row)`, and `IntGridLayer.Value(identifier)`. `Tilemap.LayerStack()` lists tile, image, object and IntGrid layers together, bottom first, in the order the level stacks them; an IntGrid layer with auto-layer tiles comes directly before the tile layers built from them. `LoadLDtkWorld(data, worldIdentifier, resolveImage)` returns a lazy `*LevelWorld` supporting single-world and multi-world `.ldtk` projects across `Free`, `GridVania`, `LinearHorizontal`, and `LinearVertical` layouts, placing linear levels contiguously from `(0, 0)`. Every LDtk grid layer (`Tiles`, `AutoLayer`, `IntGrid`) must have positive effective dimensions and at most `16,777,216` cells (16 Mi cells, 64 MiB of GIDs — the same per-layer limit Tiled enforces), an `IntGrid` layer's `intGridCsv` may contain at most `__cWid * __cHei` cells, and a single `LoadLDtk` or `LoadLDtkAll` call caps total allocated dense cells (including stacked-tile overflow layers and IntGrid value grids) at `67,108,864` (64 Mi cells, 256 MiB); malformed dimensions return a `*loaderr.Error` pointing at the offending field. Layers may use different `__gridSize` values: the map's cell size is the finest grid among layers that draw tiles, counting an `IntGrid` layer whose definition has an auto-layer tileset (or, in a level with none, the finest `IntGrid` grid) and its dimensions follow the level's pixel size, a coarser tile layer's tiles sit in the bottom-left map cell of their footprint, and each `IntGrid` cell, shifted by the layer's `__pxTotalOffsetX`/`__pxTotalOffsetY` (rounded to whole map cells for a layer at least as coarse as the map), sets the flags of every map cell it overlaps, so a half-size collision layer merges into the tile cells; a grid layer whose grid size is neither a multiple nor a divisor of the map's returns a `*loaderr.Error` at its `__gridSize`. A level identifier that `LoadLDtk` or `LoadLDtkWith` does not find in a project with levels returns a `*loaderr.Error` that matches `tilemap.ErrLevelNotFound` with `errors.Is`.
- **LDtk stacked tiles and entity pivots**: when multiple tiles occupy the same cell in an LDtk `Tiles`, `AutoLayer`, or `IntGrid` auto-layer, the loader preserves every tile in LDtk's draw order by emitting additional `TileLayer`s named `<layer>#2`, `<layer>#3`, … with the same offset, opacity, and visibility as `<layer>`. LDtk entities convert pivot-relative `px` to top-left `Object.X`/`Object.Y` (`px - pivot*size`) using `__pivot` (falling back to `defs.entities` `pivotX`/`pivotY`, or `(0, 0)` when omitted) so entity rectangles and `PhysicsShape`/`PhysicsBodies` align with their visual bounds, while storing the normalized anchor in `Object.PivotX` and `Object.PivotY` (`(o.X + o.PivotX*o.Width, o.Y + o.PivotY*o.Height)` recovers the original `px`).
- **Tiled `.world` files**: `ParseTiledWorld(data)` parses Tiled `.world` JSON files — both explicit `maps` entries (`fileName`, `x`, `y`, optional `width`/`height`) and regex `patterns` (`regexp`, `multiplierX`, `multiplierY`, `offsetX`, `offsetY`, `mapWidth`, `mapHeight`) — returning `*loaderr.Error` with line, field, and fix guidance on malformed JSON or invalid patterns. `TiledWorld.Resolve(fileNames)` expands patterns deterministically without duplicating explicit entries, and `LoadTiledWorld(data, loader)` builds a lazy `*LevelWorld` that peeks `.tmj` JSON or `.tmx` XML map headers whenever `width`/`height` are omitted and sets each loaded map's `Origin` to its `.world` placement.
- **Region-based level streaming (`WorldStream`)**: keeps only the levels overlapping a camera or query rectangle (expanded by `LoadMargin`) loaded at their world origins and unloads levels outside `UnloadMargin`, firing `OnEnter`/`OnLeave` and returning `[]WorldStreamEvent` in deterministic world order. `WorldStream` also provides seamless multi-level `Draw`, `UpdateAnimations`, `LevelAt`, `FlagsAtWorld`, `TilesInRect`, `Raycast`, and direct `physics.TileGrid` + `physics.TileGridOrigin` methods (`TileSize`, `GridSize`, `GridOrigin`, `TileFlagsAt`, `GridFlagsAt`), so a `physics.Body` or `physics.CharacterBody` walks across seams between adjacent levels without snagging.

```go
world, err := tilemap.LoadLDtkWorld(ldtkBytes, "", func(relPath string) core.ImageSource {
	return core.Src("asset:" + relPath)
})
if err != nil {
	return err
}

stream := tilemap.NewWorldStream(tilemap.WorldStreamConfig{
	World:        world,
	LoadMargin:   64,
	UnloadMargin: 128,
	OnEnter: func(lvl *tilemap.WorldLevel, m *tilemap.Tilemap) {
		// Spawn entities or attach fog for lvl.ID...
	},
	OnLeave: func(lvl *tilemap.WorldLevel, m *tilemap.Tilemap) {
		// Clean up entities belonging to lvl.ID...
	},
})
defer stream.Close()

// Inside update:
stream.UpdateCamera(cam)
stream.UpdateAnimations(dt)

// Inside draw (after cam.Apply(d)):
stream.Draw(d, cam)
```

## Collision shapes, round-tripping, and change tracking

The collision object group authored on each tile in Tiled's collision editor (`.tmj`, `.tsj`, `.tmx`, or `.tsx`) is preserved verbatim in `Tileset.TileCollisions` (`map[uint32]*ObjectLayer`, keyed by local tile ID, queried with `m.TileCollisionGroup(gid)`), and its rectangles, polygons, ellipses and polylines also load into `Tileset.Shapes` as `TileShape` values in the tile's own coordinates: an ellipse becomes `EllipseShapeSegments` points, and an object's rotation is applied. `m.TileShapes(gid)` returns a placed tile's shapes flipped and rotated by its GID's flip bits, the same transform `DrawLayer` draws the tile with, and `m.TileBox(gid)` the size of the tile they are measured in. `EncodeTiled(m)` writes a deterministic Tiled JSON (`.tmj`) document that preserves tilesets, Wang sets (including classes and probabilities), layers (including `ObjectLayer.DrawOrder`), map `BackgroundColor`, `RenderOrder`, `ParallaxOrigin`, properties, animations, and per-tile collision object groups across round trips through `LoadTiled`.

`*Tilemap` satisfies `physics.TileGrid` and `physics.TileGridOrigin` directly (`TileSize`, `GridSize`, `GridOrigin`, `TileFlagsAt`), so `physics.MoveAndSlide(body, m, dt)`, `physics.World{Tiles: m}`, and `physics.RigidWorld{Tiles: m}` work with no adapter.

`m.TileRevision()` and `m.TileChangesSince(rev, fn)` track collision flag edits as well as tile edits: `SetCellFlags` and `ClearCellFlags` log the cell they change, and `SetFlags`, which can change every cell showing the tile, asks callers for a full rebuild. Calls that change nothing log nothing. `m.Flags(gid)` returns the flags set on a tile ID, and `m.CellFlags(col, row)` the per-cell override, if any.

[tileshape](tileshape.md) builds on both: its `View` is also a `physics.TileGrid`, derives slopes from tile shapes, merges solid cells and partial tile shapes into `Boxes`, `StaticShapes`, `Outline`, and light occluders, and rebuilds only around each change.

Plain orthogonal, projected and chunked layers can opt into `Tilemap.SetAtlasBatching(true)` to collect compatible tiles from the same tileset image into `DrawAtlas` runs. The default keeps legacy operation ordering. Tinted and flipped tiles flush around incompatible runs; animated tiles batch using their current frame rectangles.

## Virtual cameras (`camera.Director`)

When a 2D game blends between a `CameraRig`, boss-room fixed shots, `tween.BezierPath` dollies, or multi-target group framing, drive `*tilemap.Camera` through `game/camera`'s `NewDirector2D`:

- **Virtual cameras for 2D**: combine `camera.NewRig2D` (wrapping `*tilemap.CameraRig`), `camera.NewFixed2D`, `camera.NewDolly2D` (following a `*tween.BezierPath` at constant speed or closest to a tracked target), `camera.NewGroup2D` (weighted targets framed with padding and `[MinZoom, MaxZoom]`), and `camera.NewFunc2D`.
- **Bounds & reduced-motion impulses**: set `Director.Bounds2D` (or per-camera `Bounds2D`) to clamp every unshaken 2D pose inside level `Bounds`, and trigger post-blend additive shake with `dir.Impulse(&camera.ImpulseSource{Profile: camera.DefaultImpulseProfile2D()}, strength)` (honoring `a11y.Assist` and `core.Scope` reduced-motion settings).
- **Per-room confiners**: give a camera a `Confiner2D` to keep its whole view inside a rectangle (`Bounds`) or convex polygon (`NewPolygonConfiner2D`) before blending, so a blend at a room's door moves straight from one room's framing to the next.
- **Scene integration**: `.scene.yaml` `"vcam"` and `"vcam_trigger"` components wire directly into `BuiltScene.BuildVCamDirector` to switch camera priorities when the player enters trigger zones; a vcam's `confiner` names the object whose `polygon2d`, `collider2d` or `trigger2d` box, or scaled square holds that camera's view.

```go
cam2d := &tilemap.Camera{Width: 640, Height: 360, Zoom: 1}
dir2d := camera.NewDirector2D(cam2d)
dir2d.DefaultBlend = camera.BlendDef{Duration: 350 * time.Millisecond, Style: camera.BlendEaseInOut}

rig2d := &tilemap.CameraRig{Camera: &tilemap.Camera{Width: 640, Height: 360, Zoom: 1.6}}
vFollow := camera.NewRig2D("follow", rig2d)
vFollow.Rig2DPosFn = func() core.Point { return core.Point{X: 160, Y: 220} }

vGroup2d := camera.NewGroup2D("arena",
	camera.GroupTarget2D{Pos: core.Point{X: 160, Y: 220}, Weight: 1, Radius: 24},
	camera.GroupTarget2D{Pos: core.Point{X: 620, Y: 180}, Weight: 1, Radius: 24},
)
dir2d.Add(vFollow, 10)
dir2d.Add(vGroup2d, 5)
dir2d.Snap()

dir2d.SetPriority(vGroup2d, 20)
dir2d.Step(16 * time.Millisecond)
```

![2D Rig2D single-target follow before Director blend](../../screenshots/virtual-cameras/platformer2d-before.png)

![2D Director blended to Group2D framing hero and goal](../../screenshots/virtual-cameras/platformer2d-after.png)
