# Agent Note: Alpha-masked and alpha-hashed parts cast cut-out shadows

Status: implemented

## Problem

Every rasterizer shadow depth pass (`DirectionalShadowMap`, `CascadedShadowMap`, `SpotShadowMap`, `SpotShadowAtlas`, `PointShadowMap`) was a vertex-only pipeline that wrote depth for the whole caster mesh, and the caster API took only a mesh and a matrix. `scenemodel.Renderer.RecordShadows` left out blended parts only, so a `cutout` or `hash` part's main pass showed its holes while every shadow map saw a solid surface: in #3800's repro the floor under a card's transparent half read 411 (R+G+B) against 765 on open floor. The path tracer has let shadow rays through alpha since #3780, so the two renderers disagreed.

## Decision

- `render3d.ShadowCutout` describes a cut-out caster's alpha the way the main pass computes it: base color texture and sampler (white when nil), base alpha, cutoff, hash, UV transform and triplanar box projection. `ShadowCutoutMesh` is a sealed interface over `*GPUMesh` and `*GPUColoredMesh`; a colored mesh's vertex alpha multiplies the caster's alpha.
- Each shadow map has `DrawCutoutCaster`, which draws through `shadowCutoutCasters` (`pkg/render3d/shadow_cutout.go`). It owns a second caster bind group over the map's existing caster buffer, a texture/sampler layout, and pipelines with a fragment stage `fs_shadow_cutout` that discard below the cutoff and at or below the main pass's alpha-hash threshold evaluated at the shadow-map texel. All of them, and the texture bind groups (cached by texture and sampler, dropped once either is closed), are created on a map's first cutout caster; the vertex-only pipeline and `DrawCaster` stay as they were.
- The cutout params (32 bytes) follow the caster's matrices in the same dynamic-offset slot: the directional slot alignment rises to fit 96 bytes, the cascaded caster stride to fit 96, and the local maps' 256-byte slots already fit 160. The params reach the fragment stage as varyings, so one fragment shader serves every map and the fragment stage binds only the texture group.
- `CascadedShadowMap` now tracks the pipeline its pass has set, because a cutout caster switches it: `DrawCaster` and `DrawCasterGroup` set the depth pipeline and rebind the active cascade's group after a cutout caster. A cutout caster takes its own slot keyed by model and encoded cutout, so it is reused across cascades.
- `RecordShadows` routes every `BlendAlphaMask` part (cutout or hash) to `DrawCutoutCaster` with its material's texture, sampler, alpha, cutoff, hash, UV transform and triplanar flag, and its colored mesh when it draws vertex colors, keeping its shadow mode and winding. A frame capture labels those draws `shadow_cutout` with an `alpha_mask` blend state and a `.cutout` pipeline key.

## Alternatives considered

- One shadow pipeline with a fragment stage for every caster: simpler, but every opaque caster would pay for a fragment stage and a texture bind, and the issue requires opaque casters to keep the vertex-only pipeline.
- A caller-owned texture bind group passed in `ShadowCutout`: no cache in the map, but `scenemodel` would have to create and free a bind group per material per shadow map type, and each map's layout object differs.
- Cutout params in a per-material uniform buffer bound with the texture: no varyings, but a part's alpha comes from its own material and object and changes at run time, so a shared buffer would have to be rewritten per draw.
- `textureSample` with derivatives instead of `textureSampleLevel(…, 0)`: matches the main pass's mip choice, but the triplanar branch is not uniform control flow, and sampling all four projections unconditionally quadruples the cost on the software rasterizer.

## Consequences

- The repro's floor reads 765 under the transparent half and 411 under the opaque half for the single map, cascades, spot and point lights, and an alpha-hashed card at opacity 0.5 lets 0.49 to 0.50 of the light through in linear radiance. Raster and path tracer agree on the floor seen through the card.
- Cut-out shadows ignore the visibility dissolve the main pass applies through `fade`, and sample mip level 0, so a distant mipmapped cutout's shadow can be slightly sharper than its main-pass silhouette.
- On a device whose uniform alignment is below 96 bytes, the directional caster buffer and the cascaded caster stride grow to the next alignment step.
- Testing: `TestShadowCutoutCasters` (render3d, internal) counts depth texels for opaque, half-cut, hashed and vertex-alpha casters in every map and checks that only cutout casters create pipelines; `TestCutoutCastsCutoutShadow`, `TestAlphaHashCastsPartialShadow`, `TestCutoutShadowMatchesPathTracer` and `TestShadowPassesDrawOnlyMaskedPartsAsCutouts` (scenemodel) cover the repro, the hash transmission and determinism, the path tracer and the frame capture.
