# Agent Note: 3D spatial query parity — broadphase-accelerated ShapeCast, TestMotion, ClosestPoint, and RaycastOptions

Status: implemented

## Problem

Spatial queries in `pkg/physics3d` had four gaps relative to Jolt Physics and Godot 4 3D (issue #4372):

1. `World.shapeCastFirst` and `World.shapeCastAll` linearly scanned `w.bodies`, `w.triMeshes`, and `w.heightfields` instead of querying the persistent broadphase `w.bp`, convex conservative advancement (`sweepCvxVsCvx3D`) re-ran `toCvx` in `float32` each iteration and missed zero-depth touching approaches at `T == 0`, and `VoxelCollider.shapeCastHit` relied on fixed-step sampling rather than exact per-voxel sweeps.
2. There was no non-mutating `World.TestMotion` query returning safe/unsafe travel fractions, optional initial-overlap recovery, and rest contact geometry without modifying simulation state.
3. `ClosestPoints(a, b)` ([physics3d closest points](./2026-12-04-physics3d-closest-points.md)) compared only two standalone shapes with no `World.ClosestPoint`, `TriMeshCollider.ClosestPoint`, `HeightfieldCollider.ClosestPoint`, or `VoxelCollider.ClosestPoint` surface queries.
4. `Raycast*` unconditionally returned `T == 0` when starting inside any solid collider and always flipped back-facing triangle normals, with no `RaycastOptions` for `HitFromInside`, `BackfaceCulling`, `IgnoreTriggers`, or multi-body exclusions (`ExcludeBodies`).

## Decision

Extend `pkg/physics3d` across its broadphase and query layer while keeping all legacy `Raycast*`, `ShapeCast*`, `OverlapLayer`, and simulation stepping paths backwards-compatible and FMA-free on arm64:

- **Broadphase swept-AABB & distance queries (`pkg/physics3d/broadphase.go`, `shapecast.go`)**:
  - Add `aabbTree.sweptAABBOrdered` (expanding node AABBs by the swept shape's half-extents plus scale-aware float32 padding and traversing front-to-back along the center ray with conservative tie-break slack and a `1e-30` axis slab threshold) and `aabbTree.closestPointOrdered` (nearest-first branch-and-bound on float64 squared point-to-AABB distance), exposed via `broadphase3D` with `bruteForce` parity paths.
  - Guard `broadphase3D` tree insertions and updates with `boxIsFinite` (verifying `Center`, `HalfExtents`, `Min()`, and `Max()`) so a body or collider carrying non-finite or overflowing bounds never poisons parent node AABBs with `NaN`.
  - Switch `shapeCastFirst` and `shapeCastAll` from linear scans to `w.bp.sweptAABBOrdered` (or `queryAABB` for zero-delta sweeps), add `ExcludeBodies` to `ShapeCastOptions`, strip `Trigger` children from compound cast shapes via `stripTriggerChildren` whenever `IgnoreTriggers` is set (matching target filtering consistently across bodies, meshes, heightfields, and voxels), translate `cvx` directly in `float64` inside `sweepCvxVsCvx3D` with a physical-distance touching-at-`T==0` probe and post-contact penetration verification (`verifyPenetration`) so flush/near-miss slides never snag, and upgrade `VoxelCollider.shapeCastHit` to exact chunked `sweepPrimitiveVsPrimitive3D` sweeps with float64 chunk-count and `int64` cell-count overflow guards, `VoxelBoundsGrid` clipping, and occluded-face filtering.
- **Non-mutating `World.TestMotion` (`pkg/physics3d/query.go`)**:
  - `World.TestMotion(shape, from, rot, delta, TestMotionOptions)` never mutates `World` or any `Body`. When `opts.Recovery` is enabled, it iteratively depenetrates any initial overlap with `Depth > 0` (with 2-plane wedge escape and finiteness guards) before sweeping from `from + Recovery` along `delta`.
  - When blocked, `UnsafeFraction` reports the exact TOI while `SafeFraction` backs off by at least `max(opts.Margin, 1e-4)` along the approach normal (verified non-overlapping by binary refinement if needed), returning `Travel`, `Remainder`, `Recovery`, `Recovered`, and full rest contact metadata.
- **World and static-collider `ClosestPoint` (`pkg/physics3d/query.go`)**:
  - `TriMeshCollider.ClosestPoint(p, maxDist)` traverses the mesh BVH with float64 Voronoi triangle projection (`closestPointOnTriangle64`, guarded against zero-area degenerate edges) and conservative branch-and-bound pruning without 1-ULP `maxDist` truncation.
  - `HeightfieldCollider.ClosestPoint` and `VoxelCollider.ClosestPoint` expand Chebyshev cell/voxel shells outward from the clamped query cell with float64 range clamping before integer conversion, early ring-distance termination, a sparse-grid visit cap, and `int` overflow guards (`safeVoxelFloor`).
  - `World.ClosestPoint(p, maxDist)` and `World.ClosestPointWith(p, ClosestPointOptions)` traverse `w.bp.closestPointOrdered` plus `w.voxels`, evaluating exact surface projections for all 8 `ShapeKind` values (`Box`/OBB, `Sphere`, `Capsule`, `ConvexHull`, `Cylinder`, `TaperedCapsule`, `TaperedCylinder`, `Compound`), using high-precision `tol = 1e-12` GJK (`closestPointConvex64`) for general convex shapes so `Distance == |p - Point|` holds even on thin exterior shells. Points inside a solid shape or solid voxel report `Inside: true`, `Distance: 0`, `Point` projected onto the nearest outer surface, and outward unit `Normal`.
- **Configurable `RaycastOptions` (`pkg/physics3d/raycast.go`, `cylinder.go`, `tapered.go`, `compound.go`, `mesh_heightfield.go`, `voxel.go`, `layers_triggers.go`)**:
  - Add `RaycastOptions` (`LayerMask`, `HitFromInside`, `BackfaceCulling`, `IgnoreTriggers`, `IgnoreBody`, `IgnoreBodyID`, `ExcludeBodies`) and `World.RaycastWith` / `World.RaycastFirstWith`.
  - `HitFromInside` defaults to `false` on `RaycastOptions`: all 7 convex primitives skip origin-inside hits, compound shapes skip only enclosing children while still testing downstream siblings, and `VoxelCollider` tracks `inSolid` through contiguous starting blocks until exiting into air and striking a later solid face.
  - `BackfaceCulling: true` rejects `det < eps` in `raycastTriangleNormOpt` for both `TriMeshCollider` and `HeightfieldCollider`.
  - Existing `World.Raycast`, `RaycastFirst`, `RaycastLayer`, `RaycastFirstLayer`, and `RaycastFirstLayerFilter` pass `HitFromInside: true` and `BackfaceCulling: false` to preserve existing behavior.

Related notes: [physics shape casts](./2026-11-25-physics-shape-casts.md), [physics3d closest points](./2026-12-04-physics3d-closest-points.md), [physics persistent broadphase and parallel islands](./2026-12-01-physics-persistent-broadphase-and-parallel-islands.md), and [physics3d decompose and tapered shapes](./2026-12-21-physics3d-decompose-and-tapered-shapes.md).

## Alternatives considered

- **Defaulting `RaycastOptions.HitFromInside` to `true` (or adding an inverted `IgnoreFromInside` bool)** — Matching legacy `World.Raycast` inside behavior on the zero struct avoids a behavioral difference between `Raycast` and `RaycastWith(from, to, RaycastOptions{})`, but Go option structs cannot distinguish unset `false` from explicit `false` without pointers, and Godot 4 / Jolt hitscan callers overwhelmingly want `HitFromInside: false` when opting into `RaycastOptions`. Keeping legacy `Raycast*` at `HitFromInside: true` and defaulting `RaycastOptions.HitFromInside` to `false` preserves 100% backwards compatibility while giving clean zero-value ergonomics on `RaycastWith`.
- **Returning negative signed distance when `p` is inside a shape in `World.ClosestPoint`** — Negative distances directly encode penetration depth without a separate field, but break distance-ordered priority/pruning (`Distance >= 0` lower bounds in `aabbTree.closestPointOrdered`), diverge from `ClosestPoints` (which returns `dist == 0` on overlap), and are undefined for open `TriMeshCollider` surfaces. Reporting `Inside: true`, `Distance: 0`, and projecting `Point`/`Normal` onto the nearest outer boundary keeps branch-and-bound sound while still exposing the exact exit vector (`Point.Sub(p)`).
- **Reusing `queryAABB(unionBounds)` for `ShapeCast` instead of adding `sweptAABBOrdered`** — A single union AABB query requires less broadphase code, but long diagonal sweeps build huge axis-aligned bounding boxes that touch unrelated geometry and cannot prune farther subtrees once a near hit is found. Adding `sweptAABBOrdered` reuses the existing `raySlab` machinery in ~45 lines and gives tight swept culling plus front-to-back pruning.

## Consequences

- **Benefits**:
  - `ShapeCast*`, `TestMotion`, `ClosestPoint*`, and `RaycastWith*` all support all 8 `ShapeKind` values plus `TriMeshCollider`, `HeightfieldCollider`, and `VoxelCollider`, with verified bit-identical parity between broadphase trees and brute-force scans (`TestBroadphaseParityForShapeCastClosestPointAndRaycastWith`).
  - `World.TestMotion` is proven non-mutating via full `World.Save()` JSON and `World.Checksum()` invariance checks.
  - Non-finite bounds and extreme coordinates (`1e38`) are safely rejected without poisoning broadphase trees or overflowing `int` voxel coordinates.
- **Costs and known limits**:
  - `VoxelCollider.ClosestPoint` on custom `VoxelGrid` implementations that do not implement `VoxelBoundsGrid` requires a finite `maxDist` (and caps empty-grid shell scans at 64 voxels) to avoid unbounded scans; grids implementing `VoxelBoundsGrid` search their full populated bounds even at `+Inf`.
  - `ShapeCastWith`, `TestMotion`, `ClosestPointWith`, and `RaycastWith` check live `b.Layer` and `b.IsTrigger`, while direct mutations to `b.Pos`/`b.Rot`/`b.Shape` still require `World.SyncBroadphase()` before querying between `World.Step` calls (matching existing `Raycast` and `QueryOverlap`).
