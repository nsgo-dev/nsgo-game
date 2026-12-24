# Agent Note: Hooked PBR honors NoToneMap, FlatShading and Dithering

Status: implemented

## Problem

#4262 added `Material.NoToneMap`, `Material.FlatShading` and `Material.Dithering`. `MaterialUniforms` packs them as bits 4, 8 and 16 of `visibility.z`. Hooked PBR (`emitHookedPBRForwardWGSL` in `pbr_hooks.go`) uploads the same `MaterialUniforms` as `_r3d_pbr`, but its generated fragment read only the NoFog bit (#5018). The other three flags were ignored without error: a hooked material always went through the pipeline's tone-map operator, always used the interpolated normal, and never dithered.

## Decision

- The generated library now includes `renderStateHelpersWGSL`, and the fragment calls the same `r3d_flat_normal` and `r3d_dither_8bit` helpers that `MaterialWGSL` uses. `compactHookedLibraryWGSL` drops whichever helper a given variant does not call.
- Flat shading replaces `_r3d_geom_n` after the double-sided back-face flip and before the normal map perturbs it. This is the same point where the `Material` path applies it, so lighting, shadows and IBL all see the face normal.
- NoToneMap skips the ACES or Reinhard operator and clamps instead, which is exactly what `ToneMapNone` does. With `LinearOutput` the flag has no effect, because the tone-map resolve that runs later owns the operator.
- Dithering runs after `linear_to_srgb`. It is skipped for `LinearOutput` and `SkipSRGBEncode`, because the 8-bit quantization happens later in both cases. The `Material` path makes the same choice.

## Alternatives considered

### Pass the flags as pipeline options

Adding them to `PBRHookOptions` would compile one pipeline per flag combination. The `Material` path reads them per draw from the uniform it already uploads, and hooked PBR uploads that same uniform, so a runtime branch keeps a single pipeline and matches `Material`.

## Consequences

- With every flag off, the output does not change: the flat and dither branches are skipped, and the clamp under the tone-map guard is what `linear_to_srgb` applied anyway.
- `TestHookedPBRHonorsRenderStateFlags` compiles hooked PBR for six setups and seven output modes. It pins one flat block per variant, one NoToneMap guard per tone-mapped variant, and one dither block for each sRGB-encoded variant only. `TestHookedPBRNoToneMapFlatShadingAndDithering` checks the pixels on the software renderer.
- The hooked full-feature stack grows by the two helpers and three branches. It stays under the 128 KiB limit that `TestPBRHooksFullFeatureStackFitsWGSLLimit` enforces.
