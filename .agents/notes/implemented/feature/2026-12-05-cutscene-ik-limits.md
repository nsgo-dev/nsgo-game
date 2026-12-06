# Agent Note: Cutscene IK joint limits

Status: implemented

## Problem

A cutscene `ik` track (`pkg/cutscene/timeline_ik.go`) solves a two-bone chain analytically and writes whatever rotations the solve gives to `upper` and `lower`. A goal on the wrong side of the pole, or a pole behind the knee, bends a knee backwards or swings a hip past what the rig allows, and a cutscene file has no way to say what range a joint may take. `anim3d.ChainIK` already clamps its joints (`JointLimit`, `clampJointLimit`), and issue #3260 asks for joint limits on `ik` tracks enforced by the solver through a shared clamp.

## Decision

`cutscene.Track.Limits` is an optional list of `IKLimit` entries on two-bone `ik` tracks, at most one per joint, each naming `upper` or `lower`. An entry with `axis` is a hinge: the rotation about that local axis is clamped to `[min, max]` degrees with `-180 <= min <= max <= 180` (`min` defaults to -180) and any rotation off the axis is removed. An entry without `axis` is a swing cone: the joint's total rotation is clamped to `max` degrees with `0 < max <= 180`, and `min` is refused. Hinge ranges may be entirely non-positive (`min: -150, max: 0`), because which sign a joint bends to depends on the rig's axis, not on the format.

`Parse` and `NewTimelinePlayer` check every rule above, refuse degenerate near-zero axes (`lenSq <= 1e-12`) so parsing agrees with `anim3d.ClampJointLimit`, refuse `limits` on any other track kind (and on chain-form `ik` tracks), and report each refusal at `tracks[i].limits[k].<field>` (or `axis[n]` for a non-finite component). `game check` (`pkg/tooling/assetcheck/cutscene.go`) reports the same refusals with file and line.

`anim3d.ClampJointLimit` is exported and shares `resolveJointLimit` / `clampJointLimit` with `ChainIK`, which calls `ClampJointLimit` directly in both `applyFABRIK` and `applyCCD` without heap allocations.

In `pkg/cutscene/timeline_ik.go`, tracks without `limits` run the analytic `SolveTwoBoneIK` path unchanged so poses remain bit-identical. When a track has `limits`, `solveIK` clamps the analytic result relative to each joint's local rotation at `NewTimelinePlayer` and runs deterministic constrained CCD refinement (`refineIKWithLimits`, fixed 32-sweep cap, world tolerance `1e-4` divided by `maxAxisScale(parent)`):
- Each hinge joint step projects the bone-to-end and bone-to-goal vectors onto the plane perpendicular to the hinge axis in the joint's rest frame and clamps through `anim3d.ClampJointLimit`; unlimited or cone joints use shortest-arc aiming followed by `anim3d.ClampJointLimit`.
- The solver starts from the clamped analytic pose so the clip's `pole` still chooses the bend side whenever reachable on that side. If that pass cannot reach `goal` within tolerance (for example when `pole` lies on the forbidden side of a knee hinge and clamping straightens the leg into a collinear lock), it also tries the reflected pole across the `upper -> goal` line and, for a hinged `lower`, deterministic interior hinge seeds, keeping the closest valid pose found (never worse than the clamped analytic pose).
- `easeIn`/`easeOut` slerp is applied after the constrained solve. Because each frame resets `upper` and `lower` to their construction rotations and the refinement is pure and deterministic, `Seek(t)` equals stepped `Update` and `Reset` restores the joints.

`tooling/refs` lists each `limits[].joint` in `Project.CutsceneObjects` as `FieldCutsceneIKLimit`, so `game mv` and `game index` see the IDs like `upper`, `lower` and `end`.

## Alternatives considered

- **Copy the clamp into `pkg/cutscene`.** It avoids exporting a clamp from `anim3d`. Rejected because the two IK paths would drift apart on edge cases such as the shortest-arc choice in `clampAngleOnCircle` and reversed/non-finite bounds.
- **Clamp after `SolveTwoBoneIK` without CCD refinement.** It is simpler and faster. Rejected because clamping a knee to `[0, 150]` when the pole is behind the leg leaves the leg straight and short of a reachable goal, and clamping a hip cone leaves the knee unadjusted.
- **Naive CCD from the clamped analytic pose alone (without reflected-pole or hinge-interior seeds).** Rejected because clamping a backward knee bend to `min: 0` straightens the leg and makes `hip -> knee -> ankle` collinear with an in-reach goal after one `hip` step, stalling naive CCD permanently; a sideways pole perpendicular to the hinge plane causes the same lock even after reflecting the pole.
- **Require `max > 0` for every limit.** It keeps one range rule for both modes. Rejected because a hinge that bends towards its axis's negative side (a knee about +X that bends to -X) needs `max <= 0`.

## Consequences

- Authors can stop a cutscene from hyperextending a knee or over-swinging a hip with the same semantics as `anim3d.ChainIK`, reachable goals within the limits land within `1e-3`, unreachable goals land strictly closer than clamping alone, bone lengths never change, and `Seek(t)` remains deterministic.
- Tracks without `limits` pay zero extra cost and keep bit-identical poses.
- `anim3d.ClampJointLimit` is public API taking radians while the cutscene YAML format takes degrees (`applyIKLimit` converts); `ChainIK` and cutscene `ik` tracks share the exact same clamp path.
- Golden software-GPU renders (`TestTimelineIKLimitGolden`, `ik_limit_unlimited.png` and `ik_limit_hinge.png`) visually verify that the repro knee bends backwards without the limit and forwards with it.
