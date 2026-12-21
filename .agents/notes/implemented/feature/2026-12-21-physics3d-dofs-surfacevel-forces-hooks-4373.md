# Agent Note: Physics 3D Contact Hooks, Per-Axis AllowedDOFs, Static SurfaceVel Conveyors, and Substep-Safe Force/Torque Accumulators

Status: implemented

## Problem

Four standard 3D rigid-body controls were missing in `pkg/physics3d` and `pkg/sceneformat` (#4373):

1. `World` exposed only post-step `OnContact`, `OnTrigger`, and `OnJointBreak` callbacks, with no pre-narrowphase `ShouldCollide` filter and no `PreSolve` contact hook to disable contacts (one-way platforms/shields) or override per-contact friction, restitution, or tangent velocity before solving.
2. `Body` exposed only a single `LockRotation` boolean, with no per-axis world-space linear or angular DOF locks for 2.5D-in-3D games, upright yaw-only characters/turrets, or axis-constrained mechanisms.
3. Static bodies zero `Vel`/`AngVel` in `AddBody`, and `solveSingleFriction` only read `pointVel`, leaving no way to model static or kinematic conveyor belts, treadmills, or turntables on `Body` or `TriMeshCollider` without moving the collider.
4. `Body` exposed only `ApplyImpulse*`, which dumps an entire frame's `F*dt` into substep 0 when `World.Substeps > 1`, and `sceneformat`'s `body3d` omitted `bullet`, `allowSleep`, `angVx`/`angVy`/`angVz`, axis locks, and `surfaceVel*`.

This extends [physics3d manifolds and inertia](2026-11-25-physics3d-manifolds-and-inertia.md), [physics3d parallel islands](2026-12-01-physics-persistent-broadphase-and-parallel-islands.md), and [physics3d arm64 FMA guard](../../implemented/bug-fix/2026-12-20-physics3d-arm64-fma-4189.md).

## Decision

### Per-axis `AllowedDOFs` locks

- `AllowedDOFs` (`uint8` bitmask on `Body`) uses zero (`DOFsAll = 0`) to mean all six world-space axes unlocked so zero-initialized `Body` literals remain backwards-compatible. Bit flags `LockLinearX/Y/Z` and `LockAngularX/Y/Z` (plus convenience masks `LockLinearAll`, `LockAngularAll`, `LockAll`, `DOFsPlaneXY`, `DOFsPlaneXZ`) combine with `LockRotation: true` via `effectiveDOFLocks()`.
- Angular locks zero the locked rows and columns of the world-space 3x3 symmetric inverse inertia tensor (`maskWorldInvInertia`) in `WorldInvInertiaTensor`, `refreshInvICache` (which caches `invICacheDOFs` so runtime lock changes invalidate immediately), and `activeWorldInvInertia` (including the scalar `InvInertia` fallback when `InvInertiaTensor` is zero). Gyroscopic integration (`integrateGyroscopic`) is skipped when any angular axis is locked so single-axis constrained rotation preserves energy cleanly.
- Linear locks use `activeLinearInvMassAlong` / `activeLinearInvMassPairAlong` for 1D rows, FMA-free float64 axis-masked diagonal mass terms in `solveBlockLCPMasked` and `buildManifoldBlockEntry`, diagonal mass masking in `pointConstraintMassMatrixBodies`, and `maskLinearVec` on all linear velocity and position updates across PGS contacts, shock propagation, CCD, all 11 built-in `Joint3D` types, `ApplyImpulse*`, `ApplyForce*`, `CharacterController` push/weight, and XPBD rigid attachments.
- When `AllowedDOFs == DOFsAll`, every solver path executes the exact baseline scalar expressions so `TestGoldenTrajectory3D` and `TestGoldenSoftWorld3D` stay bit-identical.

### Static and kinematic conveyor `SurfaceVel` and `SurfaceAngularVel`

- `Body` and `TriMeshCollider` add world-space `SurfaceVel Vec3` and `SurfaceAngularVel Vec3` (sanitized in `AddBody`/`AddTriMesh` and on read via `finiteVecOrZero`).
- `solveSingleFriction` uses `contactRelativeFrictionVel` to include `SurfaceVel + SurfaceAngularVel x r` (about `WorldCenterOfMass` for `Body` and about the world origin for `TriMeshCollider`) in tangential friction solving without modifying normal restitution or moving static colliders.
- `SoftWorld.resolveParticleCollisions3D` offsets each particle's tangential displacement by `surfVel * h` during XPBD surface friction against `Body` and `TriMeshCollider`.
- Sleeping stability (`trySkipSleepingStep`, `updateAllSleepingStable`), `wakeDisturbed`, `canWakeOther`, and `updateSleep` treat non-zero surface velocity on a body or triangle mesh like moving kinematic support so sleeping bodies wake when a conveyor turns on and stay awake while conveyed.

### Substep-safe continuous force and torque accumulators

- `Body` adds unexported `force` and `torque` accumulators with `ApplyForce`, `ApplyForceAtPoint`, `ApplyTorque`, `ClearForces`, `Force()`, and `Torque()`.
- Inputs are sanitized for non-finiteness, masked by `AllowedDOFs` / `LockRotation`, ignored on static/kinematic bodies, and wake sleeping dynamic bodies on any non-zero effective accumulation.
- Each substep of `World.Step` integrates `force * InvMass * subDt` and `WorldInvInertiaTensor() * torque * subDt` before damping, prevents actively forced bodies from sleeping during that step, and `World.Step` clears `force`/`torque` automatically after all substeps finish.

### Deterministic `ShouldCollide` and `PreSolve` hooks

- `World.ShouldCollide func(a, b *Body) bool` is invoked in canonical ID order (`a.ID <= b.ID`) on the main goroutine in deterministic pair order across `wakeTouched`, discrete narrowphase (contacts and triggers), sleeping active-contact preservation (sorted by `compareContactKeys`), and CCD `sweepFastBody` (after sorting `candBodies` by ID).
- `World.PreSolve func(*PreSolveContact)` is invoked on the main goroutine once per sorted contiguous solid contact manifold (and on CCD impacts) before warm-starting and before island partitioning, ensuring identical order and bit-exact parity across `Workers=1` and `Workers>1`. `Disable()` suppresses solver impulses, positional correction, warm-start caching, and solid `OnContact` recording for that manifold; `Friction`, `Restitution`, and `TangentVel` overrides are sanitized (`NaN`/`±Inf`/out-of-range clamped) and applied to all points of the manifold (recomputing restitution bias when `Restitution` changes).
- Both callbacks disable `trySkipSleepingStep` while set, are excluded from snapshots and `Checksum()`, and survive in-place `World.Restore`.

### Snapshot v8 persistence and `sceneformat` `body3d` schema

- `SnapshotVersion` bumps from `7` to `8` (still restoring v1–v7), persisting `BodySnapshot.AllowedDOFs`, `SurfaceVel`, `SurfaceAngularVel`, `Force`, `Torque`, and `TriMeshSnapshot.SurfaceVel`, `SurfaceAngularVel` with validation of unknown DOF bits and non-finite vectors in `Restore`. `World.Checksum()` hashes these fields under optional tags (`6`–`10` on bodies, `2` on triangle meshes) only when non-zero so existing golden hashes stay unchanged.
- `sceneformat.Body3DComponent()` exposes `angVx`/`angVy`/`angVz`, `bullet`, `allowSleep`, `lockLinearX`/`Y`/`Z`, `lockAngularX`/`Y`/`Z`, `surfaceVelX`/`Y`/`Z`, and `surfaceAngVx`/`Y`/`Z`, wired through `BuildPhysics`, `BuildPhysics3D`, `cloth3d`, and `ragdoll` static colliders. `SceneSchema` builds component schemas dynamically from `PhysicsComponentRegistry()` so no static schema JSON files changed; updating the `body3d` reference table in `docs/public/{en,zh}/editor.md` is deferred out of this PR to keep edits disjoint from parallel editor work.

## Alternatives considered

### Inverted `AllowedDOFs` bitmask where zero means all axes locked

Matching Jolt's `EAllowedDOFs` bit-polarity (`TranslationX = 1<<0`, `All = 0x3F`) would require every `Body{}` literal and constructor to explicitly set `AllowedDOFs = DOFsAll` or treat zero as a magic sentinel that breaks `AllowedDOFs(0)` meaning "lock all". Encoding lock bits (`LockLinearX..LockAngularZ`, zero = all unlocked, `LockAll = 0x3F`) makes zero-initialized structs naturally unlocked, lets callers lock all six axes explicitly with `LockAll`, and matches Godot's `axis_lock_*` mental model.

### Invoking `PreSolve` inside parallel island workers

Calling `PreSolve` per-contact inside `solveVelocityParallel` would avoid a separate pass before island building, but would execute caller callbacks concurrently from arbitrary worker goroutines in non-deterministic order and race on caller state. Running `PreSolve` once per sorted manifold span on the main goroutine before warm-starting guarantees deterministic order, race-free callbacks, and bit-exact `Workers=1` vs `Workers>1` parity.

### Storing conveyor velocity directly in `Body.Vel` on static bodies

Allowing non-zero `Vel`/`AngVel` on static bodies would require special-casing static bodies out of position integration, broadphase displacement, CCD sweeps, and normal bounce bias. Dedicated `SurfaceVel`/`SurfaceAngularVel` fields keep static bodies strictly stationary everywhere except tangential friction and mirror Godot's `constant_linear_velocity` / `constant_angular_velocity`.

## Consequences

- **Benefits**: 2.5D-in-3D and upright axis locks work identically across contacts, joints, CCD, XPBD, and parallel islands; static/kinematic bodies and triangle meshes act as conveyors and turntables without moving; continuous forces and torques integrate smoothly across substeps and auto-clear; `ShouldCollide` and `PreSolve` provide deterministic filtering and per-contact overrides; all state round-trips through JSON `WorldSnapshot` v8 and `sceneformat` `body3d`.
- **Costs**: `Body` grows by `AllowedDOFs`, `SurfaceVel`, `SurfaceAngularVel`, cached `invICacheDOFs`, and private `force`/`torque` accumulators; `TriMeshCollider` grows by `SurfaceVel`/`SurfaceAngularVel`; `solverContact` adds `tangentVel`, `triMesh`, and `heightfield` references (cleared at the end of each substep); setting `ShouldCollide` or `PreSolve` bypasses the all-sleeping whole-step skip optimization so callbacks can react dynamically each step.
