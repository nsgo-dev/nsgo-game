# Agent Note: Rebake CSG colliders at their nodes' current pose

Status: implemented

## Problem

`finalizeCSGColliders` baked each `csg: {collision: true}` mesh into world space once, at the end of Build, and `physics3d.TriMeshCollider` has no transform, so `Built.CSGColliders` kept the build pose forever. `BuildPhysics`, the cloth worlds and the cutscene ragdoll track copied those triangles, while the ragdoll track placed `collider3d` statics at their live pose: a ragdoll starting after a track slid a CSG floor into place fell through it (nsgo-dev/nsgo-game#3674).

## Decision

- `Built` keeps each CSG collider's local-space mesh, tag, layer and mask with the world matrix it was baked at (`csgSources`). `(*Built).RefreshCSGColliders()` compares every source's node `WorldTransform().ToMat4()` with that matrix and rebakes only the ones that changed, returning how many.
- A rebake stores a **new** `*physics3d.TriMeshCollider` in `Built.CSGColliders`; the old one is never mutated, because a `physics3d.World` that added it caches it in its broadphase and owns its `ID`.
- Callers that create a world read the current pose: `BuildPhysics` and `AddCSGCollidersToWorld` refresh first, and the ragdoll track refreshes before copying the colliders, next to where it places `collider3d` statics at their live pose.
- Each cloth's collision world now holds its own copies of the CSG colliders (`Cloth.csgColliders`); a refresh removes a moved object's copy from every cloth world and adds a copy of the new collider. `Built.SimulateTo` refreshes before stepping when the scene has cloth.
- A CSG collider stays static inside a running `BuildPhysics` world; the doc says to call `BuildPhysics` again after moving one, even under a kinematic parent.

## Alternatives considered

1. **Mutate the existing collider in place**: callers holding the pointer would see the new pose with no API change. Rejected because the collider may already sit in a world's broadphase with cached bounds and a world-assigned ID, which in-place mutation would silently corrupt.
2. **Give `TriMeshCollider` a transform**: no rebake at all. Rejected because it changes `physics3d`'s narrow phase and BVH queries for every mesh collider, far beyond this bug.
3. **Treat CSG colliders under kinematic nodes as kinematic bodies in `BuildPhysics`**: correct motion during simulation. Rejected for this change because `physics3d` has no kinematic triangle-mesh body; documenting the static behaviour is the issue's other option.

## Consequences

- **Benefits**: physics, cloth and ragdoll worlds created after a CSG object moved collide with it where it is, matching `collider3d` statics.
- **Costs**: `Built` retains each CSG collision mesh in local space, and a refresh rebuilds the BVH of each moved collider. Code that cached a collider pointer from `Built.CSGColliders` keeps the old pose until it reads the map again.
