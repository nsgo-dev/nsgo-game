# Agent Note: scenemodel draws `shading: toon` materials as cel shading

Status: implemented

## Problem

Material YAML files have accepted `shading: toon` and `toon: {bands, rim}` since [material file maps and render modes](../architecture/2026-11-29-material-file-maps-1384.md), and `render3d` implements cel shading (`ToonQuantizeBand`, `EvaluateToon`) in its standalone `ToonRenderer`. `scenemodel.MaterialFromFile` dropped both fields, and `scenemodel.Renderer` drew every lit part through the PBR fragment stage, so a scene authored in YAML could not get cel shading that shares the scene's clustered lights, shadows, fog, exposure and tone mapping (#3217).

## Decision

`scenemodel.Material` gains `Shading MaterialShading` (zero value `MaterialPBR`, plus `MaterialToon`) and `Toon ToonShading{Bands int; Rim float32}`. `MaterialFromFile` maps `shading: toon` with `toon.bands` (0 becoming `render3d.DefaultToonBands`) and `toon.rim`; `shading: unlit` keeps mapping to `Material.Unlit`, which wins over toon. `resource.Parse` already rejects a negative band count and a rim outside 0..1, so `Build` only adds the band range `render3d` can draw (0 or an integer in 2..8). That error comes back like any other error loading the material file, as a `*sceneformat.FieldError` at the object's `material` field, because a `FieldError` path addresses the scene document and `toon` lives in another file.

Cel shading is a renderer-internal pipeline variant, not a `DrawPipeline` bit:

- `partPipeline` sets `toonPipelineBit` (bit 9, 512), above `normalMapPipelineBit` and `coloredPipelineBit`, when `drawsToon` holds (toon, not unlit, not transmissive, no custom shader). `DrawPipeline` is unchanged, so the 128 shared pipeline IDs (`pipelineIDs`), `foliagePipes`, `transPipes`, the SSR and outline indexes and `AppendDrawItems` callers do not grow or move. `pipelineGroup` and `litPipeIndex` strip the bit like the other two.
- `Renderer.toonPipes[colored][litPipeIndex]` holds the lit toon pipelines, made per pipeline group the first time a toon part in that group is prepared in `ShadingLit`, or on `SetShading(ShadingLit)` for the groups the earlier plans recorded in `toonPipeGroups`. A scene without toon parts compiles none. In any other shading toon parts draw through `pipes[shading]` like every other part.
- The toon shader is `buildShaderPreludeWGSL` (storage or fallback lights, plain or vertex-colored vertex stage) plus banded versions of `shade_pbr_layered_spots` and the clustered loops, so spot shadow atlas tiles and spot cookies apply as on PBR parts. Area lights are banded as one-sided point lights at their center. Ambient and `evaluate_probe_irradiance_sh` are added unbanded (multiplied by `ssao_tex` when `environment.ssao` is active, 1.0 otherwise) without specular IBL, the rim is `rim * smoothstep(0.61, 0.69, 1 - N·V)` as in `render3d.DefaultToonMaterial()`, and the lit or linear tail applies fog, exposure and tone mapping.
- The band count, rim and first band edge reach the shader packed into the draw uniform's `visibility.w` (`toonDrawParams`), which PBR parts use for the occlusion strength, and the shadow color and smoothness in its `ext_params` (`toonExtParams`); the layout is in [toon controls](2026-12-10-toon-controls-thresholded-shadows.md). `pbr_params.xy` keep metallic and roughness, because the SSR normal-roughness pass reads roughness from `pbr_params.y` for every opaque part.

How a light's shadow combines with its band changed in [toon controls](2026-12-10-toon-controls-thresholded-shadows.md): the shadow caps the band instead of multiplying N·L before quantization.

## Alternatives considered

- Taking bit 2 (4) of `DrawPipeline` for toon, as the first version of this change did before `Material.Unlit` claimed it: every material with `unlit: true` would have drawn cel shaded. Any other `DrawPipeline` bit would double `pipelineIDs` and every array sized by it for a mode only lit parts use.
- Passing bands and rim in `pbr_params.xy`: SSR would have read the rim strength as roughness and reflected a rim-0 toon surface like a mirror.
- Growing `render3d.PBRDrawUniform` with a toon block: widens every draw buffer and changes `pkg/render3d` for one material mode.
- Pointing the `FieldError` past `material` at `toon/bands`: the path would name keys that do not exist in the scene document.

## Consequences

Toon and PBR parts mix in one pass with clustered lights, directional, point and spot shadows, cookies, probes, fog, exposure and tone mapping, on storage and uniform-buffer fallback devices, mirrored parts and vertex-colored models, and outlines combine with toon surfaces. Not covered: a toon part draws without its normal map and without its occlusion map, and a transmissive toon part, a part with a baked lightmap and terrain foliage keep PBR shading; the docs say so. `pkg/scenemodel/toon_test.go` pins the material mapping, the build error, local material overrides, goldens for 2, 3 and 4 bands, rim and shadow, pixel parity with `render3d.EvaluateToon`, `ShadingUnlit`, mirroring and the fallback shader; `toon_internal_test.go` pins the pipeline bit, lazy creation and the uniform packing.
