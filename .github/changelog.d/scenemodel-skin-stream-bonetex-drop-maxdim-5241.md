### Added

- `pkg/scenemodel`: add `(*Assets).MaxTextureDimension(maxDim int)` to cap oversized decoded and `KeepImagesPacked` glTF and material file textures cleanly while preserving aspect ratios and cross-GLB digest deduplication (#5241).

### Changed

- `pkg/scenemodel`: stream GPU-skinned base, outline, and LOD buffers incrementally through `SceneUploader` / `Uploader` within `BytesPerFrame`, share one `GPUBoneTexture` and per-frame bone upload per skinned character instead of per part, and reclaim uploaded GPU-skinned CPU vertex and skin influence slices in `Built.DropUploadedData` (#5241).
