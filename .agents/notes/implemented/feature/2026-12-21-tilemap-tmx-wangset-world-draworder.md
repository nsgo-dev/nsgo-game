# Agent Note: Tiled TMX/TSX WangSet parity, .world .tmx support, sceneformat template loader, and drawOrder/map attributes

Status: implemented

## Problem

Tiled `.tmx`/`.tsx` XML loading, `.world` header peeking, `sceneformat.Build` Tiled loading, and `EncodeTiled` round-tripping lagged behind `.tmj`/`.tsj` JSON support in four ways (#4341):

1. `parseXMLTileset` and `parseXMLTile` in `pkg/tilemap/tmx.go` ignored `<wangsets>` and `<tile probability="...">`, whereas `tiled.go` already parsed both from JSON.
2. `peekTiledMapBounds` in `pkg/tilemap/tiled_world.go` unconditionally called `json.Unmarshal`, failing when a `.world` file referenced `.tmx` maps with omitted `width`/`height`.
3. `tilemapBuilder.external` in `pkg/sceneformat/build.go` constructed `tilemap.TilesetLoader` without `LoadTemplate`, breaking `.tx`/`.tj` object templates in scenes.
4. `tiledMap` and `parseXMLMap` omitted `backgroundcolor` and `renderorder`, `tiledLayer` and `ObjectLayer` omitted `draworder` (so `DrawObjectLayer` never Y-sorted `"topdown"` object layers), and `EncodeTiled` dropped `WangSet.Class`, `WangColor.Class`, and programmatic `WangTile.Probability`.

This note complements [2026-11-25-tilemap-tmx-tsx-and-encoded-data.md](./2026-11-25-tilemap-tmx-tsx-and-encoded-data.md) and [2026-11-25-tilemap-wang-sets.md](./2026-11-25-tilemap-wang-sets.md).

## Decision

Bring TMX/TSX, `.world`, `sceneformat.Build`, `DrawObjectLayer`, and `EncodeTiled` to full parity through the shared `tiledMap` intermediate representation without adding dependencies or breaking existing `Tilemap` APIs:

- **XML `<wangsets>` and tile `probability` (`pkg/tilemap/tmx.go`, `pkg/tilemap/tiled.go`)**:
  - Parse `<tile probability="...">` in `parseXMLTile` with `parseXMLFloat64` (rejecting non-finite values immediately) and validate non-negative probabilities in `buildTileset` with the element's exact XML `(line, col)`.
  - Parse `<wangsets>` / `<wangset>` (`name`, `type`, `class`, `tile`, `<properties>`) / `<wangcolor>` (`name`, `color`, `tile`, `probability`, `class`, `<properties>`) / `<wangtile>` (`tileid`, comma-separated 8-element `wangid`) into the existing `tiledWangSet`/`tiledWangColor`/`tiledWangTile` structs (extended with `line`/`col`), capping `<wangcolor>` at 255 entries and checking `strings.Count(val, ",") == 7` before allocating in `parseXMLWangID` to guard against oversized XML inputs.
- **`.world` `.tmx` header peeking (`pkg/tilemap/tiled_world.go`)**:
  - Branch `peekTiledMapBounds` on `isXML(data)`: when XML, call `parseXMLRoot(data, "map", ...)` (handling UTF-8 BOM, XML declaration, comments, directives, and whitespace) and read only the `<map>` header attributes without scanning map layers. Validate non-negative map dimensions, dimension overflow (`Width > MaxInt/Height` and `Width > MaxInt-Height`), positive finite tile dimensions, and finite `WorldBounds()` coordinates for both JSON and XML, returning located `*loaderr.Error` values with `fixTiledXML` for XML.
- **`sceneformat` template loading (`pkg/sceneformat/build.go`, `pkg/sceneformat/deps.go`, `pkg/sceneformat/placement.go`)**:
  - Wire `TilesetLoader.LoadTemplate` alongside `LoadTileset` and `LoadImage` through `joinProjectRelPath(dir, source)` in `tilemapBuilder.external`, `collectTilemapDeps` (recording templates as `DependencyTilemap` so `pkg/assets` preloads template bytes and discovers transitive tilesets/images), and `ExtractPlacementInput`, preventing path traversal outside the project root.
- **Map/layer attributes, `RenderOrder`, and `DrawObjectLayer` (`pkg/tilemap/{tilemap,cache,tiled,tmx,tiled_encode}.go`)**:
  - Reuse the existing `Tilemap.BackgroundColor core.Color` and `Tilemap.ParallaxOrigin *core.Point` fields: parse `backgroundcolor` (`#RRGGBB` and Tiled `#AARRGGBB`) from both `.tmj` and `.tmx` via `parseTiledColor`, and encode it back via `formatTiledColor` (fixing `core.Transparent` to serialize as `#00000000`).
  - Add `Tilemap.RenderOrder string` (`"right-down"`, `"right-up"`, `"left-down"`, `"left-up"`; omitted normalizes to `"right-down"`) and honor it in orthogonal `DrawLayer` (including atlas-batched fast path), `drawChunkedLayer` (chunk traversal and in-chunk cell traversal), `CacheStaticLayer`, and `CacheStaticChunk` by reversing row iteration for `*-up` and column iteration for `left-*`.
  - Add `ObjectLayer.DrawOrder string` (`"topdown"` for map `objectgroup`s and `NewObjectLayer`; `"index"` default for tile collision `objectgroup`s matching Tiled's collision editor so TMX/TMJ fixtures and round-trips stay equivalent).
  - Honor `ObjectLayer.DrawOrder` in `DrawObjectLayer`: when `DrawOrder != "index"`, collect visible finite tile-object indices into a stack-backed buffer (`[64]int`) and run `slices.SortStableFunc` by ascending `Object.Y` only when out of order, leaving `layer.Objects` unmutated. When `DrawOrder == "index"`, iterate `layer.Objects` directly in slice order.
  - Preserve `WangSet.Class`, `WangColor.Class`, programmatic `WangTile.Probability` (via `tmjTile.Probability` fallback when absent from `Tileset.TileProbabilities`, rejecting negative/NaN/Inf weights), `BackgroundColor`, `RenderOrder`, `ParallaxOrigin`, and `ObjectLayer.DrawOrder` in `EncodeTiled`.

## Alternatives considered

### Add separate `ParallaxOriginX`/`ParallaxOriginY` float32 fields on `Tilemap`

Adding scalar fields would mirror Tiled's JSON key names directly, but `Tilemap.ParallaxOrigin *core.Point` already exists on `Tilemap`, is already parsed from `parallaxoriginx`/`parallaxoriginy` in both `.tmj` and `.tmx`, is honored by `effectiveLayerOffset` across tile/image/object/Y-sort layers, and is already used by LDtk loaders and `EncodeTiled`. Reusing `Tilemap.ParallaxOrigin` avoids duplicate public state and breaking existing callers.

### Default tile collision `<objectgroup>` `DrawOrder` to `"topdown"`

Using `"topdown"` uniformly for all `<objectgroup>` elements is simpler, but Tiled's collision editor writes `draworder="index"` on `<tile><objectgroup>` in `.tmx`/`.tsx` while hand-authored or minimal `.tmj`/`.tsj` fixtures omit it. Defaulting tile collision groups to `"index"` matches Tiled's own convention and preserves exact `reflect.DeepEqual` parity between `.tmx`/`.tsx` and `.tmj`/`.tsj`.

### Sort `layer.Objects` in place inside `DrawObjectLayer`

Sorting `layer.Objects` in place would avoid an index buffer, but mutating caller-owned scene/map slices during rendering breaks index-based lookups and surprises callers inspecting `ObjectLayer.Objects`. A stack-allocated `[64]int` index buffer keeps typical layers allocation-free without mutating input data.

## Consequences

- **Benefits**:
  - `.tmx`/`.tsx` and `.tmj`/`.tsj` fixtures with Wang sets, tile probabilities, `backgroundcolor`, `renderorder`, `parallaxoriginx`/`parallaxoriginy`, and `draworder` decode to identical `*Tilemap` values and round-trip idempotently through `EncodeTiled`.
  - Orthogonal dense, chunked, and statically cached tile layers draw overlapping tiles in exact Tiled `RenderOrder` back-to-front order.
  - `LoadTiledWorld` supports `.tmx` maps with omitted dimensions without loading explicitly sized maps eagerly.
  - `sceneformat.Build`, `Dependencies`, and `ExtractPlacementInput` all load Tiled maps referencing `.tx`/`.tj` templates safely within the project root and include template files and transitive tilesets/images in scene dependencies.
  - `DrawObjectLayer` matches Tiled's `"topdown"` Y-sorting and `"index"` manual ordering without mutating `ObjectLayer.Objects`.
- **Costs**:
  - `ObjectLayer` and `Tilemap` gain one string field each (`DrawOrder` and `RenderOrder`), `DrawObjectLayer` performs one linear scan (plus stable sort only when unsorted) on `"topdown"` layers with more than one object, and `drawChunkedLayer` sorts `ChunkCoords()` when `RenderOrder` reverses an axis and `cam == nil`.
