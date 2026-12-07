### Fixed

- `pkg/scenemodel`: render `Part.VertexColors` on skinned parts (both glTF `COLOR_0` skins and envelope skins) in bind pose and posed frames across lit, unlit, `MASK`/`BLEND`, shadow-casting, SSR, HDR, `NoGPUCompute`, and async `Uploader` paths, keeping uncolored skinned parts on the 32-byte pipeline with zero extra overhead (#3600).
