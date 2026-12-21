# Agent Note: Fix cutscene particle control clip atlas binding, fixed-grid stepping and 2D world placement

Status: implemented

## Problem

Cutscene `control` track particle clips had three runtime defects in `pkg/cutscene/timeline_tracks.go` (issue #4567):

1. **Empty frames on atlas-backed 2D clips**: `NewTimelinePlayer` called `particles.NewEmitter(cfg)` (which runs `ReloadConfig` immediately) before assigning `em.Atlas = bo.Atlas`, leaving `em.Frames` and `em.Flipbook.Frames` empty for definitions using `frameNames` / `flipbook.frameNames`. `OnControlParticles` also fired only after the first activation step, so particles spawned on step 1 (including `time: 0s` bursts) kept zero frames and drew nothing.
2. **O(t) replay-from-0 at non-60 Hz update rates (2D and 3D)**: `evalControlParticles` folded sub-tick remainders into the emitter (`hasRemainder = true`) and reset/replayed from `t=0` on the next forward step (`pc.hasRemainder && simTarget > pc.simTime`). Any non-60 Hz loop (120 Hz, 144 Hz, measured variable `dt`, forward scrubbing) triggered O(elapsed) replays on almost every frame and collapsed world-space trails onto moving targets.
3. **Parent-relative 2D placement**: 2D control emitters added `docObjects[target].X/Y` directly instead of transforming offsets through the target's 2D world transform, ignoring parent position, rotation, and scale and leaving `emitter.Rotation` unset.

## Decision

1. **Atlas binding and activation hook ordering**: Construct 2D control emitters with `&particles.Emitter{Atlas: atlas}` before calling `em.ReloadConfig(cfg)` so `FrameNames` and `Flipbook.FrameNames` resolve before any step runs. Fire `OnControlParticles(clip, emitter, true)` (and `OnControlParticles3D` for symmetry) right after placement and reset on clip activation, before advancing ticks, and run `syncAtlasFrames()` to re-resolve `frameNames` / `flipbook.frameNames` whenever `emitter.Atlas` changes while preserving any custom `Frames` / `Flipbook.Frames` explicitly assigned by the host.
2. **Whole-tick fixed 60 Hz grid without remainder folding**: Both 2D and 3D control emitters advance only whole `controlParticleStep` (`1/60s`) increments while tracking `simTime` (simulated whole ticks, capped at `maxControlParticleSimDuration`) and `lastTarget` (raw `at - start`). Forward steps carry fractional time implicitly without marking the emitter dirty; the emitter resets and replays from `t=0` only on clip (re)activation or when `at - start < pc.lastTarget` (backward seek). This supersedes the remainder-step behavior described in [cutscene-control-particles3d](../feature/2026-12-06-cutscene-control-particles3d.md).
3. **2D world transform placement**: Index `p.docParents` in 2D mode for both `BuiltScene` and `SceneDoc` targets. `placeParticle2D` transforms `(baseX + offsetX, baseY + offsetY)` by `BuiltObject.World` when a built scene is present or by a cycle-guarded parent-chain composition of `ObjectDoc.LocalTransform()` for document-only targets, and sets `emitter.Rotation` from the world transform's rotation plus `baseRot`.

## Alternatives considered

- **Calling `em.ReloadConfig(cfg)` whenever `em.Atlas` changes in `OnControlParticles`**: Simpler than tracking `frameNames` and `resolvedFrames`, but `ReloadConfig` overwrites `X`, `Y`, `Rotation`, `Rate`, and other fields the host may intentionally customize inside `OnControlParticles`. Targeted frame resolution preserves host overrides while handling atlas binding and swapping.
- **Snapshotting emitter state before stepping fractional remainders**: Would keep sub-tick display positions during 120/144 Hz playback while avoiding O(t) replay, but `particles.Emitter` and `particles.Emitter3D` hold live particle slices, trails, sub-emitters, and PCG RNG state whose per-frame deep clone would add significant allocation churn for minimal visual gain over a 60 Hz fixed grid.
- **Reusing `sceneformat`'s `decomposeTRS` / `emitterWorldTransform` helpers for 2D rotation**: `decomposeTRS` and `emitterWorldTransform` (`pkg/sceneformat/build.go:1030-1062`) are unexported inside `pkg/sceneformat`, and `docWorldTransform2D` needs to work identically on document-only `SceneDoc` targets without a built scene. Extracting rotation directly from the world `math2d.Affine` via `affineRotation2D` keeps both paths identical and handles non-uniform, negative, and zero-scale matrices cleanly.

## Consequences

- **Benefits**: 2D control-track particle clips with `frameNames` / `flipbook.frameNames` draw from step 1 (both via target atlas inheritance and `OnControlParticles`), 2D and 3D clips step in O(1) per frame at 120 Hz / 144 Hz / variable `dt` while preserving world-space trails on moving targets and exact backward-`Seek` determinism, and child-targeted 2D emitters inherit parent position, rotation, and scale in both `BuiltScene` and `SceneDoc` modes.
- **Costs**: `Seek` to a non-60 Hz-grid timestamp now lands on the floor whole `1/60s` tick instead of stepping a sub-16.67 ms fractional tail; all existing determinism and 3D golden tests pass unchanged under this contract.
