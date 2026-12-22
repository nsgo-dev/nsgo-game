---
title: 3D Math Conventions
description: Coordinate conventions, vectors, rotations, matrices and rays.
group: 3D & Real-Time
order: 95
---

`math3d` provides pure-Go `float32` vectors, matrices, quaternions, transforms, bounding volumes, rays, planes, and frustums with a single consistent set of conventions matching glTF 2.0, WebGPU, and Metal.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/math3d"
```

## Quick Reference

| Property | Convention | Notes |
| --- | --- | --- |
| Handedness | Right-handed, Y-up | `+X` right, `+Y` up, `-Z` forward |
| Angles | Radians | Right-handed CCW looking down `+axis`; `DegToRad` / `RadToDeg` |
| Matrix storage | Column-major (`[9]float32`, `[16]float32`) | Matches WGSL `mat4x4<f32>`, Metal `simd::float4x4`, GLSL `mat4`, glTF 2.0 |
| Vector convention | Column vectors (`M * v`) | Composition runs right-to-left: `(A * B) * v = A * (B * v)` |
| Transform order | `TRS` (`T * R * S`) | Scale first, then rotate, then translate |
| Clip-space depth (NDC) | `[0, 1]` default (`ZO`) | WebGPU / Metal / Vulkan; `[-1, 1]` available via `*NO` |
| Quaternions | `(X, Y, Z, W)` | Identity `{0, 0, 0, 1}`; matches glTF 2.0 `[x, y, z, w]` |
| Euler order | Intrinsic `YXZ` default; all 6 orders | `QuatFromEuler` (`YXZ`), `*XYZ`, or `EulerOrder` (`XYZ`, `YXZ`, `ZXY`, `ZYX`, `YZX`, `XZY`) |

## Coordinate System

`math3d` uses a **right-handed, Y-up** coordinate system:

- `+X` points **right** (`Vec3Right()`).
- `+Y` points **up** (`Vec3Up()`).
- `-Z` points **forward** (`Vec3Forward()`). A camera at the origin with identity view looks down `-Z`, while `+Z` points out of the screen toward the viewer.

Cross products obey the right-hand rule:

```text
+X × +Y = +Z
+Y × +Z = +X
+Z × +X = +Y
```

All rotation functions take **radians**. A positive angle rotates **counter-clockwise** when looking from the positive tip of the rotation axis toward the origin (curl the fingers of your right hand with your thumb pointing along `+axis`):

- `RotateX(+π/2)` rotates `+Y` to `+Z`.
- `RotateY(+π/2)` rotates `-Z` (forward) to `-X` (left).
- `RotateZ(+π/2)` rotates `+X` to `+Y`.

## Matrices and Storage Layout

`Mat3` (`[9]float32`) and `Mat4` (`[16]float32`) are stored in **column-major** order. The element at `(row, col)` sits at `col*3 + row` for `Mat3` and `col*4 + row` for `Mat4`:

```text
Mat4 indices:
  col 0   col 1   col 2   col 3
[  m[0]    m[4]    m[8]   m[12] ]   row 0
[  m[1]    m[5]    m[9]   m[13] ]   row 1
[  m[2]    m[6]   m[10]   m[14] ]   row 2
[  m[3]    m[7]   m[11]   m[15] ]   row 3
```

Because WGSL (`mat4x4<f32>`), Metal (`simd::float4x4`), GLSL (`mat4`), and glTF 2.0 `node.matrix` are all column-major, a `Mat4` can be uploaded directly to a GPU uniform buffer with no transpose.

Vectors are column vectors multiplied on the right (`M * v`). Matrix multiplication therefore composes **right-to-left**:

```go
// Scale first, then rotate, then translate: M = T * R * S
model := math3d.TRS(pos, rot, scale)

// Model -> World -> View -> Clip: MVP = P * V * M
mvp := proj.Mul(view).Mul(model)
```

For surface normals under non-uniform scale, transform with `NormalMatrix(model)` (the inverse-transpose of the upper-left 3×3) and re-normalize.

## Clip Space and Depth Range

`Perspective` and `Ortho` default to **zero-to-one (`[0, 1]`)** NDC depth, matching **WebGPU**, **Metal**, **Vulkan**, and **Direct3D**:

- View-space `z = -near` maps to NDC `z = 0`.
- View-space `z = -far` maps to NDC `z = 1`.
- View-space `x` and `y` map to `[-1, 1]`.

Both depth conventions are provided explicitly so code targeting OpenGL or WebGL can opt into `[-1, 1]` without custom matrices:

| Depth range | Perspective | Orthographic | Frustum extraction |
| --- | --- | --- | --- |
| `[0, 1]` (WebGPU / Metal / Vulkan) | `Perspective` / `PerspectiveZO` | `Ortho` / `OrthoZO` | `FrustumFromMat4` / `FrustumFromMat4ZO` |
| `[-1, 1]` (OpenGL / WebGL) | `PerspectiveNO` | `OrthoNO` | `FrustumFromMat4NO` |

## Quaternions and Transforms

`Quat` stores `{X, Y, Z, W}` with identity `QuatIdentity() = {0, 0, 0, 1}`, matching glTF 2.0's `[x, y, z, w]` ordering.

- **Equivalence**: `q` and `-q` represent the same 3D rotation. `Slerp` and `Nlerp` automatically negate the target when `q.Dot(b) < 0` so interpolation always follows the **shortest arc**.
- **Composition**: `q1.Mul(q2)` applies `q2` first and then `q1`, matching `q1.ToMat4().Mul(q2.ToMat4())`.
- **Euler angles**: `QuatFromEuler(pitch, yaw, roll)` and `ToEuler()` use intrinsic **YXZ** (`Ry(yaw) * Rx(pitch) * Rz(roll)`), standard for cameras and characters. Intrinsic **XYZ** (`Rx(x) * Ry(y) * Rz(z)`) is available via `QuatFromEulerXYZ` and `ToEulerXYZ`. All six intrinsic orders (`EulerXYZ`, `EulerYXZ`, `EulerZXY`, `EulerZYX`, `EulerYZX`, `EulerXZY`) are available via `Euler`, `QuatFromEulerOrder`, `ToEulerOrder`, and `Mat4FromEulerOrder`, where `Euler{X, Y, Z}` always holds angles around the X, Y, and Z axes respectively. All extractors run in float64, keeping outer axes separate right up to the ±90° gimbal pole; only an exact lock folds the third axis into the first.
- **Shortest-arc alignment**: `QuatFromUnitVectors(from, to)` builds the shortest-arc rotation between two directions (normalizing internally and handling antiparallel pairs with a deterministic orthogonal 180° axis). `Quat.AngleTo` and `Quat.RotateTowards` measure and step shortest-arc angles.
- **Orientation vs. View**: `LookRotation(forward, up)` builds a world orientation quaternion whose local `-Z` points along `forward` and local `+Y` points toward `up`. For a camera at `eye` looking at `target`, `Transform{Pos: eye, Rot: LookRotation(target.Sub(eye), up), Scale: Vec3One()}.ToMat4()` is the exact inverse of `LookAt(eye, target, up)`.

`Transform` pairs `Pos`, `Rot`, and `Scale` for scene hierarchies and interpolation (`Lerp` linearly interpolates position and scale and uses `Slerp` for rotation). `parent.Mul(child)` composes TRS directly; for hierarchies that combine non-uniform parent scale with rotated children (which introduces shear), compose as `Mat4`. Likewise `t.Inverse()` undoes `t` under `Mul` but is the geometric inverse only for rigid, uniformly scaled or unrotated transforms: the inverse of a non-uniform scale under a rotation shears, so it is not a TRS. `t.InverseMat4()` returns the exact inverse matrix for every transform (and `false` when a scale component is zero or the inverse would overflow `float32`), so use it to map world points back into a non-uniformly scaled local space.

## Bounds, Rays, Planes, and Frustums

- **`AABB`**: Axis-aligned bounding box `{Min, Max}`. Start incremental bounds with `AABBEmpty()`, grow with `ExpandPoint` / `Union`, intersect with `Intersect`, query with `ClampPoint` / `ClosestPoint` / `BoundingSphere`, and transform tightly into world space with `Transform(m)`.
- **`OBB`**: Oriented bounding box `{Center, HalfSize, Rotation}` built directly or via `OBBFromAABB(aabb, m)`, supporting `ContainsPoint`, `ClosestPoint`, exact 15-axis SAT `IntersectsOBB` / `IntersectsAABB`, `IntersectsSphere`, `IntersectRay`, `Transform`, `Corners`, and tight world `AABB()`. Zero or non-finite rotations are sanitized to identity; under shear or perspective matrices `Transform` orthonormalizes the frame and conservatively bounds all eight transformed corners.
- **`Capsule`**: Swept-sphere volume `{Start, End, Radius}` (reducing to a sphere when `Start == End`) with `ContainsPoint`, `ClosestPoint`, `IntersectsSphere`, `IntersectsCapsule`, exact piecewise-quadratic `IntersectsAABB`, cylinder-plus-hemisphere `IntersectRay`, and tight `AABB()`.
- **`Sphere`**: `{Center, Radius}` with `Contains`, `IntersectsSphere`, `IntersectsAABB`, `ExpandPoint`, `Union`, and `Transform`.
- **`Plane`**: `{Normal, D}` representing `Normal · p + D = 0`, constructible via `PlaneFromPointNormal` or CCW `PlaneFromCoplanarPoints`. Call `Normalized()` so `SignedDist(p)` returns Euclidean signed distance (positive on the side `Normal` points toward), and use `ProjectPoint`, `IntersectLine`, `Transform`, `ReflectionMatrix(plane)` (Householder reflection across `plane` with `det == -1`), and `ObliqueProjection(proj, clipPlaneView, reversedZ)` (Lengyel oblique near-plane clipping for both standard `[0, 1]` and reversed-Z `[1, 0]` depth, finite or infinite far, perspective or orthographic).
- **`Ray`**: Half-line `P(t) = Origin + t * Dir` (`t >= 0`) with `IntersectAABB` (slab test), `IntersectOBB`, `IntersectCapsule`, `IntersectSphere`, `IntersectPlane`, `IntersectTriangle` (double-sided Möller–Trumbore returning `(t, u, v, hit)`), `ClosestPointToPoint`, `DistanceSqToSegment`, and affine `Transform` (preserving parameter `t`). Parallel tests are relative to the vector lengths, so tiny triangles and short ray directions still hit.
- **`Triangle` & `Line3`**: `Triangle{A, B, C}` uses CCW front-face winding (`Normal`, `Area`, `Midpoint`, `IsFrontFacing`, `Barycoord`, plane-projected `ContainsPoint`, and `ClosestPoint`). `Line3{Start, End}` provides `Delta`, `Distance`, `At`, and clamped or unclamped `ClosestPointToPoint` / `ClosestPointToPointParameter`.
- **`Spherical` & `Cylindrical`**: Right-handed Y-up coordinate conversions (`SphericalFromVec3`/`ToVec3`, `CylindricalFromVec3`/`ToVec3`). `Spherical{Radius, Phi, Theta}` measures polar `Phi` from `+Y` in `[0, π]` and azimuth `Theta` around `+Y` from `+Z` toward `+X`, with `ClampPoles()` keeping orbit directions away from the ±Y poles. `Cylindrical{Radius, Theta, Y}` measures horizontal `Radius` in the XZ plane, azimuth `Theta` from `+Z` toward `+X`, and height `Y`.
- **`Frustum`**: Six inward-pointing normalized planes (`FrustumLeft` through `FrustumFar`) extracted from any perspective or orthographic view-projection matrix via Gribb–Hartmann (`FrustumFromMat4` for `[0, 1]`, `FrustumFromMat4NO` for `[-1, 1]`), supporting `ContainsPoint`, `IntersectsSphere`, and `IntersectsAABB`. A point on a plane counts as inside, with a small slack relative to the plane's distance from the origin so float rounding does not cull geometry on a distant far plane.

```go
view := math3d.LookAt(math3d.Vec3{X: 0, Y: 3, Z: 8}, math3d.Vec3Zero(), math3d.Vec3Up())
proj := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
frustum := math3d.FrustumFromMat4(proj.Mul(view))

if frustum.IntersectsAABB(worldBounds) {
	// Object is visible.
}
```

## Curves and Surfaces

`LineCurve3D`, `EllipseCurve3D` (including `NewArcCurve3D`), `QuadraticBezier3D`, `CubicBezier3D`, `CubicHermite3D`, `HermiteSpline3D`, `CatmullRom3D`, `NURBSCurve`, and `CurvePath3D` share the `Curve3D` interface: `Point`, `Tangent`, `Length`, arc-length lookups (`DistanceToT`, `PointAtDistance`) and rotation-minimizing frames (`FrameAt`, `FrameAtDistance`) for cameras and objects that follow a path.

- `CurvePath3D` joins heterogeneous `Curve3D` segments into one arc-length-parameterized curve (`Point(t)` moves at uniform speed across segments) with continuous Double Reflection RMF transport across segment junctions and closed-loop holonomy twist correction.
- `NURBSCurve` (`NewNURBSCurve`) evaluates Non-Uniform Rational B-Splines from unmultiplied 3D control points and positive weights (nil weights default to `1`) over the clamped active knot domain `[knots[degree], knots[len(controlPoints)]]` mapped to `t ∈ [0, 1]`, using `float64` Cox–de Boor evaluation and exact analytical rational derivatives.
- `NURBSSurface` (`NewNURBSSurface`) evaluates tensor-product rational surfaces from `[numU][numV]` control grids with `Point(u, v)` (matching `func(u, v float32) Vec3`), `DerivativeU` / `DerivativeV`, unit `TangentU` / `TangentV`, and unit `Normal(u, v)` (with inward-step recovery at singular poles and pinched corners).
- `NewHermiteSpline3D` uses the uniform Catmull-Rom tangent `(next - previous) / 2` for points without an entry in `tangents`; pass a zero tangent explicitly where the curve should stop.
- `NewCatmullRom3DAlpha` with `alpha` 0 is the uniform spline, whose knots are evenly spaced even when neighboring points coincide; the default `NewCatmullRom3D` is centripetal (`alpha` 0.5).
