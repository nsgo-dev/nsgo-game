# Agent Note: Runtime directional lightmaps, mixed shadowmask lighting, and lightmapped shadow/IBL parity

Status: implemented

## Problem

Baked lightmaps in `render3d` and `scenemodel` decoded flat irradiance only: `PartLightmap.DirectionalTexture` was loaded from `.lightmaps.yaml` but never uploaded or sampled, `sceneformat.LightDoc.Bake` had no `"mixed"` mode for shadowmask baking, and lightmapped PBR pipelines bound neither dynamic directional/CSM shadow maps nor reflection-probe/sky specular IBL, causing visual discontinuities between static lightmapped surfaces and dynamic PBR props.

## Decision

We extend the PBR lightmap pipeline ([PBR lightmaps](2026-11-25-render3d-pbr-lightmaps.md)) and lightmap baker/sidecar ([Lightmap baker and sidecar](../architecture/2026-12-02-lightmap-baker-and-sidecar-1396.md)) with four coordinated contracts:

### Directional lightmaps and energy-conserving normal-map relief

- `PBRLightmapGroup` (`@group(3)`) keeps bindings `0` (`pbr_lm`), `1` (`pbr_lightmap_tex`), and `2` (`pbr_lightmap_samp`) and places the linear `RGBA8Unorm` L1 directional lightmap at binding `7` and linear 4-channel `RGBA8Unorm` shadowmask at binding `8`. Bindings `3..6` remain free so `scenemodel`'s lit decal injection (`withSceneDecalsLightmapWGSL`) composes with zero binding collisions.
- Missing directional lightmaps bind a neutral 1×1 linear fallback `{128, 255, 128, 0}` (`dir = +Y`, `coherence = 0`); missing shadowmasks bind a 1×1 linear white fallback `{255, 255, 255, 255}`.
- Because `lightbake` encodes unit dominant world-space direction in RGB (`dir * 0.5 + 0.5`) and coherence in A (`|L1| / L0`), diffuse modulation computes `mix(1.0, clamp(hl(n, domDir) / max(hl(geomN, domDir), 0.125), 0.0, 2.0), coherence)` where `hl(a, b) = clamp(dot(a, b) * 0.5 + 0.5, 0.0, 1.0)`. Flat un-normal-mapped surfaces (`n == geomN`) evaluate to exact `1.0`, preserving energy conservation and backward compatibility, while normal-mapped surfaces gain directional bump relief plus an optional coherence-weighted dominant-direction GGX specular lobe (`PBRLightmap.DirectionalSpecular`, opt-out via `DisableDirectionalSpecular`).
- `PBRLightmapUniformSize` expands from 192 to 224 bytes to add `dir_params: vec4<f32>` and `shadowmask_targets: vec4<u32>`. Each `shadowmask_targets` lane encodes a light slot (`0` unused, `1+di` directional, `16+pi` point, `32+si` spot), avoiding dynamic vector indexing for WGSL backend portability.

### Mixed lighting and 4-channel shadowmask baking

- `sceneformat.LightDoc.Bake` adds `LightBakeMixed` (`"mixed"`), supported for `directional`, `point`, and `spot` lights (and explicitly refused on `area` lights because `PBRLightmapWGSL` evaluates only directional, point, and spot direct lighting). `render3d.LightmapAtlasDoc` adds optional `shadowmaskPath` and `shadowmaskLights` (up to 4 unique light object IDs) with strict unknown-field refusal, `assetcheck` dimension verification, and deterministic YAML round-trips.
- `lightbake.BakeShadowmask` and `BakeScene` (via a minimal early dispatch when mixed lights are present) exclude mixed lights from bounce-0 direct irradiance (preventing direct diffuse double-counting because mixed lights stay active in real time), include mixed lights in bounces `>= 1` for indirect GI color bleed, and trace static occlusion visibility `[0, 1]` into R/G/B/A shadowmask channels with chart-seam dilation (`dilateShadowmask`).

### Dynamic shadow and specular-only IBL parity in `scenemodel.Renderer`

- `pkg/scenemodel/lightmap_shadowmask.go` packs dynamic directional/CSM shadow bindings (`lm_scene_env`, `shadow`, `csm`, `shadow_map`, `shadow_sampler`) onto Group 1 (`LightGroup`) alongside `r.lmLightBuf` (binding `r.lmLightBuf`'s own projector cookie atlas and tracking its epoch), and appends `render3d.PBRLightmapSpecularIBLWGSL` (bindings `9..13`) onto Group 3 (`PBRLightmapGroup`). Fragment resource usage stays within WebGPU portable limits: 13–14 sampled textures (`<= 16`), 9–10 samplers (`<= 16`), 8–10 uniform buffers (`<= 12`), and `< 65,536` WGSL bytes across all 8 colored/linear/lit-decal variants.
- For directional light 0, real-time CSM/directional visibility combines with baked shadowmask visibility via `min(realtimeVis, bakedShadowmask)` when the scene's primary shadowed directional light is non-static (gating off dynamic directional shadows via `DisableDynamicDirectionalShadow` if the shadow map belongs to a `bake: static` light omitted from `r.lmLightBuf`). Because `csm_shadow_factor` fades smoothly toward `1.0` at the outer edge of the last cascade, dynamic character shadows fade smoothly while baked static shadows persist seamlessly beyond CSM range.
- Reflection-probe and sky IBL on lightmapped parts evaluate only the specular reflection lobe (`evaluate_pbr_lightmap_specular_ibl`), never adding diffuse SH irradiance over the baked lightmap.
- Replaced bind groups are retired until the next `BeginFrame` or `Close` (with a bounded cap in `prepareFrame` only for unframed callers that never call `BeginFrame`) rather than closed mid-encoder; per-part `lmDrawGroup` handles are closed directly inside `releasePart`, and GPU allocations follow NSGo v0.7.0 scope safety (`runInScope`, `dev.IsLost()`, `cx.Disposed()`, `Retained`).

## Alternatives considered

- **Placing directional and shadowmask textures at bindings 3 and 4 of `PBRLightmapGroup`**: rejected because `pkg/scenemodel/decal_lit.go` injects lit decal bindings at `@group(3) @binding(3..6)` and expects `render3d.PBRLightmapWGSL()` to compose cleanly without modifying `decal_lit.go`. Using bindings `7` and `8` avoids collisions across both standalone and decal-enabled pipelines.
- **Dividing Half-Lambert directly by `max(coherence, 1e-4)`**: rejected because `lightbake` stores normalized dominant direction in RGB and coherence in A separately (unlike encodings that pre-multiply RGB by coherence); dividing by small coherence values would amplify flat surfaces by up to `10000x`. Normalizing by `max(hl(geomN, domDir), 0.125)` and mixing with `1.0` by `coherence` guarantees exact unity on flat surfaces and bounded contrast on normal-mapped slopes.
- **Adding a 5th bind group for shadows and IBL**: rejected because WebGPU portable limits cap pipelines at 4 bind groups; packing dynamic shadows into Group 1 and specular IBL into Group 3 stays within 4 bind groups and `<= 16` sampled textures.

## Consequences

- **Benefits**: Normal-mapped static geometry shows directional bump relief from baked lighting; `bake: mixed` lights combine real-time dynamic character shadows inside CSM range with persistent baked static shadows beyond CSM range and crisp real-time specular highlights; metallic lightmapped surfaces match un-lightmapped PBR specular reflections without diffuse IBL double-counting.
- **Costs**: `PBRLightmapUniformSize` grows by 32 bytes (192 → 224 bytes), and `PBRLightmapBindGroupLayout` adds two linear texture bindings (with 1×1 fallbacks when unused). At most 4 mixed lights per atlas receive dedicated shadowmask RGBA channels; additional mixed lights still contribute indirect GI bounce and remain active real-time lights without baked static occlusion.
