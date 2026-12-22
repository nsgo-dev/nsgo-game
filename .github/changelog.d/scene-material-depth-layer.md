### Fixed

- `pkg/scenemodel`: a glTF material's `extras.depthLayer` now reaches scenes as `Material.DepthLayer`, and `Renderer` applies it in every vertex stage that draws a part's depth from the camera, so coplanar decals, signs and road markings no longer z-fight in scenes (#4244).

### Added

- `pkg/resource`: material files take `depthLayer`, which `scenemodel` draws the same way, and `ExportGLB` writes the layer back as the material's `extras.depthLayer` (#4244).
