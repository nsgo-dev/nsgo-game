# Agent Note: Spring tracks on scene-object chains

Status: implemented

## Problem

`anim3d.SpringBones` simulates secondary motion deterministically, but only on an `anim3d.Rig` reached from Go (a glTF skin or the animation graph's `springBones` modifier). Scenes draw models without skins, and a cutscene file had no track kind that simulates anything: `Parse` refused `kind: spring`. A tail, antenna or cable made of plain scene objects stayed rigid while its parent moved unless every joint was hand-keyed. Text-authored, headless pipelines such as kiln seek every frame independently, so any wiring has to make the simulated pose a pure function of the timeline time.

## Decision

A built-in `kind: spring` timeline track names a parent chain of 3D scene objects with `root` and `tip`, carries the physical parameters (`stiffness`, `drag`, `gravity`, `radius`, `wind`) and optional sphere `colliders` on other scene objects in a typed `spring` block, and uses its clips as the windows in which the simulation runs, with `easeIn`, `easeOut` and `easing` blending the simulated rotations over the unsimulated ones.

At `NewTimelinePlayer` the track resolves the chain (through `scene3d.Node` parents where the objects are registered, the scene document's hierarchy otherwise) and builds an `anim3d.Rig` from it: one joint per chain object with its local transform as rest, plus one root-level joint per collider. The rig's model space is the space of `root`'s parent. Each collider joint's local transform is the collider's world center mapped into that space, scaled so anim3d's radius scaling matches the collider object's world scale, and is refreshed every step.

The simulated pose at time `t` in a clip is defined as `Reset` at the clip's start, an `Apply` with `dt = 0` on the pose at the start (which initializes the chain at rest), one `Apply` with `dt = 1/60 s` for every whole step time up to `t`, and finally an `Apply` with `dt = 0` on the pose at `t`, whose rotations are the output. Every step reads its inputs at that step's time through `samplePose3D`, which restores the pose snapshots and evaluates actor, animation, parent, copy, aim, ik and splineik tracks without callbacks or playback state changes. `advanceSprings` runs these steps at the start of `applyPose`, before the frame's own pose is built, and caches the simulator after the last whole step with its clip and step count; stepping forward runs only the new steps, while a seek to an earlier time or another clip starts again from the clip's start. Step times are integer `time.Duration` values (`k * time.Second / 60` after the clip's start), so the step grid does not depend on the frame rate.

`evalSpring` runs after ik and splineik tracks and before camera tracks, writes only the local rotations of `root` through the joint before `tip`, and writes nothing outside clips. `restoreSpringJoints` resets those rotations to their `NewTimelinePlayer` values at the start of every frame and of every sampled step, as `restoreIKJoints` does for ik chains, so no frame starts from the previous frame's output.

Spring tracks read the pose the other kinds of track give and not each other's output. Validation refuses at `Parse` a missing `root`, `tip` or `spring`, `root == tip`, a track-level `target`, negative `stiffness` or `radius`, `drag` outside [0, 1], non-finite vectors, a collider without `object`, and `hold` or other kinds' fields on clips; `NewTimelinePlayer` and `game check` refuse missing objects, a `tip` not below `root`, a non-uniformly scaled simulated joint, and a collider object inside the chain.

## Alternatives considered

- Reset and run a single `Apply` with `dt` equal to the timeline time on every frame. It needs no cache and no sampling, but anim3d clamps `dt` to eight substeps, so after about 0.13 s every frame shows the same quick droop with no lag or settling, and it never sees the parent move. Rejected as not simulating anything over time.
- Keep the simulator running across frames and feed it each frame's `dt`. It is the cheapest per frame, but `Seek(t)` would depend on the frames seeked before, which breaks kiln's per-frame rendering and `-only`/`-range` output. Rejected for determinism.
- End each pose with a step of the remainder after the last whole step (the shape sketched in issue #3261). It gives sub-step motion at `t`, but caching the state at the last whole step would then need a way to copy or restore `SpringBones`' internal segment state, which anim3d does not expose. Applying the cached state without integrating gives the same determinism with no new anim3d API, and the step grid stays at 1/60 s, finer than the 24 to 60 fps frames it is drawn at.
- Spring settings as a namespaced custom track or under `custom`. It avoids extending the format, but files would depend on each game's registration and lose field-level validation and the published schema.
- Let spring tracks see earlier spring tracks' output in the sampled steps. It would make nested chains follow each other, but each sampled step would have to step every spring track in lockstep with a shared grid while each track's grid starts at its own clip; independent chains (several tails or cables on one body) are the common case, so spring tracks read only the other kinds of track for now.

## Consequences

- A chain of scene objects lags, swings and settles from text alone, and `Seek(t)`, a fresh player seeking to `t`, and `Update` at any frame rate give the same joint rotations. Bone lengths never change, because only rotations are written.
- Seeking backwards or from a fresh player costs one sampled pose and one simulation step per 1/60 s since the clip's start (about 3.6 ms for a 10 s clip with one five-joint chain in `BenchmarkTimelineSpring`), and stepping forward costs only the new steps; neither allocates.
- Sampled steps raise no callbacks, so a game that moves the chain's parent from `OnActorPose3D` or between frames is read only at the step that happens to run after the change, and a seek can then differ from stepping. A spring chain under another spring chain does not follow it.
- Colliders on objects other tracks move follow them step by step; a collider inside the chain is refused rather than feeding the simulation back into itself.
