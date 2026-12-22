### Added

- `pkg/particles`: `EffectPlayer.Tint` multiplies every 2D emitter the player draws, trails included, and `pkg/sceneformat` sets it from an effect object's and its layer's modulate and alpha (#4565).

### Changed

- `pkg/particles`: sub-emitter children, 2D and 3D, emit only the bursts their parent triggers and ignore their own `Rate` and `Bursts` (#4565).

### Fixed

- `pkg/particles`: a zero-seed 2D sub-emitter keeps its derived seed through `ReloadConfig`, so `Reset` and a second `EffectPlayer.Play` replay identical child particles (#4565).
- `pkg/particles`: `Emitter.Tint` and scene modulate now reach gradient and textured trails (#4565).
- `pkg/sceneformat`: a layer whose only drawables are particle effect objects is drawn instead of skipped (#4565).
