### Fixed

- `game/scenemodel`: `SpawnParticles3D` and `SpawnParticles3DAttached` run a `simulation: gpu` definition at its `fallbackMaxParticles` cap, like scene emitters, effects, cutscenes and cue effects, on a fresh spawn and on a pooled reuse (#4948).
- `game/resource`: `Clone` of a material no longer shares `VertexInputs` with the source (#4966).
- `game/scenemodel`: an opaque sub-emitter child of a transparent external emitter, or a transparent child of an opaque one, set with `SetParticles3D` after `Prepare` draws in that frame even when nothing else opens its render stage (#4964).
