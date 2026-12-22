# Agent Note: Runtime 3D camera controls, local TransformControls, DragControls, and frustum SelectionBox

Status: implemented

## Problem

Interactive 3D camera navigation and object manipulation were split and incomplete:

- `scene3d.OrbitController` only supported spherical screen-plane orbit without azimuth limits, auto-rotation, ground-plane panning (`MapControls`), orthographic `OrthoHeight` zoom, zoom-to-cursor, or platform-neutral pointer/wheel/touch routing.
- `scene3d` had no gimbal-free quaternion `ArcballController` and no damped 6-DOF `FlyController` with roll (the existing `NewFlyController` returned an Euler `*FPSController` with clamped pitch).
- `render3d.Gizmo` hardcoded world axes, lacked planar scale handles, a view-aligned outer rotate ring, and camera-distance scaling, and there were no runtime stateful `TransformControls`, `DragControls`, or 3D frustum marquee selection (`SelectionFrustum` / `Scene.SelectBox`).

## Decision

1. **Keep all new runtime controls in `pkg/scene3d` free of `nsgo` imports.** `OrbitController` extensions (`OrbitPanMode`, `MinYaw`/`MaxYaw`, `AutoRotate`, `ZoomBy`, `ZoomToCursor`, `NewMapController`, orthographic `OrthoHeight` sync), `ArcballController`, 6-DOF `FlyController` (`NewFreeFlyController`), `CameraInputAdapter` (`PointerInput`/`WheelInput`/`TouchInput`), `TransformControls`, `DragControls`, and `SelectionFrustum`/`Scene.SelectBox`/`Scene.SelectBoxInto` depend only on the Go standard library and `pkg/math3d`.
2. **Preserve backwards compatibility for existing APIs.**
   - `scene3d.NewFlyController(pos, target) *FPSController` remains unchanged so existing callers and tests stay intact; the new 6-DOF quaternion type is `FlyController` constructed with `NewFreeFlyController(pos)`.
   - `OrbitController` keeps unbounded azimuth when `MinYaw == MaxYaw == 0` (clamping activates when `MinYaw < MaxYaw`), keeps `PanScreenSpace` as the zero-value default, and syncs orthographic `OrthoHeight` proportionally to `Distance` without jumping on the initial `Apply`.
   - `render3d.Gizmo` keeps zero/identity `Orientation` in world space and only emits the outer `AxisScreen` rotate ring when `ViewDir` is non-zero, preserving exact segment counts and zero-allocation buffer sizes for zero-valued `Gizmo`.
3. **Use exact Gribb-Hartmann sub-frustum row combinations for `SelectionFrustum`.** Computing `(r0 - ndcMinX*r3)`, `(ndcMaxX*r3 - r0)`, `(r1 - ndcMinY*r3)`, and `(ndcMaxY*r3 - r1)` in `float64` before normalizing avoids precision blow-up on narrow marquees and handles perspective, orthographic, asymmetric, shifted, forward-Z, finite reversed-Z, and infinite reversed-Z (`Far = +Inf`, where the far plane row is `(0, 0, 0, near)`) uniformly.
4. **Render `TransformControls` via `render3d.DrawTransformControls` and `GizmoCameraScale`.** Both `scene3d.TransformControls` and `render3d.Gizmo` share identical handle dimensions and camera-distance scaling formulas so rendered handles match picked hit regions without creating a circular dependency.

## Alternatives considered

- **Import `nsgo/core` events directly in `pkg/scene3d` for `CameraInputAdapter`:** Strongest argument is zero event-struct translation for NSGo UI callers. Rejected because `scene3d` controllers must remain usable headlessly and independent of the windowing layer.
- **Replace `NewFlyController`'s return type with `*FlyController`:** Strongest argument is a shorter constructor name for the 6-DOF controller. Rejected because `NewFlyController` is already tested and documented as returning `*FPSController` (`Yaw`, `Pitch`, `MaxLookDelta`); breaking it would disrupt existing callers.
- **Always emit the outer screen-space rotate ring in `render3d.Gizmo.Segments`:** Strongest argument is zero configuration needed for rotate mode. Rejected because a zero-valued `Gizmo` has no camera view direction and existing tests assert `32*3` segments for default `GizmoRotate`.

## Consequences

- **Benefits:** Games, 3D viewers, and tools built on `nsgo-game` gain reusable Orbit/Map/Arcball/6-DOF Fly controllers with pointer/wheel/touch input routing, World/Local `TransformControls`, plane-constrained `DragControls`, local-space `render3d.Gizmo` handles, and zero-allocation BVH-backed 3D marquee selection across all depth conventions.
- **Costs:** `scene3d.TransformControls` and `render3d.Gizmo` duplicate handle geometry constants (planar square bounds, center sphere radii, outer ring radius) to keep `scene3d` free of `render3d`/`nsgo` imports; any change to handle geometry must update both files together.
