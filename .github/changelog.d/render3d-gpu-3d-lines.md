### Added

- `game/render3d`, `game/scenemodel`: add retained GPU 3D lines (`LineMesh`, `GPULineMesh`, 1 px `LinePipeline`, and portable screen-space `FatLinePipeline` with near-plane clip-space clipping, pixel/world-unit widths, SDF anti-aliasing, caps, and arc-length dashes), `ExtractEdges`/`ExtractWireframe` mesh extractors, and glTF `ModeLines`/`ModeLineStrip`/`ModeLineLoop` rendering in `scenemodel` (#4256).
