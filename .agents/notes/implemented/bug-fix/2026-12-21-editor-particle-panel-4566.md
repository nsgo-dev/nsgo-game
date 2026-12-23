# Agent Note: Particle panel shapes, emitter hot reload transforms, single-loop edit stepping, and sub-emitter thumbnails

Status: implemented

## Problem

Issue #4566 found five defects around the 2D Particle Emitter panel and the editor's particle previews ([editor-particle-emitter](../feature/2026-11-25-editor-particle-emitter.md)):

- The radius field rebuilt the shape with `particles.Circle` or `particles.Ring`, dropping `innerRadius`, so one edit turned a filled annulus into a ring edge and the next save lost it. The kind select had no `line` option and no length field, and the viewport overlay drew no line or inner circle.
- Every panel edit is a history command, and `afterMutate` rebuilds the scene through `liveResolver`, which read the emitter file from disk, so placed copies showed the saved file and the panel's unsaved edits never reached them. On save, `hotReloadSceneEmitters` saved the live emitter's position and rotation, called `Emitter.ReloadConfig`, and restored them. Restoring the rotation threw away a changed `cfg.Rotation`, and `BuiltObject.emitterBaseRot` kept the build-time value, so `Sync` reapplied the old one; `ReloadConfig` also overwrote the object's `z` override with the file's `z`.
- `StepTileAnimations` called `BuiltScene.Update`, which steps every emitter, effect, skeleton, path follower and layer scroll, while `StepSceneEmitters` stepped the emitters on its own loop. With an animated tile in the scene, placed emitters ran at double speed and placed effects animated only then.
- `RenderParticles2DAt` and `RenderParticles3DAt` framed and drew only the root emitter's particles, so effects made visible by sub-emitters rendered nearly empty thumbnails.
- The editor guide said the panel edits every `particles.Config` field.

## Decision

- `particles.Shape.WithInnerRadius` sets a circle's or ring's inner radius and keeps its kind, because a YAML `circle` with `innerRadius` has no other public constructor and `Annulus` always yields a ring. The panel builds round shapes through `particleRoundShape`, which clamps the inner radius to `[0, radius]` whichever field changes, shows an inner radius field for both kinds, and offers `line` with a length field. `SetParticleShape` checks `innerRadius` and `length` with the YAML loader's rules before the edit. The overlay draws the inner circle and the line segment along the emitter's rotation, transforming both endpoints through the layer affine.
- `liveResolver` serves the panel's config for the project file the panel has open (`Editor.liveParticleConfig`), so the `Rebuild` after each panel edit places that file's emitters with the edited config, rotation and draw order included, the way it already serves the Tileset Editor's unsaved tileset.
- `sceneformat.BuiltScene.ReloadEmitterConfig` owns reloading a placed emitter in place (on save, and before each edit's rebuild), since only `sceneformat` knows the object's world transform (`emitterWorldTransform`) and the layer's Z-ordered drawables. It keeps the emitter's position and live particles, sets rotation to world rotation plus `cfg.Rotation`, records `cfg.Rotation` as `emitterBaseRot`, keeps a nonzero object `z`, and when the effective `z` changes moves the emitter's drawable after the drawables of equal `z` and regroups the draw items. `hotReloadSceneEmitters` calls it for each matching emitter.
- `StepSceneEmitters` is the only edit-mode stepper of placed emitters and effects, and its loop runs when the scene has either. `StepTileAnimations` steps each layer's `Map.Update` only, so skeletons, path followers and layer scroll no longer move in the edit viewport just because a tile is animated.
- Both thumbnail renderers gather particles from the emitter and its `Children()` recursively for framing and drawing, and fall back to a demo burst only when `TotalCount()` is zero. `RendererVersion` stays `thumbcache.v1`: the thumbnail cache has not shipped in a release, so no user has stale sub-emitter thumbnails to invalidate.
- The editor guide lists the shapes the panel edits and names the fields it has no controls for (`blend`, damping, radial and tangential acceleration, `alignToVelocity`, velocity stretch, `flipbook`, `attractors`, `turbulence`), which round-trip unchanged.
- Regression tests: `TestParticlePanelKeepsAndEditsAnnulusInnerRadius`, `TestParticlePanelShowsAndEditsLineShape`, `TestSetParticleShapeValidatesInnerRadiusAndLength`, `TestParticleHotReloadKeepsObjectRotationAndZ`, `TestEditViewportStepsPlacedEmittersOnceWithAnimatedTiles` and `TestParticleViewportOverlayDrawsLineAndAnnulusShapes` in `pkg/editor`, `TestReloadEmitterConfigKeepsObjectTransformAndReordersOnZ` in `pkg/sceneformat`, `TestRenderParticlesIncludesSubEmitterParticles` in `pkg/editor/thumbcache`, and the `WithInnerRadius` subtest in `pkg/particles`.

## Alternatives considered

- **Build every annulus with `particles.Annulus`**: the issue's suggestion and no new API, but a `circle` with `innerRadius` would turn into a `ring` on the first edit and the kind select would jump, and a ring whose inner radius is cleared would become a circle; both change the authored file beyond the edited field.
- **Restore `od.Z` and recompute rotation inside the editor**: avoids a new `sceneformat` method, but the editor cannot set `emitterBaseRot` or reorder the layer's drawables, so `Sync` would still revert the rotation and a changed file `z` would keep its old draw position.
- **Rebuild the scene when the effective `z` changes, without the live config**: `Rebuild` read emitter files from disk through the resolver, so unsaved panel edits would vanish from placed copies; serving the live config fixes that for edits, and saving, which records no history step and so rebuilds nothing, still needs the in-place reload.
- **Skip the rebuild after particle edits to keep placed copies' live particles**: every history command runs `afterMutate`, which other panels rely on, and a particle edit can change what Build derives (draw order, sub-emitters), so the rebuild stays and placed copies restart their particles on each edit, as before.
- **Keep `BuiltScene.Update` in the tile loop and drop emitters from `StepSceneEmitters` while tiles animate**: one stepper either way, but effects, skeletons and path followers would still move only when a tile is animated, which is the coupling the issue reports.

## Consequences

- Editing a placed emitter's file in the panel shows the edit, its rotation and its draw order on placed copies right away, saved or not, and a nonzero object `z` always wins over the file's `z`. Play mode and the other scene builds that go through `liveResolver` (history previews, checkpoints) see the unsaved config too.
- In the edit viewport, placed emitters and effects advance at Play speed whatever the scene's tiles do, and skeletons, path followers and layer scroll stay still as they do in scenes without animated tiles.
- `particles` gains `Shape.WithInnerRadius` and `sceneformat` gains `BuiltScene.ReloadEmitterConfig`; game code that hot-reloads emitter files can use the latter instead of calling `Emitter.ReloadConfig` on a placed emitter.
