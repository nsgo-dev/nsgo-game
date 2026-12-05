# Agent Note: CSG tube primitive swept along a Path3D

Status: implemented

## Problem

A `path3d` curve has no geometry of its own, and the only way to turn one into a mesh was a CSG `polygon` in `mode: path` with a hand-written `points` outline (#3205). A pipe, cable or rope therefore needed a list of N trigonometric points that `validateCSGOutline` had to accept, changing its thickness or side count meant regenerating the list, and the sweep gave each side quad its edge's flat normal, so a 16-gon rendered as a faceted prism.

## Decision

`csg.Tube{Path, Radius, Segments, Interval, Rotation, Joined}.Build` in `pkg/world3d/csg/polygon.go` builds a regular ring of `Segments` sides (default 24, clamped by `clampSegments`) and sweeps it with `extrudePath`, the same function and frames `Polygon` uses in `PolygonPath` mode. `extrudePath` takes an optional `radial []v2`: nil keeps the per-edge normal for polygons, and a tube passes each ring point's unit direction, which `radialNormal` maps through the frame's right and up axes. The side is therefore smooth-shaded while caps, UVs (U around the circumference, V along arc length), step count, `Joined` and the three rotation modes are shared with the polygon sweep.

The scene format adds `shape: tube` to `CSGDoc.Shape`, reusing `radius` (required, positive), `segments`, `path` (required), `interval`, `rotation` and `joined`. `validateCSG` refuses `points`, `mode`, `depth`, `spinDegrees`, `spinSides`, `size`, `height`, `topRadius` and `tubeRadius` on a tube, each at its own field path, so a stray field is an error instead of being silently ignored and still hashed. `hashCSGSubtree` in `pkg/scenemodel/csg.go` resolves and hashes the Path3D for a tube exactly as for a path-mode polygon; without it the sweep received a nil `*bezierPath3D` inside a non-nil `math3d.Curve3D` and panicked, a missing path was not reported at `csg.path`, and moving the path did not invalidate the CSG cache. `game check` (`csgObject` in `pkg/tooling/assetcheck/scene.go`) reports a tube `path` that names no Path3D object.

## Alternatives considered

- **Build a regular polygon and call `Polygon{Mode: PolygonPath}.Build`** — the smallest change and no edit to `extrudePath`, but the side keeps one flat normal per edge, the exact faceting the issue asks to remove; the tube would add nothing over a generated `points` list.
- **A separate sweep function for tubes** — it could emit normals without touching the polygon path, but it duplicates the frame computation for three rotation modes, joined loops and winding flips, which would drift apart. A nil-able normal slice keeps one sweep.
- **Both a `csg.Tube` struct and a `TubeSolid` function** — the first draft had both; one API matching `csg.Polygon` is enough.

## Consequences

- **Benefits**: a pipe is four fields in a scene file, it shades round, and it composes with CSG booleans, materials, colliders and `game bake csg` like any other primitive.
- **Costs and known limits**: the radius is constant along the path (no per-point radius or taper), `Path3DPoint.tilt` is still not applied to the frames, and `joined` is not checked against the path's `closed` flag; each is a separate issue if wanted. When `PathRotationPolygon` flips the winding (a path heading toward +Z), the polygon sweep also negates its per-edge side normals, which then point inward; that pre-existing polygon behavior is left alone here, and the tube's radial normals stay outward (`TestTubeFlippedWindingKeepsOutwardNormals`).

## Verification

`go tool nsgo test ./pkg/world3d/csg/ -- -run Tube` checks the welded ring count `(steps+1) * segments`, radial side normals and tangent-facing cap normals for all three rotations, a joined loop with no caps or boundary edges, defaults and errors, and union and subtract with a box. `TestCSGTubeValidation` (sceneformat), `TestCSGTubeBuildBakeAndCache` and `TestCSGBuildErrorsCarryFieldPath` (scenemodel), and `TestCSGChecks` (assetcheck) cover the scene path. `TestCSGTubeGoldenRender` keeps `pkg/scenemodel/testdata/golden/csg_tube.png` (smooth) beside `csg_tube_polygon_sweep.png`, the same pipe as a 24-point polygon sweep (faceted).
