# Agent Note: Environment SSAO in scenemodel.Renderer

Status: implemented

## Problem

`environment.ssao` (`radius`, `intensity`, `samples`) was added to version 4 scenes in #1388 / #2261, but validation only checked finiteness and non-negativity, `scenemodel.Build` ignored `doc.SSAO`, and `scenemodel.Renderer` never ran an SSAO pass or applied ambient occlusion to ambient light or probe/sky IBL. Headless renders through `scenemodel.RenderImage` and custom loops using `scenemodel.Renderer` therefore showed no contact shadows in corners or under objects, and invalid values outside `render3d.SSAOConfig.Validate` ranges were accepted silently by `sceneformat.Parse`.

## Decision

Wire `environment.ssao` across `pkg/sceneformat`, `pkg/render3d` (WGSL only), and `pkg/scenemodel`:

- **Validation & JSON Schema**: `pkg/sceneformat/scene3d.go` rejects `intensity` outside `[0, 4]` and `samples` outside `{0} ∪ [4, 16]` with field-path errors (`environment.ssao.intensity`, `environment.ssao.samples`). `SceneSchema` (`pkg/sceneformat/schema.go`) and `tools/gameschema` emit matching draft-07 constraints (`maximum: 4` and a `oneOf` covering `const: 0` or `[4, 16]`) into `website/public/schemas/scene.v4.json`.
- **Environment resolution & quality gating**: `buildEnvironment` maps `doc.SSAO` into `Environment.SSAO render3d.SSAOConfig` and `Environment.HasSSAO bool`, starting from `render3d.DefaultSSAOConfig()` and overriding non-zero `radius`, `intensity`, and `samples`. `Environment.ForQuality(preset)` turns `HasSSAO` off when `preset.Effects` is false (`quality.Low`) and leaves it on for `Medium` and `High`, without adding a new field to `quality.Preset`.
- **Ambient and IBL-only occlusion**: `pkg/render3d/light.go` and `pkg/render3d/clustered.go` add `shade_pbr_layered_spots_ao`, `shade_pbr_layered_ao`, `shade_pbr_clustered_layered_spots_ao`, and `shade_pbr_clustered_layered_ao` (both clustered and uniform-buffer fallback WGSL) scaling only `lights.ambient.xyz * base_color` by `ao`, while keeping existing WGSL signatures as wrappers with `ao = 1.0`. `scenemodel`'s lit mesh (including normal-mapped and `COLOR_0` vertex-colored variants), foliage, fur, and terrain shaders sample the AO texture at `in.clip.xy * scene_env.viewport.xy` (keeping `scene_env.extra.yz` dedicated to `ShadingDepth` near/far), multiply with any glTF material occlusion map, and pass the combined `ao` to both `shade_pbr_clustered_layered_spots_ao` and `evaluate_probe_ibl`.
- **Opt-in depth prepass & zero-regression fallback**: `Renderer.RecordDepthPrepass(target)` lazily creates a single-sampled `FormatDepth32Float` texture (sized by `SetViewport`), opaque depth prepass pipelines (vertex-only for solid opaque meshes, terrain chunks, fur ribbons, and opaque foliage; fragment-discard alpha-aware pipelines honoring alpha-mask cutouts, alpha-hash dithering, visibility dissolve, `COLOR_0` alpha, face culling, mirrored winding, and depth-write state), and a `render3d.SSAOPass` configured with the prepared camera's projection (`render3d.SSAOConfigFromCamera` semantics so perspective, orthographic, and region cameras match depth). `Prepare` resets the scene bind group to a 1×1 linear white AO texture every frame, so scenes without `ssao`, `ShadingUnlit` and auxiliary AOV passes (`ShadingDepth`, `ShadingNormal`, `ShadingObjectID`), and caller-driven loops that never call `RecordDepthPrepass` render byte-identically to before. `RenderImage` calls `RecordDepthPrepass` automatically on both its direct (with or without SSR) and HDR paths.

## Alternatives considered

### Post-pass multiply with `SSAOPass.Apply`

Multiplying the computed AO texture into the final rendered color via `SSAOPass.Apply` would avoid modifying the clustered shading WGSL. Rejected because `scenemodel.Renderer` writes tone-mapped sRGB directly in the lit fragment shader, so a post-pass multiply would darken directly sunlit surfaces and operate on post-tonemap sRGB values rather than linear ambient and IBL radiance.

### Running `RecordDepthPrepass` automatically inside `RecordScene`

Calling `RecordDepthPrepass` inside `RecordScene` would enable SSAO automatically for `RecordScene` callers. Rejected to keep `RecordDepthPrepass` explicitly opt-in for caller-driven render loops (matching `RecordShadows` and preserving byte-identical behavior for loops that do not call `RecordDepthPrepass`), while `RenderImage` calls `RecordDepthPrepass` explicitly on both its direct and HDR paths.

## Consequences

- **Benefits**: Headless `RenderImage` renders and opt-in `Renderer` loops gain physically grounded contact shadows on ambient light and IBL for both perspective and orthographic cameras, compatible with MSAA (because the prepass depth is single-sampled) and `nsgotest.NoGPUCompute`, with deterministic golden coverage (`pkg/scenemodel/testdata/golden/ssao_corner.png`).
- **Costs**: Scenes with `environment.ssao` that call `RecordDepthPrepass` incur an opaque depth prepass (vertex-only for solid opaque draws; fragment-discard with a base-texture sample for alpha-mask, alpha-hash, and visibility-dithered draws) and `SSAOPass.ComputeAO` pass (raw AO + bilateral blur).
- **Related notes**: Builds on `.agents/notes/implemented/architecture/2026-11-29-postfx-scene-settings-1388.md` (which defined `environment.ssao` in the scene format) and `.agents/notes/implemented/feature/2026-11-24-render3d-post-processing.md` (which implemented `render3d.SSAOPass`).
