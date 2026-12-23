# Agent Note: Every lit PBR shader honors FlatShading and Dithering

Status: implemented

## Problem

#4262 added `PBRMaterial.FlatShading` and `PBRMaterial.Dithering` (bits 21 and 22 of `PBRDrawUniform.visibility.y`) by editing `litPBRFragmentHeadWGSL` and the `LitPBRWGSL` / `LitPBRFogWGSL` endings only. Every other lit PBR module had its own copy of the fragment preamble or ending, so it ignored one or both flags without error:

- The directional, spot, spot-atlas, point, point-atlas, VSM and cascaded shadow heads and `clusteredLitFragmentWGSL` never computed a flat normal.
- The skinned, morph, morph-skinned, IBL, probe-IBL, scalable-skinned and instanced-skinned sRGB endings never dithered.
- `LitPBRIBLWGSL` and `LitPBRProbeIBLWGSL` evaluated image-based lighting with the interpolated normal, so flat shading changed only the direct light. The `Material` path uses the flat normal for everything.

The vertex-colored head and the instanced-morph shaders had the same gap and were fixed first in #5001.

## Decision

- `light.go` owns the shared pieces: `litPBRFlatDerivativesWGSL` (the `dpdx`/`dpdy` calls, run first while control flow is uniform), `litPBRFragmentNormalWGSL` (dissolve discard, `shade_n`, `view_dir`), `litPBRFragmentPreambleWGSL` (open, derivatives, alpha-hash discard, normal step), `litPBRDitherWGSL` and `litPBRSRGBEndingWGSL`.
- Every shadowed head and the clustered head start from `litPBRFragmentPreambleWGSL` and pass `shade_n` wherever they passed `in.world_normal`, including the shadow-sampling normal. This matches the `Material` path, which samples shadows with its flat `geom_n`.
- The IBL and probe-IBL modules pass `shade_n` to `evaluate_ibl_clearcoat` / `evaluate_probe_ibl_clearcoat`.
- The scalable and instanced skinned head keeps its own normal-map tangent frame and replaces its `geom_n` with `r3d_flat_normal` before perturbing it, as the `Material` path does.
- Linear-output variants flat-shade but do not dither, because they write to an HDR target and the 8-bit quantization happens later, in the tone-map resolve.

## Alternatives considered

### Patch each shader's own copy of the preamble

This is the smaller diff, but it is the duplication that let #4262 miss these shaders in the first place. With shared constants, the next per-material flag has one place to go.

### Add a WGSL helper function for the sRGB ending

A function in `renderStateHelpersWGSL` would also reach the `Material` shaders and the `scenemodel` sources that embed those helpers, where it would sit unused and count against their size budgets. A Go string constant is spliced only into the lit PBR modules.

## Consequences

- `TestLitPBRModulesHonorRenderStateFlags` lists every lit PBR module and compiles it. It checks that each one branches on flat shading, that modules built on the preamble have no `in.world_normal` left outside the normal step, and that only the sRGB modules dither. A new lit PBR module must be added to `litPBRModules`.
- With the flags off, the output does not change: `shade_n` is `in.world_normal`, and the dither branch is skipped.
- `scenemodel` builds its own lit shaders from `LightWGSL`, `ProbeIBLWGSLForGroup` and the shadow function libraries. This change leaves all of those untouched, so `scenemodel` shader sizes and `stripWGSLFunctions` lists are unaffected.
