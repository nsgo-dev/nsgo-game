# Agent Note: Material file blend modes in 3D

Status: implemented

## Problem

A material file's `blend` (`resource.Material.Blend`, a canvas composite operation) drew on 2D sprites only. `scenemodel.MaterialFromFile` ignored it, so a 3D part asking for additive glow or a multiply shadow decal drew with plain alpha blending (nsgo-dev/nsgo-game#3705).

## Decision

- **Three modes reach 3D.** `MaterialFromFile` maps `lighter` to `MaterialBlendAdd`, `multiply` to `MaterialBlendMultiply` and `screen` to `MaterialBlendScreen` on the new `Material.Blend`, and sets `render3d.AlphaBlend` whatever `alpha.mode` says. Every other composite operation (`overlay`, `xor`, `destinationOut` and the rest) leaves `MaterialBlendNormal`, because fixed-function blending cannot express it without reading the destination in the shader.
- **Blend modes ride on `AlphaBlend`.** `Renderer` applies `Material.Blend` only to parts whose `AlphaMode` is `render3d.AlphaBlend`, so the existing blended path does everything else: `drawBlendMode` puts them in the transparent pass, `render3d.Queue` sorts them back to front with the other blended parts, `DrawPipeline` gives them the blend bit (no depth writes unless `depth.write: on`), and outlines, SSR and the auxiliary passes treat them as they treat blended parts. `DrawPipeline` and the pipeline arrays are unchanged.
- **Variants are copies of the alpha-blended pipeline.** Every built-in part pipeline is created through `Renderer.createPartPipeline` (`pkg/scenemodel/blend.go`), which remembers the description of each one whose color target blends. `drawResolved` passes the pipeline it picked through `blendPipeline`, which returns it unchanged for `MaterialBlendNormal` and otherwise returns a copy of its description with the blend mode's state, made on first use and cached per base pipeline and mode in `Renderer.blendPipes`. This covers the lit, unlit, vertex-colored, normal-mapped, feature and toon families without a new `PipelineID` bit. Custom shader materials take the same state through `customShaderDescFromMaterial`, and `customShaderKeyHash` mixes `Blend` in only when it is set, so existing keys stay the same.
- **Blend equations assume straight alpha**, which is what the scene fragment stages write: add is `gpu.BlendAdditive()` (src·a + dst), multiply is `gpu.BlendMultiply()` (src·dst) and screen is src·(1 − dst) + dst. Multiply and screen cannot apply the surface's alpha without a premultiplied fragment output, so they use the color at full strength; the docs say so.
- Transmissive parts and baked-lightmap parts keep `MaterialBlendNormal`: their pipelines come from `transmission.go` and `render3d.NewPBRLightmapPipeline`, which take no blend state.

## Alternatives considered

- **New `DrawPipeline` bits for the blend mode**: keeps pipeline selection in one integer and lets `Prepare` create every variant ahead of drawing, but it doubles or quadruples every pipeline array (`pipes`, `coloredPipes`, `normalPipes`, the feature and toon arrays) and every `ensure*PipelineGroups` loop for a feature few scenes use. Deriving variants from the recorded description touches the creation sites once and the draw path once.
- **Premultiply the fragment output for blend-mode parts**, so multiply and screen fade with alpha: correct for translucent multiply, but every fragment tail (lit, linear, unlit, toon, feature, normal-mapped, the render3d shaders) would need a branch on a new uniform bit. Kept for a later change if translucent multiply is needed.
- **Map more composite operations** (`lighten`/`darken` through `BlendMax`/`BlendMin`): expressible, but the issue asked for add, multiply and screen, and their alpha behavior would be another special case to document.

## Consequences

- **Benefits**: a material file with `blend: lighter` glows additively in 3D, with sprites, custom shaders and 3D parts reading the same field. Scenes without a 3D blend mode make no variant and render byte for byte as before (existing goldens unchanged).
- **Costs and known limits**: a variant is created inside `drawResolved` on the first frame that draws it, a one-time pipeline creation during pass recording; if creation fails the part is skipped for that frame. Multiply and screen ignore alpha, and blending happens on the display-encoded colors the scene pipelines write, as alpha blending already does.

## Verification

`pkg/scenemodel/material_blend_test.go` checks the mapping, the blend equation of each mode against an unlit background, back-to-front ordering with an alpha-blended part, byte-identical output without a 3D blend mode, and the `testdata/golden/material_blend_modes.png` golden (64x36, `AssertGoldenTolerant` with each channel within 3 and 0.5% of pixels); `material_blend_internal_test.go` checks that variants are made only on demand and that custom shader materials use the blend state.
