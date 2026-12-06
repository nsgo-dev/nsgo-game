# Agent Note: Cutscene stretch track

Status: implemented

## Problem

3D timeline cutscenes could move, rotate, scale or solve fixed-length chains (`move3d`, `animation`, `aim`, `ik`, `splineik`), but had no declarative way to make one scene object span from its origin to a moving target while preserving volume—such as a piston rod, hydraulic arm, cable, spring, or squash-and-stretch limb (#3256). Hand-keying per-frame rotations and scales drifts whenever either end's motion changes, and a game-registered custom track cannot be shared across headless tools or validated by `game check`.

## Decision

Add a built-in 3D-only timeline track kind `stretch` (`TrackStretch`) modeled on Blender's Stretch To constraint:

- Format (`pkg/cutscene/format.go`, `website/public/schemas/cutscene.v2.json`): track fields `object` (required scene object ID), optional `axis` (`x`, `y` default, `z`, `-x`, `-y`, `-z`), optional `volume` (`xz` default, `x`, `z`, `none`), and optional positive finite `restLength`; clip fields `target` or `targetPos` (exactly one required), optional finite `bulge` (default 1), and `easeIn`/`easeOut`/`easing` (`hold` refused). Cross-track validation in `checkTimeline` refuses any `stretch` track whose `object` is also `upper` or `lower` of an `ik` track in the same cutscene (in either track order) because `ik` requires uniform scale on `upper`.
- Runtime (`pkg/cutscene/timeline_stretch.go`, `pkg/cutscene/timeline3d.go`, `pkg/cutscene/timeline.go`): at `NewTimelinePlayer`, `initStretchTrack` validates `object` and clip targets (refusing missing objects, self or descendants, 2D scenes and pre-v4 scenes) and captures `restLength` in `object`'s parent space against the first clip's goal when omitted. At the start of each frame, `restoreStretchTracks` restores `object`'s local rotation and scale to construction values so `Seek(t)` in any order matches stepping forward. `evalStretch` runs in file order after actor, animation, activation and `aim` tracks and before `ik`, `splineik` and camera tracks, so cameras and `ik` chains targeting a child of the stretched object see the stretched pose in the same frame.
- Parent-space solve: `solveStretch` maps the goal into `object`'s parent space via `parentWorldMatrix3D(object).Inverse()`, applies the shortest-arc swing (`shortestArc`) from the current rotated local axis to the goal direction (preserving twist about the axis), sets stretch-axis scale to `restScale[axis] * (d / restLength)`, scales perpendicular axes according to `volume` and `bulge` (`(1/ratio)^(bulge/2)` on both for `xz`, `(1/ratio)^bulge` on one perpendicular axis for `x` or `z`, untouched for `none`), blends rotation (slerp) and scale (lerp) by clip weight over what earlier tracks left, and writes to both `scene3d.Node` and `sceneformat.ObjectDoc`. Zero distance or zero `restLength` leaves the object unchanged.
- Tooling (`pkg/tooling/assetcheck/cutscene.go`, `pkg/tooling/refs/scan.go`): `game check` checks scene version/3D kind, `object`, clip targets, and self/descendant cycles; `refs.Scan` records `object` under `FieldCutsceneStretchObject`.

## Alternatives considered

- Solving in world space and decomposing back to local transform: rejected because a parent with non-identity rotation and non-uniform scale introduces shear that `math3d.Transform` drops, causing the drawn far end to miss the goal. Solving in parent space via the inverse parent world matrix matches `solveIK` in [cutscene ik track](2026-12-04-cutscene-ik-track.md) and guarantees exact drawn-end placement.
- Capturing default `restLength` lazily on the first frame the track evaluates: rejected because seeking directly to a later timestamp would capture the stretched distance instead of the rest distance, breaking `Seek` order independence. Capturing once at `NewTimelinePlayer` guarantees deterministic seeking.
- Treating `volume: x` / `volume: z` literally as local X / local Z even when `axis` is `x` or `z`: rejected because it would either overwrite the stretch axis or become a no-op; mapping `x` and `z` to the first and second perpendicular axes (matching X and Z literally whenever they are perpendicular to `axis`) preserves volume for all six axes.

## Consequences

- Agents and authors can declare volume-preserving stretch rigs in text cutscenes with full schema, `game check`, `refs`, `Seek`, `Reset`, and headless render support.
- At every frame start, the stretched object's local rotation and scale reset to their `NewTimelinePlayer` values before earlier tracks run (matching `ik` and `splineik` semantics), so game-mutated rotations or scales on the stretched object do not persist across frames during playback.
- Blender's "Plane" (keep X/Z) twist mode, Maintain Volume scale factor, Limit Distance, and glTF skeleton bone stretching via `anim3d` remain out of scope per #3256.
- Verified with unit tests, refusal table tests, scene-doc-only tests, camera/IK same-frame tests, `assetcheck` and `refs` tests, schema check, and software-GPU golden renders of the piston repro at 0s, 1s, and 2s (`pkg/cutscene/timeline_stretch_test.go`, `pkg/cutscene/testdata/golden/stretch_{0s,1s,2s}.png`). This extends [the 3D timeline note](2026-12-02-cutscenes-3d-timeline.md).
