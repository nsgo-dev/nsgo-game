### Added

- `game/scene3d`: extended `OrbitController` (azimuth clamps, `AutoRotate`, `PanGroundPlane` / `NewMapController`, orthographic `OrthoHeight` zoom, `ZoomToCursor`), added gimbal-free `ArcballController`, 6-DOF `FlyController`, platform-neutral `CameraInputAdapter`, stateful `TransformControls` and `DragControls`, and BVH-accelerated 3D frustum `SelectionFrustum` / `Scene.SelectBox` (#4286).
- `game/render3d`: added local-space `Gizmo.Orientation`, planar scale handles, view-aligned outer rotate ring (`AxisScreen` via `Gizmo.ViewDir`), `GizmoCameraScale`, and `DrawTransformControls` (#4286).
