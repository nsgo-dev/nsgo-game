### Added

- `pkg/render3d`, `pkg/scenemodel`, `pkg/resource`: add reusable `render3d.PipelineRenderState` (stencil, color write mask, full blending + blend constant, depth compare/write, hardware depth bias) and per-material `NoFog`, `NoToneMap`, `FlatShading`, and `Dithering` flags (#4262).
