# Agent Note: cutscene 3D control-track particles and scenemodel.Renderer particle draw

Status: implemented

## Problem

Cutscene `control` tracks could only play 2D particle definitions (`particles:` with `offsetX`/`offsetY`), and `scenemodel.Renderer` had no particle draw path at all. A 3D timeline cutscene running against `TimelineTarget.Scene3D` could neither author a version 1 3D particle emitter clip nor render particles through `scenemodel.Renderer` on the software or hardware GPU.

## Decision

`cutscene.Clip` gains `Particles3D` (`particles3d`, mutually exclusive with `cutscene` and `particles` on a `control` track), accepting an optional `target` and an optional 3D `offset: [x, y, z]` in the target node's local space (or world space when no target is set) while refusing `offsetX`/`offsetY`. `particles3d` clips are 3D-only: `cutscene.Parse` refuses mixing them with 2D actions, and `NewTimelinePlayer` refuses them on 2D scenes or pre-v4 docs with the `tracks[i].clips[j].particles3d` field path.

`TimelineTarget` adds `LoadParticles3D` (falling back to `FS` + `particles.UnmarshalConfig3DYAML`) and `OnControlParticles3D`. Regardless of the definition's `simulation:` field, the timeline player always builds a CPU `particles.Emitter3D` (promoting seed `0` to `1`), places it by composing the target's `WorldTransform()` with `basePos + offset` and `baseRot`, and steps whole fixed 60 Hz ticks incrementally with the same 3600-step cap and reset-on-backward-seek as 2D clips (see [cutscene-particle-control-clips-4567](../bug-fix/2026-12-21-cutscene-particle-control-clips-4567.md)). `TimelinePlayer.ActiveParticleEmitters3D` returns active 3D emitters including active nested cutscenes.

`scenemodel.Renderer.SetParticles3D(emitters ...*particles.Emitter3D)` registers external 3D emitters into the unified `renderer_particles.go` path to draw after transparent geometry in `Draw`, `DrawTransparent`, `RecordScene` (including fog-volume multi-pass) and `CaptureFrame`. Each external emitter uses a lazily allocated renderer-owned `particles.GPUParticles3D` sharing the renderer's `particlePipes` and `particleWhiteGroup` (depth-tested, `DepthWrite: false`), uploaded with the camera axes from the last `Prepare`/`PrepareScene` call (with per-emitter back-to-front particle sorting for non-additive blends and global far-to-near cross-emitter sorting across both built-in scene emitters and external emitters via `slices.SortStableFunc` + `cmp.Compare`), counted into `RenderStats` (`Particles`, `TransparentDraws`, `TotalDrawCalls`, `Triangles`, `Vertices`), and closed in `Renderer.Close`. `pkg/tooling/refs`, `pkg/tooling/assetcheck` and `website/public/schemas/cutscene.v2.json` index, validate and rewrite `particles3d` paths.

## Alternatives considered

- **Reusing the `particles:` field and auto-detecting 2D vs 3D YAML**: avoids a new key, but mixes two incompatible schemas and offset conventions (`offsetX`/`offsetY` vs `offset: [x, y, z]`) under one key, weakening JSON Schema validation and static tooling.
- **Honoring `simulation: gpu` inside timeline playback**: avoids CPU stepping on very large effects, but compute-shader simulation is non-deterministic across vendors and cannot support exact backward/arbitrary-order `Seek` replay required for cutscenes and golden renders.
- **Binding `scenemodel.Renderer` directly to `cutscene.TimelinePlayer`**: avoids an explicit `SetParticles3D` call, but couples `scenemodel` to `cutscene` and cannot be reused by future multi-emitter effect clips.
- **Drawing external emitters in a separate pass or in caller order**: splits GPU pipeline/buffer management and lets near alpha emitters blend before far emitters (both among external emitters and relative to built-in scene emitters). Unifying into `particleDraws` with a single stable depth sort fixes both.

## Consequences

3D timeline cutscenes can author, deterministically scrub, and headless-render 3D particle effects with depth occlusion against scene geometry, verified by goldens under `pkg/cutscene/testdata/golden/particles3d_sparks_*.png`. External emitters share pipelines and global far-to-near depth ordering with built-in scene emitters from #3265, while multi-emitter `particles.EffectPlayer` clips remain separate and can reuse `Renderer.SetParticles3D`. Calling `SetParticles3D` after `PrepareScene` uploads on demand before pass recording using the last `PrepareScene`'s camera axes and re-merges with built-in scene particle draws, while calling it before `PrepareScene` also reflects particle draw counts in the returned `RenderStats`.
