# Agent Note: CSG colliders follow their nodes

Status: implemented

## Problem

`finalizeCSGColliders` baked each `csg: {collision: true}` mesh into world space once, at the end of `Build`, and `Built.CSGColliders` never changed after that. `physics3d.TriMeshCollider` stores world-space triangles with no transform, so every consumer (`BuildPhysics`, cloth3d's soft world through `Built.AddCSGCollidersToWorld`, and the cutscene ragdoll track) collided with a CSG object at its build pose even after a timeline track, `SeekTime`, user code or a parent moved it. The ragdoll track placed `collider3d` statics at their live pose in the same function, so a ragdoll fell through a CSG floor that an earlier track had slid into place (#3674).

## Decision

- `Built` keeps, for each CSG collider, its node, its collision mesh in the node's local space (the mesh `finalizeCSGColliders` already had) and the world matrix the current map entry was baked with (`csgColliderSource`, `pkg/scenemodel/csg.go`).
- `(*Built).RefreshCSGColliders() []string` rebakes, through `csg.ColliderFromMesh`, every entry whose node's `WorldTransform().ToMat4()` differs from the stored matrix, and returns the rebaked IDs sorted. An unmoved entry keeps its pointer, so a scene where nothing moved is byte-identical to before.
- A rebaked entry is a new `*TriMeshCollider` that copies the old one's `Tag`, `Layer`, `Mask`, `Friction` and `Restitution`; the old collider is never mutated, so a world that already holds it (including the cloth worlds `Build` made, which hold the map's pointers) keeps colliding where it was. An entry a caller deleted or set to nil stays that way.
- `BuildPhysics`, `Built.AddCSGCollidersToWorld` and the ragdoll track's world construction (`pkg/cutscene/timeline_ragdoll.go`) call `RefreshCSGColliders` before reading the map, so each world they make sees the pose at that moment, as `collider3d` statics already did.
- The colliders stay static inside a world. `BuildPhysics` documents that a CSG object moving while the world runs collides where it was at build time; a moving part needs a `collider3d` with a kinematic `body3d`.

## Alternatives considered

- Rebake in place (overwrite `Triangles`, `Bounds` and the BVH of the existing pointer): every world holding the collider would follow the node with no extra call, but a world could see its static geometry change in the middle of a step or after a checkpoint was saved, breaking `Physics.SeekTo` determinism, and `AddCSGCollidersToWorld` hands the same pointers to the cloth worlds `Build` creates.
- A non-mutating accessor that returns a fresh map at the current pose on every call: it never touches `Built`, but it rebakes every collider each time and gives callers that read `Built.CSGColliders` directly no way to see the new pose.
- Treat a CSG collider under a kinematic or animated node as a kinematic body in `BuildPhysics`: correct while the world runs, but `physics3d` has no kinematic triangle-mesh body, so it would need a new collider kind in `physics3d`.

## Consequences

- Worlds built after a CSG object moves collide with it where it is; the ragdoll track and a `collider3d` floor moved the same way now agree.
- `Built.CSGColliders` entries can be replaced by `BuildPhysics`, `AddCSGCollidersToWorld`, the ragdoll track or the caller's own `RefreshCSGColliders`, so code that keeps a pointer to an entry sees the pose of the last refresh before it took the pointer.
- `Built` retains each CSG collision mesh in local space for its lifetime, one extra copy per `collision: true` object.
- Testing: `pkg/scenemodel/csg_refresh_test.go` covers translation, rotation, a moved parent, metadata carried over, an unmoved entry keeping its pointer and a deleted entry staying deleted; it checks that `BuildPhysics` and `AddCSGCollidersToWorld` use the current pose while an existing world keeps its copy, and that a `SoftWorld` built after moving a CSG table drapes on it. `TestRagdollLandsOnCSGFloorMovedByEarlierTrack` (`pkg/cutscene/timeline_ragdoll_test.go`) slides a CSG floor and a `collider3d` floor under a ragdoll with an actor track and checks the hips rest at the same height on both. All of them fail with `RefreshCSGColliders` disabled.
- Related: [scenemodel BuildPhysics](../feature/2026-12-06-scenemodel-buildphysics-3263.md), [cutscene ragdoll track](../feature/2026-12-06-cutscene-ragdoll-track-3270.md), [scene cloth3d](../feature/2026-12-06-scene-cloth3d-xpbd-3268.md).
