# Agent Note: A projection region crops the full frame in clip space, and frame-wide decisions keep the full-frame matrix

Status: implemented

## Problem

Agents render scenes headless and need to look at a detail at final resolution, re-render part of a large still, or split one into tiles that stitch without seams (#3280). Cropping the full render gives the right pixels but pays for every pixel of the frame. Narrowing the field of view or moving the camera cannot reach an off-center rectangle, and it changes LOD selection (screen coverage grows) and shadow fitting (the eye moves), so the pixels no longer match the full frame.

## Decision

`scene3d.Projection.Region` is a `ProjectionRegion{MinX, MinY, MaxX, MaxY}` normalized to the full frame with (0, 0) at the top-left, as in image coordinates; the zero value and (0, 0, 1, 1) mean the full frame, and `Aspect` stays the full frame's. `Projection.Matrix` is `FullMatrix` left-multiplied by a clip-space remap: X scales by `1/(MaxX-MinX)` and shifts by `-(MinX+MaxX-1)` times that scale; Y scales by `1/(MaxY-MinY)` and shifts by `+(MinY+MaxY-1)` times that scale, because image Y grows downward while NDC Y grows upward. The shift multiplies clip W, so the same matrix serves perspective and orthographic projections, and depth is untouched.

`ProjMatrix`, `ViewProj`, `Frustum`, `ScreenRay` and `WorldToScreen` follow the region: culling removes only what lies outside it, and screen coordinates are pixels of the region image. Everything that sizes something by its share of the frame uses `FullProjMatrix` or `FullViewProj` instead. `render3d.Queue.BuildWithLODViewProj` takes a separate matrix for `ProjectScreenRatio`; `BuildWithOcclusion` passes its one matrix twice, and `scenemodel.Renderer.PrepareScene` passes `cam.FullViewProj()`. `render3d.FitCascadesFromCamera` fits to `cam.FullProjMatrix()`. The scene path's directional shadow (`DirectionalShadowRegion`) depends only on the eye and the scene bounds, so it needs no change.

`ProjectionRegion.Validate` rejects non-finite bounds, bounds outside [0, 1] and empty rectangles. `Matrix` returns `FullMatrix` for a region that fails it rather than producing a degenerate matrix, so entry points that take a region from outside validate it and return an error. Per-sample sub-pixel AA jitter (`Projection.Jitter`) applies in full-frame NDC before `Region` rather than relaxing `ProjectionRegion.Validate`, and `FullMatrix` ignores both (see [sub-pixel projection jitter](./2026-12-07-projection-subpixel-jitter-3605.md)). `Projection.Lerp` treats the zero region as (0, 0, 1, 1) on either side and keeps the zero value when both are full, so a blend into or out of a regioned camera moves the rectangle continuously.

`scenemodel.RenderImageOptions.Region` is an `image.Rectangle` in pixels of the `Width x Height` frame. The zero rectangle renders the full frame; any other must be non-empty and inside the frame, or `RenderImage` returns an error. `RenderImage` builds the camera for the full frame's aspect, sets `Projection.Region` to the rectangle divided by the frame size, and sizes the software target, the HDR post target and the renderer viewport to the region. Integer pixel bounds keep every sample position identical to the full frame's.

## Alternatives considered

- A lens shift plus a narrower field of view on `Projection`: it expresses off-center windows too, but a caller would have to derive both from the rectangle, and every consumer of the projection would see a different frame. The region stays a post-step on the full-frame matrix, so a lens shift added later applies before it.
- Cropping the full render: exact by construction and no API change, but it costs the full frame for any region, which is what the feature exists to avoid.
- A Queue field holding the LOD matrix instead of a new build method: smaller signature, but it is per-frame state on a reusable object that a caller forgetting to reset would carry into the next frame.
- Treating any empty `image.Rectangle` as the full frame, as the issue first described: a malformed rectangle such as `Min > Max` would then silently render the whole frame, so only the zero value means full frame and other empty rectangles are errors.

## Consequences

`pkg/scene3d/camera_region_test.go` checks the zero and (0, 0, 1, 1) regions against `FullMatrix`, that world points through the region matrix land on the full-frame pixel shifted by the region offset for regions touching each edge, off-center, non-square and odd-sized ones under both projections, `Validate`'s edge cases, and `Lerp` from no region. `pkg/render3d/region_test.go` checks that the region's frustum still culls while LOD levels and cascades match the full frame. `pkg/scenemodel/render_image_region_test.go` renders the RegionCheck scene at 320x180 with MSAA 1 and 4 and compares the four quadrants and the (37, 21)-(250, 160) region with the full render within 1 per channel; the quadrants tile the frame, so that also covers stitching. Screen-space post effects read neighboring pixels outside the region and can differ near its edges; `RenderImage` applies none of them, and overscan is left for later.
