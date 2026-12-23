# Agent Note: Kinematic and dynamic concave triangle-mesh bodies in physics3d

Status: implemented

## Problem

Triangle-mesh colliders in `pkg/physics3d` were previously limited to static `TriMeshCollider` instances registered via `World.AddTriMesh`, and `sceneformat.BuildPhysics3D` rejected `collider3d` with `shape: trimesh` on kinematic or dynamic `body3d` objects. Moving concave props such as bowls, rings, chains, and animated mesh platforms had to be approximated with convex hulls or convex decompositions, altering contact behavior on thin or hollow geometry (#4910).

## Decision

Add `ShapeTriMesh` (`TriMesh`, `NewTriMesh`, `TriMeshFromMesh`, `TriMeshShape`) as a first-class `ShapeKind` on `physics3d.Body`, and allow `sceneformat` / `scenemodel` to build kinematic and dynamic `body3d` objects with `collider3d: { shape: trimesh }` as `ShapeTriMesh` bodies while keeping static `trimesh` colliders on `TriMeshCollider`.

### Architecture and contracts

- **Immutable local geometry + per-proxy world BVH cache**: `TriMesh` mirrors `ConvexHull` by holding a local `Center` and an immutable shared `*triMeshGeom` (compacted vertices, triangle indices, local BVH, and precomputed mass properties). Inside `World`, each `bpProxy` whose `worldShape` is `ShapeTriMesh` owns a `triMeshWorldCache` that transforms triangles to world space and refits BVH AABBs bottom-up in O(N) with zero steady-state heap allocations whenever `Pos` or `Rot` changes. Sleeping bodies skip refitting.
- **Per-triangle and triangle-vs-triangle narrowphase**: In `World.Step`, pairs involving `ShapeTriMesh` emit per-triangle contacts (using `buildTriangleManifold` against convex shapes and `TestTriangleTriangle` via iterative dual-BVH traversal against other `ShapeTriMesh` bodies, static `TriMeshCollider`s, and `HeightfieldCollider`s). Each `solverContact` records 1-based body triangle indices (`triIdxA1`, `triIdxB1`) so `manifoldGroupEnd` keeps per-triangle manifolds distinct, `contactSortKey` preserves deterministic ordering, and `solverContact.current()` re-evaluates exact triangle pairs during fallback positional correction.
- **Kinematic motion and surface velocity**: Because kinematic trimeshes are ordinary `*Body` entries in `World.bodies`, `pointVel` automatically transfers linear (`Vel`), angular (`AngVel.Cross(r)`), and virtual (`SurfaceVel`, `SurfaceAngularVel`) surface velocities to dynamic contacts, and `scenemodel.Physics` drives kinematic trimesh nodes from `BeforeStep` / `WorldTransform()` and replays them deterministically through `SeekTo`.
- **Mass and inertia**: Closed meshes compute exact signed-volume mass properties via tetrahedron integration (handling inward winding and verifying positive-definiteness); open or thin-shell meshes fall back to exact area-weighted triangle-shell inertia. Callers may override inertia via `SetInertia` or `SetInertiaTensor`.
- **Snapshots without version bump**: `TriMesh` implements strict `MarshalJSON` / `UnmarshalJSON` (refusing unknown fields and rebuilding the deterministic BVH on load), and `ShapeTriMesh` body contacts skip `w.cache` warm-starting just like static `TriMeshCollider` contacts, preserving `SnapshotVersion` compatibility.

## Alternatives considered

1. **Extend `TriMeshCollider` with a transform and velocity instead of adding `ShapeTriMesh` to `Body`**:
   - *Strongest argument*: Reuses `TriMeshCollider` directly without touching `ShapeKind` switches across `physics3d`.
   - *Why rejected*: Static `TriMeshCollider` has no rigid-body dynamics, inertia tensor, sleeping/island participation, joints, or `scenemodel.Physics` body bindings. Supporting dynamic concave bodies cleanly requires a real `*Body`, and making `ShapeTriMesh` a `ShapeKind` automatically integrates kinematic velocity, joints, triggers, layers, raycasts, shapecasts, closest-point queries, snapshots, and `scenemodel.Physics`.
2. **Keep dynamic moving meshes restricted to convex decomposition (`DecomposeMesh`) and only support kinematic `TriMeshCollider`**:
   - *Strongest argument*: Avoids O(N) per-step BVH refit and triangle-vs-triangle contact complexity on dynamic bodies.
   - *Why rejected*: Thin and hollow concave shapes (bowls, rings, chains) lose exact interior cavities under coarse decomposition or require many convex pieces. Offering GImpact-style dynamic `ShapeTriMesh` alongside documented cost guidance gives authors exact concave dynamics when triangle counts are modest while keeping convex hulls and decomposition available for large high-poly meshes.

## Consequences

- **Benefits**: Kinematic triangle-mesh bodies push dynamic convex bodies with accurate normals and angular/linear surface velocity; dynamic concave bodies (such as a bowl holding a sphere) rest stably and simulate bit-deterministically; static `TriMeshCollider` paths remain untouched; `sceneformat` and `scenemodel` support kinematic and dynamic `shape: trimesh` without JSON schema changes.
- **Costs**: Dynamic `ShapeTriMesh` bodies refit O(N) triangles whenever they move and emit per-triangle contacts, so high-poly dynamic meshes are significantly more expensive than convex shapes; docs and type comments document this trade-off. Per-triangle body contacts bypass `w.cache` warm-starting (matching static `TriMeshCollider`) to keep snapshot format unchanged.
