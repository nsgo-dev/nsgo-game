### Added

- `pkg/scenemodel`: export `Texture.MaxDimension` and add `Assets.MaxTextureDimensionFor(func(modelPath, imageName string) int)` for per-model and per-texture dimension capping across eager decode, `KeepImagesPacked` background `unpackAhead`, and `SceneUploader` lazy streaming with cap-aware cache and digest deduplication (#5268).
- `pkg/render3d`: add `SmoothOutlineNormalsInto` to compute angle-weighted welded outline normals into a caller buffer without copying `Positions`, `UVs`, or `Indices`.

### Changed

- `pkg/render3d`, `pkg/scenemodel`: reduce transient memory allocations in `SmoothOutlineNormals` and `scenemodel` outline mesh generation by replacing 24-byte position-key scratch entries with 4-byte representative indices, reusing the output normal buffer during accumulation, and avoiding redundant geometry slice copies.
