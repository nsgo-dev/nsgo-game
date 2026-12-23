### Added

- `particles`: `Emitter3D.SortOwnByDepth` and the `AppendOwnInstances`, `AppendOwnHDRInstances`, `AppendOwnFlipbookInstances` and `AppendOwnFlipbookHDRInstances` packers sort and pack one emitter without its sub-emitters (#4578).

### Fixed

- `particles`: 3D trails fading after a particle dies, `DetachTrail3D` or a `ReloadConfig` without a trail keep their mode, width, color and `Lifetime`, and an emitter whose trails have faded steps on the trail-free kernels again (#4578).
- `scenemodel`: each emitter of a 3D sub-emitter hierarchy is drawn with its own blend, flipbook and HDR layout, depth state and sort (#4578).
- `particles`: gravity on a rotated `SpaceLocal` emitter is world-space on `Emitter3D`, `GPUEmitter3D` and `Emitter` (#4578).
- `particles`: `Emitter3D.ReloadConfig`, and so `EffectPlayer` on `Play` and parameter changes, keeps runtime collider, attractor and mesh-surface callbacks a definition cannot carry (#4578).
- `particles`, `jsonschema/sourcedocs`: docs name `EffectPlayer.OnEvent`, the `VectorFieldFn` concurrency contract and the frame of point and mesh shapes, and a field no longer inherits a comment that only mentions it (#4578).
