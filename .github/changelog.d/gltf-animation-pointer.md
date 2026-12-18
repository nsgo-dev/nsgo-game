### Added

- `gltf`: `KHR_animation_pointer` channels load and animate materials, lights and cameras (#4033).
- `scenemodel`: `ExportGLB` writes `GLBAnimation.Pointers` as `KHR_animation_pointer` channels (#4033).

### Changed

- `gltf`: a channel with an unknown target path is listed in `Animation.Skipped` instead of failing the load (#4033).
