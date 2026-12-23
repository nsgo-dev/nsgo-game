### Added

- `pkg/particles`: add `EffectPlayer.ReloadFile`, and `pkg/sceneformat`: add `BuiltObject.ReloadParticlesFile` (#4564).

### Changed

- `pkg/sceneformat`: a scene object's 2D emitter file keeps its `x` and `y` as an offset in the object's frame, as an effect does, instead of dropping them (#4564).

### Fixed

- `pkg/sceneformat`: `BuiltScene.Instantiate` and data layers build `particles.effect` objects, their particles follow `autostart`, `onFinished`, `prewarm`, world gravity and modulate as built ones do, and freeing one removes its effect (#4564).
- `pkg/particles`: `EffectPlayer.SetTransform` turns 3D emitters' offsets and orientation with the effect, and cull bounds cover stretched particles, trails and live 3D particles so visible effects no longer freeze (#4564).
- `pkg/editor`: the 2D edit viewport draws, hides and hot-reloads effect objects (#4564).
