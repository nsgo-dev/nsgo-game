# Agent Note: Panorama, aperture blades and motion blur on scene cameras

Status: implemented

## Problem

`lightbake.RenderCamera` draws panoramas, polygonal bokeh and motion blur, but a scene file could carry none of them, so tools that stage Blender scenes as scene files dropped them.

## Decision

`Camera3DDoc` gains `panorama` and `motionBlur`, and `DOFDoc` gains `blades` and `bladeRotation`. `lightbake.CameraRenderOptions.ApplySceneCamera` maps them, with the authored `dof`, to render options.

- The panorama is a block beside `projection`, not new projection kinds. `lightbake` itself treats it as a replacement for a perspective camera's projection, and the many callers that branch on perspective or orthographic keep a camera they can draw as a preview.
- Raster image renders of the scene's own camera refuse a panorama. A `Renderer` handed a `scene3d.Camera` cannot see it and draws the perspective view.
- `motionBlur` is in frames, as in Blender. The scene file has no animation of its own to pose, so the caller supplies the pose function and the length of a frame; `game render` uses the timeline.
- `ApplySceneCamera` leaves depth of field out for equirectangular and mirror-ball cameras, which `RenderCamera` refuses to combine, because Blender keeps the setting on such cameras and ignores it.
- An `fStop` panorama takes its blur from the radius of the opening, since `LensBlur` is a fraction of the frame height and each panorama maps height to angle in its own way.

## Alternatives considered

- **New `ProjectionKind` values**: every comparison with the perspective kind (field of view animation, export, the editor) would need to learn them, for a camera only the path tracer draws.

## Consequences

`game render -renderer pathtrace` now draws an authored `dof` that it ignored before, so such renders change.
