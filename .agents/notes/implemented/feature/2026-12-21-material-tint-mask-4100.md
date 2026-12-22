# Agent Note: Tint mask and per-region tint colors in PBR materials

Status: implemented

## Problem

Team colors, dyes and character customization need one texture recolored by a few runtime colors. Without engine support, every palette is its own base color texture, or every game writes a custom shader and loses the built-in PBR path (#4100).

## Decision

- **Formula**: `base.rgb *= Π_i (1 + mask_i × (color_i − 1))` over the mask's red, green, blue and alpha channels, mask clamped to [0, 1], applied to the sampled base color before alpha testing and lighting. It is the multiplicative form of `lerp(1, color_i, mask_i)` from the issue: white colors multiply by exactly 1.0, so a white palette is bit-identical to no mask on every path, and overlapping regions compose by product. `render3d.ApplyTintMask` is the CPU reference and `apply_tint_mask` in `render3d.TintMaskWGSL` the shader, in the same float32 order; the CPU form rounds the product before the sum so no fused multiply-add changes the result.
- **Format**: `tintMask: {texture, colors}` in material files, `colors` at most four CSS colors converted from sRGB to linear light, white when unset. The mask is linear data. It is refused alongside `shader`, cloned, counted as an image dependency, reference and thumbnail cache dependency, cleared with the other built-in shading in the editor, and merged field by field on local material hot reload like `heightMap`.
- **render3d**: `MaterialFeatures.TintMask` (`TintMaskFeature`: texture, sampler, four linear colors). `GPUMaterial` always binds a mask (the white fallback when unset) and a 64-byte `MaterialTintUniformSize` color buffer at `MaterialGroup` bindings 11–13, and every shader built from `MaterialBindingsWGSL` samples the base color through `material_sample_base_color`. `GPUMaterial.Update` rewrites only the color buffer, so the bind group survives a color change, and refuses a different mask texture or sampler like any other binding change. `EvaluateMaterial` tints `BaseColorSample` when `HasTintMaskSample` is set.
- **scenemodel**: a part with `TintMaskTexture` draws on its lit feature pipeline, as rim or sheen do. The mask becomes a fourth layer of the part's lobe map array ([2026-12-12-material-sheen-subsurface-3903.md](2026-12-12-material-sheen-subsurface-3903.md)), its layer number in the unused `backlight.w` of the feature uniform. The array is RGBA8 sRGB, so the mask's red, green and blue are stored through `lobeMaskSRGB`, the sRGB byte whose decoding is nearest the linear value, exact at 0 and 1. Its mips are box filtered from the linear bytes and encoded per level (`lobeMapMipChain`), since averaging encoded bytes would weaken partial coverage at a distance. The four colors follow `PBRDrawUniform` in the part's draw buffer (`tintDrawUniformSize`, lobe-mapped parts only, the LOD cross-fade draw buffer included), which `uploadDraw` re-encodes every frame from `Material.TintMask.Colors`, so changing them recolors a registered part without registering it again.

## Alternatives considered

- **A new mask texture binding in scenemodel's feature pipelines**: simpler sampling and no sRGB round trip, but the normal-mapped lobe-mapped variant with lit decals already samples 16 textures, WebGPU's per-stage limit, so the mask has to share the lobe array.
- **Colors in the feature uniform**: one buffer fewer per part, but the feature uniform belongs to the material slot, shared by every part that uses the material, so a per-part color change would need a material per instance; the draw buffer is per part and already rewritten each frame.
- **A blend form `mix(base, base × color, mask)` per region, summed**: equivalent for one region, but overlapping masks would double-tint or need normalizing; the product stays bounded and leaves white an exact identity.
- **Per-object colors in scene documents**: an `ObjectDoc` override would let one material file serve many differently colored objects, but it adds a scene format field and a merge rule for something games set at run time; a material file per palette or `Material.TintMask.Colors` covers the issue.

## Consequences

- **Benefits**: one greyscale texture and a mask serve any number of palettes, recolored at run time on `GPUMaterial` and in `scenemodel` without new pipelines, bind groups or textures per color.
- **Costs and known limits**: `GPUExtendedMaterial` (clearcoat, transmission) ignores the mask, and the scenemodel feature pipeline a tinted part draws on shades no clear coat. Unlit, toon, transmissive and lightmapped parts, terrain, the path tracer and `ExportGLB` ignore it, and `ExportGLB` reports it as a dropped property. Between 0 and 1 the scenemodel mask is quantized to sRGB steps, within half a step of the linear value. Every lobe-mapped part's draw buffer grows by 64 bytes, tinted or not.

## Verification

- `go tool nsgo test ./pkg/render3d -- -run Tint`: `ApplyTintMask` is an identity for white colors and scales one region proportionally to its mask, `EncodeTintColors` writes four vec4s with non-finite channels as 1, validation refuses colors outside [0, 1] and stale handles, and `MaterialWGSL` on the software GPU draws white colors pixel-identical to no mask, matches `EvaluateMaterial` within 3/255 at a masked pixel for two colors set through `Update` on the same bind group, leaves unmasked pixels unchanged, and refuses a different mask texture.
- `go tool nsgo test ./pkg/scenemodel -- -run 'Tint|Lobe'`: a card with a white tint mask draws the same pixels as without one, a red first region recolors only the masked half, setting `Material.TintMask.Colors` to blue recolors it on the next frame, a grey tint darkens both draws of a part cross-fading between LODs, and the lobe-mapped variants still compile with normal maps and lit decals.
- `go tool nsgo test ./pkg/resource ./pkg/sceneformat -- -run Tint`: parsing, round trip, validation fields, deep clone and local material hot reload keeping a locally edited color while taking the file's new texture.
- `go run ./tools/gameschema -check`.
