### Added

- `game/render3d`: skinned cel/toon shading and outlines. `ToonSkinnedWGSL` and `ToonSkinnedOutlineWGSL` bind a `GPUSkinPalette` at `ToonSkinGroup` (3); `ToonPipelineOptions.SkinLayout` and `ToonRendererOptions.SkinLayout` build them, and `ToonRenderer.DrawSkinned` draws `GPUSkinnedMesh` values with their palettes, so animated glTF characters get bands, ramp, specular, rim light and inverted-hull outlines that follow the pose (#3636).
