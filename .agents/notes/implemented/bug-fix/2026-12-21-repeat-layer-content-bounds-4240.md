# Agent Note: Choose repeat copies from a layer's content bounds, not the view alone

Status: implemented

## Problem

A world-space layer with `RepeatX` / `RepeatY` drew the copies `floor(viewMin/period)` through `ceil(viewMax/period)-1`, each the layer shifted by `index*period` (#4240). That covers the view only when the content lies in `[0, period)`. A backdrop authored centred on the origin, `[-W/2, W/2]` with period `W`, left an empty strip at the view's right edge once the camera panned, because the copy that would fill it had an index outside the range. The same formula lived in `scene.Layer` (draw and hit testing), `sceneformat.BuiltLayer.RepeatTileRanges` (game and editor viewport) and a copy in `pkg/mcp/screenshot.go`.

## Decision

- Copy `i` holds content `[cMin + i*p, cMax + i*p]`, so the copies overlapping view `[vMin, vMax]` are `floor((vMin - (cMax - p))/p)` through `ceil((vMax - cMin)/p) - 1`. The content bounds are always joined with the repeat cell `[0, p]`; with content inside the cell both shifts are exactly zero, so such a layer gets bit-for-bit the cells it got before, and content the code cannot measure is still covered as before.
- `scene.Layer` measures its sprite batches (`Batch.ContentBounds`, so hidden sprites are skipped and outline and filter overflow counts), tilemaps (`Tilemap.WorldBounds`) and visible canvas and cached groups (fixed `Bounds` plus padding, otherwise their items); custom `Drawable`s and group `Draw` callbacks have no bounds short of recording them and stay assumed inside the cell. `BuiltLayer` measures its tilemap batch and map, sprite batches, tiling sprites, vector graphics, nine-slice panels, polygons and polylines (sheared tiling sprites and graphics, nine-slices and meshes through `BuiltObject.World`); particles and skeletal rigs stay assumed inside the cell. Bounds are measured per call, without allocation, since sprites move.
- `scene.Layer.RepeatRanges` is exported so `pkg/mcp`'s screenshot overlay uses the engine's ranges instead of a third copy of the formula.
- `scene` hit testing also tests the copies whose content may hold the point (the same formula with `vMin = vMax`), joined with the view's copies and the cells next to the one under the point.
- Content much wider than its period would add many overlapping copies. `scene.Layer` caps the extension at 128 copies on each side of the view's own cells, so its existing unbounded cell range is unchanged; `BuiltLayer` keeps its 256-per-axis cap, now centred on the copy whose content centre is nearest the camera, which is the old `floor(cam/p)` when the content is the cell.

## Alternatives considered

- **Document that content must lie in `[0, repeatWidth)`**: the issue's fallback. It pushes the split into every scene and tool that writes backdrops (Kiln's `parallax` already splits each image into two frames) for a fix the engine can make from data it holds.
- **Exact content bounds without joining the cell**: draws at most one copy fewer for off-origin content, but changes the copies of layers whose content sits inside the cell and drops coverage of content that cannot be measured.

## Consequences

- Centred or offset backdrops tile without gaps in the game, the editor viewport and MCP screenshots; a layer whose content is off the cell may draw one more copy than strictly needed.
- `repeat_content_test.go` in `pkg/scene` and `pkg/sceneformat` sweep the camera over a centred band on each axis and check the drawn images cover the view, pin the old ranges for content inside the cell, check a centred polygon, the hit-test paths and the wide-content cap.
