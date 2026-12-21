# Agent Note: Physics 3D Character Controller Resize, Mass Interaction, Fluid Buoyancy, and Arbitrary Up

Status: implemented

## Problem

`pkg/physics3d/character.go` and `pkg/physics3d/area.go` had four gaps compared to Jolt `CharacterVirtual` and Godot 4 `CharacterBody3D` (#4376):

1. `CharacterController.Radius` and `Height` had no overhead or wall clearance query before growing the capsule (such as standing up from a crouch).
2. Dynamic body interaction applied wall pushes only at body center of mass (`ApplyImpulse`), ignored body/character mass and closing velocity, and imparted zero downward weight onto dynamic `GroundBody` floors (seesaws, buoyant rafts, bridges).
3. `evaluateShapeAreasForCharacter` hardcoded `invMass = 0`, causing `resolveMatchedAreas3D` to always emit `BuoyancyAccel = 0`, and neither `CharacterController` nor `MoveResult` exposed `SubmergedFraction`, `InFluid`, or `FluidVelocity`.
4. Movement hardcoded `+Y` up (breaking spherical `PointGravity` walking), tied floor snapping to `StepHeight`, omitted `FloorStopOnSlope`/`FloorConstantSpeed`/`SlideOnCeiling` and `MoveResult.SlideCollisions`, and scanned `world.bodies` linearly in `collectOverlaps` instead of querying `world.bp`.

This builds directly on [moving-platform carry](2026-11-25-physics3d-character-moving-platforms.md) and [gravity/damping/buoyancy areas](2026-11-25-physics-gravity-damping-buoyancy-areas.md) while preserving pure-Go zero-cgo execution and arm64/amd64 bit-for-bit determinism.

## Decision

### Clearance-checked resize (`pkg/physics3d/character.go`)

- `CharacterController.CanResize(world, radius, height)` syncs dynamic broadphase entries and tests a candidate capsule at `Pos` oriented along `effectiveUp()` via a shared `deepestOverlapCapsuleIgnoring` broadphase helper. Non-positive, non-finite, or float32-overflowing dimensions (`2*radius` or capsule endpoints) return `false`; penetrations up to `resizeClearanceEps` (`1e-3`) are tolerated so floor resting contact does not falsely block standing up.
- `CharacterController.TryResize(world, radius, height)` clamps `height >= 2*radius` and updates `Radius` and `Height` only when `CanResize` succeeds.
- `Move` rejects only a non-finite `Height`; a finite `Height` below `2*Radius`, including the zero value of a controller literal, is clamped by `capsuleAt`, so such a controller still moves as a sphere as it did before #4476.

### Mass-aware wall pushing and dynamic floor weight (`pkg/physics3d/character.go`)

- `CharacterController` adds `Mass` (default `0`, also from `NewCharacterController`, so every mass-driven effect is opt-in; `<= 0` disables buoyancy acceleration, dynamic floor load, and `MaxPushForce`-only wall pushing while legacy `PushForce > 0` still acts as a kinematic pusher) and `MaxPushForce`. Effective horizontal push force is `min(PushForce, MaxPushForce)` when both are positive, `MaxPushForce` when `Mass > 0`, `PushForce` when only `PushForce > 0`, and disabled when both are `<= 0` (preserving existing zero-push blocking).
- Each wall contact against a dynamic body records the world contact `point`. At the end of `Move`, `applyWallPushes` computes the closing speed `relSpeed = (charVel - pointVel(b, r)) · pushDir`, the effective inverse mass at the contact point `K = b.InvMass + pushDir · ((I_world^-1 (r × pushDir)) × r) + charInvMass`, caps `J = min(relSpeed / K, maxForce * dt)`, and applies `b.ApplyImpulseAtPoint(pushDir * J, point)` so off-center/top pushes tip crates realistically without launching light bodies past walking speed.
- `applyGroundWeight` applies coupled downward normal load onto a dynamic `GroundBody` at the foot contact point using contact-point effective inverse mass `kBody + charInvMass` and the relative downward velocity `relDownVel = prevDownVel + downMag*dt - curDownVel` against the body's previous post-weight contact-point velocity, capping `J = min(Mass * downMag * dt, relDownVel / (kBody + charInvMass))`. This gives zero extra impulse on free-falling unsupported boxes, bounded coupled `I + m*r²` angular acceleration on light seesaws, and exact Archimedes equilibrium on buoyant rafts of any mass.
- The awake-body impulse adds velocity directly instead of calling `ApplyImpulseAtPoint`, whose `Wake` resets the sleep timer, so a body resting under a standing character falls asleep like any resting stack. `weightBody`, `weightPoint`, and `weightLoad` record the last applied load; while that body sleeps and the contact point stays within `weightPointSlack` (`0.01`) and the load within `weightLoadSlack` (`1%`), the load is skipped, and any larger change, a new `GroundBody`, or landing again wakes it through `ApplyImpulseAtPoint`. When the load goes away (the character leaves the ground, moves to another `GroundBody` or a static floor, sets `Mass <= 0`, or moves to another `World`), `releaseWeight` wakes the old `weightBody` if it is asleep, so a raft or spring rises back instead of staying frozen at its loaded depth.

### Character fluid buoyancy and swimming state (`pkg/physics3d/area.go`, `pkg/physics3d/character.go`)

- `evaluateShapeAreasForCharacter` and `evaluateShapeAreasForCharacterWithEntries` accept `invMass` derived from `CharacterController.Mass` (guarded for zero/non-finite mass) and pass it into `resolveMatchedAreas3D`. `Move` integrates `(eff.Gravity + eff.BuoyancyAccel) * EffectiveGravityScale()` and re-evaluates fluid immersion at the committed post-move pose when active area triggers exist.
- `resolveMatchedAreas3D` falls back to submerged-fraction-weighted `FluidVelocity` when `FluidLinearDrag == 0` so fluid flow speed is still reported accurately.
- `CharacterController` and `MoveResult` expose `SubmergedFraction`, `InFluid`, and `FluidVelocity`.

### Arbitrary `UpDirection`, slope/ceiling toggles, `SlideCollisions`, and broadphase `collectOverlaps` (`pkg/physics3d/character.go`)

- All capsule construction, normal classification (`n · up`), tangential projection, jump detection, stair stepping, floor snapping, steep-slope sliding, moving-platform twist (`quatTwistAroundAxis`), carry splitting, and `PlatformOnLeave` clamping use `effectiveUp()` (defaulting zero or non-finite `UpDirection` to `(0, 1, 0)`).
- `FloorSnapLength` (default `0.35`, independent of `StepHeight`; `<= 0` or non-finite disables snapping) sweeps up to two iterations along `-up` so stepping down off sharp corners slides cleanly onto lower walkable treads within the snap budget without committing tentative positions on failure.
- `FloorStopOnSlope` (default `true`) halts passive sliding on walkable slopes when tangential input is zero; when `false`, the tangential normal reaction from the slope accelerates the character downhill.
- `FloorConstantSpeed` (default `true`) aligns uphill and downhill slope motion to maintain constant surface speed; when `false`, uphill motion projects orthogonally onto the slope plane (`cos θ`) and downhill motion uses full tangential distance.
- `SlideOnCeiling` (default `true`) projects rising velocity (when `Vel · normal < 0`) and remaining displacement onto sloped ceilings, and projects only the non-`wishTan` airborne velocity (`airCarryVel + up*curUp`) when updating `airCarryVel` so transient horizontal input is never baked into permanent airborne drift; when `false`, ceiling contact zeroes upward velocity immediately.
- `MoveResult.SlideCollisions []SlideCollision` records deduplicated contacts in deterministic impact order (rolling back uncommitted step-up probes) and clones the slice on return so callers can retain `MoveResult` values across ticks.
- `collectOverlaps` queries `world.bp.queryAABB` and sorts candidates by `(kind, order)` before narrowphase checks, matching `sweepCapsuleHit` and keeping broadphase parity bit-identical to brute force.

## Alternatives considered

### Gating dynamic floor weight behind `PushForce > 0 || MaxPushForce > 0`

Passive weight on a seesaw or floating raft is a consequence of character mass (`Mass * g`), not active arm pushing, so requiring game authors to set `PushForce` just to weigh down a raft is counterintuitive. Weight, buoyancy, and `MaxPushForce`-only pushing are all gated on `Mass > 0` instead.

### Defaulting `Mass` to `70` kg in `NewCharacterController`

The first version of #4476 did this so buoyancy and floor weight worked out of the box. Review after merge found that the default capsule (radius `0.3`, height `1.8`, about `0.452` m³) then has an implied density near `155` kg/m³, so it floats like a cork in any `FluidDensity` area: in `0.6` m of water it never touches the floor and stays ungrounded. A kinematic capsule is a gameplay proxy rather than a body-shaped volume, so no single default mass gives believable wading, and characters had no buoyancy before #4476. `Mass` therefore defaults to `0`, restoring the pre-#4476 behavior, and games opt in by setting `Mass` (with a capsule or `FluidDensity` tuned for the buoyancy they want). `TestCharacterControllerFluidBuoyancyAndSwimmingState/DefaultCharacterStandsOnFloorInShallowFluid` pins the default and floats a `Mass = 70` capsule in the same water, so it fails if the gate stops working.

### Keeping `MoveResult` comparable by storing `SlideCollisions` only on `CharacterController`

Exposing `SlideCollisions()` as a method on `CharacterController` instead of a slice field on `MoveResult` would have kept `MoveResult` comparable with `==`. Because `physics3d` is experimental, #4376 explicitly specifies `MoveResult.SlideCollisions`, and storing collisions directly on the returned value matches 2D `physics.SlideResult.Collisions` and avoids callers reading stale controller state across steps.

### Reusing `CharacterController.Move` scratch slice directly in `MoveResult.SlideCollisions`

Returning a view into an internal buffer would save one small slice allocation when contacts occur, but callers commonly append `MoveResult` values across ticks (for replays, determinism checks, and debugging), which would silently corrupt prior results. Cloning only when `len(slideCols) > 0` keeps free-fall ticks at zero allocations while making every returned `MoveResult` value-safe. A grounded `Move` allocates anyway in its sweep and overlap candidate lists, so a shared buffer would not make it allocation-free.

## Consequences

- **Benefits**: Characters safely check overhead/wall clearance before uncrouching; tip crates via contact-point impulses without launching light objects; load dynamic seesaws and buoyant rafts realistically; float, sink, and drift accurately in fluid `AreaSettings` triggers with `SubmergedFraction`, `InFluid`, and `FluidVelocity`; walk and jump cleanly around spherical `PointGravity` planets; control slope/ceiling behavior independently via `FloorSnapLength`, `FloorStopOnSlope`, `FloorConstantSpeed`, and `SlideOnCeiling`; inspect per-step contacts via `MoveResult.SlideCollisions`; and run O(log N + k) depenetration overlaps via `world.bp`.
- **Costs**: Adding `SlideCollisions []SlideCollision` makes `MoveResult` non-comparable (requiring explicit field/slice comparison in tests and an experimental `### Changed` changelog entry), and games must set `Mass` explicitly to get buoyancy, dynamic floor weight, or `MaxPushForce`-only pushing; a positive `Mass` floats a capsule whenever `Mass` is below `FluidDensity` times the capsule volume.
