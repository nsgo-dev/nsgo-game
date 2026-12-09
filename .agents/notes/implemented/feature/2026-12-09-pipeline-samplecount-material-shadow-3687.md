# Agent Note: SampleCount on built-in pipelines and shadowed material pipeline

Status: implemented

## Problem

An app composing `DirectionalShadowMap`, a 4x MSAA `HDRTarget`, `BloomPass` and `ToneMapPass` could not reuse `render3d`'s built-in pipelines: the lit PBR, material, extended material and toon pipeline options had no sample count, so their single-sampled pipelines are refused in a 4x pass, and no built-in pipeline shaded a textured `GPUMaterial` with a directional shadow (nsgo-dev/nsgo-game#3687).

## Decision

- `SampleCount int` on `LitPBRPipelineOptions`, `MaterialPipelineOptions`, `ExtendedMaterialPipelineOptions` and `ToonPipelineOptions`, resolved with `ClampSampleCount`, the same clamp `MSAATarget` uses and the one `HDRTarget` matches (2 or more becomes 4 with `Features.MSAA4x`, otherwise 1). `newLitPBRPipeline` takes the count; its fixed-function callers (fog, IBL, clustered, probes, plain) pass 1 and keep their behavior. `UnlitPipelineOptions` already had a raw `SampleCount` and is unchanged.
- `MaterialPipelineOptions.ShadowLayout` with `MaterialShadowGroup = 2`: `materialWithShadow` rewrites the built material source by inserting `ShadowWGSLForGroup(2)` after `MaterialBindingsWGSL`, taking the key light direction from `shadow.to_light` when it is non-zero, and multiplying the direct term by `sample_directional_shadow(in.world_pos, geom_n)`. It applies to the plain, colored and linear variants because all share `materialFragmentShadeWGSL`. It returns an error, which `NewMaterialPipeline` passes on, when the source lacks one of the three lines it rewrites, so a later edit to those lines cannot silently drop the shadow or leave the key light fixed while the shadow follows `DirectionalShadowConfig.Direction`.
- Group 2 is shared with fog and skinning, so those combinations are refused, as `LitPBRPipelineOptions` refuses its group 3 combinations.

## Alternatives considered

1. **Keep the material shader's fixed key light direction and only attenuate it**: no change to lighting. Rejected because a shadow map along any other direction would then shade one side lit and cast its shadow elsewhere; following the shadow's direction keeps the two consistent, and with strength 0 and the default direction the image equals the plain pipeline's (tested).
2. **Shadow on `ExtendedMaterialPipelineOptions` too**: the issue offers either. Not done: the plain material pipeline covers textured glTF metallic-roughness, and the extended shader's group 2 is used by its transmission and other extension bindings, which needs its own layout decision.
3. **Using the raw `SampleCount` like `UnlitPipelineOptions`**: simpler. Rejected because a value of 2 is invalid for the GPU, and `ClampSampleCount` makes a request match the target's own clamp on every device.

## Consequences

- **Benefits**: custom loops reuse the built-in pipelines in MSAA HDR targets, and textured materials get directional shadows without hand-written WGSL.
- **Costs**: a shadowed material draw has neither fog nor skinning; material shaders have no model matrix, so casters must be drawn with the model that matches the world-space mesh.

## Verification

- `pkg/render3d/pipeline_msaa_shadow_test.go`: `TestPipelinesDrawIntoMSAAHDRTarget` draws each pipeline built with `SampleCount: 4` into a 4x `HDRTarget` on the software device without error, and checks that a single-sampled pipeline is refused there. `TestMaterialPipelineReceivesDirectionalShadow` shows the floor under the cube at least 40 luma darker with the shadow, the far floor unchanged, and strength 0 matching the plain pipeline. `TestMaterialShadowFollowsShadowDirection` moves the light to a lower, X/Z-mirrored direction and checks that the shadow lands at the new projected point and that the floor at strength 0 is darker than under the plain pipeline's fixed key light (it fails when the `shadow.to_light` override is removed). `TestMaterialShadowVariantsCompile` builds the linear, vertex color, vertex color linear and 4x MSAA HDR shadow variants, and `TestPipelinesDrawIntoMSAAHDRTarget` also draws the shadowed linear material pipeline with `SampleCount: 4`. `TestMaterialWithShadowRefusesMissingAnchors` checks the anchor error. `TestMaterialShadowLayoutConflicts` covers the refused combinations.
