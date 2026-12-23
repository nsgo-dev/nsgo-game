### Added

- `resource`, `sceneformat`, `scenemodel`: material files (`*.material.yaml`) and per-object `localMaterial` copies can reference `*.shadergraph.yaml` via `shaderGraph` with typed `params` (including `bool`) and per-object `shaderParams` overrides, rendered by `scenemodel.Renderer` through `render3d.NodeMaterial` (#4790).
- `render3d`, `lightbake`: `ShaderGraph` gains DCC input nodes (`objectPosition`, `generatedUV`, named `vertexAttribute`, and `objectRandom`), and `ShaderGraphEvaluator` evaluates the same validated IR on the CPU in `lightbake.RenderCamera` for rasterizer/path-tracer parity (#4790).
