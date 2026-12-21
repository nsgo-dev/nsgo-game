# Agent Note: 2D RigidBody Controls, One-Way Collision, Pair Exceptions, and Solver Hooks

Status: implemented

## Problem

`pkg/physics` lacked common 2D gameplay physics controls and solver hooks needed by platformers, top-down action games, and vehicle/contraption simulations (#4344):

- Dynamic `RigidBody` instances could not lock rotation cleanly without manually zeroing `InvInertia` after every shape change.
- Sleep could only be disabled globally on `RigidWorld.DisableSleep`, not per body while letting independent islands sleep.
- `RigidBody.ensureLocal()` always snapped free-shape poses (`Polygon`, `Capsule`, `Compound`) to `Shape.Centroid()`, leaving no way to assign an off-center `CenterOfMass` with parallel-axis inertia.
- `OneWay` collision existed only on `TileOneWay` tiles and upward-only `Body.OneWay`, not on static or kinematic `RigidBody` platforms (including tilted ramps, moving platforms, and CCD sweeps) or directional `Body.OneWay` surfaces.
- Only joint-connected pairs could suppress collisions; arbitrary gameplay pair exceptions (`IgnoreCollision` / `AllowCollision`) did not exist on `RigidWorld` or `World`.
- Callers had no deterministic `ShouldCollide` filter or `PreSolve` hook to disable contacts or override `Friction`, `Restitution`, and `TangentSpeed` per step.

## Decision

### Body controls (`rigid_controls.go`, `rigid.go`, `rigid_parallel.go`, `rigid_island.go`, `rigid_ccd.go`, `joints.go`, `joint_tree.go`, `area.go`)

- **`LockRotation`**: `RigidBody.LockRotation bool` forces `InvInertia = 0`, `AngularVel = 0`, and `torque = 0` inside `prepareMass()` and guards `ApplyTorque`. When cleared, `prepareMass()` restores `InvInertia` from `Inertia` or recomputes derived inertia via `computeDerivedInertia()`.
- **Per-body `AllowSleep`**: Follows `RigidBody.GravityScale` and `pkg/physics3d`: exported `AllowSleep bool` paired with private `allowSleepSet bool`, `SetAllowSleep(allow bool)`, and `EffectiveAllowSleep() bool`. Zero-value `&RigidBody{}` literals default to allowing sleep (`AllowSleep || !allowSleepSet`), constructors and `AddBody` materialize `AllowSleep: true, allowSleepSet: true`, and `SetAllowSleep(false)` immediately calls `Wake()` and prevents the body's island from sleeping in `wakeDisturbed` / `updateSleep` / `trySkipSleepingStep` without affecting other islands.
- **Custom `CenterOfMass`**: `RigidBody.CenterOfMass core.Point` (with `customCenterOfMass bool`, `SetCenterOfMass`, `ClearCenterOfMass`, `WorldCenterOfMass`) keeps `(b.X, b.Y)` as the shape pose origin (matching `pkg/physics3d`) so `Box`/`Circle`/narrowphase/queries/rendering remain unchanged and zero-COM trajectories remain bit-identical. `ensureLocal()` skips overwriting `(b.X, b.Y)` when `customCenterOfMass || CenterOfMass != (0, 0)`. `computeDerivedInertia()` applies the parallel-axis shift `I_centroid + mass * |com - localCentroid|^2` across primitives and `ShapeCompound` using explicit `float64(...)` product conversions to stay FMA-free on arm64. All dynamic solver lever arms, area evaluation, joints (`joints.go`, `joint_tree.go`), CCD impact resolution, and substep integration (`integrateStepPose`, `applyPositionDelta`, `updateBodyDelta`) operate around `solverPivot()` (`WorldCenterOfMass()` for dynamic bodies, `(X, Y)` for static/kinematic bodies).

### One-way collision (`rigid_controls.go`, `rigid.go`, `rigid_ccd.go`, `rigid_island.go`, `slide.go`, `tile.go`, `shapecast.go`)

- Static and kinematic `RigidBody` instances support `OneWay bool`, `OneWayNormalX/Y float32` (defaulting to local `(0, -1)` rotated by `Angle`), and `OneWayMargin float32` (defaulting to `oneWayTileMargin`).
- `RigidWorld.filterOneWayPair` checks front-face alignment (`dot(nFromPlat, u) >= 0.5`), relative velocity along the blocking normal (including kinematic platform linear and angular velocity), and depth against `approachSpeed*h + margin` (bypassed for already-held contacts so heavy resting loads stay supported). Pairs overlapping from behind are recorded in `RigidWorld.oneWayPassThrough` and stay suppressed until overlap fully clears, preventing mid-overlap snapping or popping when a jump apex occurs inside a platform.
- `rigid_ccd.go` enforces `ccdOneWayAllows` and `isOneWayPassThrough` across static and moving CCD sweeps.
- `Body` gains optional `OneWayNormalX/Y` and `OneWayMargin`, and `World.MoveAndSlideWith` enforces both directional `Body.OneWay` (defaulting to `MoveOptions.Up` and `slideOneWayEps` for full backward compatibility) and `RigidBody.OneWay` on `World.RigidWorld` / `MoveOptions.RigidBodies`.

### Pair exceptions and deterministic hooks (`rigid_controls.go`, `rigid.go`, `rigid_events.go`, `rigid_island.go`, `rigid_ccd.go`, `world.go`, `slide.go`)

- `RigidWorld` and `World` provide `IgnoreCollision`, `AllowCollision`, and `IsCollisionIgnored`. Invalid inputs (`nil`, self, unadded bodies) are ignored safely; `RemoveBody` / `Remove` cleans up all pairs referencing the removed body; `RigidWorld` pair changes wake affected sleeping bodies and their partners. Exceptions suppress contacts, CCD, and sensor overlaps (both whole-body sensors and compound sensor children).
- `RigidWorld.ShouldCollide func(a, b *RigidBody) bool` is invoked in canonical `RigidWorld.Bodies` index order (`a.index < b.index`) across contacts, CCD, and sensors; returning `false` suppresses the pair and ends active touches (`ContactEnd`).
- `RigidWorld.PreSolve func(*PreSolveContact)` runs in deterministic manifold order before solving and contact-event recording. `PreSolveContact.Disable()` suppresses solving, warm-start caching, and contact persistence (emitting `ContactEnd` when active). `Friction` and `Restitution` overrides clamp non-finite or negative values to `0`; finite `TangentSpeed` subtracts `ts * (-ny, nx)` from manifold surface velocity and marks `hasSurfaceVel = true` so conveyor belts behave identically regardless of body order, keep resting bodies awake, and match across `Workers == 1` and `Workers > 1`.

### Snapshots and golden compatibility (`snapshot.go`)

- `SnapshotVersion` bumps from `7` to `8` while `Restore` remains backward-compatible with versions `1..7` (initializing legacy `< 8` bodies with `AllowSleep: true, allowSleepSet: true`).
- `WorldSnapshot` and `RigidWorldSnapshot` persist all new body fields, canonical sorted `IgnoredPairs`, and `OneWayPassThrough`, validating indices and finiteness atomically before mutating live worlds.
- `Checksum()` hashes new fields only when non-default so all existing `TestGoldenTrajectory*` hashes remain bit-identical.

## Alternatives considered

### Shifting `(b.X, b.Y)` directly to the custom center of mass

Translating `(b.X, b.Y)` to coincide with `CenterOfMass` would let the existing solver pivot at `(X, Y)` unchanged. Rejected because `ShapeBox` and `ShapeCircle` derive their world geometry centered at `(b.X, b.Y)`, and renderers/scene transforms place visuals at `(b.X, b.Y)`. Keeping `(b.X, b.Y)` as the shape pose origin and pivoting dynamics around `WorldCenterOfMass()` matches `pkg/physics3d` and keeps all existing geometry and golden paths untouched.

### Storing `DisallowSleep bool` instead of `AllowSleep bool` + `SetAllowSleep`

An inverted `DisallowSleep bool` field avoids needing a companion `allowSleepSet` flag for Go's zero value. Rejected because the issue and `pkg/physics3d` both establish `AllowSleep` as the public name alongside `SetAllowSleep` / `EffectiveAllowSleep`, matching `RigidBody.GravityScale` + `SetGravityScale` + `EffectiveGravityScale` in the same package.

### Applying `PreSolve.TangentSpeed` only in the serial velocity solver

Handling `TangentSpeed` directly inside `solveManifoldVelocitySubstep` would avoid modifying `surfVX`/`surfVY`. Rejected because reusing the manifold's per-point surface velocity (`surfVX`, `surfVY`, `hasSurfaceVel`) automatically works in both serial and parallel island solvers (`rigid_parallel.go`), preserves body-order sign symmetry (`t = (-ny, nx)`), and keeps bodies awake on active conveyors without duplicating code.

## Consequences

- **Benefits**: Full feature parity for 2D rigid-body rotation locking, per-body sleep control, off-center mass/inertia, static/kinematic and directional one-way platforms, pair exceptions, and deterministic `ShouldCollide`/`PreSolve` hooks with snapshot rollback, `Workers > 1` determinism, and zero arm64 FMA contractions.
- **Costs**: `RigidBody` and `Body` gain control fields, `SnapshotVersion` increments to `8`, and `RigidWorld` skips the all-sleeping fast path when `ShouldCollide` or `PreSolve` hooks or active `oneWayPassThrough` pairs are present.
- **Limitation**: `ShouldCollide` and `PreSolve` callbacks are Go function pointers and are not serialized by `Save()`; callers restore hooks on the target `RigidWorld` alongside `Restore()` (matching `Trigger` callbacks). Scene-file authoring (`pkg/sceneformat`) is kept out of scope for this change.
