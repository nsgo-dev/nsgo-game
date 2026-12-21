# Agent Note: 2D MotorJoint, FrictionJoint, GearJoint, PulleyJoint, and Position Spring Drives

Status: implemented

## Problem

`pkg/physics` previously provided seven 2D rigid-body joints (`DistanceJoint` with rope/range mode, `SpringJoint`, `RevoluteJoint`, `PrismaticJoint`, `WeldJoint`, `WheelJoint`, and `MouseJoint`; see [physics-2d-joints-limits-motors](2026-11-25-physics-2d-joints-limits-motors.md)) but lacked four standard Box2D constraint joints and position/angle spring-damper servo drives (#4348):

1. Top-down 2D games lacked `FrictionJoint` for bounded linear and rotational ground drag that still lets bodies sleep cleanly at rest.
2. Active 2D ragdolls and pose-following rigs lacked `MotorJoint` and position/angle spring-damper servo drives on `RevoluteJoint` and `PrismaticJoint` (which previously offered only velocity motors).
3. Platformer and puzzle contraptions (counterweight lifts, drawbridges, synchronized gears, rack-and-pinion doors) lacked `PulleyJoint` and `GearJoint`.
4. `GearJoint` couples up to four bodies across two existing sub-joints, which breaks the two-body `jointPair(j)` assumption used by island waking, sleeping, `awakeJoints`, and the parallel island solver ([physics-persistent-broadphase-and-parallel-islands](2026-12-01-physics-persistent-broadphase-and-parallel-islands.md)).

## Decision

### New 2D joints (`pkg/physics/joints.go`)

- **`MotorJoint` (`NewMotorJoint`)**: drives body B toward `LinearOffset` (in A's local frame, with lever arm `rA = R_A * LinearOffset` so angular momentum is conserved when A rotates) and `AngularOffset` (shortest-path wrapped into `(-pi, pi]`), bounded by `MaxForce` and `MaxTorque`. `CorrectionFactor` defaults to `0.3` when zero and is scaled against the full step duration `lastDt` (falling back to substep `dt` when called outside `Step`) so substepping does not multiply Baumgarte stiffness by `Substeps`. `drivenJoint` keeps driven bodies awake while `MaxForce > 0 || MaxTorque > 0`.
- **`FrictionJoint` (`NewFrictionJoint`)**: applies bounded 2D linear dry friction at local anchors `AnchorA`/`AnchorB` (`MaxForce`) and bounded angular friction (`MaxTorque`). Because friction is purely passive, `drivenJoint` returns `false`, letting bodies settle to rest and sleep normally.
- **`PulleyJoint` (`NewPulleyJoint`)**: enforces `lengthA + Ratio * lengthB == Constant` between local anchors and fixed world `GroundAnchorA`/`GroundAnchorB` (balancing counterweights under uniform gravity when `mB == Ratio * mA`). Zero-length rope vectors (`len <= 1e-6`) set the unit vector to `(0, 0)` and weight `InvMass` by `|u|^2` in the effective mass so degenerate configurations never divide by zero or produce `NaN`. Implements `substepJoint2D` (`solveVelocitySubstep`, `solvePushOut`, `solveRelax`) and `solvePosition` so length drift stays tight under default `EnablePositionCleanup == false`.
- **`GearJoint` (`NewGearJoint`)**: couples any two distinct `*RevoluteJoint` or `*PrismaticJoint` constraints across all four combinations (`coord1 + Ratio * coord2 == Constant`). Its Jacobian merges terms per distinct `*RigidBody` pointer across up to four bodies so shared dynamic chassis bodies get the exact `J M^-1 J^T` effective mass. Implements `substepJoint2D` and `solvePosition`.

### Position spring-damper drives on `RevoluteJoint` and `PrismaticJoint` (`pkg/physics/joints.go`)

- Both joints add `EnableDrive`, `DriveTarget`, `DriveStiffness`, `DriveDamping`, and `DriveMax` (`0` means unlimited; negative or non-finite values disable the drive). When `EnableDrive == false`, `preStep` and `solveVelocity*` execute the exact legacy path unchanged.
- Drives use `softSpringParams64` (implicit Euler ERP/CFM) solved after the velocity motor and before hard limits so limits always override drive impulses.
- On `RevoluteJoint`, when `EnableLimit` is off (or invalid), the angle error wraps into `(-pi, pi]` via `wrapAnglePi` so free hinges take the shortest angular path; when valid limits are enabled, the unwrapped error `angle - DriveTarget` is used so wide bounded ranges (for example `[-2.5, 2.5]` rad) travel inside the range rather than wrapping into the opposite stop.
- `drivenJoint` returns `true` when `EnableDrive && (DriveStiffness > 0 || DriveDamping > 0)`.

### Multi-body island coupling and live sub-joint validation (`pkg/physics/rigid.go`, `rigid_island.go`, `rigid_parallel.go`)

- `jointReaction` carries unexported `worldStamp` and `worldIndex` stamped once per `RigidWorld.Step` (updated when `evaluateBreakableJoints` compacts `w.Joints`, and cleared on `RemoveJoint` or joint break). `RigidWorld.jointInWorld` verifies both `stamp == w.stamp` and `w.Joints[idx] == j` (preventing cross-world stamp collisions). `RigidWorld.gearJointValid` verifies in O(1) with zero allocations that both sub-joints are distinct, currently present in `w.Joints`, unbroken, non-static-only, non-zero finite ratio with finite constant, and have all four bodies in `w.Bodies`; invalid, missing, removed, broken, self-referential, zero-ratio, or static-only sub-joints cleanly deactivate the `GearJoint`.
- Unexported `multiBodyJoint` (`jointBodiesList(*[4]*RigidBody) int`) and zero-allocation `collectJointBodies` / `visitJointBodies` / `unionJointBodies` replace two-body `jointPair` loops in `AddJoint`, `RemoveJoint`, `evaluateBreakableJoints`, `wakePartners`, `wakeDisturbed`, `wakeIslands`, `awakeJoints`, `updateSleep`, and `buildSolverIslands`. All awake dynamic bodies coupled by a `GearJoint` (and both sub-joints) are guaranteed to land in one sleep island and one parallel solver island.
- `GearJoint.jointBodyPair` returns the primary moving bodies of `Joint1` and `Joint2` so `CollideConnected: false` suppresses collisions between meshing gears/racks and `JointBreakEvent` reports the coupled pair.

### Backward-compatible snapshots, validation, and golden checksum preservation (`pkg/physics/snapshot.go`)

- `SnapshotVersion` bumps from `5` to `6`; `Restore` still accepts versions `1` through `5`.
- `RigidJointSnapshot` adds kinds `"motor"`, `"friction"`, `"gear"`, and `"pulley"`, drive fields on `"revolute"` and `"prismatic"`, and `Joint1Index`/`Joint2Index`/`DetachedJoint1`/`DetachedJoint2` for `"gear"`.
- `RigidWorld.Restore` restores joints in two passes so `GearJoint` resolves `Joint1` and `Joint2` regardless of slice order (and handles broken `GearJoint` break events). `validateRigidJointSnapshot` strictly rejects out-of-range sub-joint indices, self-referential or duplicate sub-joint indices, sub-joints of kinds other than `"revolute"`/`"prismatic"`, gear cycles, conflicting index + detached sub-joint pairs, zero or non-finite gear ratios, non-positive pulley ratios, negative drive stiffness/damping/max, and non-finite parameters or persisted solver state before mutating `RigidWorld`.
- `hashJointDrive` hashes drive fields only when any drive configuration or runtime field is non-zero, keeping all existing golden trajectory checksums bit-identical for worlds that do not enable drives.

## Alternatives considered

### Require static ground bodies on `GearJoint` sub-joints (Box2D style)

Box2D's `b2GearJoint` assumes `Joint1.A` and `Joint2.A` are static ground bodies and builds a 2-body Jacobian on `Joint1.B` and `Joint2.B`. Rejecting dynamic `A` bodies would prevent mounting geared mechanisms on a moving dynamic chassis or vehicle. Merging Jacobian terms across all up to four distinct bodies takes ~30 lines, degrades to the exact 2-body equations when `A` is static, and supports dynamic frames with exact momentum conservation.

### Always wrap `RevoluteJoint` drive error to `(-pi, pi]`

Always wrapping `angle - DriveTarget` to `(-pi, pi]` even when `EnableLimit` is active fails on bounded joints whose span exceeds `pi` (for example `[-2.5, 2.5]` rad): driving from `-2.0` to `+2.0` would wrap `-4.0` to `+2.283` and slam backward into the `-2.5` lower stop. Wrapping only when limits are inactive gives shortest-path behavior on free hinges while respecting bounded angular intervals.

### Scale `MotorJoint.CorrectionFactor` directly by substep `subH`

Using `CorrectionFactor * err / subH` makes the position bias `Substeps`× stiffer (4× stiffer at `DefaultSubsteps = 4`), narrowing the force-limited braking zone and causing excessive bang-bang oscillation under moderate `MaxForce`. Scaling by the full step duration `lastDt` keeps `CorrectionFactor` consistent with Box2D and independent of `RigidWorld.Substeps`.

## Consequences

### Benefits

- 2D games gain `MotorJoint`, `FrictionJoint`, `GearJoint`, `PulleyJoint`, and position spring-damper drives on `RevoluteJoint` and `PrismaticJoint` with full reaction readouts, break thresholds, `CollideConnected`, island waking/sleeping, and deterministic `Save`/`Restore`/`Checksum`.
- Multi-worker (`RigidWorld.Workers > 1`) worlds with `GearJoint` islands remain race-free and bit-identical to `Workers <= 1`.
- Existing golden trajectories (`TestGoldenTrajectory2D`, `TestGoldenTrajectorySoftWorld2D`) and snapshots (versions 1–5) stay fully compatible, and `TestNoFusedMultiplyAddOnArm64` verifies zero arm64 FMA contractions across all new solver code.

### Costs

- `RigidJointSnapshot` carries additional optional JSON fields (all `omitempty`) and `SnapshotVersion` advances to `6`, so older binaries refuse snapshots saved by builds writing version `6`.
- `RigidWorld.Step` performs an O(`len(w.Joints)`) stamp pass once per step to validate live `GearJoint` sub-joints in O(1) without allocating a map.

### Testing

- `pkg/physics/joints_drives_test.go` verifies `MotorJoint` offset tracking and caps, `FrictionJoint` top-down rest and sleeping, all four `GearJoint` combinations plus dynamic shared-chassis waking and invalid/removed/broken sub-joint handling, `PulleyJoint` counterweight balance across multiple ratios and degenerate zero-length anchors, `RevoluteJoint` and `PrismaticJoint` position drives (caps, limits, shortest-path vs limited travel, disabled zero-value parity), `Workers=1` vs `Workers=4` bit-identical checksums with `-race`, order-independent `GearJoint` snapshot round-trip, version 1–5 restore compatibility, and strict snapshot validation.
