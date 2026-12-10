### Added

- `game/render3d`: `CustomShaderDesc.Prelude` adds the caller's WGSL declarations to a custom shader, and the Kage builtin `sceneDecals(worldPos, normal, rgb)` calls the `scene_decals_draw` it declares (#3853).
- `game/scenemodel`: a custom `.kage` material that calls `sceneDecals` before its own lighting receives the scene's lit decals as its base color and normal, as `.wgsl` materials calling `scene_decals_draw` do; Kage shaders that do not call it are unchanged (#3853).
