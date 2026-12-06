# Agent Note: Per-material unlit rendering in scenemodel

Status: implemented

## Problem

Material YAML files already parsed and validated `unlit: true` and `shading: unlit` ([material file maps and render modes](../architecture/2026-11-29-material-file-maps-1384.md)), and `pkg/gltf` parsed `KHR_materials_unlit` into `gltf.Material.Unlit`, yet `pkg/scenemodel` ignored all three. Every part in a scene rendered lit under `ShadingLit`, while `SetShading(ShadingUnlit)` switched the entire frame to an editor unlit view that skipped fog and tone mapping. Unlit surfaces such as signage, sky geometry, stylized flat-shaded meshes, baked-lighting assets and Khronos `KHR_materials_unlit` models therefore rendered shaded and shadowed in scene builds (#3216).

## Decision

`scenemodel.Material` carries `Unlit bool`, populated from `rm.Unlit || rm.Shading == "unlit"` in `MaterialFromFile` and from `gm.Unlit` on the glTF path, and included in `materialKey` so an unlit material and an otherwise identical lit material receive distinct `MaterialID`s and renderer cache entries. `shading: toon` remains unmapped.

- `DrawPipeline` sets bit 2 (`unlitPipeline = 4`) when `m.Unlit` is true, returning `0–3` for lit materials and `4–7` for unlit materials across the double-sided (bit 0) × alpha-blend (bit 1) combinations.
- `Renderer` shifts its internal negative-scale winding bit `mirroredPipeline` to `8` (see [negative-scale winding](../bug-fix/2026-12-05-negative-scale-winding.md)), growing `pipes` to `[2][16]*gpu.Pipeline` (`0–7` CCW, `8–15` CW) and `foliagePipes` to `[2][8]*gpu.Pipeline`. `lmPipes` stays `[8]*gpu.Pipeline` (`lmMirroredPipeline = 4`) because unlit parts bypass the PBR lightmap path in `drawResolved`.
- In `ShadingLit`, pipeline IDs with bit 2 set (`4–7`, and `12–15` when mirrored) compile a per-material unlit fragment variant (`materialUnlitFragmentBodyWGSL`) paired with `litFragmentTailWGSL` or `linearFragmentTailWGSL` (when `RendererOptions.LinearOutput` is set), in both storage-buffer and uniform-buffer fallback forms. It computes `base_color * texel + emissive` with the same alpha cutout, visibility-dither and blend handling as `unlitFragmentBodyWGSL`, applies `apply_fog` and `scene_tonemap_srgb` (or linear HDR output), and skips lights, shadows, IBL, probes and lightmaps.
- `SetShading(ShadingUnlit)` keeps drawing every part (`0–7` and mirrored `8–15`) with the whole-frame `unlitShaderWGSL` (no lighting, fog or tone mapping). `PrecompileUnlit`, the pipeline cache and `Retained` device-loss recreation cover all IDs.
- Unlit parts continue to cast shadows according to their object's `castShadow` because `RecordShadows` filters only by blend mode and shadow mask, not by `Material.Unlit`.

## Alternatives considered

- Branch on a flag inside `litFragmentBodyWGSL` instead of compiling separate per-material unlit pipelines: avoids four extra pipelines per shading, but forces every unlit fragment through the full clustered-PBR shader (and keeps `DrawPipeline` unable to group lit vs unlit draws in `render3d.Queue`). Dedicated pipelines keep the unlit fragment stage cheap and preserve queue batching by `PipelineID`.
- Route unlit parts to `render3d.NewUnlitPipeline`: duplicates bind group layouts, draw uniform uploads and fog/tonemapping wiring that `scenemodel.Renderer` already maintains in `buildShaderPreludeWGSL`, and would not share the scene's fog, exposure, tone mapping or visibility-dither path without rewriting `render3d`'s unlit shader.
- Skip fog and tone mapping for per-material unlit surfaces (reusing `unlitFragmentBodyWGSL` directly): breaks visual integration in fogged, exposed or HDR-graded scenes; applying `apply_fog` and `scene_tonemap_srgb` (or linear output) matches Godot's unshaded mode and Blender's emission surfaces while keeping `ShadingUnlit` unchanged as the editor debug view.

## Consequences

Material files (`unlit: true`, `shading: unlit`) and glTF `KHR_materials_unlit` models render without lighting in scenes while sitting naturally in fogged, tone-mapped and HDR-graded frames, preserving alpha mask discard, alpha blending, double-sided culling, negative-scale mirroring and shadow casting. `ShadingLit` compiles one additional fragment shader module and four more non-mirrored pipelines (eight when mirrored parts exist); pipeline caching amortizes this across runs. Callers inspecting `DrawPipeline` now observe IDs `0–7` instead of `0–3`. `shading: toon` remains out of scope and unmapped.

## Testing

`pkg/scenemodel/unlit_material_test.go` verifies `MaterialFromFile` for `unlit: true`, `shading: unlit`, `shading: pbr`, `shading: toon` and omitted fields; distinct `MaterialID`s for lit vs unlit material files and glTF materials; the full `0–7` `DrawPipeline` table; golden renders of the #3216 two-sphere repro (checking every unlit pixel matches `#ff8800` within ±1 while the lit sphere shades), the same scene with linear fog, `ShadingUnlit`, `LinearOutput`/HDR and `nsgotest.NoGPUCompute` fallback; golden renders of a textured unlit plane and the Khronos `UnlitTest` glTF sample; blended unlit depth/compositing, glTF `alphaMode: MASK` + `KHR_materials_unlit` discard, `castShadow: on`/`off` shadow casting onto a lit floor, and mirrored unlit boxes. `pkg/scenemodel/internal_test.go` verifies `unlitPipeline | mirroredPipeline` (`12`) selection.
