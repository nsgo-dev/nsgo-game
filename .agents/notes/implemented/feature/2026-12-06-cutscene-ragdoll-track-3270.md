# Agent Note: Cutscene ragdoll track and ragdoll3d scene components

Status: implemented

## Problem

`pkg/physics3d` already ships `BuildRagdoll`, `SkeletonJoint`, joint limits, and `RagdollBlended`, yet nothing in `pkg/sceneformat` or `pkg/cutscene` exposes them to YAML scenes or headless cutscene rendering (#3270). Agents authoring 3D scenes and timelines as text need a declarative way to turn a scene-object bone hierarchy into a ragdoll and scrub/render any frame deterministically.

## Decision

1. **Built-in `ragdoll3d` and `ragdollBone3d` components in `pkg/sceneformat`**:
   - Registered alongside `body3d` / `collider3d` / `trigger3d` in `PhysicsComponentRegistry()` and listed by `PhysicsComponentNames()`, with a new `FieldVec3` (`[3]float64`) field kind for `ragdollBone3d.hingeAxis`.
   - `BuildRagdollSkeleton` walks the root and its non-excluded descendants in document order, computing `LocalPos`/`LocalRot` from world poses (honoring uniform scale), defaulting each bone's `Length` to the distance to its first included child (or `0.25` for a leaf), splitting total `mass` (default `60`) proportionally by bone length while honoring explicit per-bone overrides, and mapping `ragdoll3d`/`ragdollBone3d` overrides directly onto `[]physics3d.SkeletonJoint`.
   - `AddStaticColliders3D` / `AddStaticObjectCollider3D` reuse `BuildPhysics`'s 3D shape code so static `collider3d` objects (where `body3d` is `static` or absent, non-trigger) honor world scale identically.
   - `CheckRagdoll3DNodes` and `assetcheck` (`game check`) validate component fields, unknown physics layers (via `game.yaml` `physics.layers`), uniform bone scale (skipping `exclude: true` subtrees), and `ragdollBone3d` outside a `ragdoll3d` hierarchy with exact file, line, and column.

2. **Built-in `kind: ragdoll` track in `pkg/cutscene`**:
   - Targets a 3D scene object carrying `ragdoll3d`, allows at most one ragdoll track per target, forbids overlapping clips, and adds `Clip.Velocity` (`[x, y, z]` m/s, refused on all other track kinds with field path `tracks[i].clips[j]`).
   - Evaluates in `applyPose3D` after simulation, actor, animation, activation, driver, and parent tracks and before `copy`, `aim`, `ik`, `splineik`, `spring`, and camera tracks, so cameras targeting a bone and `ik` tracks on ragdoll bones see the simulated pose in the same frame.
   - Runs in fixed `1/60s` (`time.Second / 60`) integer steps from clip start, capped at 3600 steps (60 s), resuming forward from cached steps and rebuilding/replaying when seeking backward or switching clips. Never steps `physics3d.World` on sub-step nanosecond remainders (which would destabilize Baumgarte `1/dt` terms).
   - At clip start (sampling earlier tracks at `clip.Start` without callbacks when `clip.Start != at`), builds a fresh `physics3d.World` with gravity from `Scene3DTarget.PhysicsSettings` (or `physics3d` defaults), static `collider3d` objects, and shallow-copied `Built.CSGColliders` refreshed to their live pose by `Built.RefreshCSGColliders` (with `ID = 0` in sorted key order so no collider in `Built` is mutated), calls `physics3d.BuildRagdoll`, `SetMode(RagdollBlended)`, `SyncFromPose`, and adds `velocity` to every bone body.
   - Output blending (`easeIn`, `easeOut`, `easing`) interpolates between the live animated pose at `at` and `ragdoll.WritePose()` rather than calling `SyncFromPose` destructively on every `easeIn` substep, so `velocity` is not multiplicatively damped away over `easeIn` frames while still guaranteeing zero pop at clip start and smooth blend-out to other tracks' poses.
   - Writes world bone poses back as local `Pos`/`Rot` on both `scene3d.Node` and `ObjectDoc` in pre-order (root before children) through each bone's `parentWorldMatrix3D`. `hold: true` (when `easeOut == 0`) holds the final simulated pose; `Reset` clears cached worlds and restores scene-file transforms.
   - A clip whose ragdoll cannot be built (a static collider whose physics material or mesh fails to resolve, or a bone that earlier tracks leave with non-uniform or zero scale) leaves the bones at the pose earlier tracks give, goes to `TimelineTarget.OnRagdollError` once per track until `Reset` (mirroring `OnDriverError`; the pose stops when the callback re-entered the player), and is remembered with its error per track, so the player neither rebuilds the static world on every frame of that clip nor loses the report when a callback-free sampling pass (`samplePose3D`, the parent-track sampler) hit the failure first. Leaving the clip or `Reset` clears it. Construction cannot refuse these cases instead: static colliders resolve assets through `Scene3DTarget.PhysicsAssets` only at clip start, and the skeleton is rebuilt from the live pose there.

## Alternatives considered

- **Calling `Ragdoll.SyncFromPose` on every `easeIn` step**: `SyncFromPose` scales `b.Vel *= w` per step; over a 150 ms (9-step) `easeIn`, cumulative scaling `∏(k/9) ≈ 0.0009` destroys 99.9% of `velocity: [0, 0, -1.5]`, causing the repro figure to crumple straight down instead of tipping in `-Z`. Keeping the cached simulation pure and blending the read pose preserves both `velocity` and smooth zero-pop `easeIn`/`easeOut`.
- **Stepping remainder nanoseconds (`rem = local % step`) as in control-track particles**: `1s % (time.Second / 60)` leaves a 40 ns remainder; passing 40 ns into `physics3d.World.Step` (10 ns per substep) divides by `dt` in joint/contact constraints and causes solver instability. Stepping only exact `time.Second / 60` increments guarantees stability and bit-identical `Seek`/`Update` parity.
- **Building ragdolls from glTF skins**: blocked on #3192 exposing skin joint nodes as scene nodes; scoping to scene-object hierarchies matches `ik` and `splineik` and lets #3192 reuse the same components later.

## Consequences

- `scenemodel.Renderer` renders ragdoll collapses with zero renderer changes.
- Stepping dynamic `body3d` objects in timelines, glTF skin ragdolls (#3192), `joint3d` scene components (#1379), and baking ragdoll clips into `*.animation.yaml` remain out of scope as separate follow-ups.
