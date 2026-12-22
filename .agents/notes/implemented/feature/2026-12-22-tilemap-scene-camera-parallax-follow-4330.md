# Agent Note: 2D Camera ZoomAt/PixelSnap/Zoom Interpolation, Parallax Decoupling & Limits, and FollowViewport Layers

Status: implemented

## Problem

2D camera and parallax workflows across `pkg/tilemap`, `pkg/scene`, and `pkg/sceneformat` lacked several Godot 4 `Camera2D` / `Parallax2D` / `CanvasLayer` controls (#4330):

1. `tilemap.Camera` had no exported point-anchored zoom (`ZoomAt` / `ZoomBy`) for desktop cursor zooming, skipped `Zoom` in fixed-step interpolation (`BeginStep` / `InterpolatedPose`), and lacked integer pixel-snapping (`PixelSnap`) with a sub-pixel remainder accessor (`SubpixelOffset`).
2. Parallax layers in `pkg/scene` and `pkg/sceneformat` unconditionally inherited camera zoom and rotation (including trauma shake roll) and had no per-axis scroll clamp bounds (`LimitBeginX/Y`, `LimitEndX/Y`).
3. `SpaceScreen` layers could not follow the 2D camera at a configurable scale (`FollowViewport` / `FollowViewportScale`) consistently across drawing and hit-testing.

## Decision

### `tilemap.Camera` (`pkg/tilemap/camera.go`)

- **`ZoomAt` and `ZoomBy`**: reuse `anchorPoint` and `viewOffset` so the world point beneath `viewPoint` stays invariant across arbitrary zoom and rotation. Non-positive or non-finite zoom/factor and non-finite `viewPoint` coordinates are no-ops; when `Camera.Bounds` is non-nil, `ZoomAt` clamps the resulting camera position inside `Bounds`.
- **Zoom interpolation**: `BeginStep` (and `ResetInterpolation`) records the camera's effective zoom (`c.zoom()`, mapping `<= 0` to `1`) alongside `X`, `Y`, and `Rotation`. `InterpolatedZoom(alpha)` linearly interpolates between `prevZoom` and the current effective zoom (matching `InterpolatedPose` and `CameraRig.Step`), clamping `alpha` to `[0, 1]` and returning current effective zoom before the first `BeginStep` or when `alpha` is `NaN` (and `1` on a nil camera). `InterpolatedPose`'s 3-return signature remains unchanged for backwards compatibility.
- **`PixelSnap` and `SubpixelOffset`**: `viewOrigin()` computes the view-space translation of world origin `T_raw = (W/2, H/2) - z * R(-rot) * (X+sx, Y+sy)` and rounds it with `math.Round` to integer points `T_snap`, with remainder `T_raw - T_snap` strictly in `[-0.5, 0.5]`. When `PixelSnap` is true, `Apply` emits `Translate(T_snap)` followed by `Scale(z)` and `Rotate(-rot)` so integer-aligned tiles land on exact pixel coordinates even across non-unit `Zoom`, odd viewport dimensions, `Rotation`, and `Shake`. `WorldToView`, `ViewToWorld`, and `VisibleBounds` use the same `T_snap` so rendering and coordinate transforms stay exact inverses, `SubpixelOffset()` returns `T_raw - T_snap` (or `(0, 0)` when `PixelSnap` is false), and `Camera.Parallax` propagates `PixelSnap`.

### Parallax decoupling, scroll limits, and `FollowViewport` (`pkg/scene`, `pkg/sceneformat`)

- `scene.Layer`, `sceneformat.LayerDoc`, `sceneformat.LayerOverride`, and `sceneformat.BuiltLayer` add `IgnoreCameraZoom`, `IgnoreCameraRotation`, optional `*float32` bounds `LimitBeginX`/`LimitBeginY`/`LimitEndX`/`LimitEndY` (zero-value-safe so `0` is a valid clamp limit while `nil` is unbounded), `FollowViewport`, and `FollowViewportScale` (`<= 0` defaults to `1`).
- In `pkg/scene`, `Layer.usesCamera(cam)` and `Layer.parallaxCamera(cam)` centralize all layer-to-camera math across `Draw`, `HitTest`, `Layer.Filters`, `Layer.Isolate`, `Layer.CacheAsTexture`, and `BackBufferCopy`. `SpaceScreen` layers with `FollowViewport` apply the viewport-centered scale transform `V(P) = (W/2, H/2) + (baseZoom * FollowViewportScale) * R(-rot) * (P - pcam)` while staying unlit in `DrawLit` / `DrawLitRange`.
- In `pkg/sceneformat`, `BuiltLayer.usesCamera(cam)` and `BuiltScene.layerCameraParams(layer, vw, vh)` centralize the exact same transform across `Draw`, `DrawLayersLit`, `DrawLayersLitRange`, `BackBufferCopy`, `Isolate`, `CacheAsTexture`, tilemap culling, and `HitTest` (`viewToLayerContent`), with `screenTileView` serving fixed screen-space layers.
- `Validate` refuses non-finite limits, `LimitBegin > LimitEnd`, and negative or non-finite `FollowViewportScale`; `Resolve` re-validates resolved limits after applying `LayerOverrides` so an override cannot produce an inverted range against base bounds. All 8 fields wire through `Clone`, `Resolve`, `Merge`, `PartitionScene`, and generated JSON schemas (`tools/gameschema`).

## Alternatives considered

### Rounding `(Camera.X, Camera.Y)` in world space for `PixelSnap`

Rounding `c.X` and `c.Y` directly before `Camera.Apply` is simpler, but breaks pixel alignment whenever `Width` or `Height` is odd (`W/2 = k + 0.5`), when `Zoom != 1` (world remainder `0.5` becomes `0.5 * Zoom` screen pixels, escaping `[-0.5, 0.5]`), or when `Rotation` or fractional `Shake` is active. Snapping the effective view-space origin `T_raw` keeps every pixel grid aligned in view space and guarantees `SubpixelOffset()` stays strictly inside `[-0.5, 0.5]`.

### Changing `Camera.InterpolatedPose` to return 4 values

Returning `(x, y, rot, zoom)` from `InterpolatedPose` would expose interpolated zoom in one call, but breaks every existing caller and test expecting 3 return values. Adding `InterpolatedZoom(alpha float32) float32` alongside `InterpolatedPose` keeps full API compatibility while recording `prevZoom` in the same `BeginStep` / `ResetInterpolation` lifecycle.

### Requiring `FollowViewportScale` to be a pointer `*float32` on `LayerDoc`

Using `*float32` on `LayerDoc` would distinguish an explicit `0` from omitted, but a zero follow-viewport scale collapses the layer transform to a singular matrix with non-invertible hit-testing. Matching `LayerDoc.RepeatWidth` / `RepeatHeight` (`float32` with `0` defaulting to `1` on `LayerDoc`, `*float32` on `LayerOverride`) keeps YAML concise and prevents degenerate transforms.

## Consequences

- **Benefits**: Desktop cursor zoom, smooth fixed-step zoom interpolation, and shimmer-free pixel-art camera snapping work out of the box in `pkg/tilemap`; distant parallax layers stay upright and constant-sized under gameplay camera zoom/shake; bounded parallax layers clamp cleanly at world edges; and `FollowViewport` `SpaceScreen` layers bridge world-anchored overlays with HUD rendering identically across `pkg/scene` and `pkg/sceneformat`.
- **Costs**: `LayerDoc` gains 8 optional fields (30 total) and `LayerOverride` gains 8 optional pointer fields (28 total), reflected in `scene.v1..v4.json` schemas and `TestMergeCoversAllDocumentFields`. When `PixelSnap` is false, `Camera.Apply` emits the exact legacy transform ops with zero overhead.
- **Verification**: Unit and pixel-readback tests (`softraster.RenderRGBA` / `sceneformat.RenderBuilt`) cover `ZoomAt`/`ZoomBy` invariance across zoom, rotation, and bounds, `InterpolatedZoom`, `PixelSnap` + `SubpixelOffset`, `IgnoreCameraZoom`, `IgnoreCameraRotation`, parallax scroll limits (including `0`, negative, one-sided, and inverted validation), `FollowViewport` + `FollowViewportScale` across `Draw`, `DrawLit`, `BackBufferCopy`, and `HitTest`, YAML round-trip, `Clone`, `Resolve`, `Merge`, `PartitionScene`, WASM build, `staticcheck`, `gameschema -check`, `changelog check`, and `internal/repocheck`.
