### Added

- `render3d`, `render3d/lightbake`, `sceneformat`, `scenemodel`: runtime L1 directional lightmaps with normal-map relief and optional GGX specular, `bake: mixed` 4-channel RGBA8 shadowmask baking and sidecar metadata (`shadowmaskPath`, `shadowmaskLights`), and dynamic CSM/directional shadow plus specular-only reflection-probe/sky IBL parity on lightmapped PBR pipelines (#4397).

### Changed

- `render3d`: `PBRLightmapUniformSize` grows from 192 to 224 bytes and `PBRLightmapBindGroupLayout` adds linear directional lightmap (binding 7) and shadowmask (binding 8) textures while keeping bindings 3–6 free for lit decals (#4397).
