### Fixed

- `game/pkg/scenemodel`: `Renderer.RecordDepthPrepass` counts its SSAO depth prepass draws in the frame's `RenderStats` totals and in the new `DepthPrepassDraws`, `DepthPrepassTriangles` and `DepthPrepassVertices`, reported by `Plan().Stats`, `ImageRenderer.LastStats`, the editor viewport stats and the MCP perf readout (#4027).
