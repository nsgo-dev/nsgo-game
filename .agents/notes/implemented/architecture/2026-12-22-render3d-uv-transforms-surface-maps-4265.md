# Agent Note: Per-slot UV transforms, UV2 channels, and lazy-variant surface maps

Status: implemented

## Problem

`render3d.UVTransform` previously lacked rotation and pivot center support, and `scenemodel` baked `KHR_texture_transform` / `TEXCOORD_1` of `baseColorTexture` directly into `Mesh.UVs`, which made it impossible to use distinct UV channels or transforms across BaseColor, MetallicRoughness, Normal, Occlusion, and Emissive slots on the same primitive (#4265). In addition, `AlphaMap`, screen-space derivative `BumpMap`, vertex-stage `DisplacementMap`, `DetailFeature` maps, `AnisotropyFeature.FlowMap`, and per-material `EnvMap` + `EnvMapRotation` overrides had no wired GPU pipeline or CPU parity evaluator, while adding all extra textures unconditionally to existing monolithic shaders would exceed WebGPU's 16-texture-per-stage ceiling and 65,536-byte WGSL budget.

## Decision

Extend `render3d.UVTransform`, `render3d.Material`, and `scenemodel.Material` cleanly while routing materials that use per-slot transforms, `TEXCOORD_1`, or extended surface maps through a lazy-variant pipeline:

- **Affine `UVTransform` & per-slot `MaterialSlotUVs`**: `render3d.UVTransform` adds `Rotation` (glTF `KHR_texture_transform` CCW radians in top-left UV space) and `Center` (default `(0, 0)`), evaluated as `T(Offset) * T(Center) * R(Rotation) * S(Scale) * T(-Center)` and packed into two `vec4<f32>` rows (`row0 = [m00, m01, m02, uvSet]`, `row1 = [m10, m11, m12, mirror]`, where `mirror` holds the [signs of the scale](../bug-fix/2026-12-26-surface-map-normal-tangents-5171.md)) for all 10 texture slots (`BaseColor`, `MetallicRoughness`, `Normal`, `Occlusion`, `Emissive`, `Alpha`, `Bump`, `Displacement`, `Detail`, `FlowMap`).
- **Non-destructive glTF import**: `scenemodel.Build` populates `Material.SlotUVs` for the five core glTF slots and keeps `Mesh.UVs` (`TEXCOORD_0`) and `Mesh.UV2s` (`TEXCOORD_1`) unmutated whenever `EffectiveTexCoord() <= 1`, only falling back to UV baking for `TEXCOORD_2+` and preserving existing animated `KHR_texture_transform` / VRM pointer overrides and `KHR_materials_variants` checks.
- **Lazy-variant WGSL & resource limits**: Both `render3d.SurfaceMapRenderer` (`SurfaceMapWGSL(flags)`) and `scenemodel.Renderer`'s lazy `surfaceMapRendererState` (`sceneSurfaceMapWGSL(flags)`) compile shader variants keyed by active `SurfaceMapFeatureFlags` so unused maps bind zero texture/sampler slots and add zero WGSL bytes. In `scenemodel`, the surface-map path binds a lean `@group(1)` (lights + fog + scene_env + active env cubemap = 1 texture/1 sampler), `@group(2)` (dynamic-offset `SceneSurfaceUniform` + 5 core PBR maps = 5 textures/5 samplers), and optional `@group(3)` (only active extra maps = 0..6 fragment textures and 0..1 vertex texture sampled with `textureSampleLevel(..., 0.0)`), staying within `<= 12` fragment textures/samplers and well under 65,536 WGSL bytes even with every feature active.
- **Dynamic-offset uniform ring & NSGo GPU v0.7.0 safety**: Uniform updates write into a dynamic-offset ring buffer aligned to `max(256, dev.Limits().MinUniformBufferAlignment)` that grows by doubling and defers retiring old buffers and bind groups until `BeginFrame()` or `Close()`, never closing resources mid-encoder or submitting inside `Draw`. All GPU resource creation and cleanup run inside `runInScope` / `ownedChildScope` with `Retained` threaded into all descriptors.
- **CPU parity**: `DisplaceVertex`, `PerturbBumpNormal` (Mikkelsen surface-gradient perturbation guarded against zero derivatives), `BlendDetailAlbedo`, `BlendDetailNormalRNM`, `ApplyFlowMapTangent`, and `EvaluateSurfaceMaterial` mirror the WGSL math on the CPU.

## Alternatives considered

- **Add all surface maps and 20 UV rows into `MaterialWGSL` and `scenemodel`'s monolithic lit shader**: avoids a separate pipeline path. Rejected because `scenemodel`'s default `@group(1)` + `@group(3)` already bind 9+ fragment textures and sit close to WebGPU's 16-texture limit and 65,536-byte WGSL cap, and would penalize ordinary materials that never use extra maps.
- **Bake per-slot UV transforms on the CPU into duplicated vertex attributes**: requires no shader changes for UV transforms. Rejected because a single primitive can assign different transforms to BaseColor, Normal, Occlusion, and Detail maps simultaneously, and baking destroys shared meshes and dynamic transform updates.
- **Compute bump normals in a pre-pass CPU height-to-normal conversion**: avoids `dpdx`/`dpdy` in fragment shaders. Rejected because `BumpScale` and per-slot UV transforms can vary per draw and dynamically per frame, and NSGo's software GPU implements 2x2 quad derivatives cleanly alongside hardware backends.

## Consequences

- **Benefits**: Multi-UV and rotated glTF materials render accurately without mutating `Mesh.UVs`; `AlphaMap`, `BumpMap`, vertex `DisplacementMap`, `DetailFeature`, `AnisotropyFeature.FlowMap`, and per-material `EnvMap` work across both `render3d.SurfaceMapRenderer` and `scenemodel.Renderer` with CPU-vs-GPU parity and zero overhead for standard materials.
- **Costs**: Parts routed through `scenemodel`'s surface-map path are excluded from batch instancing and bind their own lean `@group(1)` (invalidating `st.lightGroup` so subsequent standard PBR draws rebind `r.sceneGroup`), and do not combine with lightmaps, toon shading, or transmission in the same draw.
