### Added

- `game/sceneformat`, `game/scenemodel`, `game/render3d`: wired `environment.ssao` end-to-end — validated `intensity` in `[0, 4]` and `samples` in `{0} ∪ [4, 16]` with matching `scene.v4.json` schema, resolved `Environment.SSAO` / `HasSSAO` with `ForQuality` gating on `preset.Effects`, added `Renderer.RecordDepthPrepass` (opaque single-sampled `FormatDepth32Float` prepass + `render3d.SSAOPass.ComputeAO`) called automatically by `RenderImage`, and darkened only ambient light and probe/sky IBL in clustered and fallback PBR shaders (#3239).
