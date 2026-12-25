### Fixed

- `render3d/lightbake`: the path tracer and the bakes turn textures by their rotation and read each map from its own UV set and transform, as the rasterizer does, instead of reading every map from the first UV set, scaled and offset (#5169).
- `scenemodel`: tangents generated for a normal map on `TEXCOORD_1` follow that UV set, and the maps of a skinned part no longer keep a transform its UVs already went through (#5169).
