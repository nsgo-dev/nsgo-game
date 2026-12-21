# Agent Note: Active/powered ragdolls, partial-body simulation, hit impulses, and get-up pose recovery

Status: implemented

## Problem

`pkg/physics3d.Ragdoll` and `pkg/sceneformat`'s `ragdoll3d`/`ragdollBone3d` components previously supported only global `RagdollKinematic`, `RagdollDynamic`, and kinematic-teleport `RagdollBlended` modes (`nsgo-dev/nsgo-game#4378`), leaving four gaps:

1. No physically simulated active ragdoll: `RagdollBlended` teleports transforms with `lerpVec3`/`Slerp` instead of driving `HingeJoint` and `SwingTwistJoint` angular PD springs (added in [SwingTwist drives and soft limits](2026-12-21-physics3d-joints-drives-softlimits.md)) toward animated poses so gravity, collisions, and hits react physically and recover.
2. No partial-body simulation: a single global `Ragdoll.Mode` applied to every bone, preventing dynamic hit arms or active upper bodies over kinematically animated legs.
3. No hit-impulse, settled-pose, or get-up recovery APIs: callers lacked bone lookup by name, NaN/kinematic-safe impulse application, resting velocity detection (`IsSettled`), face-up vs face-down ground root alignment (`RecoveryRootPose`), and pop-free blending back into `anim3d.Pose`.
4. `sceneformat` `ragdoll3d`/`ragdollBone3d` lacked YAML authoring and JSON Schema definitions for angular drive profiles (`driveStiffness`, `driveDamping`, `driveMaxTorque`), per-bone `mode`, and partial-simulation `group`.

Any additions must keep `pkg/physics3d` NSGo-free and glTF-free (see [headless gameplay packages](../../implemented/architecture/2026-12-14-headless-gameplay-packages-nsgo-free.md)), arm64 FMA-free (see [arm64 FMA determinism](../../implemented/bug-fix/2026-12-20-physics3d-arm64-fma-4189.md)), and deterministic.

## Decision

### 1. Physically driven `RagdollActive` and root world-space PD springs (`pkg/physics3d/ragdoll.go`)

Add `RagdollActive` to `RagdollMode` and per-bone drive overrides (`DriveStiffness`, `DriveDamping`, `DriveMaxTorque`) plus `Group` to `SkeletonJoint`:

- `SyncFromPose` runs in two passes: pass 1 records all finite animated target positions and rotations so arbitrary parent index orderings always see fresh parent and child frames; pass 2 updates each bone according to its effective mode.
- For child bones in `RagdollActive`, `updateBoneJointDrive` computes the exact parent-relative target orientation `qRel = animRot[parent]^-1 * animRot[child]`:
  - `SwingTwistJoint` receives `DriveTargetRot = qRel * qBasisB * qBasisA^-1` (canonicalized to `W >= 0`), matching `qTargetFB = rotA * DriveTargetRot * qBasisA` regardless of initial bind-pose relative rotation.
  - `HingeJoint` projects `qRel * refPerpB` perpendicular to `LocalAxisA` and resolves `DriveTargetAngle` via `resolveHingeTargetAngle` to pick the nearest equivalent angle inside `[MinAngle, MaxAngle]`, or the limit stop with smaller circular distance `|wrapPi(rawTarget - limit)|` when the target lies outside limits.
- For root bones (`Parent < 0`) in `RagdollActive`, a private world-space `*SixDOFJoint` (`BodyA = nil, BodyB = rootBody`, tagged with `ragdollRootDrive: true` and persisted in `JointSnapshot.RagdollRootDrive`) drives linear position and 3D orientation with mass-scaled defaults (`DefaultRagdollRootLinearStiffnessPerKg` / `DampingPerKg`, `DefaultRagdollRootAngularStiffnessPerKg` / `DampingPerKg`). The root drive stays out of `Ragdoll.Joints` (preserving `len(Ragdoll.Joints) == len(Skeleton)-1`), is added to `World` only while a root bone is `RagdollActive` with non-zero root drive parameters, adopts or cleans up restored ragdoll root drives cleanly across `World.Save()`/`World.Restore()` without touching user-created `SixDOFJoint`s, and is removed immediately on leaving `RagdollActive`, zeroing root drive parameters, or calling `Destroy()`.
- Switching any bone to `RagdollDynamic`, `RagdollKinematic`, or `RagdollBlended` zeroes `DriveStiffness`, `DriveDamping`, and `DriveMaxTorque` on its joint and removes any active root drive. Invalid `RagdollMode` values are rejected without mutating state.

### 2. Partial-body modes, bone lookup, hit impulses, and get-up recovery (`pkg/physics3d/ragdoll.go`)

- Track per-bone `boneModes`, `boneJoints`, `children`, and `nameToIndex` on `Ragdoll`, exposing `BoneMode`, `SetBoneMode`, `SetSubtreeMode` (deterministic BFS with cycle guard), and `SetGroupMode`. Moving a `RagdollKinematic` parent in `SyncFromPose` wakes direct dynamic children so attached limbs never freeze asleep mid-air.
- Add `BoneIndex`, `BodyByName`, `ApplyBoneImpulse`, and `ApplyBoneImpulseByName`, rejecting out-of-range indices, missing names, static/kinematic bodies, and non-finite inputs without mutating velocities, and waking the connected island via `World.wakeIslandsOf`.
- Add `IsSettled(linThresh, angThresh)` returning `true` only when at least one dynamic bone exists and every dynamic bone is sleeping or within velocity thresholds (rejecting negative/non-finite thresholds and non-finite body position, rotation, or velocity).
- Add `RecoveryRootPose(RagdollRecoveryOptions)` returning `RagdollRecoveryPose`: classifies `RagdollFacingUp` vs `RagdollFacingDown` from `FacingBone`'s `LocalForward` dot `WorldUp`, preserves chest facing yaw when the spine is nearly upright (`spineDir.Dot(worldUp) > 0.85 * |spineDir|`) so small leans do not spin yaw, uses `±spineHoriz` when lying down, and resolves ground height from `GroundHeight` or `World.RaycastFirstLayerFilter` (passing `LayerAll` when `GroundMask == 0` and filtering out triggers, compound trigger children, and all ragdoll bodies).
- Add `WriteLocalPose`, `BlendIntoPose`, and `BlendIntoLocalPose` returning `[]math3d.Transform` (using FMA-free `physics3d` `lerpVec3` and `Quat.Slerp` with plain struct conversion and non-finite input sanitization so no `math3d` arithmetic inlines arm64 FMA into `physics3d`), matching `anim3d.Pose.Joints` directly without importing `pkg/anim3d`.

### 3. `sceneformat` authoring and published JSON Schema (`pkg/sceneformat/`, `tools/gameschema/`)

- Extend `Ragdoll3DComponent` with `mode` (`"kinematic"`, `"dynamic"`, `"blended"`, `"active"`) and `driveStiffness`/`driveDamping`/`driveMaxTorque` (`>= 0`, finite).
- Extend `RagdollBone3DComponent` with `mode` (`"inherit"`, `"kinematic"`, `"dynamic"`, `"blended"`, `"active"`), `group` (validated against `ValidGroupName` in both `resolvePhysicsComponent` and `CheckRagdoll3DNodes` with exact file/line/column), and per-bone `driveStiffness`/`driveDamping`/`driveMaxTorque` overrides (`0` inherits `ragdoll3d`). Both `mode` and `group` are per-bone rather than inherited from parent bones so a kinematic root with active children authors cleanly.
- Extend `RagdollSkeleton` / `RagdollBoneInfo` with resolved mode, group, and drive fields (keeping non-overridden `SkeletonJoint.Drive*` at `0` so runtime edits to `Ragdoll.Drive*` propagate to inherited bones) and add `RagdollSkeleton.Spawn(world)` applying per-bone modes directly without transient root joint add/remove churn.
- Register `Ragdoll3DComponent` and `RagdollBone3DComponent` in `tools/gameschema/main.go` and regenerate `docs/public/schemas/scene.v{1..4}.json` and `pkg/jsonschema/schemadocs/docs.json`.

## Alternatives considered

### Importing `pkg/anim3d` directly from `pkg/physics3d` for `BlendIntoPose`

Strongest argument: `BlendIntoPose` could accept and return `anim3d.Pose` directly without callers wrapping `Joints`.

Rejected because `pkg/anim3d` imports `pkg/gltf` and `pkg/scene3d`, which violates both `TestPhysics3DDoesNotDependOnGLTF` and `TestHeadlessPackagesDoNotDependOnNSGo` in `internal/repocheck/headless_deps_test.go`. Returning `[]math3d.Transform` from `WriteLocalPose` and `BlendIntoLocalPose` plugs straight into `anim3d.Pose{Joints: ...}` and `anim3d.BlendPoses` while keeping `pkg/physics3d` strictly headless and glTF-free.

### Making the root bone kinematic in `RagdollActive` mode

Strongest argument: eliminates the internal root `SixDOFJoint` and guarantees zero root sag under gravity.

Rejected because a rigidly kinematic pelvis ignores `ApplyBoneImpulse` hits to the root and cannot recoil or stumble physically. Using a mass-scaled `SixDOFJoint` PD spring by default keeps the root dynamic and impact-responsive, while callers who want a rigid pin or free-falling active ragdoll can still choose `SetBoneMode(0, RagdollKinematic)` or zero `RootLinearStiffness`/`RootAngularStiffness`.

### Inheriting `ragdollBone3d.mode` and `group` down the scene hierarchy

Strongest argument: authors could tag one parent bone to set a mode or group for an entire limb subtree in YAML.

Rejected because placing `mode: kinematic` on the root (`hips`) for a kinematic-root active ragdoll would silently override every child bone to kinematic, and tagging `spine` with `group: torso` would misclassify attached arms and head. Per-bone semantics match `radius`/`length`/`mass` in `ragdollBone3d`, while runtime subtree changes are served directly by `Ragdoll.SetSubtreeMode`.

## Consequences

- **Benefits**: Full physically simulated active ragdolls, partial-body ragdoll subtrees/groups, safe hit-impulse helpers, deterministic face-up/face-down get-up recovery with zero-pop `anim3d.Pose` crossfade, and strict YAML + JSON Schema authoring in `*.scene.yaml`, all arm64 FMA-free and headless-safe.
- **Costs**: Active ragdolls with non-zero root drive add one internal `SixDOFJoint` per active root bone to `World.Joints()` while active (removed automatically on mode switch or `Destroy()`). Callers converting between `Ragdoll` and `anim3d.Pose` pass `pose.Joints` (`[]math3d.Transform`) rather than `anim3d.Pose` directly.

## Verification

- `pkg/physics3d/ragdoll_active_test.go`: tests `RagdollActive` tracking over `HingeJoint` + `SwingTwistJoint`, hit impulse recoil and recovery, drive disabling on mode switch, unpinned active root, `Destroy()` cleanup, partial-body `SetSubtreeMode` and `SetGroupMode`, `BoneIndex`/`BodyByName`/`ApplyBoneImpulse` guards and island waking, `IsSettled`, `RecoveryRootPose` face-up/face-down and raycast floor filtering, pop-free `anim3d.Pose` FK crossfade, and bit-identical checksum determinism.
- `pkg/sceneformat/ragdoll_test.go`: tests strict validation (invalid modes, negative/NaN/Inf drives, invalid group names with file/line/col), deterministic YAML round-trip, JSON Schema validation, `BuildRagdollSkeleton`, and `RagdollSkeleton.Spawn`.
- Verified with `go tool nsgo check`, `go tool nsgo test ./pkg/physics3d/... ./pkg/sceneformat/... -- -race`, `TestNoFusedMultiplyAddOnArm64` in `pkg/physics3d` and `internal/detmath`, `go run ./tools/gameschema -check`, `staticcheck`, `internal/repocheck`, `go run ./tools/changelog check`, and all three `.agents/skills/write-notes-like-deepseek/scripts/verify-*.ts` scripts.
