# Agent Note: math3d OBB, Capsule, NURBSCurve, and NURBSSurface

Status: implemented

## Problem

`pkg/math3d` provided `AABB`, `Sphere`, `Plane`, `Ray`, `Frustum`, and polynomial/elliptical `Curve3D` implementations, but lacked oriented bounding boxes (`OBB`), swept-sphere `Capsule` volumes, and rational B-spline curves and surfaces (`NURBSCurve`, `NURBSSurface`) (#4318). Callers doing tight picking, trigger volumes, character clearance, or exact conic/CAD geometry either had to lose tightness with world-space `AABB`s, pull in `pkg/physics3d` internals, or approximate circles and lofted surfaces with cubic polynomials.

## Decision

`pkg/math3d` adds `OBB`, `Capsule`, `NURBSCurve`, and `NURBSSurface` strictly additively with zero new dependencies, keeping all intermediate geometry and basis math in `float64`:

- **`OBB` (`pkg/math3d/obb.go`)**:
  - Stores `{Center Vec3, HalfSize Vec3, Rotation Quat}` matching `Transform` and `CurveFrame.Rotation`. Zero or non-finite `Rotation` values sanitize to `QuatIdentity`, and negative or non-finite `HalfSize` / `Center` values mark the box `Empty()`.
  - `IntersectsOBB` runs the exact 15-axis Separating Axis Theorem in `float64`. The 6 face normals are tested directly without epsilon bloat; each of the 9 edge cross-product axes `uA[i] x uB[j]` measures `|L| = hypot(r[i1][j], r[i2][j])` (avoiding cancellation near `|r[i][j]| = 1`), skips parallel pairs (`|L| <= 1e-6`, which are already covered by the 6 face normals), and applies a purely length-scaled tolerance `1e-12 * (rA + rB + |t[i2]|*|r[i1][j]| + |t[i1]|*|r[i2][j]|)`.
  - `Transform` and `OBBFromAABB` Gram-Schmidt orthonormalize the transformed local axes into a proper right-handed basis (`det == +1`, handling negative/reflection scales and 1–3 zero-scale axes cleanly) and project transformed half-edges onto the orthonormal frame so rigid/TRS transforms stay exact while sheared matrices conservatively enclose all eight transformed corners.
  - `IntersectRay` (and symmetric `Ray.IntersectOBB`) runs the local-space slab test returning `(tMin, tMax float32, hit bool)` with `tMin == 0` when `r.Origin` starts inside, matching `Ray.IntersectAABB`.
- **`Capsule` (`pkg/math3d/capsule.go`)**:
  - Stores `{Start, End Vec3; Radius float32}`, reducing smoothly to a `Sphere` when `Start == End` and a segment when `Radius == 0`.
  - `IntersectsCapsule` uses Ericson's exact segment-to-segment squared-distance solver in `float64` with a relative parallelism threshold (`denom > 1e-18 * a * e`) for parallel, collinear, and degenerate segments.
  - `IntersectsAABB` minimizes the convex piecewise-quadratic squared distance between the closed segment and the box across the at most 7 intervals between the 6 slab-plane crossings (O(1), stack-allocated, exact even for long diagonal capsules grazing box corners).
  - `IntersectRay` (and symmetric `Ray.IntersectCapsule`) unions the full-line intersections with the two endpoint spheres and the finite cylinder between them using cancellation-free midpoint quadratics in `float64`, then clamps to `t >= 0` so rays starting inside, rays parallel to the axis, and distant origins all produce exact `(tMin, tMax, hit)` intervals.
- **`NURBSCurve` and `NURBSSurface` (`pkg/math3d/nurbs.go`)**:
  - Constructors (`NewNURBSCurve`, `NewNURBSSurface`) accept unmultiplied 3D `controlPoints` and separate positive `weights` (defaulting to all `1` when `weights == nil`) rather than pre-multiplied homogeneous `Vec4` coordinates, validate degree, grid shape, non-decreasing finite knots, non-empty active domains, and positive finite weights, and defensively copy slices into internal `float64` homogeneous arrays.
  - `findKnotSpan` selects a strictly non-empty span `U[span] < U[span+1]` even at repeated endpoint knots, so Cox-de Boor denominators in `basisFuns1` can never vanish; degrees `<= 7` evaluate on stack-backed scratch arrays with zero heap allocations.
  - `NURBSCurve` implements `Curve3D` (see [Composable 3D CurvePath3D, 2D curves/Shape2D, and exported hole triangulation](2026-12-21-math3d-curves-shapes.md)), computing analytical quotient-rule derivatives `C'(u) = (A'(u) - w'(u)*C(u)) / w(u)`, subdividing per distinct knot span for 5-point Gauss-Legendre arc-length integration (so quadrature never straddles `C^0` interior knots), and binary-searching the non-uniform knot table for `DistanceToT` and Double Reflection `FrameAt`.
  - `NURBSSurface` exposes `Point(u, v)` (directly compatible with `func(u, v float32) Vec3`), unnormalized `DerivativeU` / `DerivativeV`, unit `TangentU` / `TangentV` (preserving `pkg/math3d`'s package-wide `Tangent*` = unit, `Derivative*` = unnormalized convention), and unit `Normal(u, v)` with knot-domain-invariant derivatives and a scale-relative singularity threshold (`|dU x dV| > 1e-12 * max(|dU|, |dV|)^2`) for inward-step fallback at singular poles or pinched corners.

## Alternatives considered

- **Store `OBB.Rotation` as `Mat3` instead of `Quat`**: saves converting quaternion to axes on every query, but allows callers to pass sheared, scaled, or left-handed matrices into `OBB` literals and breaks symmetry with `Transform.Rot` and `CurveFrame.Rotation`. Storing `Quat` guarantees every `OBB` represents a valid rigid orientation while `mat3f64` builds exact orthonormal axes on demand.
- **Accept homogeneous `[]Vec4` control points in `NewNURBSCurve` / `NewNURBSSurface`**: mirrors raw NURBS formulas and Three.js's internal arrays, but is a frequent source of user bugs (forgetting whether `(x, y, z)` is pre-multiplied by `w`). Separate `controlPoints []Vec3` and optional `weights []float32` make unmultiplied coordinates explicit and allow `nil` weights for non-rational B-splines.
- **Return unnormalized partial derivatives from `NURBSSurface.TangentU` / `TangentV`**: saves two method names, but breaks `pkg/math3d`'s universal convention where every `Tangent` method returns a unit vector and `Derivative` returns the unnormalized derivative. Exposing both `DerivativeU`/`DerivativeV` and unit `TangentU`/`TangentV` keeps the surface API consistent with every `Curve3D` type.
- **Approximate `Capsule.IntersectsAABB` by clamping the segment closest point to the box center**: simple and fast, but returns false negatives whenever a long capsule passes near an AABB corner or edge far from the box center. The 6-plane piecewise-quadratic solver stays O(1) and allocation-free while remaining analytically exact.

## Consequences

- Benefits: callers get exact oriented-box and capsule spatial queries without depending on `pkg/physics3d`, plus exact rational conic/CAD curves (composable with `CurvePath3D`) and surfaces (composable with `mesh3d.ParametricMesh`) in pure Go.
- Costs: `pkg/math3d` is a stable package, so `OBB`, `OBBFromAABB`, `Capsule`, `NURBSCurve`, `NewNURBSCurve`, `NURBSSurface`, `NewNURBSSurface`, and `Ray.IntersectOBB`/`Ray.IntersectCapsule` become part of its frozen public API surface.
- Verification: `pkg/math3d/obb_capsule_test.go`, `pkg/math3d/nurbs_test.go`, and runnable examples in `pkg/math3d/example_test.go` verify 15-axis SAT face and edge-edge separations, parallel-edge guards, shear/reflection `OBB.Transform`, capsule segment/hemisphere/AABB/ray intersections, exact rational circular arcs (`radius error < 1e-5`), rational cylindrical/bicubic/polar NURBS surfaces, `-race`, `wasm` build, `staticcheck`, and `internal/repocheck`.
