# Agent Note: Composable 3D CurvePath3D, 2D curves/Shape2D, and exported hole triangulation

Status: implemented

## Problem

`pkg/math3d` provided single-segment Bézier/Hermite curves and homogeneous splines, but lacked `LineCurve3D`, `EllipseCurve3D`/`ArcCurve3D`, and a heterogeneous `CurvePath3D` joining mixed `Curve3D` segments. As a result, `pkg/scenemodel/csg.go` carried a private `bezierPath3D` whose `FrameAt` re-initialized the RMF from `worldUp` at the start of every segment, producing visible frame twist jumps at segment joins on non-planar multi-segment sweeps. Separately, `pkg/math2d` had no 2D curves, fluent `Path2D`/`Shape2D` builders, or exported 2D polygon-with-holes triangulator, leaving `pkg/world3d/csg/polygon.go` with unexported ear-clipping and hole-bridging code and raw `[]math3d.Vec2` inputs (#4261).

## Decision

The changes extend stable `pkg/math3d` and `pkg/math2d` strictly additively and unify the duplicated curve-path and hole-triangulation code in `pkg/scenemodel` and `pkg/world3d/csg`:

- **3D curves and composite paths (`pkg/math3d/curve.go`)**:
  - `LineCurve3D` and `EllipseCurve3D` (with `NewArcCurve3D`) implement `Curve3D`. `EllipseCurve3D` builds an orthonormal plane basis from `xAxis` and `yAxis`, resolves full `2*pi` sweeps with a `1e-5` rad tolerance so `float32(2*math.Pi)` never wraps to near zero, integrates arc length with 64-step 5-point Gauss–Legendre quadrature and safeguarded Newton–Raphson inversion, and precomputes Double Reflection RMFs with closed-loop twist correction.
  - `CurvePath3D` joins heterogeneous `Curve3D` segments into one arc-length-parameterized `Curve3D` (`Point(t)` maps proportionally to cumulative `float64` arc length). Rather than sampling RMFs uniformly in global distance (which would starve a short tight fillet arc next to a long straight line), each active segment owns its own local arc-length sample table (`2` steps for `LineCurve3D`, `32` for curved segments, `64` for a single segment) linked continuously across every segment junction via `doubleReflectionStep` (falling back to shortest-arc transport at C0 corners). Closed paths compute holonomy across the closing junction and distribute `-phi` linearly in global arc-length fraction `d / total`. All read methods are immutable and safe for concurrent access after `NewCurvePath3D` / `Add` / `ClosePath`.
- **`pkg/scenemodel/csg.go` migration**:
  - The private `bezierPath3D` type is removed; `newCSGPath` constructs a `*math3d.CurvePath3D` from the transformed `*math3d.CubicBezier3D` segments while preserving the exact `bezierSegCtrl` cache hash layout. This fixes the midpoint RMF twist jump on multi-segment `Path3D` polygon sweeps (verified visually in `pkg/scenemodel/testdata/golden/csg_tube_polygon_sweep.png`).
- **2D curves, fluent builders, and exported hole triangulation (`pkg/math2d/curve.go`, `path.go`, `triangulate.go`)**:
  - `Curve2D` is implemented by `LineCurve2D`, `QuadraticBezier2D`, `CubicBezier2D`, `EllipseCurve2D` (`NewArcCurve2D`), `SplineCurve2D` (Barry–Goldman Catmull–Rom with configurable `alpha`), `Path2D`, and `Shape2D`.
  - `Path2D` and `Shape2D` provide fluent `MoveTo`, `LineTo`, `QuadraticCurveTo`, `BezierCurveTo`, `SplineThru`, `Arc`, `Ellipse`, `ClosePath`, `Points`, and `SpacedPoints` builders. `Arc` and `Ellipse` take absolute centers (matching Canvas 2D) and insert a connecting `LineCurve2D` only when the path already has a current point differing from the arc start. `Shape2D` exposes `Holes []*Path2D` alongside fluent `AddHole`, `HolePoints`, `SpacedHolePoints`, `ExtractPoints`, and `Triangulate`.
  - `TriangulatePolygon(outer []Vec2, holes [][]Vec2) ([]Vec2, [][3]int, error)` normalizes arbitrary contour windings (outer CCW, holes CW), deduplicates consecutive/closing vertices, bridges holes via rightmost-vertex `+X` ray visibility, and ear-clips to CCW triangles.
  - Because `pkg/math2d` is enforced FMA-free by `internal/detmath/determinism_test.go` (`TestNoFusedMultiplyAddOnArm64`), every product feeding an addition or subtraction in `pkg/math2d` is explicitly rounded with `float64(...)` / `float32(...)`.
- **`pkg/world3d/csg/polygon.go` reuse**:
  - `triangulate2D` and `triangulateWithHoles` delegate directly to `math2d.TriangulatePolygon`, removing the duplicated hole-bridging implementation introduced in [CSG polygon shapes with holes](2026-12-06-csg-polygon-holes-3206.md) (while keeping `text.go`'s clearance-aware `triangulateRing` and `bridgeHole` untouched for glyph extrusion).
  - `PolygonFromShape(shape *math2d.Shape2D, divisions int) Polygon` converts a `Shape2D` and its holes directly into a `csg.Polygon` ready for depth, spin, or path extrusion.

## Alternatives considered

- **Equal-per-segment `t` parameterization for `CurvePath3D`**: matches `HermiteSpline3D` / `CatmullRom3D` where `t = i / N` lands on control point `i`, but causes sudden speed jumps when mixing long lines and short arcs and diverges from `scenemodel`'s prior `bezierPath3D` and Three.js `CurvePath`. Arc-length-proportional `t` keeps `Point(t)` uniform-speed and makes `Point(DistanceToT(dist)) == PointAtDistance(dist)` exact.
- **Relative center coordinates for `Path2D.Arc` / `Ellipse`**: mirrors Three.js `Path.arc` (which offsets from `currentPoint`), but forces callers to distinguish `arc` from `absarc` and commonly produces off-center holes. Absolute centers with Canvas 2D auto-connect semantics make both standalone circles (`NewPath2D().Arc(cx, cy, r, ...)`) and filleted contours natural with one method.
- **Unifying `pkg/world3d/csg/text.go`'s `bridgeHole` / `triangulateRing` into `math2d.TriangulatePolygon`**: `text.go` passes a non-zero T-junction weld clearance `ex.tol` to `triangulateRing` so narrow font ears wider than `tJunctionEps` are preferred first. Keeping that specialized clearance pass in `text.go` avoids exposing a CSG-internal tolerance knob on `math2d`'s stable API.

## Consequences

- Benefits: callers get composable heterogeneous 3D paths with continuous RMFs across vertical and closed loops, fluent 2D curve/shape construction, deterministic arm64/amd64 hole triangulation, and direct `Shape2D -> csg.Polygon` extrusion, while removing ~440 lines of duplicated private curve-path and hole-triangulation code across `scenemodel` and `csg`.
- Costs: `pkg/math3d` and `pkg/math2d` are stable packages, so the new exported types and functions (`LineCurve3D`, `EllipseCurve3D`, `CurvePath3D`, `Curve2D`, `LineCurve2D`, `QuadraticBezier2D`, `CubicBezier2D`, `EllipseCurve2D`, `SplineCurve2D`, `Path2D`, `Shape2D`, `TriangulatePolygon`) become part of their frozen API surface, and `pkg/world3d/csg` now imports `pkg/math2d` (which depends only on `math` and `nsgo/core`, remaining within `cpuGeometryPackages`).
- Verification: `pkg/math3d/curve_test.go`, `pkg/math2d/curve_test.go`, `pkg/world3d/csg/shape_extrude_test.go`, runnable `Example` tests in all three packages, `TestNoFusedMultiplyAddOnArm64`, `-race` runs, `staticcheck`, `internal/repocheck`, and updated `csg_tube_polygon_sweep.png` golden verify continuity, triangulation accuracy, determinism, and watertight 3D extrusion.
