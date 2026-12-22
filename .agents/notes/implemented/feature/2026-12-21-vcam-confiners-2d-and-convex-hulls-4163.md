# Agent Note: 2D vcam confiners and convex confiners from scene files (#4163)

Status: implemented

## Problem

`buildVCam2D` gave every 2D vcam the scene camera bounds and never read `vcam.confiner`, so a per-room 2D camera could not be held inside its room from the scene file, and games set `Bounds2D` by hand after `BuildVCamDirector`. A 3D `confiner` object always became an oriented box from its scale, so an angled room let the view leak past its walls even though `camera.NewConvexHullConfiner3D` existed. This builds on [the virtual camera note](2026-12-02-virtual-cameras-and-vcam-component-1634.md).

## Decision

- `camera.Confiner2D` confines a 2D vcam's own pose before the Director blends, like `VirtualCamera.Confiner` in 3D. It holds an optional rectangle (`Bounds`, clamped exactly as `tilemap.Camera.Clamp` does) and an optional convex polygon (`Polygon`, built by `NewPolygonConfiner2D` as the convex hull of any points). The polygon clamp keeps every corner of the turned view inside: each edge moves inward by the view's support along its normal, the resulting region is clipped from the polygon, and the center goes to the region's closest point. When no center fits, the view is shrunk about its center by bisection until one does, which centers it on the polygon's widest part. `Smoothing` mirrors `Confiner3D.Step`.
- `VirtualCamera` remembers the last positive view size the Director stepped it with (and `Director.Snap` passes it before snapping), because `Snap` and lazy `Pose2D` step with a zero view size.
- The scene's `confiner` resolves in `pkg/sceneformat/vcam_confiner.go`. In 2D the area is the object's `polygon2d` outline, else its `collider2d` or `trigger2d` box (other shapes are an error), else the unit square its transform scales, all through the object's world transform. An axis-aligned result becomes `Bounds` intersected with the scene camera bounds (an empty intersection is an error); anything else becomes `Polygon`, cut to the scene bounds because the Director clamps every pose to them afterwards, with the scene bounds as `Bounds`. In 3D the volume is the hull of the object's `path3d` points, else the hull of its top-level convex `collider3d` or `trigger3d` (the same mesh or model physics hulls, loaded through `VCamBuildOptions.FileResolver`), else the old oriented box.
- The scene camera bounds stay on every 2D pose (`Pose2D.Bounds`), so the Director still clamps the blended pose to the level.

## Alternatives considered

- Putting each room's rectangle in `VirtualCamera.Bounds2D` (or the rig's `Camera.Bounds`), which needs no new type. `Pose2D.Lerp` holds the outgoing pose's bounds until a blend ends and the Director clamps the blended pose to them, so a blend from room A to room B would stay pinned to A's wall and then jump a full view width when it finished.
- One polygon path for rectangles too. A polygon shrinks an oversized view uniformly, while `tilemap.Camera.Clamp` centers only the axis that does not fit and keeps the other clamped; rooms narrower than the view but taller than it would then show past their ceilings and floors.
- Hulling every `mesh` or `model` confiner object. Existing scenes may draw a primitive on their box confiner object, and a `model` would start needing a `FileResolver`; the hull is opt-in through a convex collider or trigger, or a `path3d`, which no box confiner object carried before.
- A new `vcam_confiner` component with a point list. Point sets already have an editable home in `polygon2d` and `path3d`, and a 3D point-list field kind would have touched the component registry, schema generator and inspector.

## Consequences

- Benefits: 2D room-by-room cameras are authored in the scene file and blend smoothly at the door; 3D rooms of any convex shape confine exactly. Scenes without `confiner`, and 3D confiner objects without `path3d` or a convex collider, build as before.
- Costs: the polygon clamp clips the polygon once per step (40 times while bisecting an oversized view), with scratch buffers so steady-state steps do not allocate. A confiner is resolved once when the director is built and does not follow a moving confiner object.
- Tests: `pkg/camera/confiner2d_test.go` covers hulls, the rectangle's parity with `tilemap.Camera.Clamp`, rotated views inside polygons, oversized views, smoothing, a confined blend without a jump and zero allocations; `pkg/sceneformat/vcam_confiner_test.go` walks a target through two confined rooms with a trigger blend and covers polygon, rotated-box, path3d and convex-trigger confiners and their errors.
