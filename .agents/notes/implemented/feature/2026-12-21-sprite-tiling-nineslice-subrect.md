# Agent Note: Bounded TilingSprite, NineSlice Axis Stretch Modes, Frame.SubRect, and Scene Components

Status: implemented

## Problem

Bounded repeating 2D textures and flexible 9-slice panels had three gaps across `pkg/sprite` and `pkg/sceneformat` (#4325):

1. `pkg/sprite` had no bounded repeating sprite (`TilingSprite`) capable of scrolling, scaling, and rotating standalone images or packed/trimmed atlas frames inside `[0, Width] × [0, Height]` without bleeding adjacent packed atlas pixels (`pkg/scene/parallax.go` only repeats entire world layers across the camera viewport).
2. `sprite.NineSlice` only offered `TileCenter bool` — its four edge strips always stretched, it lacked `TileFit` (integer-count tiled stretch with no mid-tile clipping), `HideCenter`, and `Alpha`/`Tint`/`Blend`, and `pkg/sceneformat` had no built-in YAML component for nine-slice or tiling sprites (see [Nine-Slice Sidecars, Tiled NineSlice, and the Image Screen Node](./2026-12-01-gameui-image-nineslice.md) for the earlier `Atlas.Slices` / `gameui` work).
3. `sprite.Frame` had no `SubRect(x, y, w, h float32) Frame` helper for cropping sub-rectangles in untrimmed frame coordinates while adjusting `X, Y, W, H, OffsetX, OffsetY, Width, Height` accurately for trimmed frames.

## Decision

`pkg/sprite` adds `TilingSprite`, `StretchMode` (`StretchModeStretch`, `StretchModeTile`, `StretchModeTileFit`) plus `HideCenter`/`Alpha`/`Tint`/`Blend` on `NineSlice`, and `Frame.SubRect` as additive, backward-compatible APIs. `pkg/sceneformat` adds built-in schema-validated `"tiling_sprite"` and `"nineslice"` components (`version: 1`) wired into `BuiltLayer` Z-order interleaving, `BuiltObject.Sync`, layer/scene modulation, runtime `Instantiate`/`Free`, `Dependencies`, and `tools/gameschema` JSON Schemas.

### Zero-bleed tiling and bounded tile counts (`pkg/sprite/tiling.go`)

- **Axis-aligned fast path (`TileRotation == 0` and unflipped frame)**: wraps `TileOffsetX`/`TileOffsetY` modulo the scaled tile period in `float64` (preventing precision loss after hours of scrolling), computes the visible tile grid, intersects each tile's trimmed pixel rect with `[0, Width] × [0, Height]`, and maps the clipped destination span proportionally back into `[srcX, srcX+srcW] × [srcY, srcY+srcH]` with post-cast `float32` bounds clamping. Every emitted `DrawImageFrom`/`DrawTintedImageFrom` source rect stays strictly inside the frame and every destination rect stays inside `[0, Width] × [0, Height]`, so adjacent atlas frames never bleed and even clip-ignoring test rasterizers see exact bounds.
- **Rotated / flipped path (`TileRotation != 0` or `Frame.FlipX`/`FlipY`)**: wraps the tile offset along the rotated tile-space axes, transforms the four corners of `[0, Width] × [0, Height]` into tile-space `(u, v)` to bound the covered cell range, clips strictly to `Rect(0, 0, Width, Height)`, and draws each tile with its exact source sub-rect `(srcX, srcY, srcW, srcH)` so neighbor pixels in the atlas are never sampled.
- **Standalone image sizing & safety guards**: standalone images resolve dimensions through `meshTextureSize` (`Size`, `Pixels`, `Offscreen`, or encoded `Data` scaled by `Density()`). Non-positive `Width`/`Height`/`TileScaleX`/`TileScaleY`/`Alpha`, zero `ScaleX`/`ScaleY`, non-finite fields, transparent non-zero `Tint`, empty `Mask`, and unsized URI-only standalone images draw nothing. Tile ranges are capped symmetrically at `maxTilingPerAxis = 4096` and `maxTilingTotal = 65536` (preserving full length along the short axis when one axis is `<= 256`, and clamping both to `256×256` when both exceed `256`) before loop entry so pathological tiny scales like `1e-9` never hang or OOM. The total is sized so a 16-point tile still fills a 4K box: an earlier 4096 (64×64) cap left the edges of an ordinary full-screen 16-point background blank.

### Backward-compatible `NineSlice` stretch modes (`pkg/sprite/nineslice.go`)

- `HorizontalStretch` and `VerticalStretch` apply independently to the horizontal edges (top/bottom), vertical edges (left/right), and center cell. When `TileCenter` is true, any center axis left at `StretchModeStretch` upgrades to `StretchModeTile`, keeping existing `TileCenter: true` callers and recorded draw ops bit-for-bit identical.
- `StretchModeTileFit` computes `count = max(1, round(dest / src))` (capped at 4096 per axis / 65536 total per cell, the same budget as `TilingSprite`, so a tiled center still fills a full-screen panel as the removed uncapped `tileRect` did) and subdivides `[dx, dx+dw]` by exact rational endpoints `dx + dw*i/count` so adjacent tiles meet watertightly with no mid-tile clipping.
- `Alpha == 0` on a zero-value struct literal continues to draw at full opacity without wrapping in `Save`/`Restore`; callers that need explicit zero opacity call `SetAlpha(0)`, tracked via an unexported `alphaSet bool` value field (matching `scene.Layer.SetOpacity`).

### Trimmed-aware `Frame.SubRect` (`pkg/sprite/atlas.go`)

- Clamps `(x, y, w, h)` to `[0, origW] × [0, origH]` (falling back to `(W, H)` when both `Width` and `Height` are 0), intersects the clamped rectangle with `[OffsetX, OffsetX+W] × [OffsetY, OffsetY+H]`, rebases `X, Y, W, H, OffsetX, OffsetY, Width, Height`, and preserves `Name`, `FlipX`, and `FlipY`. A sub-rect wholly inside the transparent trimmed margin preserves clamped `Width`/`Height` with `W = 0, H = 0`; non-finite, non-positive, or completely out-of-bounds inputs consistently return the zero `Frame{}`.

### Built-in `"tiling_sprite"` and `"nineslice"` scene components (`pkg/sceneformat/tiling_nineslice.go`)

- Follows the exact pattern of [Textured 2D polylines and polygons](./2026-12-02-sprite-line2d-polygon2d.md):
  - `tiling_sprite` (`version: 1`) accepts either standalone `image` (`FieldResource`, `image`) or `atlas` + `frame`, plus `width`, `height`, `tileOffsetX`, `tileOffsetY`, `tileScaleX`/`tileScaleY` (`ExclusiveMin: 0`), `tileRotation`, `alpha`, `tint` (`FieldColor`, with explicit zero-alpha tints such as `#00000000` collapsing alpha to 0), and `blend` (`resource.BlendModes()`).
  - `nineslice` (`version: 1`) accepts either `image` or `atlas` + `frame`, destination `width`/`height`, insets either inline (`left`/`top`/`right`/`bottom`) or from `Atlas.Slices[slice]` (`slice`, mutually exclusive with inline insets and requiring `atlas`), `horizontalStretch`/`verticalStretch` (`stretch`, `tile`, `tile_fit`), `tileCenter`, `hideCenter`, `alpha`, `tint`, and `blend`.
  - Standalone `image` resolution checks `ImageResolver` first, then falls back to `FileResolver` (so `FSAssets` loads encoded image bytes into `ImageSource.Data` and propagates missing-file errors), and `standaloneImageFrame` resolves dimensions across `Size`, `Pixels`, `Offscreen`, and `Data`/`Density()`.
  - Both attach to `BuiltObject` (`TilingSprite`, `NineSlice`, `NineSliceWidth`, `NineSliceHeight`), interleave in `BuiltLayer` Z order alongside sprites, emitters, skeletons, lines, polygons, and `Map.HasAltZ()` tiles, support `BuiltScene.HitTest`/`HitTestAll`, `BuiltObject.Sync`, `BuiltLayer` modulation and visibility/light filtering, `DataLayers`, `ParameterAsset` bindings (`builtinParamComponents`), runtime `Instantiate`/`Free`, `Dependencies`, and `tools/gameschema` (`scene.v1..v4.json`). The editor registers both in its built-in component registry, so the inspector, Add Component, and Play-in-Editor connection validation know them, and the viewport hit test selects an object anywhere inside its component box.

## Alternatives considered

### Implementing `TilingSprite` via `Drawing.DrawVertices` instead of `DrawImageFrom`

A single triangulated vertex mesh (like `sprite.Polygon`) would submit one draw call even for rotated tiles. Rejected because `DrawVertices` takes full-image UVs without per-draw sub-rect clamping against packed atlas neighbors unless every tile is split into its own clipped polygon cell (repeating the complex Sutherland-Hodgman pipeline of `Polygon`), and `DrawVertices` does not participate in `gametest.ImageDraws` or `DrawTintedImageFrom`'s exact tint/composite semantics. Using `DrawImageFrom`/`DrawTintedImageFrom` keeps atlas sub-rect isolation exact by construction across every NSGo backend and `softraster.RenderRGBA`.

### Making zero-value `NineSlice.Alpha == 0` hide the nine-slice like `Sprite.Alpha`

Matching `Sprite` directly would avoid `alphaSet` and `SetAlpha`. Rejected because `pkg/sprite` is Stable and every existing caller (including `pkg/sprite/nineslice_test.go`) constructs `sprite.NineSlice{Image: img, Frame: f, Insets: ins}` with zero `Alpha`; making `Alpha == 0` invisible would be a silent breaking change. Defaulting unset zero `Alpha` to `1` while providing `SetAlpha(0)` preserves 100% backward compatibility while supporting explicit fade-to-zero.

### Allowing `nineslice.slice` to merge with inline `left/top/right/bottom` overrides

Allowing inline fields to override individual sides of an atlas slice would save copying three unchanged margins. Rejected because explicit refusal of combined `slice` + inline insets keeps YAML intent unambiguous and catches accidental stale inline values left behind after switching to an atlas slice.

## Consequences

- **Benefits**: 2D games and declarative YAML scenes gain bounded repeating sprites (standalone or atlas-backed, zero neighbor bleed), full per-axis `Stretch`/`Tile`/`TileFit` nine-slice panels with `HideCenter` and `Atlas.Slices` resolution, and trim-preserving `Frame.SubRect` cropping with zero new dependencies.
- **Costs**: `TilingSprite` and tiled `NineSlice` emit one `DrawImageFrom`/`DrawTintedImageFrom` op per visible tile (bounded to 65536 total tiles per sprite/cell), and `BuiltLayer` gains two drawable lists (`TilingSprites`, `NineSlices`) alongside `Lines` and `Polygons`.
- **Verification**: covered by `pkg/sprite/subrect_test.go`, `pkg/sprite/tiling_test.go` (including magenta-sentinel neighbor-bleed pixel tests across scrolling, scaling, trimming, flipping, and `TileRotation`), `pkg/sprite/nineslice_test.go`, and `pkg/sceneformat/tiling_nineslice_test.go`, plus `gameschema -check`, `staticcheck`, `changelog check`, and `internal/repocheck`.
