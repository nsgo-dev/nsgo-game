# Agent Note: 2D CharacterBody and MoveAndSlide rigid-body pushing, rotating platforms, platform leave velocity, and slope stability

Status: implemented

## Problem

`World.MoveAndSlideWith` and `CharacterBody` (`pkg/physics/slide.go`, `pkg/physics/character.go`) previously skipped every non-static `RigidBody`, lacked `FloorStopOnSlope`, `FloorConstantSpeed`, `FloorBlockOnWall`, `SafeMargin` enforcement in `MoveAndSlideWith`, and `PlatformOnLeave` momentum transfer, and only carried linear `(DeltaX, DeltaY)` displacement on `MovingPlatform` (#4346). Characters could not ride kinematic rigid platforms, push dynamic crates, stand still on ramps without gravity sliding, run at uniform speed up and down slopes, or inherit momentum once when jumping or walking off moving platforms.

## Decision

Extend `MoveOptions`, `World.MoveAndSlideWith`, `CharacterBody`, `MovingPlatform`, and `WorldSnapshot` (`SnapshotVersion = 10`) while keeping zero-value `MoveOptions{}` bit-identical to legacy behavior and zero-allocating on steady-state `*Into` calls:

- **Slope stability and `SafeMargin` (`pkg/physics/slide.go`)**:
  - `FloorStopOnSlope`: in `MotionGrounded` mode, when a floor hit occurs with negligible horizontal velocity and downward-or-zero remaining motion, cancel tangential downhill slide and velocity so standing bodies stay stationary on walkable slopes while nonzero horizontal input moves freely.
  - `FloorConstantSpeed`: before sweeping a grounded non-jumping body with horizontal velocity, probe the immediate floor normal via `checkFloorRest` and align step displacement along the floor tangent `(-ny, nx)` at speed `|vHoriz|`; mid-step floor transitions rescale remaining tangent motion by `initVHoriz * secs * remTimeFrac` until a wall or ceiling is hit, at which point remaining displacement reverts to the unrotated velocity `(outVX, outVY) * secs * remTimeFrac` (preventing synthetic upward climbing on vertical walls even when `FloorBlockOnWall` is false), and grounded steps restore horizontal velocity without imparting upward launch velocity at slope crests.
  - `FloorBlockOnWall`: in `MotionGrounded` mode, when a grounded non-jumping body hits a wall and tangent projection would move along `+Up`, zero the upward slide displacement and velocity, and run an independent bounded two-slide `1e-3` post-sweep support probe (even after a 1-slide `FloorSnapLength` sweep hits a wall at `t = 0`, without mutating offset) so floor contact is preserved at wall-floor corners regardless of collider order.
  - `SafeMargin`: inflate the swept hull radius by clamped non-negative `SafeMargin` (matching `World.TestMotion` / `World.MoveAndCollide` in `pkg/physics/test_motion.go`) while keeping pre-sweep depenetration on the exact uninflated shape and inflating `checkFloorRest` probes consistently.
- **One-shot `PlatformOnLeave` and snapshot rollback (`pkg/physics/slide.go`, `pkg/physics/tile.go`, `pkg/physics/snapshot.go`)**:
  - `PlatformLeaveMode` (`PlatformLeaveDoNothing` zero default, `PlatformLeaveAddVelocity`, `PlatformLeaveAddUpwardVelocity`) matches `pkg/physics3d`'s semantics (`AddUpwardVelocity` clamps only the downward component along `-Up` to zero while preserving horizontal and upward components).
  - `Body` stores private `lastPlatformVX`/`lastPlatformVY` (persisted on `BodySnapshot` in `SnapshotVersion = 10`, hashed in `hashBody` only when non-zero so existing golden digests remain unchanged). Pre-leave takeoff (`jumped := vUp > 0`) is captured before adding leave velocity so jumping off a fast descending platform (`pvy >= |jumpVY|`) never re-triggers `FloorSnapLength`, support probes, or `MovingPlatform` carry/rest. Takeoff jumps apply leave velocity before the sweep; walk-offs apply it once when transitioning from `wasGrounded` to `!OnFloor`; grounded steps overwrite it from the current floor (clearing it on static floors) and airborne steps clear it so velocity is never applied twice.
- **Rotating `MovingPlatform` carry and `CharacterBody.MoveOptions` (`pkg/physics/character.go`)**:
  - `MovingPlatform` adds `DeltaAngle`, `PivotX`, `PivotY` (start-of-step rotation pivot). Riding characters translate along the rotated arc around `(PivotX, PivotY)` plus `(DeltaX, DeltaY)` and report exact `v + omega × r` in `CharacterBody.PlatformVelocity` and `MoveResult.PlatformVelocity`, feeding `PlatformOnLeave`.
  - `CharacterBody` adds `MoveOptions` and `PlatformVelocity`, forwarding options cleanly on both the `World` fast path (including tile-only `World`s when custom `MoveOptions` are set, with `Up`-aware and `PlatformOnLeave`-aware rest fallback) and the combined slope/platform path (including sweep-carrying on kinematic `RigidBody` / moving `World.Body` floors).
- **Opt-in kinematic and dynamic `RigidBody` interaction (`pkg/physics/slide.go`, `pkg/physics/test_motion.go`)**:
  - `CollideKinematicRigid` includes non-static kinematic or infinite-mass `RigidBody` colliders, computing contact surface velocity `v + omega × r` about `solverPivot()`. When carrying a body on a moving/rotating kinematic rigid body whose pre-sweep depenetration already pushed the body outward along `+FloorNormal`, `resolvePlatformCarryDelta` subtracts `min(moveN, depenN)` along the floor normal so rising platforms and rotating beams never double-count normal lift regardless of `RigidWorld.Step` / `MoveAndSlideWith` call order while still reporting the full velocity in `PlatformVelocity`.
  - `PushDynamicRigid` includes dynamic `RigidBody` colliders (`!Static && !Kinematic` with positive mass) and applies a bounded contact impulse `J = (closing / effInvMass) * (ratio / (1 + ratio))` tracked per-step in a stack-allocated `pushedRigidTracker` so hitting multiple faces of the same dynamic `RigidBody` never exceeds `MaxPushImpulse` in a single step (with `PushMassRatio` defaulting to `1`), waking sleeping bodies via `Wake()` and respecting `LockRotation` and custom `CenterOfMass` via `prepareMass()` / `solverPivot()` / `applyImpulseRaw`. Probes and carry sweeps set `noPush` so they never mutate dynamic bodies; `World.TestMotion` and `World.MoveAndCollide` stay strictly non-mutating on dynamic rigid bodies.
  - All new float fields guard against `NaN`, `±Inf`, and negative values; all multiply-add expressions wrap products in `float64(...)` and use `internal/detmath` so arm64 emits zero FMA instructions.

Related prior notes: [World.MoveAndSlide against bodies, shapes, tiles and static rigid bodies](2026-11-25-physics-world-move-and-slide.md) and [Physics floor snap](2026-11-29-physics-floor-snap.md).

## Alternatives considered

### Always collide with kinematic and dynamic `RigidBody`s by default

Enabling kinematic and dynamic rigid-body collisions unconditionally would simplify `MoveOptions`. Rejected because existing callers and tests (such as `TestWorldMoveAndSlideLayersAndStaticRigidBodies`) rely on `World.MoveAndSlide` skipping non-static rigid bodies in shared `RigidWorld`s; opt-in `CollideKinematicRigid` and `PushDynamicRigid` flags preserve exact backward compatibility.

### Apply `PlatformOnLeave` by inferring platform velocity from `Body.Shape` history

Computing platform velocity solely from previous-frame body displacement would avoid storing `lastPlatformVX`/`lastPlatformVY` on `Body`. Rejected because static conveyor tiles and static `RigidBody.SurfaceVX`/`SurfaceVY` surfaces do not move their shapes, and rollback snapshots require explicit deterministic state for mid-ride restores.

### Push dynamic rigid bodies with raw velocity-difference impulses uncapped by mass ratio

Setting `J = closing / effInvMass` directly would match character speed in one step regardless of crate mass. Rejected because heavy crates/boulders would feel weightless and could inject excessive impulses into stacked rigid islands; scaling by `ratio / (1 + ratio)` guarantees `deltaV < closing` (preventing solver explosion even when `MaxPushImpulse == 0`) while letting `PushMassRatio` and `MaxPushImpulse` tune weight and strength cleanly.

## Consequences

- **Benefits**: `World.MoveAndSlideWith` and `CharacterBody` support full Godot 4-style 2D slope stability, safe-margin sweeping, one-shot `PlatformOnLeave`, rotating `MovingPlatform` carry, linear/rotating kinematic `RigidBody` riding, and bounded dynamic `RigidBody` pushing with snapshot rollback, zero arm64 FMA contractions, bit-identical legacy golden trajectories, and zero steady-state heap allocations in `MoveAndSlideWithInto` and `CharacterBody.MoveWorldInto`.
- **Costs**: `SnapshotVersion` bumps from `9` to `10` (retaining full read compatibility with versions `1..9`), `Body` gains two private `float32` fields (`lastPlatformVX`, `lastPlatformVY`), and `MoveOptions` / `CharacterBody` gain opt-in configuration fields.
- **Limitations**: `RigidWorld.ShouldCollide` takes `(*RigidBody, *RigidBody)` pairs and applies to rigid-vs-rigid contacts rather than `*Body`-vs-`*RigidBody` sweeps; character sweeps filter rigid bodies via `Layer`/`Mask`, `Sensor`, `OneWay`, and `MoveOptions.ExcludeRigidBodies`.
