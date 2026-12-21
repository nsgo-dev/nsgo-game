# Agent Note: Physics 3D Per-Triangle/Per-Cell Materials and In-Place BVH Refit

Status: implemented

## Problem

Static level colliders in `pkg/physics3d` (`TriMeshCollider` and `HeightfieldCollider`) had two runtime limitations (#4374):

1. Each `TriMeshCollider` and `HeightfieldCollider` stored only one scalar `Friction` and `Restitution`, preventing a single terrain or level mesh from assigning distinct friction, restitution, or surface IDs to asphalt, ice, mud, or metal regions, and preventing raycasts and shape casts from reporting which surface material was struck for footstep audio, skidmarks, or tire grip.
2. Mutating vertices of a deformable or animated static `TriMeshCollider` left `tm.nodes` (the internal BVH), `tm.Bounds`, attached worlds' static broadphase proxies, and resting sleeping dynamic bodies stale, forcing callers to remove and rebuild the entire BVH from scratch.

This builds on [physics3d broadphase](2026-11-25-physics3d-broadphase.md) and [physics3d snapshot material identity](../../implemented/bug-fix/2026-11-28-physics3d-snapshot-material-identity-userdata.md) while preserving the cross-architecture FMA-free determinism contract.

## Decision

### Per-triangle and per-cell physics materials

- `TriMeshCollider` adds `Materials []*PhysicsMaterial` and `TriangleMaterials []uint16` (indexed by `Triangles` index); `HeightfieldCollider` adds `Materials []*PhysicsMaterial` and `CellMaterials []uint16` (row-major `cz*(Cols-1) + cx`).
- Rigid-body manifold generation (`world.go`), CCD impact restitution (`ccd.go`), and XPBD soft-body surface collisions (`xpbd.go`) query triangle/cell indices via internal zero-allocation helpers (`queryTrianglesIndexed`, `queryCellTriangles`) and resolve clamped `(Friction, Restitution)` through `triangleSurface` / `cellSurface` (`clampNonNegative32`, `clampUnit32`). Missing, `nil`, or out-of-range entries fall back to the collider's scalar `Friction` and `Restitution`, preserving bit-identical trajectories for single-material colliders.
- `RaycastHit`, `ClosestPointHit`, `TestMotionResult`, and `OverlapHit` expose `MaterialIndex int`, defaulting to `-1` (matching `ChildIndex` and `TriangleIndex`) for bodies, voxels, and static colliders without per-triangle/per-cell material tables. When `Materials` is populated, out-of-range or `nil` slots report `-1` so callers checking `MaterialIndex >= 0` can safely index `Materials`; when `Materials` is empty and `TriangleMaterials`/`CellMaterials` is populated, `MaterialIndex` reports the caller's raw surface ID directly while physics uses scalar fallback values.
- `TriMeshCollider.raycastOpt` breaks equal-distance hits by lowest triangle index so raycasts are invariant to BVH topology (matching `ShapeCast` and `ClosestPoint`). In `World.Step`, `solverContact` records `triIdx` and `contactSortKey` uses `triIdx` as the final tie-breaker for `TriMeshCollider` spans (with `manifoldGroupEnd` also separating distinct `triIdx` values), so a refitted `TriMeshCollider` and a freshly built or restored `TriMeshCollider` produce bit-exact `World.Checksum()` parity.
- `WorldSnapshot` bumps `SnapshotVersion` to `7` (still reading v1–v6), storing `MaterialIndices` (sharing the world's deduplicated `WorldSnapshot.Materials` table with `BodySnapshot.MaterialIndex`), `TriangleMaterials` / `CellMaterials`, and `TriMeshSnapshot` indexed vertex topology (`VertexCount`, `Indices`) validated during `Restore`. In-place rollback `Restore` preserves existing `*TriMeshCollider` and `*HeightfieldCollider` pointers by `ID` (deleting matched IDs from lookup maps to prevent duplicate-ID aliasing) and refits or rebuilds geometry in place so caller handles stay live across rollback after `UpdateVertices`. `World.Checksum()` hashes material fields only when non-empty so existing golden trajectories remain bit-identical.
- `pkg/vehicle3d` integration (`rawHitFriction` consuming `hit.MaterialIndex`) is intentionally deferred to a separate follow-up PR so this change stays strictly within `pkg/physics3d`.

### In-place `TriMeshCollider` BVH refit

- `NewTriMeshCollider` records `vertexCount` and the kept triangles' `[3]uint32` vertex index triples (`triIndices`) alongside `Triangles`.
- `(*TriMeshCollider).UpdateVertices(positions []Vec3) error` validates non-nil receiver, exact indexed topology (`len(tm.triIndices) == len(tm.Triangles)`), exact vertex count, and finiteness of every vertex before mutating any triangle, then updates `Triangles` in place and calls `Refit()`.
- `(*TriMeshCollider).Refit()` exploits the pre-order allocation invariant of `buildBVH` (every internal node `i` satisfies `left > i` and `right > i`) to refit all leaf and internal AABBs in a single reverse loop from `len(tm.nodes)-1` down to `0` in O(N) time and zero heap allocations without altering `tm.nodes` length, capacity, or tree topology. If `Triangles` was directly emptied or resized by the caller, `Refit()` clears `nodes`/`triOrder` (destroying any static broadphase proxy without waking origin sleepers when previously empty) or rebuilds the BVH safely rather than panicking.
- `World.AddTriMesh`, `World.RemoveTriMesh`, and `World.Restore` maintain a `tm.worlds []*World` attachment list (mirroring `VoxelCollider`, nilling vacated tail slots on detach). On `Refit()`, each attached world clears `allSleepingStable`, updates the collider's leaf in `broadphase3D.staticTree` in place via `updateTriMesh` (keeping bounds tight on both growth and shrinkage with zero allocations), and wakes sleeping dynamic bodies via `WakeInBox` over the union of old and new bounds padded by `0.05` (so resting bodies separated by `positionSlop` above a flat floor still wake reliably). `WakeInBox` uses a small stack buffer (`[16]*Body`) so refit wakeups stay allocation-free.

## Alternatives considered

### Rebuilding `tm.nodes` from scratch inside `UpdateVertices`

Re-running `buildBVH` would keep optimal SAH/median splits after extreme mesh topology inversions. However, it allocates new `triBounds`, `triCentroids`, `triOrder`, and `nodes` slices on every frame at O(N log N) cost and violates the zero-reconstruction runtime refit requirement. Bottom-up AABB refitting runs in O(N) with zero allocations and preserves exact query and collision parity against a freshly built BVH across deformations.

### Returning `0` instead of `-1` as the default `MaterialIndex`

Using `0` as the zero-value default avoids setting `-1` in non-mesh hit constructors. However, `0` is a valid index into `Materials` (for example, asphalt at index `0`), making a real material-0 hit indistinguishable from a body hit or an untagged mesh without a separate boolean flag. Using `-1` matches existing `ChildIndex` and `TriangleIndex` conventions across `pkg/physics3d`.

### Separate `SurfaceMaterial` struct instead of reusing `PhysicsMaterial`

Introducing a second material struct for static colliders would add surface-specific fields like a string name, but would duplicate `Friction`/`Restitution` clamping and break sharing a single `*PhysicsMaterial` pointer between dynamic bodies, triangle meshes, heightfields, and `WorldSnapshot.Materials`. Reusing `*PhysicsMaterial` keeps one material table and lets callers associate custom audio/VFX metadata by `MaterialIndex`.

## Consequences

- **Benefits**: Single `TriMeshCollider` and `HeightfieldCollider` instances support multi-material surfaces across rigid manifolds, CCD, XPBD, snapshots, and all spatial queries (`Raycast`, `ShapeCast`, `ClosestPoint`, `TestMotion`, `OverlapLayer`); deformable/animated static meshes update BVH bounds, broadphase proxies, and sleeping dynamic bodies in O(N) time with zero allocations.
- **Costs**: `TriMeshCollider` stores `triIndices` (`12` bytes per kept triangle) and an attached `worlds` slice; extreme deformations that invert or scatter triangles far apart can increase BVH node overlap until a caller explicitly rebuilds the collider; `RaycastHit`, `ClosestPointHit`, `TestMotionResult`, and `OverlapHit` each gain one `int` field (`MaterialIndex`).
