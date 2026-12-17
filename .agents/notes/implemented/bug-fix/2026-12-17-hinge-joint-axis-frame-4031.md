# Agent Note: NewHingeJoint converts the axis into B's frame

Status: implemented

## Problem

`physics3d.NewHingeJoint` stored its one `localAxis` as both `LocalAxisA` and `LocalAxisB` and fixed the reference perpendiculars immediately (#4031). The axis is only right for B when A and B have the same rotation, so a hinge between differently oriented bodies (fracture shards, a door turned relative to its frame) pulled B's local axis onto A's world axis instead of hinging. Callers that build hinges from a world pivot and axis (`pkg/sceneformat/physics_joint3d.go`, Kiln) had to fill a `HingeJoint` literal so the reference initialised lazily, and `BuildRagdoll` in `pkg/physics3d/ragdoll.go` overwrote `LocalAxisB` and reset the unexported `refInitialized` after construction.

## Decision

`NewHingeJoint` keeps its signature and documents that `localAnchorA` and `localAxis` are in A's local space and `localAnchorB` in B's. It sets `LocalAxisB` to `conj(rotB) * rotA * localAxis` from the bodies' current rotations, with a nil body counting as the world frame, before `initReference` runs. When the two rotations are equal it keeps the axis bit-for-bit, so existing same-orientation hinges and their snapshots and checksums do not change. Callers that already work around the bug keep working: the ragdoll's override computes the same axis, and the scene loader only calls the constructor when both local axes already agree.

## Alternatives considered

- **Add `NewHingeJointWorld(a, b, worldPivot, worldAxis)`**: it is the clearest API for world-space tools, but it leaves the existing constructor silently wrong for any caller with rotated bodies, and adds a second public entry point. Fixing the existing constructor repairs every caller; a world-space convenience can still be added later if wanted.
- **Leave the constructor and only document the frame**: no behaviour change, but every caller would still need the struct-literal workaround that depends on unexported lazy initialisation.

## Consequences

- Hinges built with `NewHingeJoint` between differently oriented bodies now hinge around A's axis in world space; `TestHingeBetweenDifferentlyOrientedBodiesUsesOneWorldAxis` in `pkg/physics3d/dynamics_test.go` covers a frame turned 90 degrees about Z holding a motor-driven door while kicked about the locked axes.
- A caller that relied on the old behaviour (B's axis equal to A's local axis numerically, with different rotations) now gets a different, correct joint; that behaviour was the bug.
- `LocalAxisB` depends on the bodies' rotations at construction, so the joint must be built after the bodies are posed, as for the anchors and reference already.
