# Agent Note: custom WGSL shaders light themselves through a scene include

Status: implemented

## Problem

A custom material shader (`resource.Material.Shader`) drew through `render3d.CustomMaterial` with only the camera, its own params and the draw uniform bound, so it could not read the scene's lights, shadows, IBL or fog, and its output went to the target as is: a lit look meant re-implementing PBR, and the shader could not tell whether the target wanted linear color (glow, `LinearOutput`, sRGB-format targets) or display-encoded color (#4242). Texture params were always sampled as stored values, so an albedo map authored in sRGB came out washed out, and `params.color` reached the shader as sRGB components with nothing to decode them.

## Decision

- `pkg/scenemodel/custom_scene.go` declares an opt-in include for WGSL sources that call one of `scene_light_pbr`, `scene_lighting`, `scene_fog`, `scene_output`, `scene_output_linear` or `scene_srgb_to_linear` (matched on the comment-stripped source by `customShaderUsesScene`). The include is the built-in lit shader's own declarations (`render3d.LightWGSL`, the clustered or fallback local-light bindings, fog, the scene env uniform, directional, spot and point shadows, tone mapping, probe IBL from the draw group, the lit-decal functions) rebound from group 1 to `customSceneGroup` (3), so `scene_lighting` calls the same `shade_pbr_clustered_layered_spots_ao` and `evaluate_probe_ibl` the built-in PBR material uses at zero clearcoat and matches it pixel for pixel.
- The renderer binds `r.sceneGroup`, the bind group the built-in lit parts use, at group 3 for such a material (`bindCustomExtraGroup`), and `withCustomScene` sets the material's `ExtraLayout` to `r.sceneLayout`; a shader using the include therefore cannot declare group 3 itself, and its `scene_decals` / `scene_decals_draw` read the decals from the same group instead of the separate decal group.
- The output encoding travels in the scene env uniform's unused `viewport.z` as bits written by `sceneOutputFlags`: tone map (lit, non-linear target), sRGB encode (non-sRGB-format target, not linear output) and unlit (`ShadingUnlit`, where `scene_lighting` and `scene_fog` return their input). `scene_output` applies exposure and tone mapping, then the encode, as the built-in parts do for the same frame, except on an sRGB-format target: the built-in lit shader encodes there too, so the target encodes twice, while `scene_output` leaves the encoding to the target as #4242 asks.
- The include is pruned to the functions reachable from the user's source (`pruneWGSLFunctions`) and stripped of comments, indentation, blank lines and the spaces around punctuation (`compactWGSL`), because NSGo v0.7.0's WGSL front end refused sources over 64 KiB. The pinned NSGo compiles GPU pipelines through `wgsl.CompilePipeline`, bounded at 256 KiB, while the reachable lighting code grew to about 66 KB in the worst case (every include function with lit decals) as main added lighting features, so `TestCustomScenePreludeFitsWGSLLimit` caps the include at 192 KiB, leaving a shader at least 64 KiB; `TestCompactWGSLKeepsTokens` checks that the squeezing never joins two tokens.
- `Build`'s compile check compiles every variant a scene-include shader can take (clustered and fallback local lights, with lit decals when the shader calls them), so a name clash with the include fails at `Build`, not at first draw.
- `resource.ShaderParams.Textures` holds `ShaderTexture{Path, ColorSpace}`. YAML accepts the old plain path and a `{path, colorSpace}` mapping with `srgb` or `linear`; a texture without a color space is written back as a plain path, so existing files round-trip unchanged. `srgb` makes `acquireTexture` create an sRGB-format texture, as it does for built-in base color maps, and adds one byte to the material's key hash only when set, so existing materials keep their cache keys. `colorSpace: srgb` together with `params.texturePrecision` is refused at load, since render3d only decodes sRGB from 8-bit uploads.

## Alternatives considered

- **A separate scene bind group with only lights and fog, built for custom shaders**: it would keep group 3 free for user bindings, but would duplicate the shadow, cluster and decal resources and drift from the built-in path; binding the existing group gives identical lighting for free.
- **Passing the encoding as a WGSL override constant or a per-material uniform**: overrides would need a pipeline per target format and shading mode, and a material uniform would have to be rewritten per frame; the env uniform is already per frame and per target.
- **Always prepending the include to every custom WGSL shader**: it would cost WGSL source budget and compile time and reserve names in shaders that never asked for the scene, and change their bind group layout; matching the calls keeps existing shaders byte for byte the same.
- **Kage builtins for the same functions as well**: Kage authors would get the same lighting, but the issue asks for a WGSL include and Kage would need its own builtin surface; Kage has no counterpart for now.

## Consequences

- A custom WGSL material can be lit exactly as the built-in PBR material under the scene's lights, with or without `environment.glow`, and writes correct color on 8-bit, sRGB-format and HDR targets.
- A shader using the include gives up group 3 and the names the include declares, documented in `docs/public/{en,zh}/scenemodel.md`; the include only exists in the fragment stage.
- The pruning and compaction keep the include well inside the 256 KiB WGSL pipeline limit of the pinned NSGo; `compactWGSL` could go if the limit is lifted, and pruning still keeps compile time down.
- `ShaderParams.Textures` changed element type from `string` to `ShaderTexture`, which Go callers of `pkg/resource` must follow (`pkg/editor`, `pkg/editor/thumbcache`, `pkg/sceneformat` were updated).

## Verification

- `go tool nsgo test ./pkg/scenemodel`: `TestCustomShaderSceneLightMatchesBuiltin` renders a sphere on a floor under a shadowing sun, a point lamp, sky light and fog with the built-in PBR material and with a custom shader calling `scene_light_pbr` + `scene_output`, on the full and no-GPU-compute (fallback lights) devices, with and without glow, lit and unlit, and requires a per-channel difference of at most 2, and that removing the lights changes the lit frame; `TestCustomShaderSceneOutputLinear`, `TestCustomShaderSceneOutputSRGBTarget`, `TestCustomShaderSRGBTextureParam`, `TestCustomShaderSceneDecalsMatchBuiltin`, `TestCustomShaderSceneNameClash` and `TestSceneOutputFlags` cover encoding, sRGB textures, decals and errors.
- `go tool nsgo test ./pkg/resource`: `TestShaderTextureColorSpace`, `TestShaderTextureRefusesInvalidForms` and the format conformance file `testdata/team.material.yaml`.
