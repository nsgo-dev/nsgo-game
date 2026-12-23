# Agent Note: Effect objects share the emitter file paths for instancing, modulate, placement, culling and editor preview

Status: implemented

## Problem

A scene object can name a particle effect (`particles: {effect: ...}`) instead of a single emitter file, and [the effect file note](../feature/2026-11-28-particle-effect-files.md) built that path in `sceneformat.Build` only. Every other path that handles a file emitter ignored effects (#4564): `BuiltScene.Instantiate` and data layers resolved `particles.file` `""` and failed, freeing an effect object left it in `BuiltLayer.Effects` and its drawables, the object's modulate and alpha and the layer's tint and opacity never reached the effect, and the editor's 2D viewport neither stepped, drew, hid nor hot-reloaded effects. Inside `particles.EffectPlayer`, `SetTransform` rotated only 2D slots, and the cull bounds counted each 2D particle as a half frame box and each 3D slot as its origin, so a velocity-stretched streak, a trail or a 3D plume still on screen was culled and frozen. The same emitter file also landed in two places: placed directly, its `x`/`y` were overwritten by the object's position, while inside an effect they offset the emitter.

## Decision

- `buildObjectParticles` in `pkg/sceneformat/build.go` builds both kinds of particles onto a `BuiltObject` without registering them; `buildObject` (Build) and `buildSubtreeObject` (Instantiate and data layers) call it and register the result in their own staged lists. Both use the same caching loaders (`makeMeshSurfaceLoader`, `makeParticles3DLoader`, `makeEffectLoader`) and take Z from `BuiltObject.WorldZ`, so an instanced effect gets the same params, atlas, mesh surfaces, point caches, field files, Z and transform as a built one. The builder also applies the particles lifecycle (`autostart`, `onFinished`, an emitter file's `prewarm`, and the effect's finished callback through `bo.scene`), which the instancing path had skipped, so an instanced emitter file now emits and an instanced `autostart: false` effect waits for `StartParticles`. `BuiltScene.registerEffects` starts a later effect at the level `SetParticleQuality` last set. `removeObjectDrawables` and `insertDrawable` handle `effect` drawables like emitter ones.
- A 2D emitter file's `x`, `y` and `rotation` are an offset in the object's frame, rotated with the object, for a directly placed file exactly as `EffectPlayer.placeEmitters` treats an effect slot. `BuiltObject.emitterBaseX/Y/Rot` hold the offset; `emitterPlacement` applies it in Build, Instantiate, `Sync` and `ReloadParticlesFile`.
- `EffectPlayer.SetTint` writes one tint onto every 2D slot emitter; sub-emitters and trails inherit it through `Emitter.Draw`. `syncEmitterAppearance` computes one color from the object's modulate, alpha and visibility for both `Emitter.Tint` and `EffectPlayer.SetTint`, and `drawEffectWithModulate` layers the layer tint and opacity on top for the duration of one draw and applies the object material's blend mode, as `drawEmitterWithModulate` does; every effect draw path (plain, interleaved with map Z levels, draw items, Y-sorted and back-buffer compositing segments) goes through it.
- `placeEmitters` turns each 3D slot's config position plus offsets about Z by the effect rotation, using the same formula as 2D slots, and composes `QuatFromAxisAngle(Z, rotation)` before the config `Rotation`; at rotation zero the config rotation is left untouched, so a zero quaternion still means identity.
- `effectBounds` pads each 2D particle by the distance to the farthest corner of the quad `Emitter.Draw` emits (frame offset, `Size*Stretch` by `Size`), which covers any rotation; adds every 2D trail point padded by half the widest trail width, transformed for local space; and adds every live 3D particle (and 3D sub-emitter particle) padded by its size plus `speed*StretchFactor` for stretched billboards.
- The editor steps `BuiltLayer.Effects` in `StepSceneEmitters`, counts them in `sceneHasBuiltEmitters`, draws and hides them in `drawEditScene`, and hot-reloads both kinds through `BuiltObject.ReloadParticlesFile`, which calls `EffectPlayer.ReloadFile` for effect slots naming the saved file. `StepTileAnimations` steps only `BuiltLayer.Map`, so the emitter loop is the only thing advancing placed particles.

## Alternatives considered

- **Keep dropping a placed file's `x`/`y` and strip them inside effects too** — it keeps every existing scene emitter where it is, but makes an effect slot ignore its config position while 3D scene emitters (`scenemodel`) keep theirs as an offset, so two of three paths would still disagree; treating `x`/`y` as an offset everywhere matches the effect and 3D rules and only moves scene emitters whose file sets a non-zero `x`/`y`.
- **Tint effects by setting `Emitter.Tint` from the scene through `EffectPlayer.Emitters()`** — it needs no new API, but the scene would have to repeat it after every `ReloadConfig` and for sub-emitters, and the tint would not survive a player rebuilt by the game; a player-level tint keeps one owner.
- **Keep `BuiltScene.Update` in `StepTileAnimations` and skip emitters in `StepSceneEmitters` when tiles animate** — it avoids touching the tile loop, but `Update` also moves path followers, scrolls layers and plays sounds in edit mode; stepping only the maps keeps edit mode to what `StepTileAnimations` documents.

## Consequences

- **Benefits**: an effect can be spawned from a prefab or a data layer, fades and tints with its object and layer, lands where the same file placed directly lands, turns its 3D half with `SetTransform`, stays live while any drawn part is on screen, and previews and hot-reloads in the editor.
- **Costs and known limits**: a scene whose emitter file sets non-zero `x`/`y` now draws that emitter offset from the object. Cull bounds treat a 3D mesh particle as a sphere of its size and ignore 3D trails, and `InstancePool` still builds no particles of either kind.

## Verification

- `pkg/particles/effect_player_objects_test.go`: tint, 3D rotation, stretched-streak, trail and 3D-particle culling, and `ReloadFile`.
- `pkg/sceneformat/particles_effect_objects_test.go`: Instantiate parity with Build and freeing, modulate parity with file emitters, and the shared `x`/`y` offset after Build, Sync and Instantiate.
- `pkg/editor/particles_effects_internal_test.go`: edit-mode stepping, drawing, hiding and hot reload of effects, and single stepping with animated tiles.
