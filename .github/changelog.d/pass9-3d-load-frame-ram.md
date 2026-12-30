### Added

- `pkg/gltf`: added `LoadOptions.CompactBuffers` and `LoadModelFSWithOptions` to compact GLB binary buffers after mesh decoding (#5283).

### Changed

- `pkg/scenemodel`, `pkg/gltf`, `pkg/mesh3d`, `pkg/render3d`: shared zero-weight morph meshes copy-on-write across instanced glTF models, pooled GLB binary scratch buffers, reduced MikkTSpace and skinned-bounds overhead, fused 4:2:0 YCbCr 2x2 downscaling, and eliminated redundant steady-state uniform/shadow work (#5283, #5279).
