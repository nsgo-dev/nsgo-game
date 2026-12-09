# Agent Note: scenemodel 3D physics simulation and deterministic seek

Status: implemented

## Problem

Scene files support built-in 3D physics components (`body3d`, `collider3d`, `trigger3d`, see [scene physics components](./2026-11-25-scene-physics-components.md)), and `scenemodel.Build` generates world-space static `TriMeshCollider` entries for CSG objects with `collision: true` (see [world3d CSG BSP](../architecture/2026-12-02-world3d-csg-bsp-1394.md)). However, `sceneformat.BuildPhysics` only accepts a 2D `*sceneformat.BuiltScene` and writes stepped poses back to 2D `BuiltObject`s, ignoring `scene3d.Node.Local` and `Built.CSGColliders`. Headless 3D renderers and timeline-driven scenes built with `scenemodel.Build` also had no deterministic random-access `SeekTo(t)` API for rigid bodies or animated kinematic pushers.

## Decision

The 3D physics construction path in `pkg/sceneformat` is factored into a shared internal collector (`buildObject3DInto`) invoked by both `sceneformat.BuildPhysics` (keeping its public API and behavior unchanged) and a new `sceneformat.BuildPhysics3D` entry point that walks `*sceneformat.Nodes3D` using each `scene3d.Node.WorldTransform()` and `Node.UserData.(*ObjectDoc)` without building a 2D `BuiltScene`. `sceneformat.PhysicsSettings` gains an additive `FixedStep time.Duration` field (zero defaults to 1/60 s), and `SyncNode3DFromWorldPose` / `SyncObjectDocFromNode3D` handle parent-local pose conversion and `ObjectDoc` synchronization.

`scenemodel.BuildPhysics(b *Built, settings *sceneformat.PhysicsSettings, resolver sceneformat.AssetResolver) (*Physics, error)` builds a `*physics3d.World` directly from `*Built`:

- `Built` retains its depth-first `objectOrder` and `models` (`ModelResolver`), and `scenemodel.Assets` implements `sceneformat.PhysicsMaterialResolver` via its `resource.Library`. When `resolver` is nil (or omits an optional interface), `BuildPhysics` falls back to `Built.Terrains` and `Built.models` so glTF models, `*.terrain.yaml` heightfields, and `*.physics.yaml` materials share the same loaded instances as rendering.
- Every `Built.CSGColliders` entry is refreshed to its node's current pose (`Built.RefreshCSGColliders`, see [CSG colliders follow their nodes](../bug-fix/2026-12-09-csg-colliders-follow-nodes-3674.md)) and registered in deterministic sorted object-ID order via a shallow copy (`ID: 0` before `World.AddTriMesh`) so `Tag`, `Layer`, `Mask`, `Friction`, and `Restitution` are preserved without mutating `Built.CSGColliders` across repeated builds.
- `Physics.Step(dt)` advances the simulation and writes dynamic and kinematic poses into `Built.Objects[id].Local` (relative to `node.Parent().WorldTransform()`, preserving `Local.Scale`) and `ObjectDoc` so `scenemodel.Renderer` renders updated poses without rebuilding.
- `Physics.BeforeStep(t)` runs with each step's target simulation time before every fixed step (including steps replayed by `SeekTo`). Kinematic bodies whose node world transform changed since the previous sync become node-driven: their world position, orientation, linear velocity, and FMA-free angular velocity (via `internal/detmath.Atan2`) are derived from the node delta so moving and rotating kinematic bodies push dynamic bodies deterministically, and zero out their velocity when animation holds them still. Unanimated kinematic bodies with initial `vx/vy/vz` integrate velocity directly.
- `Physics.SeekTo(t)` quantizes `t` into whole fixed steps (`int64(t / fixedStep)`), caches `World.Save()` checkpoints along with simulated node locals, `ObjectDoc` fields, and kinematic tracking state at step 0 and every 60 fixed steps, and restores the nearest earlier checkpoint before replaying forward on backward or off-grid seeks.

## Alternatives considered

- **Build a shadow `sceneformat.BuiltScene` inside `scenemodel.BuildPhysics`**: Rejected because it pulls the 2D runtime builder into the 3D render path, requires 2D atlas resolution, and duplicates object allocation.
- **Step the sub-step remainder `t % fixedStep` at the end of `SeekTo(t)`**: Rejected because integer nanosecond division of `time.Second / 60` (`16666666 ns`) leaves tiny 20-120 ns remainders for `0.5 s` and `3 s`; stepping a nanosecond slice causes numerical instability in kinematic velocity derivation (`delta / dt`) and diverges from fixed-step forward `Step` calls.
- **Mutate `Built.CSGColliders` pointers directly in `World.AddTriMesh`**: Rejected because `AddTriMesh` overwrites `TriMeshCollider.ID` in place, which would leak collider IDs if `BuildPhysics` is called more than once on the same `*Built`.

## Consequences

- `scenemodel` consumers render physics scenes (including CSG colliders, glTF trimesh/convex colliders, terrain heightfields, `trigger3d` area volumes, and animated kinematic pushers) directly from YAML scenes with zero rebuilds and bit-identical random-access frame seeking across forward, reverse, and random frame orders.
- Checkpoints keep one `WorldSnapshot` every 60 fixed steps (~1 s of simulation time) for the lifetime of `*Physics`; backward seeks replay at most 59 fixed steps.
- `SeekTo(t)` steps in whole multiples of `FixedStep` (default 1/60 s); callers needing exact alignment to another cadence (such as 24 fps) set `PhysicsSettings.FixedStep` accordingly.
- `pkg/scenemodel` remains free of `pkg/sprite` imports because `sceneformat.BuildPhysics3D` accepts `any` for its optional 3D asset resolver interfaces while `scenemodel.BuildPhysics` keeps the `sceneformat.AssetResolver` parameter signature.
