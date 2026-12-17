### Added

- `game/pkg/gltf`: load `KHR_animation_pointer` channels into `Animation.Pointers`, sample them with `PointerChannel.Sample` and `Animation.SamplePointers`, and let `Animation.Apply` and `Document.SetPointer` write material factors, texture transforms, light and camera properties, instead of failing the whole file (#4033).
- `game/pkg/scenemodel`: `ExportGLB` writes `GLBAnimation.Pointers` as `KHR_animation_pointer` channels that `gltf.Load` reads back (#4033).

### Changed

- `game/pkg/gltf`: an animation channel whose target path is neither a node property nor `pointer` is listed in `Animation.Skipped` instead of failing the load (#4033).
