### Changed

- `game/pkg/physics3d/physics3ddebug`: every `viewProj` parameter is a `math3d.Mat4`, and drawing and `Project` clip for `[0, 1]` depth by default, matching `math3d.Perspective`, `math3d.Ortho`, the `render3d` cameras and `render3d.DebugDraw`; `DebugStyle.DepthNO`, `DrawLine3DNO` and the new `ProjectNO` opt into `[-1, 1]` depth for `math3d.PerspectiveNO` and `math3d.OrthoNO`. `DebugStyle.DepthZO` and `DrawLine3DZO` are gone: drop them, since their behavior is now the default (#4190).

### Removed

- `game/pkg/physics3d`: `Mat4`, `Mat4Identity`, `Mat4Mul`, `Mat4Perspective`, `Mat4Ortho` and `Mat4LookAt`; use `math3d.Mat4`, `math3d.Mat4Identity`, `Mat4.Mul`, `math3d.PerspectiveNO`, `math3d.OrthoNO` and `math3d.LookAt` (#4190).
