### Added

- `pkg/render3d`: `CSMWGSLAt(group, baseBinding)` so custom textured PBR shaders can pack CSM shadow bindings into a shared bind group within WebGPU's 4-group limit.
- `pkg/render3d`: `SplitMeshSpatialXZ`, `StaticShadowGrid` (`BuildStaticShadowGrid`, `DrawCascade`), and `VisibleByScreenRatio` for large static-scene frustum culling and merged shadow-cascade batching.
- `pkg/render3d`: `SSAOConfig.HalfRes` option to evaluate SSAO and bilateral blur at half resolution before bilinearly compositing onto full-resolution color.
