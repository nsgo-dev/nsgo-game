# Agent Note: Contact events for triangle-mesh, heightfield and voxel colliders

Status: implemented

## Problem

`physics3d.World` reported `ContactEnter` / `ContactStay` / `ContactExit` only between two `*Body` values. Contacts against `TriMeshCollider`, `HeightfieldCollider` and `VoxelCollider` were solved in the static-collider pass of `World.stepSubstep` without being recorded, so a crate landing on mesh, terrain or voxel ground produced no event, and games had to detect landings on level geometry with velocity heuristics or ray casts (#4107).

## Decision

- **One tracked contact per body (or compound child) and static collider.** The static-collider pass keeps the deepest contact of each child against each collider and records it in the step's contact set, so a box resting across two mesh triangles, or sliding from one heightfield cell to the next, stays one contact with one `ContactEnter` instead of churning per triangle. `ContactEvent.Feature` reports the deepest touched triangle index, heightfield cell and triangle half, or voxel coordinate.
- **`ContactEvent` names the collider with pointer fields.** `TriMesh`, `Heightfield` and `Voxel` mirror `RaycastHit` and `OverlapHit`; exactly one is set and `BodyB` is nil. `Normal` points from the collider toward `BodyA`, as it does from `BodyB` for body pairs.
- **The contact key carries the collider kind.** `contactKey.bKind` (`staticNone` for body pairs) keeps collider IDs, which share no namespace with body IDs, from colliding with body keys in `activeContacts`, `RemoveBody`'s exits and dispatch suppression (`contactKey.involvesBody`). Keys sort by `a`, then `bKind`, then `b` and child indices, so body-pair ordering is unchanged and each body's pairs come before its static-collider contacts.
- **Sleeping bodies keep their static contacts.** The static-collider pass skips sleeping bodies, so before it runs, active static contacts of a body still asleep, unmoved, non-trigger, layer-compatible and with its collider still registered are carried into the step. Removing a collider wakes every dynamic body, so its contacts end with a `ContactExit` on the next `Step`.
- **Static contacts are event-only.** They never enter the warm-start cache, island unions, `wakeDisturbed`'s partner checks, or step 7's wake-on-lost-contact, so trajectories are bit-identical to before; only `Checksum()` changes for worlds with static colliders, because it hashes the new active contacts and events.
- **CCD impacts count.** A swept body stopped by a static collider records the contact like a body-body CCD impact, so a fast body that rebounds in the same step still gets `ContactEnter`. Heightfield CCD hits now carry the cell-linear triangle index (`HeightfieldCollider.triangleIndex`) instead of a per-query sequence number; both increase in the same visit order, so tie-breaking is unchanged, and `queryCellTriangles` now also reports which half of the cell each triangle is.
- **`PreSolve` gates static contacts like body pairs.** With `World.PreSolve` set, the static-collider pass parks each contact in `World.staticCandidates`, and `runPreSolve` moves it into the step's contact set only when one of its manifolds survives the hook, so disabling every manifold of a static contact suppresses its events just as it does for a body pair. CCD impacts already skip targets the hook disabled.
- **`SnapshotVersion` 9** adds `TriMeshID`, `HeightfieldID`, `VoxelID` and `Feature` to `ActiveContactSnapshot` and `ContactEventSnapshot`; `Restore` resolves them against the restored colliders and still reads versions 1 through 8.

## Alternatives considered

- **A contact per triangle, cell or voxel**: exact feature tracking, but a box on a quad gets two `ContactEnter`s, and sliding across a mesh emits an exit and an enter at every triangle edge, which is the opposite of what impact sounds and footsteps need. The issue's acceptance asks for exactly one begin per collider.
- **A `StaticB` struct with a kind enum and ID instead of pointers**: stable across `Restore` without pointer fix-ups, but every other query result in the package names static colliders by pointer, and handlers would need a lookup to reach `Tag` or the collider itself.
- **Waking a sleeping body when its static contact ends, as body pairs do**: consistent with body pairs, but it changes the dynamics of existing scenes for an events feature; collider removal already wakes everything.

## Consequences

- **Benefits**: impact sounds, footsteps, debris and decals can be driven from `OnContact` on level geometry, and tools baking physics can report impacts against passive meshes.
- **Costs**: `OnContact` handlers that dereference `BodyB` must now check for nil; the in-repo handlers (`mcp3d`, `sceneformat`, `vehicle3d`) already did. `activeContactRecord` grew to 120 bytes, still under Go's 128-byte inline map value limit. A sleeping body whose shape is edited without a pose change keeps its static `ContactStay` until it wakes.
- **Verification**: `pkg/physics3d/static_contact_events_test.go` drops a box on each collider kind and checks one `ContactEnter` naming the collider and feature, a `ContactStay` every step including while asleep, and one `ContactExit` on leaving; it also checks ordering against a body pair, run-to-run determinism, `RemoveBody` with a body ID equal to a collider ID, `RemoveTriMesh`, a JSON snapshot round trip, and that a `PreSolve` hook disabling every static manifold suppresses the events while a pass-through hook leaves them unchanged. `TestWorldSaveRestoreBitIdentical` now logs static contacts in its event comparison, and `TestGoldenTrajectory3D` pins the new checksum after the body trajectory was confirmed identical to the previous code.
