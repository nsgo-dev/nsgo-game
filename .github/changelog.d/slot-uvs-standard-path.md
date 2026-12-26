### Added

- `scenemodel`, `render3d/lightbake`: `Material.LobeUVs` gives the clear coat, transmission, thickness, sheen, subsurface, specular, iridescence and anisotropy maps a UV set and transform of their own, which glTF models load and `ExportGLB` writes (#5170).

### Fixed

- `scenemodel`: a material whose maps read different UV sets or transforms keeps its shadows, lobes, decals and SSAO, also on skinned, transmissive and toon parts, and maps on `TEXCOORD_2` and up read their own set (#5170).
- `scenemodel`, `render3d`: the shadow of an alpha-masked map, terrain foliage and `GPUPicker` follow the rotation of its UV transform (#5170).
