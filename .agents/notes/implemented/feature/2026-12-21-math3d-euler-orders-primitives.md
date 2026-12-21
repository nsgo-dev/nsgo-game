# Agent Note: math3d Euler orders and geometric query primitives

Status: implemented

## Problem

`pkg/math3d` is a stable base package whose quaternion API only exposed two intrinsic Euler orders (`YXZ` via `QuatFromEuler`/`ToEuler` and `XYZ` via `QuatFromEulerXYZ`/`ToEulerXYZ`) and lacked `Triangle`, `Line3`, `Spherical`, `Cylindrical`, `QuatFromUnitVectors`, and common geometric query helpers on `Vec3`, `Quat`, `Plane`, `Ray`, `Sphere`, and `AABB` (#4260). Callers working with DCC/CAD formats, camera rigs, or mesh queries had to duplicate edge-case math (gimbal-lock extraction, antiparallel shortest-arc rotations, ray-segment Voronoi regions, pole clamping).

## Decision

`pkg/math3d` adds all six intrinsic Euler orders and the missing geometric primitives strictly additively so existing stable APIs (`QuatFromEuler`, `ToEuler`, `QuatFromEulerXYZ`, `ToEulerXYZ`) remain unchanged:

- **Euler orders (`pkg/math3d/euler.go`)**: `EulerOrder` (`EulerXYZ` as zero value, `EulerYXZ`, `EulerZXY`, `EulerZYX`, `EulerYZX`, `EulerXZY`) and `Euler{X, Y, Z float32; Order EulerOrder}` store angles always keyed to their axis (`X`, `Y`, `Z`) with intrinsic composition `R_A * R_B * R_C`. `QuatFromEulerOrder`, `(Quat).ToEulerOrder`, and `Mat4FromEulerOrder` (plus convenience `Euler.ToQuat` and `Euler.ToMat4`) perform extraction in `float64` with a `1e-12` `math.Hypot` gimbal-lock band, matching the precision established by `ToEuler`. Unrecognized orders fall back to `EulerXYZ`.
- **Geometric primitives (`pkg/math3d/primitives.go`)**:
  - `Triangle` evaluates `Barycoord` (returning `(Vec3, bool)` with a scale-relative degeneracy check) and `ClosestPoint` (Ericson's 7-region Voronoi method) in `float64`. `ContainsPoint` tests whether `p` projected onto the triangle's plane lies inside or on the boundary, avoiding arbitrary 3D plane-thickness tolerances.
  - `Line3` exposes segment and infinite-line closest-point queries via `clampToLine bool`.
  - `Spherical` and `Cylindrical` follow the package's right-handed Y-up convention (`Phi` from `+Y`, `Theta` from `+Z` toward `+X`). `Spherical.ClampPoles` uses `eps = 1e-5` so `sin(Phi)^2 >= 1e-10 >> 1e-12` stays safely outside `LookAt`'s collinearity threshold in `float32`.
- **Shortest-arc and query helpers (`vec.go`, `quat.go`, `bounds.go`)**:
  - `QuatFromUnitVectors` evaluates normalization, dot, and cross product in `float64`, returns `QuatIdentity` for zero vectors, and chooses a deterministic orthogonal axis for antiparallel pairs (`r < 1e-12`). `spline.go`'s unexported `shortestArcTransport` keeps its existing RMF fallback semantics untouched.
  - `Vec3.AngleTo` and `Quat.AngleTo` use `atan2` in `float64` rather than `acos` to preserve precision near `0` and `pi`.
  - `Ray.Transform` applies `TransformPoint` to `Origin` and `TransformDir` (unnormalized) to `Dir`, preserving the ray parameter `t` across affine transforms (`r.Transform(m).At(t) == m.TransformPoint(r.At(t))`). `Ray.DistanceSqToSegment` runs Eberly's ray-segment Voronoi solver in `float64` and returns `(distSq, pointOnRay, pointOnSegment)`.

## Alternatives considered

- **Pass `(x, y, z float32, order EulerOrder)` to `QuatFromEulerOrder` and `Mat4FromEulerOrder` instead of `Euler`**: saves constructing a struct literal at call sites, but leaves `Euler` disconnected from the conversion constructors and forces callers to unpack `e.X, e.Y, e.Z, e.Order` on every round-trip. Taking and returning `Euler` keeps the `Quat -> Euler -> Quat` and `Euler -> Mat4` flows uniform with `QuatFromMat3`/`QuatFromMat4`.
- **Normalize `Ray.Dir` inside `Ray.Transform`**: keeps `Dir` unit-length under scale transforms like Three.js `Ray.applyMatrix4`, but breaks parameter invariance `r.Transform(m).At(t) == m.TransformPoint(r.At(t))` needed when raycasting in non-uniformly scaled local space. Existing `Ray.Intersect*` methods already handle non-unit `Dir`.
- **Use `1e-6` for `Spherical.ClampPoles`**: matches Three.js `makeSafe` (which uses `float64`), but in `float32` `sin(1e-6)^2 == 1e-12`, which still trips `LookAt`'s `r.LenSq() < 1e-12` pole fallback. `1e-5` (~0.0006 deg) gives two orders of magnitude of margin.
- **Require `Triangle.ContainsPoint` to test distance from the triangle plane**: rejects points far above or below the triangle, but introduces an arbitrary scale-dependent epsilon that breaks after float32 transforms; callers who want 3D surface proximity can compare `tri.ClosestPoint(p).Dist(p)` against their own tolerance.

## Consequences

- Benefits: callers gain all six intrinsic Euler orders and standard 3D geometric queries in pure Go with zero allocations and full `float64` intermediate precision at poles, gimbal locks, and tiny angles.
- Costs: `pkg/math3d` is stable, so the new exported types and method signatures (`Euler`, `EulerOrder`, `Triangle`, `Line3`, `Spherical`, `Cylindrical`, and the new helpers) are now part of the frozen API surface.
- Verification: `pkg/math3d/euler_primitives_test.go` tests all six Euler orders (including exact and near ±90° gimbal locks), all Voronoi regions of `Triangle.ClosestPoint` and `Ray.DistanceSqToSegment`, pole clamping, and parallel/antiparallel `QuatFromUnitVectors`, and `pkg/math3d/example_test.go` provides runnable `Example` functions for every new type.
