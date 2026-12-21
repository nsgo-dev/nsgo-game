### Added

- `pkg/math3d`: add `LineCurve3D`, `EllipseCurve3D` (`NewArcCurve3D`), and `CurvePath3D` implementing `Curve3D` with unified cumulative arc-length parameterization, continuous Double Reflection RMF transport across segment junctions, and closed-loop twist correction (#4261).
- `pkg/math2d`: add `Curve2D`, `LineCurve2D`, `QuadraticBezier2D`, `CubicBezier2D`, `EllipseCurve2D` (`NewArcCurve2D`), `SplineCurve2D`, fluent `Path2D` and `Shape2D` builders with hole support, and exported `TriangulatePolygon` (#4261).
- `pkg/world3d/csg`: add `PolygonFromShape` to extrude `math2d.Shape2D` profiles with holes directly, and reuse `math2d.TriangulatePolygon` for polygon cap triangulation (#4261).

### Fixed

- `pkg/scenemodel`: migrate CSG `Path3D` sweeps from private `bezierPath3D` to `math3d.CurvePath3D`, eliminating Rotation-Minimizing Frame twist jumps at multi-segment junctions (#4261).
