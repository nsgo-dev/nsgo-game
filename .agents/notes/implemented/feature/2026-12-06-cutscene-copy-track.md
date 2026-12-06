# Agent Note: Evaluate 3D copy cutscene tracks in TimelinePlayer and game check

Status: implemented

## Problem

PR #3403 reserved and strictly validated the built-in 3D `copy` timeline track format (`cutscene.TrackCopy`), but `TimelinePlayer` and `game check` still refused every `copy` track until evaluation landed (#3247). Without runtime evaluation, a 3D cutscene could not make one scene object follow another object's live world location, rotation or scale with per-axis masks and blended influence without duplicating motion curves by hand.

## Decision

`TimelinePlayer` now evaluates `copy` tracks in `pkg/cutscene/timeline_copy.go`, and `pkg/tooling/assetcheck/cutscene.go` validates them against their v4+ 3D scene:

- `copy` and `aim` tracks share one file-ordered pass (`evalConstraints` via `constraintOrder`) in `applyPose3D`, running after actor, animation, activation and `parent` tracks and before `ik`, `splineik` and camera tracks. Chained `copy` tracks and interleaved `copy`/`aim` tracks resolve in file order, a `copy` track sees objects carried by a `parent` track, and `ik`, `splineik` and camera tracks see constrained transforms in the same frame. `worldPos3DAt` reads the live world matrix when `at == posedAt` and evaluates constraints inside `worldPos3DAtTime` when a camera `move` clip queries another timestamp for a copied object.
- At the start of every frame in `applyPose`, `restoreCopyTracks` resets only the channels (`Pos`, `Rot`, `Scale`) that each `copy` track writes on its constrained object back to their `NewTimelinePlayer` snapshots. This keeps `Seek(t)` identical to stepped playback, leaves untouched channels alone, and lets `Reset` restore the scene-file transform.
- `solveCopy` reads world matrices via `worldMatrix3D` and writes back into parent space through `parentWorldMatrix3D(id).Inverse()`: location maps directly through `parentInv.TransformPoint`, and rotation/scale decompose `srcWorld`, `ownWorld` and `parentInv.Mul(wantMat)` via `Mat4.Decompose()`. Frames with unrepresentable shear or singular scale skip rotation and scale writes rather than corrupting the pose.
- `rotation: xyz` copies the full world rotation as a quaternion (`mix: add` composes `srcRot * curRot`). A partial rotation mask decomposes world rotations into the scene's fixed-axis `rotX`/`rotY`/`rotZ` Euler convention (`Rz * Ry * Rx`) via `sceneEulerXYZ`, selecting the smaller squared-norm branch between `(x, y, z)` and `(x+pi, pi-y, z+pi) mod 2pi` so yaw rotations past ±90 degrees stay continuous through 180 degrees.
- `mix: add` adds world location (plus `offset` on listed axes) and partial Euler rotation angles, composes full `xyz` rotation, and multiplies scale per listed axis (treating `1` as the identity, matching additive `animation` clips and Blender's Copy Scale Offset). Effective weight is `influence * clipBlendWeight`, lerping local position/scale and slerping local rotation.
- `tools/gameschema/main.go` adds the distinct-`xyz` regex pattern to `Clip.location`, `Clip.rotation` and `Clip.scale` in `website/public/schemas/cutscene.v2.json`. `NewTimelinePlayer` and `assetcheck` refuse 2D or pre-v4 scenes, missing constrained/source objects, and descendant sources with field paths.

## Alternatives considered

- **Componentwise addition (`cur + src`) for `mix: add` on scale**: contradicts `1` as the identity element for scale (an unscaled source with `(1, 1, 1)` would add `+1` to the constrained object) and diverges from both Blender's Copy Scale Offset and `pkg/cutscene`'s existing `blend: add` scale convention (`current * (1 + weight * (value - 1))`). Multiplicative `cur * src` blended with `Lerp` is consistent with both.
- **Separate parent-rotation inversion and componentwise parent-scale division instead of `parentInv.Mul(wantMat).Decompose()`**: breaks when a child is rotated under a non-uniformly scaled parent (even for axis-aligned 90-degree turns) and silently writes wrong rotations on sheared ancestors. Matrix decomposition handles exact parent-space conversion and refuses sheared frames cleanly.
- **Evaluating `copy` and `aim` in separate passes**: breaks file-order chaining when an `aim` track targets a copied object or a `copy` track copies an aimed object. Sharing `constraintOrder` preserves file order with negligible overhead.

## Consequences

Headless renderers, `game check`, `tooling/refs`, and runtime cutscenes now fully evaluate and validate 3D `copy` tracks. The temporary "not evaluated yet" refusals in `newTimelinePlayer` and `pkg/tooling/assetcheck/cutscene.go` are removed, fulfilling the follow-up required by [the copy track format note](2026-12-05-cutscene-copy-track-format.md). `pkg/cutscene/timeline_copy_test.go` (including software-GPU golden render `testdata/golden/copy3d.png`), `pkg/tooling/assetcheck/cutscene_test.go`, `pkg/tooling/refs/cutscene_test.go`, and `tools/gameschema/main_test.go` verify evaluation, interaction with [parent tracks](2026-12-06-cutscene-parent-track.md), determinism, refusals and rendering.
