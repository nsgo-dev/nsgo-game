### Added

- `game/scenemodel`: `Renderer.SetShading` and `RenderImageOptions.Shading` accept `ShadingDepth`, `ShadingNormal` and `ShadingObjectID`, auxiliary passes that write linear view depth (mapped to the camera's near and far planes or `SetDepthRange`), the encoded world normal, or a flat color per scene object that `ObjectIDColor` returns, for parts, terrain and foliage, without lighting, shadows, sky, fog, fog volumes, decals, depth of field, screen-space reflections or blended parts; `game render -shading` accepts `depth`, `normal` and `id` (#3241).
