### Added

- `game/scenemodel`: `Renderer` skins cel-shaded, outlined and alpha-masked characters on the GPU, also with SSAO, SSR and clipping planes on, and `FramePrepStats` counts the parts still skinned on the CPU by `CPUSkinReason` (#5128).
- `game/render3d`: `SkinVertexStageWGSL` adds bone-texture skinning to a vertex shader, and `SkinnedShadowCutoutMesh` casts an alpha-tested shadow of a GPU-skinned mesh (#5128).

### Changed

- `game/scenemodel`: a GPU-skinned glTF part is culled and fitted into the directional shadow map by the box its joints allow instead of its exact posed bounds, which skinned every vertex on the CPU (#5128).

### Fixed

- `game/scenemodel`: GPU-skinned characters cast variance and contact shadows again (#5128).
