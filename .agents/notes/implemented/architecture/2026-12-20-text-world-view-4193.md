# Agent Note: World-space text takes `text.WorldView`, not `*scene3d.Camera`

Status: implemented

## Problem

`pkg/text` is dimension-agnostic (layout, rich text, SDF fonts) and is used by 2D games, `gameui` and headless layout tools. Its world-space helpers in `pkg/text/world.go` (`SDFFont.LayoutWorld`, `DrawWorld`, `AppendWorldQuads`) took a `*scene3d.Camera`, and that one import linked `pkg/scene3d`, `pkg/save`, `pkg/sound`, `nsgo/gpu` and `nsgo/audio` into every program importing `text` (issue #4193). The helpers read only the view-projection, `ProjMatrix()[5]`, the camera position and forward direction, and whether the projection is orthographic, so the edge also tied `text`'s stability promotion to `scene3d`'s for no functional reason.

## Decision

`text` owns a plain value type, `text.WorldView{ViewProj, Proj math3d.Mat4; Pos, Forward math3d.Vec3; Orthographic bool}`, and the three helpers take it in place of the camera. The 3D side builds it: `render3d.TextView(cam *scene3d.Camera) text.WorldView` reads `ViewProj()`, `ProjMatrix()`, `Pos`, `Forward()` and `Projection.Kind`, exactly what the helpers read before, so projections are unchanged. `render3d.Label3D.AppendQuads` keeps its `*scene3d.Camera` signature and converts with `TextView`, so `scenemodel` and `lightbake` callers do not change. `scene3d` does not import `text`.

The zero `WorldView` stands for the old nil camera: `LayoutWorld` and `DrawWorld` show nothing through it, and `AppendWorldQuads` culls no back faces, which is what a nil camera did. `TextView(nil)` returns it.

`internal/repocheck/headless_deps_test.go` (`TestTextDoesNotLink3D`) fails if `go list -deps ./pkg/text` lists any of those five packages again.

## Alternatives considered

- **An interface in `text` that `*scene3d.Camera` satisfies** (`ViewProj() math3d.Mat4`, `Forward() math3d.Vec3`, ...): callers would pass the camera unchanged. Rejected because the camera has no method for the projection kind or the position, so `scene3d` would need new methods shaped for `text`, a nil `*scene3d.Camera` in a non-nil interface reintroduces the nil-check trap, and an interface call per label is a hidden indirection where a value of five fields is explicit.
- **Move the world-space helpers into a `text3d` subpackage**: keeps `*scene3d.Camera` in the signature. Rejected because `LayoutWorld` uses unexported layout and glyph-cache internals of `SDFFont`; splitting them would mean exporting those internals or duplicating them, a larger change than replacing one parameter.
- **Put the converter in `scene3d` as `Camera.TextView()`**: rejected because it would make `scene3d` import `text`, the reverse edge the issue forbids.

## Consequences

- **Benefits**: a 2D game or headless tool using `text` no longer links the 3D scene, save, sound, GPU or audio packages, and the repocheck guard keeps it that way. `text`'s promotion no longer waits on `scene3d`.
- **Costs and known limits**: direct callers of the three experimental methods must wrap their camera with `render3d.TextView(cam)` (a breaking change to an Experimental package, recorded in the changelog). `Label3D.AppendQuads` now computes `ViewProj()` and `ProjMatrix()` per label even though `AppendWorldQuads` reads only the culling fields; this is two 4x4 products per label, small beside the glyph layout it runs.
