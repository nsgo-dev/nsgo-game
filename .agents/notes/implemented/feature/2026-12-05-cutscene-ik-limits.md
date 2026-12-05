# Agent Note: Cutscene IK joint limits

Status: implemented

## Problem

A cutscene `ik` track (`pkg/cutscene/timeline_ik.go`) solves a two-bone chain analytically and writes whatever rotations the solve gives to `upper` and `lower`. A goal on the wrong side of the pole, or a pole behind the knee, bends a knee backwards or swings a hip past what the rig allows, and a cutscene file has no way to say what range a joint may take. `anim3d.ChainIK` already clamps its joints (`JointLimit`, the private `clampJointLimit`), but nothing outside that package can call it. Issue #3260 asks for joint limits on `ik` tracks.

## Decision

`cutscene.Track.Limits` is an optional list of `IKLimit` entries on `ik` tracks, at most one per joint, each naming `upper` or `lower`. An entry with `axis` is a hinge: the rotation about that local axis is clamped to `[min, max]` degrees with `-180 <= min <= max <= 180` (`min` defaults to -180) and any rotation off the axis is removed. An entry without `axis` is a swing cone: the joint's total rotation is clamped to `max` degrees with `0 < max <= 180`, and `min` is refused. Hinge ranges may be entirely non-positive (`min: -150, max: 0`), because which sign a joint bends to depends on the rig's axis, not on the format.

`Parse` checks every rule above, refuses `limits` on any other track kind, and reports each refusal at `tracks[i].limits[k].<field>` (or `axis[n]` for a non-finite component).

`solveIK` clamps the solved local rotations of `upper` and `lower`, measured from each joint's local rotation at `NewTimelinePlayer` (the same rest pose the player resets the joints to every frame), and then blends the clamped rotations with `easeIn`/`easeOut`. The clamp is `anim3d.ClampJointLimit`, an exported wrapper over the private `clampJointLimit` that `ChainIK` uses, so hinge and cone semantics are one implementation. Because each frame still starts from the reset pose and the clamp is a pure function of the solve, `Seek(t)` and stepping to `t` give the same pose.

`tooling/refs` lists each `limits[].joint` in `Project.CutsceneObjects` as `FieldCutsceneIKLimit`, so `game mv` and `game index` see the IDs like `upper`, `lower` and `end`.

## Alternatives considered

- **Copy the clamp into `pkg/cutscene`.** It avoids a new exported function in `anim3d`. Rejected because the two IK paths would then drift apart on edge cases such as the shortest-arc choice in `clampAngleOnCircle`.
- **Re-solve after clamping (CCD refinement over the limited joints).** It would bring `end` closer to a reachable goal that the clamp pulled it away from, which #3260 lists in its acceptance criteria. Deferred: this change ships the clamp alone, and the docs say that a limited chain can leave `end` short of a goal within reach.
- **Require `max > 0` for every limit.** It keeps one range rule for both modes. Rejected because a hinge that bends towards its axis's negative side (a knee about +X that bends to -X) needs `max <= 0`.

## Consequences

- An author can stop a cutscene from hyperextending a knee or over-swinging a hip, with the same semantics as `anim3d.ChainIK`, and the pose stays deterministic under `Seek`.
- With limits, `end` no longer lands on every goal within reach; the analytic solve is clamped and not refined. The remaining #3260 items are CCD refinement after the clamp, a golden render of the issue's repro rig, and calling the exported `anim3d.ClampJointLimit` from `ChainIK` itself (it already shares the private implementation).
- `anim3d.ClampJointLimit` is new public API that takes radians, while the cutscene format takes degrees; `applyIKLimit` converts.
