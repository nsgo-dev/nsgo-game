# Agent Note: Cutscene rigid-body simulation track

Status: implemented

## Problem

3D timeline cutscenes drove camera, actor, animation, activation, aim, IK and spline IK tracks deterministically under `TimelinePlayer.Seek`, but had no built-in way to run a `physics3d.World` rigid-body simulation as a pure function of timeline time (#3264). Consumers such as headless frame-by-frame renderers call `Seek` out of order, so wall-clock stepping breaks determinism and forces authors to hand-key tumbling crates or debris.

## Decision

A built-in 3D-only `kind: simulation` track (`cutscene.TrackSimulation`) replays a `physics3d.World` supplied on `Scene3DTarget.Physics` with object-ID bindings in `Scene3DTarget.PhysicsBodies`:

- **Format and `Clip.Hold`**: `simulation` tracks reject `target`, overlapping clips, clip durations over 60 s, 2D mixing and any clip field other than `start`, `duration`, `hold`, `id` and `label`, all with `*loaderr.Error` field paths. `Clip.Hold` is `*bool` so an omitted `hold` defaults to `false` on `animation`/custom tracks and `true` on `simulation` tracks while `hold: false` round-trips deterministically through `Parse` and `Encode`.
- **Snapshot and fixed-step replay**: `NewTimelinePlayer` requires `Scene3DTarget.Physics != nil` (failing at `tracks[i].kind` naming the track) and takes one initial `World.Save()` snapshot. At clip-local time `s`, the target step count is `floor(s * 60 / 1s)` whole steps of `time.Second / 60` (no partial remainder step, capped at 3600 steps). Snapshots are cached per clip every 30 steps in a bounded slice indexed by `step / 30`. Moving forward steps from the current step; moving backward, switching clips, or jumping past a cached checkpoint restores the nearest cached snapshot at or before the target step and replays from it.
- **Evaluation order and kinematic sync**: `evalSimulations` runs first in `applyPose3D` (after `restorePose3D` and before actors, animations, activations, drivers, parents, constraints, IK, spline IK, springs and cameras), writing bound bodies' world `Pos` and `Rot` to their `scene3d.Node` (sorted top-down by hierarchy depth and converted to parent-local space when parented, preserving scale) and `ObjectDoc`. Actor, animation, driver, parent, constraint and IK tracks on the same object overwrite the physics pose afterward, while an actor track that has not moved a physics-bound object does not clobber the simulated pose back to its initial transform. When any bound body has `Kinematic: true`, each fixed step silently evaluates the non-simulation tracks (actors, animations, drivers, parent, copy, aim, IK and spline IK) at `clipStart + k/60 s`, copies kinematic bodies' world `Pos`/`Rot` into `physics3d.Body` before `World.Step`, and restores base transforms afterward so `Seek` and stepped `Update` stay bit-identical. Spring track sampling (`samplePose3D`) and parent track precomputation (`poseTransforms3DAt`) also evaluate simulation tracks so springs and `parent` attachments compose cleanly with simulated bodies.
- **Multiple simulation tracks**: all `simulation` tracks share `Scene3DTarget.Physics`. Each track resolves its active or held clip independently and the runtime replays the candidate with the greatest clip-local fixed-step count, breaking ties by document order (later track wins) so a later short or held clip cannot silently mask or rewind an earlier longer simulation.
- **Validation**: `assetcheck` (`game check`) verifies that `simulation` tracks run on version 4+ 3D scenes and emits a warning (`Report.Warnings`, keeping `Report.OK()` true) when the referenced scene has no `body3d` objects.

## Alternatives considered

- **Adding a separate `NoHold bool` field instead of changing `Clip.Hold` to `*bool`**: keeps the old field type on an experimental package, but splits one YAML key (`hold`) across two Go fields and complicates JSON schema generation and round-tripping. `*bool` matches `pkg/sceneformat`'s optional-boolean convention (`Visible`, `Enabled`) and produces the exact same boolean JSON schema property.
- **Stepping a partial remainder `dt` like `evalControlParticles`**: would diverge between `Seek(t)` (one remainder step) and stepped `Update` (different sub-step boundaries), breaking bit-identical `World.Checksum()` across arbitrary seek orders. Whole 60 Hz steps guarantee exact determinism.
- **Waiting for `scenemodel.BuildPhysics` (#3263) before adding the track**: couples timeline playback to scene-authored physics construction. Accepting `*physics3d.World` and `map[string]*physics3d.Body` on `Scene3DTarget` works immediately with both manually constructed worlds and future `scenemodel.BuildPhysics` outputs.

## Verification

- `pkg/cutscene/timeline_simulation_test.go` verifies `Parse`/`Encode` round-trips, `*loaderr.Error` field/line/column refusals, nil `Physics` rejection, bit-identical `World.Checksum()` across `Seek` vs stepped `Update` and out-of-order seeks (`2.9s, 0.5s, 2.9s, 1s`), pose write-back with `hold: true` / `hold: false` / before-`start` / `Reset` / `Skip`, actor/animation override order, kinematic body driving, and software-GPU `scenemodel.Renderer` golden frames at `0.25s`, `1.2s`, and `2.9s` matching pixel-for-pixel between `Seek` and `Update`.
- `pkg/cutscene/timeline_simulation_internal_test.go` verifies backward seek (`2.9s -> 2.8s`) performs 18 `World.Step` calls (within the 30-step cache interval), repeated seek performs 0, and forward jump reuses cached checkpoints.
- `pkg/tooling/assetcheck/cutscene_test.go` verifies the `body3d` warning and 2D/pre-v4 rejections.

## Consequences

- `Clip.Hold` changes from `bool` to `*bool` in the experimental `game/pkg/cutscene` package; in-repo callers in `pkg/editor` and tests are updated in the same change.
- Each simulation clip holds at most 121 in-memory `physics3d.WorldSnapshot` values (for a 60 s clip at a 30-step interval); large worlds with many long simulation clips scale linearly with cached snapshots.
