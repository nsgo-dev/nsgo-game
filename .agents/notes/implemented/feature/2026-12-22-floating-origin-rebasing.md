# Agent Note: End-to-End FloatingOrigin Rebasing Across Scene Graph, Physics, Terrain Renderer, and Partition Streamer

Status: implemented

## Problem

`pkg/world3d` already provided `FloatingOrigin` (`WorldPos64` in `float64`) and `TerrainLOD.UpdateWithOrigin` (see [2026-11-25-world3d-terrain-lod.md](2026-11-25-world3d-terrain-lod.md)), but the downstream runtime subsystems had no coordinated way to shift active local coordinates when a rebase triggered (#4393):

1. `physics3d.World` and `physics3d.SoftWorld` had no `ShiftOrigin`: shifting body positions manually invalidated `lastPos` (waking sleeping stacks via `movedSinceStep`), left world-anchored joints, `TriMeshCollider`/`HeightfieldCollider`/`VoxelCollider` BVHs and origins, broadphase AABB trees, and cached `ContactStay` event coordinates at pre-rebase world coordinates.
2. `scene3d.Scene`, `BVH`, `Camera`, camera controllers, and `Decal`/`DecalPool` had no `ShiftOrigin`: moving root children manually left standalone `BVH` bounds stale for raycasts/frustum queries and required hand-updating camera targets and controller pivots.
3. `scenemodel.Renderer` always evaluated terrain via `TerrainLOD.Update` (see [2026-12-02-scene3d-terrain-rendering.md](2026-12-02-scene3d-terrain-rendering.md)) and had no `FloatingOrigin` hook or world-space cache shift for `FoliageInteractors`, baked `LightProbeGrid.Grid.Bounds`, or simulated `Cloth` `SoftWorld`s.
4. `sceneformat.Streamer` always committed partition cell root objects at their authored world coordinates and persisted live positions verbatim, so rebasing active cells would leave newly-streamed cells unshifted and cause unload/reload cycles to double-shift or write spurious persistence overrides.

## Decision

- **In-place sleep-preserving `physics3d.World.ShiftOrigin` and `SoftWorld.ShiftOrigin`** (`pkg/physics3d/floating_origin.go`):
  - Shifts `Pos`, `lastPos`, `stepStartPos`, and point-gravity `Area.GravityPoint` on all dynamic, kinematic, static, and trigger bodies without waking sleeping bodies or islands (`movedSinceStep` stays false).
  - Shifts world-space anchor/reference fields across all built-in `Joint3D` types (`Distance`, `Ball`, `Hinge`, `Slider`, `Fixed`, `SwingTwist`, `SixDOF` when `BodyA == nil` or `BodyB == nil`, `PulleyJoint.WorldAnchorA`/`B`, `RackAndPinionJoint.refPosB`, `PathJoint.Points` in place when `BodyA == nil`, plus an optional `ShiftOrigin(Vec3)` interface for custom joints) without touching body-relative anchors or cached warm-start impulses (which live in body-local coordinates in `World.cache`).
  - Shifts `TriMeshCollider` (vertices, BVH node bounds, AABB), `HeightfieldCollider` (origin and AABB), and `VoxelCollider` (origin) in place without waking resting bodies, deduplicating shared colliders.
  - Shifts broadphase proxy cached poses, world shapes, bounds, and `aabbTree` leaf/internal AABBs in place (`O(N)` bottom-up refit) without reinserting or perturbing tree topology, and translates active contact points and `contactEvents` (used by `trySkipSleepingStep`) so `ContactStay` reports rebased coordinates.
  - `SoftWorld.ShiftOrigin` shifts particle `Pos`/`PrevPos`, `bodyHistory`, and world-anchored `RigidAttachment`s (`Body == nil`). `CharacterController.ShiftOrigin` shifts `Pos`, cached `groundBodyPos`, `kinematicPoses`, `weightPoint`, `pushes`, and `slideCols`. `Ragdoll.ShiftOrigin` shifts cached `animPos` animation targets.
- **In-place `scene3d` shifting** (`pkg/scene3d/floating_origin.go`):
  - `Scene.ShiftOrigin` translates direct children of `Root()` (keeping `Root()` at `(0,0,0)` so inherited subtrees move cleanly without double-shifting), calls `UpdateTransforms()`, updates existing BVH leaves and refits internal bounds bottom-up before syncing any newly queued nodes.
  - `BVH.ShiftOrigin` translates every node's `AABB` in place while preserving handles and tree structure.
  - `Camera`, `OrbitController`, `ArcballController`, `FPSController`, `FlyController`, `ThirdPersonController`, `Decal`, and `DecalPool` each expose `ShiftOrigin` with zero/non-finite delta guards.
- **`scenemodel.Renderer` terrain and cache integration** (`pkg/scenemodel/floating_origin.go`, `pkg/scenemodel/renderer_terrain.go`, `pkg/world3d/terrain_lod.go`):
  - Exposes `TerrainLOD.WorldOrigin() WorldPos64`, `Renderer.SetFloatingOrigin(*world3d.FloatingOrigin)`, `Renderer.FloatingOrigin()`, `Renderer.ShiftOrigin(delta)`, and `Renderer.RebaseOrigin(scene, delta)`.
  - `evalTerrainFrame` routes both shadow and main terrain preparation through `TerrainLOD.UpdateWithOrigin` when a `FloatingOrigin` is attached. Each `gpuTerrain` caches its unshifted `float64` `basePos` alongside `lastNodePos` (advanced identically by `ShiftOrigin`), avoiding float32 drift across arbitrarily many fractional rebases while still picking up independent terrain-node moves. `Renderer.worldBounds` uses `terrainEffectiveModel` so directional shadow fitting stays aligned with the rebased terrain transform.
  - `Renderer.ShiftOrigin` also shifts `foliageInteractors`, deduplicated baked `LightProbeGrid.Grid.Bounds` (read directly by `Built.SampleLightProbes`), simulated `Cloth` `SoftWorld`s + their single `Built`-owned private static collision world (cloned from `CSGColliders` so caller-owned physics worlds are never double-shifted) + rest poses + `worldToLocal`, and invalidates projected decal caches. Local-space 3D particle emitters follow their shifted nodes automatically; world-space emitters are documented as caller-managed.
- **`sceneformat.Streamer` floating-origin integration** (`pkg/sceneformat/streamer.go`):
  - Adds optional `FloatingOrigin *world3d.FloatingOrigin` on `StreamerConfig`, plus `SetFloatingOrigin`, `FloatingOrigin`, and `ShiftOrigin`.
  - Rebases newly committed world-space (`SpaceWorld`) cell root objects in `commitCell` (along with their staged `Lights2D` lights and occluders) right before `commitStagedObjects` against the live `FloatingOrigin.Origin` (also covering `AlwaysLoaded` world-space roots in `NewStreamer` and data-layer reloads in `reconcileCellsDataLayers`), leaving `SpaceScreen` HUD layers untouched.
  - Tracks `appliedOrigin` (`WorldPos64`) per committed cell and for `AlwaysLoaded` roots, shifting already-committed world-space root objects (their `ObjectDoc`, `BuiltObject.Sync()`, ECS `Transform2D`, live `Lights2D` lights/occluders, and always-loaded `dataLayerBlueprints`/`dataLayerOverrides`) on `ShiftOrigin` / `syncFloatingOrigin`. Unmoved axes compute `float32(canonical - nextOrigin)` in `float64` rather than accumulating float32 deltas, eliminating cumulative drift across non-integer rebases.
  - Converts live positions back to canonical world coordinates in `captureLiveObject` (snapping unmoved axes to exact canonical coordinates so non-integer rebases never emit spurious persistence overrides) and rebases on `Restore`, preserving persistence parity across unload/reload and save/load.

## Alternatives considered

- **Rebuilding broadphase and `scene3d.BVH` trees from scratch on every rebase**: Simpler code, but causes allocation spikes, changes tree topology, invalidates handles/contact caches, and wakes sleeping physics islands. Rejected in favor of O(N) in-place AABB translation that preserves handles, warm-start impulses, and sleep state.
- **Requiring callers to exclude terrain nodes from `scene3d.Scene.ShiftOrigin`**: Would leak `scenemodel` internals into `scene3d` and break if a terrain is parented under a shifted layer or group node. Rejected in favor of tracking cumulative `floatingOriginShift` on `Renderer` so callers can unconditionally call `RebaseOrigin(scene, delta)`.
- **Storing rebased local coordinates in `sceneformat.Streamer` persistence overrides**: Would corrupt save files whenever the player reloads a cell under a different `FloatingOrigin.Origin`. Rejected in favor of keeping `ObjectOverride` and `StreamState` in canonical world space and converting at cell commit/capture boundaries.

## Consequences

- **Benefits**: Large open worlds can rebase by `(100_000, 0, -100_000)` or arbitrarily many cumulative steps while keeping resting rigid-body stacks asleep, camera-relative terrain + mesh rendering pixel-exact with zero `TerrainLOD` chunk rebuilds, BVH/physics raycasts accurate, and both previously-committed and newly-streamed partition cells aligned.
- **Costs and limits**: Callers shifting a `scene3d.Scene` rendered by `scenemodel.Renderer` with a `FloatingOrigin` attached should use `Renderer.RebaseOrigin(scene, delta)` (or call `Renderer.ShiftOrigin(delta)` alongside `scene.ShiftOrigin(delta)`) so `Renderer`'s cumulative terrain-shift bookkeeping stays synchronized with the scene graph. `Built.CSGColliders` are intentionally not shifted by `Renderer.ShiftOrigin` because colliders registered in a `physics3d.World` are shifted by `physics3d.World.ShiftOrigin` without double-shifting.
