### Fixed

- `game/render3d/lightbake`: bakes let light through cut-out and blended surfaces, light emissive surfaces through their emissive maps, decode KTX2 textures, and bounce the base color through its sampler, UV transform, triplanar projection and vertex colors, as `RenderCamera` does, so foliage cards no longer bake solid shadows and a lamp's emissive mask no longer lights the room from its whole mesh (#3820).
