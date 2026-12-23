### Added

- `pkg/gltf`, `pkg/render3d`, `pkg/scenemodel`: morph targets carry `TEXCOORD_n` and `COLOR_n` deltas (`MorphTarget.TexCoords`, `MorphTarget.Colors`) that import, draw, pose and export through `ExportGLB` losslessly (#5003).
