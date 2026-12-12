### Added

- `scenemodel`: sheen color and roughness, diffuse transmission and thickness textures from glTF are sampled by `Renderer` through one texture array bound only for parts that have them, path-traced by `lightbake.RenderCamera`, and written back by `ExportGLB` (#3903).
