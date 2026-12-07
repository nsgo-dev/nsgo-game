# Agent Note: Sub-pixel projection jitter applies in Projection.Matrix before Region while FullMatrix stays unjittered

Status: implemented

## Problem

Accumulation antialiasing and temporal antialiasing require a per-sample sub-pixel offset in the projection, so renderers that already accumulate motion-blur sub-frames can fold supersampling into the same samples instead of rendering each sub-frame at a higher resolution (#3605). `scene3d.ProjectionRegion.Validate` rejects bounds outside `[0, 1]`, so a full frame could not be shifted by a sub-pixel amount through `Projection.Region`, and `scene3d.Camera` / `scene3d.Projection` had no jitter hook.

## Decision

`scene3d.Projection` gains `Jitter math3d.Vec2`, expressing a clip-space offset in full-frame NDC (`+X` right, `+Y` up). Two helpers convert top-left pixel offsets (`+X` right, `+Y` down) for a `width x height` frame into NDC (`+2*offsetX/width`, `-2*offsetY/height` computed in float64 to avoid intermediate overflow and single-round to float32, avoiding `-0.0` on zero inputs):

- `scene3d.ProjectionJitterFromPixels(offsetX, offsetY, width, height float32) math3d.Vec2` returns zero when `width` or `height` is not positive and finite, and zeroes any non-finite or overflowing offset axis independently.
- `(*scene3d.Camera).SetSubPixelJitter(offsetX, offsetY, width, height float32)` assigns `Projection.Jitter` from `ProjectionJitterFromPixels` (safely no-oping on a nil camera and clearing stale jitter on zero or invalid dimensions).

`Projection.Matrix` builds `base := p.FullMatrix()` and left-multiplies it by a single combined clip-space affine remap: `Jitter` offsets clip `(x/w, y/w)` in full-frame NDC before `Region` crops the frame (see [projection render region](./2026-12-05-projection-render-region-3280.md)), so `ox = -(MinX+MaxX-1)*sx + jx*sx` and `oy = (MinY+MaxY-1)*sy + jy*sy` with depth untouched. That ordering preserves the region invariant: a jittered region render at `(Region.Dx(), Region.Dy())` matches the corresponding rectangle of the jittered full frame pixel-for-pixel. When `Jitter` is zero (or non-finite, sanitized per axis to 0) and `Region` is full or invalid, `Matrix` returns `base` unchanged (bit-for-bit identical); when `Region` is invalid, only `Region` is ignored while any valid `Jitter` still applies.

`Projection.FullMatrix`, `Camera.FullProjMatrix` and `Camera.FullViewProj` ignore both `Region` and `Jitter`, so frame-wide decisions such as CSM shadow cascade fitting (`render3d.FitCascadesFromCamera`) and LOD selection (`render3d.Queue.BuildWithLODViewProj` via `scenemodel.Renderer`) stay steady across AA samples. `Projection.effective` sanitizes non-finite `Jitter` components to 0, and `Projection.Lerp` blends `Jitter` linearly alongside `ShiftX`, `ShiftY` and `Region`. Because left-multiplying the clip-space remap leaves matrix entries `m[10]`, `m[11]`, `m[14]` and `m[15]` untouched and has unit/positive determinant, `render3d` depth linearization (`postClipPlanes` for SSAO and DoF), `SkyboxUniform`, `ClusteredLightSystem`, `FogVolumePass`, `Frustum`, `ScreenRay`, `WorldToScreen` and `lightbake.RenderCamera` remain mutually consistent without shader or pass changes.

## Alternatives considered

- Relaxing `ProjectionRegion.Validate` to allow bounds slightly outside `[0, 1]`: keeps the `Projection` struct unchanged, but weakens validation for malformed external crop regions, cannot compose an explicit crop `Region` with sub-pixel jitter cleanly (especially where `scenemodel.ImageRenderer` overwrites `Projection.Region` from `RenderImageOptions.Region`), and forces callers to manipulate four rectangle bounds instead of a 2D offset.
- Reusing `Projection.ShiftX` / `Projection.ShiftY` (see [camera lens shift](./2026-12-06-camera-lens-shift-3279.md)): avoids a new field, but mixes ephemeral per-sample rendering jitter with authored camera lens state, uses larger-dimension scaling with inverted subject signs, and runs inside `FullMatrix`, which would wiggle shadow cascades and LOD selection on every AA sample.
- Applying `Jitter` after `Region` in output clip-space NDC rather than in full-frame NDC before `Region`: makes `Jitter` independent of `Region` when rendering into an arbitrary target size, but breaks the invariant that a cropped region of a jittered frame matches the same rectangle of the jittered full frame when using `scenemodel.ImageRenderer` with `RenderImageOptions.Region`.

## Consequences

Callers can drive accumulation AA, temporal AA, or combined motion-blur + supersampling loops by calling `cam.SetSubPixelJitter(dx, dy, w, h)` per sample on any perspective or orthographic `scene3d.Camera`, including `scenemodel.ImageRenderer.Render`. Zero-jitter projections have zero floating-point drift relative to existing callers, and downstream renderers need no shader changes. Callers that render a `ProjectionRegion` into a zoomed target whose pixel density differs from the full frame must convert their desired target-pixel offset to full-frame NDC (scaling by `MaxX-MinX`, `MaxY-MinY`). Tests in `pkg/scene3d/camera_jitter_test.go`, `pkg/render3d/jitter_test.go`, and `pkg/scenemodel/render_image_jitter_test.go` verify zero-jitter bit identity, pixel-to-NDC conversion and non-finite guards, `WorldToScreen`/`ScreenRay` round-trips, unchanged depth, `Region` composition, `Lerp`, CSM/LOD/post-config stability, deterministic `±1 px` pixel-exact and `±0.5 px` centroid shifts on software GPU renders, and 2x2 sub-pixel accumulation antialiasing.
