# Agent Note: Mechanical and path 3D joints, SwingTwist angular drives, and soft/bouncy joint limits

Status: implemented

## Problem

`pkg/physics3d` previously shipped seven core 3D joint types (`DistanceJoint`, `BallJoint`, `HingeJoint`, `SliderJoint`, `FixedJoint`, `SwingTwistJoint`, `SixDOFJoint`), leaving three gaps tracked in `nsgo-dev/nsgo-game#4377`:

1. No mechanical coupling or curve-guided constraints (`GearJoint`, `RackAndPinionJoint`, `PulleyJoint`, `PathJoint`) for drivetrains, cranes, counterweights, and curved rails.
2. `SwingTwistJoint` lacked angular velocity motors and target-orientation PD spring drives, blocking powered/active ragdolls and motorized ball-and-socket joints.
3. All limited 3D joints enforced hard zero-restitution clamping only, with no `LimitRestitution` bounce or implicit soft spring limits (`LimitStiffness`, `LimitDamping`).

Any additions must keep `pkg/physics3d` FMA-free on arm64 (see [arm64 FMA determinism](../../implemented/bug-fix/2026-12-20-physics3d-arm64-fma-4189.md)), preserve bit-identical trajectories and `World.Checksum()` when new optional fields remain zero, and round-trip deterministically through `World.Save`/`Restore` JSON snapshots and `sceneformat` YAML.

## Decision

### 1. Mechanical and path joints (`pkg/physics3d/joints_mech.go`)

Add four validated `Joint3D` implementations with reaction force/torque readouts, `BreakForce`/`BreakTorque`, `CollideConnected`, and defensive runtime checks:

- `GearJoint` (`NewGearJoint`): couples `omegaA.a1 + Ratio * omegaB.a2 = 0` and tracks unwrapped per-body shaft angles (`AngleA`, `AngleB`) with positional phase correction (`angleA + Ratio*angleB = 0`) so gears never slip out of phase across arbitrary revolutions.
- `RackAndPinionJoint` (`NewRackAndPinionJoint`): couples pinion angular velocity to rack linear velocity (`vB.s - Ratio * omegaA.a = 0`, where `Ratio` is meters per radian) with zero linear impulse on the pinion and zero angular impulse on the rack so it composes cleanly with `HingeJoint` and `SliderJoint` as well as standalone tests.
- `PulleyJoint` (`NewPulleyJoint`): constrains weighted cable length `lengthA + Ratio * lengthB` over two fixed world sheaves (`WorldAnchorA`, `WorldAnchorB`) within `[MinLength, MaxLength]` (`Ratio > 0`), applying independent rope-line impulses to each body with optional soft/bouncy limits.
- `PathJoint` (`NewPathJoint`, `NewPathJointFromCurve`): stores a serializable polyline (`Points []Vec3`, `Closed bool`) in `BodyA`'s local space (or world space when `BodyA == nil`), computes an FMA-free double-reflection Rotation-Minimizing Frame (RMF) with closed-loop holonomy twist correction, blends adjacent segment tangents near sharp interior vertices so riders glide across 90-degree corners, supports `PathRotationFree`, `PathRotationTangent`, and `PathRotationFull` (with curvature angular velocity feedforward in `SolveVelocity`), tangential motor, position spring drive, and soft/bouncy arc-length limits. `NewPathJointFromCurve` uniformly samples any `math3d.Curve3D` (including `*math3d.CurvePath3D`) into `Points`.

### 2. `SwingTwistJoint` angular motors and target-orientation PD drives (`pkg/physics3d/joints_6dof.go`)

Add `MotorTargetVel Vec3`, `MotorMaxTorque float32`, `DriveTargetRot Quat`, `DriveStiffness`, `DriveDamping`, and `DriveMaxTorque` to `SwingTwistJoint`:

- `DriveTargetRot` and `MotorTargetVel` are expressed in `BodyA`'s local space (world space when `BodyA == nil`), matching intuitive axis-angle authoring regardless of internal swing-plane basis signs.
- `Prepare` computes `qToTarget = qTargetFB * qFB^-1` and canonicalizes to `qToTarget.W >= 0` before extracting the shortest-arc rotation vector, eliminating antipodal sign flips across the full orientation space.
- `SolveVelocity` solves both motor and PD spring drive as coupled 3x3 symmetric `SymMat3` linear systems (handling anisotropic inertia tensors without axis bias) with isotropic 3D sphere clamping to `MotorMaxTorque * dt` / `DriveMaxTorque * dt`, strictly before swing cone and twist limits so limits always override drives.

### 3. Shared soft and bouncy joint limits (`pkg/physics3d/joints.go`, `joints_6dof.go`, `joints_mech.go`)

Add `LimitRestitution` (`[0, 1]`), `LimitStiffness` (`>= 0`), and `LimitDamping` (`>= 0`) to `BallJoint`, `HingeJoint`, `SliderJoint`, `SwingTwistJoint`, `SixDOFJoint`'s `AxisConfig`, `PulleyJoint`, and `PathJoint`:

- Shared helpers `prepareLimitDynamics` and `solveLimitDelta` compute implicit Euler ERP/CFM spring-damper rows when `LimitStiffness > 0` (skipping hard positional limit clamps in `SolvePosition` so soft limits deform smoothly) and velocity-rebound bias when `LimitStiffness <= 0 && LimitRestitution > 0` above `limitRestitutionThreshold = 0.2`.
- When all three fields are zero, `solveLimitDelta` evaluates `-vRel / invEffMass` directly so existing trajectories stay bit-identical.

### 4. Snapshot versioning, checksum stability, and `sceneformat` YAML (`pkg/physics3d/snapshot.go`, `pkg/sceneformat/`)

- Bump `SnapshotVersion` from 5 to 6 while keeping `oldestSnapshotVersion = 1` for backwards-compatible restores.
- Hash new optional fields on existing joint kinds (`ball`, `hinge`, `slider`, `swingtwist`, `sixdof`) only inside tagged conditional blocks when non-zero, preserving the exact cross-architecture golden `World.Checksum()` (`0xfd66c9bdbaf17294`) for existing scenes while ensuring any non-zero new field affects `Checksum()`.
- Add `FieldVec3List` (`[][3]float64`, compact deterministic YAML flow encoding `[[x, y, z], ...]`) to `pkg/sceneformat`, extend `Joint3DComponent` and `JointAxisDoc` with the new kinds (`gear`, `rackAndPinion`, `pulley`, `path`), `swingTwist` drive/motor fields, and soft/bouncy limit fields, refuse a new field on a kind that ignores it in `resolveJoint3DComponent` only when it holds a non-default value (the editor's Add Component writes every field's default and the inspector cannot delete keys; fields older than this change stay ignored on other kinds so existing scenes still load), treat a zero `axisB`, `anchorB`, or `maxLength` as unset, and regenerate `docs/public/schemas/scene.v{1,2}.json`.

## Alternatives considered

### Storing `math3d.Curve3D` directly on `PathJoint`

Strongest argument: evaluates analytical curves directly without polyline discretization error.

Rejected because `math3d.Curve3D` is an open Go interface that cannot be losslessly serialized into plain-text JSON `WorldSnapshot` or authored in `*.scene.yaml` without a closed polymorphic curve schema, and calling arbitrary `math3d` evaluators inside `World.Step` would pull non-FMA-checked math into the stepped physics path. Storing sampled `Points []Vec3` with `NewPathJointFromCurve` supports every `math3d.Curve3D` (including `CurvePath3D`) at construction time while keeping `World.Step` FMA-free and snapshots plain-text JSON.

### Coupling `GearJoint` and `RackAndPinionJoint` via pointers to `HingeJoint` / `SliderJoint`

Strongest argument: reuses the existing hinge/slider unwrapped angle and translation directly.

Rejected because joint-to-joint pointers complicate `World.Restore` in-place pointer reuse, `RemoveJoint` / breakable joint lifecycles, and `sceneformat` data-layer activation order. Tracking each body's axis directly on `GearJoint` and `RackAndPinionJoint` keeps every `Joint3D` self-contained across snapshots, breaking, and YAML authoring while still composing seamlessly with co-located `HingeJoint` and `SliderJoint` constraints.

### Expressing `SwingTwistJoint.DriveTargetRot` in the internal `(Twist, Plane1, Plane2)` basis

Strongest argument: directly matches `qRel = qFA^-1 * qFB` inside `decompose()`.

Rejected because `NewSwingTwistJoint` auto-completes `PlaneAxisA` via `orthonormalBasis(tA)` with arbitrary sign conventions, so an X-axis rotation target would unexpectedly map to twist around `+Y` when `TwistAxisA = +Y`. Expressing `DriveTargetRot` and `MotorTargetVel` in `BodyA`'s local space aligns directly with body rotations and `sceneformat` Euler authoring.

## Consequences

- **Benefits**: Full mechanical joint suite (`GearJoint`, `RackAndPinionJoint`, `PulleyJoint`, `PathJoint`), active-ragdoll-ready `SwingTwistJoint` 3D motors and antipodal-safe PD drives, and unified soft/bouncy limits across all limited 3D joints, all bit-identical across amd64/arm64, JSON snapshot/restore safe, and schema-validated in `*.scene.yaml`.
- **Costs**: `PathJoint` discretizes curved `math3d.Curve3D` inputs into polyline segments (caller controls resolution via `samples`, default 64). Adding `FieldVec3List` extends `sceneformat.FieldKind`; `pkg/editor` falls back safely to its default string widget until a dedicated 3D waypoint editor widget is wired in a follow-up.

## Verification

- `pkg/physics3d/joints_mech_test.go`: tests kinematic ratios, phase tracking, mechanical advantage, reaction force/torque, break thresholds, and validation for `GearJoint`, `RackAndPinionJoint`, `PulleyJoint`, and `PathJoint` (including `math3d.CurvePath3D` closed loops and sharp 90-degree corners), `SwingTwistJoint` orientation drives (including antipodal invariance, `DriveMaxTorque`, and limit override) and velocity motors, soft and bouncy limits across all limited 3D joints, and JSON `Save`/`Restore`/`Checksum` determinism.
- `pkg/sceneformat/physics_joint3d_test.go`: tests all new `joint3d` YAML kinds, `swingTwist` drives, `sixDof` per-axis soft/bouncy limits, lossless YAML round-trip, and strict rejection of invalid and kind-incompatible fields.
- Verified with `go tool nsgo test ./pkg/physics3d/... ./pkg/sceneformat/... -- -race`, `TestNoFusedMultiplyAddOnArm64`, `TestGoldenTrajectory3D`, `go tool nsgo test ./internal/detmath -- -run TestNoFusedMultiplyAddOnArm64`, `go run ./tools/gameschema -check`, `staticcheck`, `internal/repocheck`, `go run ./tools/changelog check`, and all three `.agents/skills/write-notes-like-deepseek/scripts/verify-*.ts` scripts.
