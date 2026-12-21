# Agent Note: LDtk external levels, backgrounds, parallax, entity IIDs, per-tile alpha, and linear layouts

Status: implemented

## Problem

Real-world LDtk projects routinely split levels into separate `.ldtkl` files (`externalLevels: true`), author level background images (`bgRelPath`, `__bgPos`, `bgColor`), configure per-layer parallax (`defs.layers` `parallaxFactorX`/`parallaxFactorY`), wire entities across layers and levels using `iid` and `EntityRef` fields, rely on per-tile alpha (`a`) on auto-layer tiles, and organize stages in `LinearHorizontal` or `LinearVertical` layouts. Previously `pkg/tilemap/ldtk.go` ignored `externalLevels`/`externalRelPath` (silently returning empty maps when `layerInstances` was `null`), dropped level backgrounds and per-tile alpha, hardcoded layer parallax to `(1, 1)`, discarded entity `iid`, left `EntityRef` fields as untyped maps, and rejected linear layouts in `LoadLDtkWorld` (#4339).

## Decision

Extend `pkg/tilemap` and `pkg/sceneformat` in a strictly additive, backward-compatible way (preserving `pkg/tilemap`'s Stable API contract) and partially supersede the linear-layout rejection recorded in [tilemap world layout](./2026-11-25-tilemap-world-layout.md):

- **External `.ldtkl` levels** (`pkg/tilemap/ldtk.go`, `pkg/sceneformat/build.go`, `pkg/sceneformat/deps.go`, `pkg/sceneformat/placement.go`):
  - Add `LoadExternalLevel func(relPath string) ([]byte, error)` to `LDtkOptions`.
  - When a level carries `externalRelPath` with empty `layerInstances`, `buildLDtkLevel` loads the `.ldtkl` file on demand through `LoadExternalLevel` into a local copy of `ldtkLevel` (never mutating the parsed project slice so repeated or concurrent lazy `WorldLevel.Load()` calls remain race-free) and merges its layers, fields, and background metadata.
  - Missing `LoadExternalLevel` or missing `externalRelPath` (when `externalLevels: true` and `layerInstances == nil`) returns an actionable `*loaderr.Error` pointing at `levels[i].externalRelPath`. JSON syntax and layer validation errors inside `.ldtkl` files are located against the `.ldtkl` bytes with `File: externalRelPath`, relative to the `.ldtk` directory; `sceneformat.Build` and `sceneformat.Dependencies` rewrite such a `File` (and a Tiled external tileset's) to its project path instead of keeping it relative to the map.
  - `sceneformat.Build`, `sceneformat.Dependencies`, and `extractTilemapForPlacement` automatically wire `LoadExternalLevel` relative to the `.ldtk` source directory when the caller did not supply one; `sceneformat.Dependencies` also records each referenced `.ldtkl` as a `DependencyTilemap`.
  - `pkg/tooling/assetcheck` checks that each `externalRelPath` and `bgRelPath` file exists, in the top-level `levels` and in every `worlds[*].levels`, and loads projects and scene levels through `LoadLDtkAllWith` / `LoadLDtkWith` with a `LoadExternalLevel` that reads relative to the `.ldtk` directory, instead of rejecting separate level files. A load error located inside a `.ldtkl` is reported at that file and line, and marks the `.ldtk` broken so the scene's level check does not report it again.
- **Level backgrounds and `ImageLayer` source crop** (`pkg/tilemap/tilemap.go`, `pkg/tilemap/ldtk.go`):
  - Add optional `SourceX`, `SourceY`, `SourceWidth`, `SourceHeight` to `ImageLayer`; when `SourceWidth > 0 && SourceHeight > 0`, `DrawImageLayer` draws that source sub-rectangle via `DrawImageFrom` / `DrawTintedImageFrom` scaled to `(Width, Height)` (falling back to `(SourceWidth, SourceHeight)`).
  - Add `BackgroundColor core.Color` to `Tilemap`, populated from LDtk `bgColor` -> `__bgColor` -> `defaultLevelBgColor`.
  - When `bgRelPath` is non-empty, emit a bottom `ImageLayer` named `"Background"` before iterating `layerInstances` so it sits at the bottom of `layerOrder`, carrying `__bgPos` crop rect, scale, and offset plus `bgColor`/`bgPivotX`/`bgPivotY` properties.
- **Layer parallax mapping** (`pkg/tilemap/ldtk.go`):
  - Parse `parallaxFactorX`, `parallaxFactorY`, and `parallaxScaling` on `ldtkLayerDef`.
  - Convert LDtk's offset-factor convention (`0` = normal 1:1 world scroll, `1` = fixed to screen, negative = faster foreground) to `tilemap`'s Tiled scroll-rate convention (`ParallaxX = 1 - parallaxFactorX`, `ParallaxY = 1 - parallaxFactorY`, `HasParallax = true`) on emitted tile layers (including stacked overflow layers) and object layers, preserving `parallaxScaling` in `Properties` when present.
  - Add `Tilemap.ParallaxOrigin *core.Point`, a map-local anchor relative to `Origin`; `effectiveLayerOffset` displaces layers by `(camera center - (Origin + ParallaxOrigin)) * (1 - parallax)`, and nil keeps the world-`(0, 0)` anchor Tiled maps already use. LDtk loaders set it to the level center, which is where LDtk's `Camera.getParallaxOffsetX/Y` puts zero displacement, so a parallax layer in a level far from world `(0, 0)` stays behind its level instead of drifting by `worldX * factor`.
  - `parallaxScaling` (LDtk's default) scales a layer by `1 - parallaxFactorX`; `tilemap` layers have no scale, so it stays a property. With the center anchor, the level center lines up exactly and only the scale differs.
  - Tiled's map-level `parallaxoriginx` / `parallaxoriginy` is the same map-local anchor, so `LoadTiled` (TMJ and TMX) sets `ParallaxOrigin` from it when either is non-zero and `EncodeTiled` writes it back; a zero or absent origin keeps `nil` so maps placed by a `.world` file keep their world-`(0, 0)` anchor.
- **Entity IIDs and `EntityRef` resolution** (`pkg/tilemap/tilemap.go`, `pkg/tilemap/world.go`, `pkg/tilemap/ldtk.go`):
  - Add `IID string` to `Object` and copy `ent.IID` during LDtk entity loading.
  - Add typed `EntityRef` (`EntityIID`, `LayerIID`, `LevelIID`, `WorldIID`), decode `EntityRef` and `Array<EntityRef>` LDtk fields into `EntityRef` / `[]EntityRef`, and expose `Properties.EntityRef` and `Properties.EntityRefs`. These fields used to fall through to generic JSON decoding (`map[string]any` / `[]any`) under the same `Property.Type`; no doc comment promised that dynamic type, so the change is listed under `### Changed` in the changelog rather than deprecated.
  - Add `Tilemap.ObjectByIID`, `LevelWorld.LevelByIID`, and `WorldStream.ObjectByIID` for same-level and cross-level lookups.
- **Per-tile alpha** (`pkg/tilemap/tilemap.go`, `pkg/tilemap/ldtk.go`, `pkg/tilemap/ysort.go`, `pkg/tilemap/alternatives.go`, `pkg/tilemap/projection.go`, `pkg/tilemap/cache.go`, `pkg/tilemap/runtime.go`):
  - Add optional `TileAlphas []float32` (nil when every tile in the layer has alpha 1, zero memory or fast-path overhead) and `TileLayer.TileAlphaAt(col, row)` on `TileLayer`.
  - Parse `ldtkTileInstance.A` (defaulting to `1` when omitted) per stack slot.
  - Honor `TileAlphas` multiplicatively with `layer.Opacity` (respecting `core.Drawing.SetAlpha`'s replacement semantics) across live orthogonal drawing, atlas batching, Y-sort, Z-filtered alternative drawing, projected layers, and `CacheStaticLayer` RGBA baking; skip drawing tiles with alpha `<= 0`.
- **Linear world layouts** (`pkg/tilemap/ldtk.go`, `pkg/tilemap/world.go`):
  - Accept `LinearHorizontal` and `LinearVertical` in `LoadLDtkWorld` / `LoadLDtkWorldWith`, placing levels contiguously from `(0, 0)` along `+X` (accumulating `pxWid`) or `+Y` (accumulating `pxHei`) with `int64` overflow protection, and passing each level's origin into `buildLDtkLevel`. Unsupported layout names continue to return `*loaderr.Error` on `worldLayout`.
  - `LoadLDtk` and `LoadLDtkAll` keep linear levels at `Origin (0, 0)` as before: they are Stable, and shifting a level's tiles while its entity coordinates stay level-local would break existing games that load one linear stage at a time.

## Alternatives considered

### Copy `ldtkLayerDef.parallaxFactorX/Y` directly into `TileLayer.ParallaxX/Y`

Copying the raw numbers directly would avoid a `1 - factor` conversion. Rejected because LDtk defaults `parallaxFactorX/Y` to `0` for normal 1:1 gameplay layers, whereas `tilemap.effectiveLayerOffset` treats `ParallaxX = 0` (with `HasParallax: true`) as fixed to the screen (`ox += cx * (1 - px)`). Converting via `1 - factor` keeps normal LDtk layers scrolling 1:1 while matching LDtk's screen displacement `(cam - levelCenter) * factor` (with `Tilemap.ParallaxOrigin` at the level center) for background (`> 0`), fixed (`1`), and foreground (`< 0`) layers.

### Map `bgColor` onto `ImageLayer.TintColor`

Reusing `ImageLayer.TintColor` for `bgColor` would avoid adding `Tilemap.BackgroundColor`. Rejected because LDtk's `bgColor` is the solid canvas backdrop behind the background image, not a multiply tint over the background image's pixels; applying it as `TintColor` would discolor the background art and drop the color entirely on levels without `bgRelPath`.

### Store per-tile alpha in a `map[cellKey]float32` instead of `TileAlphas []float32`

A sparse map would use less memory when only one tile in a large dense layer is translucent. Rejected because dense tile rendering iterates cells in tight row-major loops where a map lookup per cell would add hashing overhead and break locality; keeping `TileAlphas` nil until a layer actually has a tile with `a < 1` retains zero cost for opaque layers while giving O(1) indexed access during drawing and static baking.

### Reject `LinearHorizontal` and `LinearVertical` in `LoadLDtkWorld`

Earlier work ([tilemap world layout](./2026-11-25-tilemap-world-layout.md)) rejected linear layouts because LDtk sets `worldX = -1, worldY = -1` on them. Superseded because contiguous placement along `+X` or `+Y` starting at `(0, 0)` is deterministic, matches LDtk's linear stage progression model, and lets games stream linear worlds through `LevelWorld` and `WorldStream` without manual origin calculation.

## Consequences

- **Benefit:** Multi-level LDtk projects using separate `.ldtkl` files, level backgrounds, parallax layers, `EntityRef` links, translucent auto-layer tiles, and linear layouts work end-to-end across `pkg/tilemap` and `pkg/sceneformat` without changing an exported signature.
- **Cost:** Code that type-asserted an LDtk `EntityRef` property's `Value` to `map[string]any` (or `[]any` for `Array<EntityRef>`) now gets `EntityRef` (or `[]EntityRef`) and must switch to `Properties.EntityRef` / `Properties.EntityRefs`.
- **Benefit:** `LoadLDtkWorldWith` keeps `.ldtkl` reads lazy until a level is actually loaded, and opaque tile layers keep `TileAlphas == nil` with zero extra allocations or fast-path branches.
- **Cost:** Dense layers containing at least one tile with `a < 1` allocate one `[]float32` parallel to `Data` (`4 bytes * width * height`), and `DrawLayer`'s single-tileset `atlasBatching` plain-tile fast path falls back to the general loop for those layers.
- **Cost:** `Tilemap.ObjectByIID` and `WorldStream.ObjectByIID` perform linear scans over object layers; maps with thousands of entities doing per-frame lookups should cache the resolved `*Object` pointer on level enter.

## Testing

- `pkg/tilemap/ldtk_test.go`: `TestLoadLDtkExternalLevels`, `TestLoadLDtkBackgroundAndLayerParallax`, `TestLoadLDtkEntityIIDAndEntityRef`, and `TestLoadLDtkTileAlpha` cover `.ldtkl` loading (eager, lazy, missing callback, read failure, malformed `.ldtkl`, invalid `.ldtkl` layer), cropped/scaled background `ImageLayer` draw ops, `BackgroundColor`, parallax conversion and camera-shifted draw ops, `Object.IID`, `EntityRef`/`Array<EntityRef>`, `Tilemap.ObjectByIID`, `LevelWorld.LevelByIID`, `WorldStream.ObjectByIID`, and per-tile alpha across live draw, atlas batching, Y-sort, and `CacheStaticLayer`. `TestLoadLDtkParallaxIsMeasuredFromLevelCenter` draws a parallax layer in a level at `worldX = 4096` unshifted with the camera on its center, and `TestLoadLDtkLinearLevelsKeepZeroOrigin` keeps `LoadLDtk` / `LoadLDtkAll` linear levels at `(0, 0)`.
- `pkg/tooling/assetcheck`: `TestLDtkExternalLevelLoads` checks a project and scene whose level lives in a `.ldtkl` file clean and reports a malformed one; the `ldtk external level` case reports a missing `.ldtkl`; `TestLDtkMalformedExternalLevelReportedInItsFile` reports a malformed `.ldtkl` once at its own line; `TestLDtkMultiWorldLevelReferences` reports a missing `.ldtkl` and background inside `worlds[*].levels` at their lines in the `.ldtk`.
- `pkg/tilemap/parallax_test.go`: `TestTiledParallaxOriginLoadsAndRoundTrips` loads `parallaxoriginx` / `parallaxoriginy` from TMJ and TMX and round-trips them through `EncodeTiled`.
- `pkg/tilemap/world_test.go`: `TestLDtkLinearWorldLayouts` verifies contiguous origins, bounds, `WorldBounds`, `LevelAt`, and lazy `Load()` for `LinearHorizontal` and `LinearVertical`, plus error reporting for unsupported layout names.
- `pkg/tilemap/example_test.go`: `ExampleLoadLDtkWith` exercises external levels, backgrounds, parallax, `EntityRef`/`ObjectByIID`, per-tile alpha, and `LinearHorizontal` world loading.
- `pkg/sceneformat/tilemap_test.go`: `TestLDtkExternalLevelBuildsAndReportsDependencies` verifies `sceneformat.Build` and `sceneformat.Dependencies` with external `.ldtkl` levels, and `TestTilemapExternalFileErrorsNameProjectPath` checks that their errors inside a `.ldtkl` or Tiled external tileset name its project path.
