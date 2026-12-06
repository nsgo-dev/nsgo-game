# Agent Note: Clearcoat shading from material files and glTF KHR_materials_clearcoat in scenemodel.Renderer

Status: implemented

## Problem

`render3d` has supported `KHR_materials_clearcoat` on CPU (`EvaluatePBR`, `ShadePoint`, `EvaluateMaterial`) and in `GPUExtendedMaterial` since [render3d clearcoat and transmission](2026-11-25-render3d-clearcoat-and-transmission.md), but scene files could not reach it: `resource.Material` carried clearcoat fields that no renderer read, `scenemodel.Material` dropped `gltf.Material.Clearcoat`, and `render3d.NewPBRDrawUniform` silently dropped `PBRMaterial.Clearcoat`, `ClearcoatRoughness`, `Transmission`, and `IOR` when packing per-draw uniforms for `LitPBRWGSL` and `scenemodel.Renderer`.

## Decision

Clearcoat is wired end to end through the shared per-draw PBR uniform block and lit WGSL helpers so material files, glTF models, `render3d.LitPBR*WGSL` pipelines, and `scenemodel.Renderer` all shade the same GGX coat layer:

- `resource.Material` already carries `clearcoat` and `clearcoatRoughness` (finite in `[0, 1]`, defaulting to `0`, refused alongside `shader`, merged by `sceneformat.syncLocalMaterial`) from [clearcoat resource fields](2026-12-06-clearcoat-resource-fields.md); this change is what draws them.
- `scenemodel.Material` adds `Clearcoat` and `ClearcoatRoughness float32`, populated by `MaterialFromFile` and `gltfMaterial` (when `gm.Clearcoat != nil`; 0 otherwise).
- `render3d.PBRDrawUniform` appends an `ext_params: vec4<f32>` block at byte offset 208 (`PBRDrawUniformSize` grows from 208 to 224 bytes, following [material UV transform](2026-12-05-material-uv-transform-3200.md)): `x = Clearcoat`, `y = ClearcoatRoughness`, `z = Transmission`, `w = effective IOR` (default 1.5 when < 1 or non-finite). `NewPBRDrawUniform` copies all four fields so no `render3d.PBRMaterial` field is silently dropped, enforced by a reflection test over every exported field of `PBRMaterial`. Every `struct PBRDrawUniform` declaration in `render3d` (`litPBRDeclarationsWGSL`, `litPBRColoredPreludeWGSL`, `customPBRDrawWGSL`) and `scenemodel` (`renderer.go`, `renderer_terrain.go`) declares both `uv_transform` and `ext_params`.
- `render3d.LightWGSL` adds `pbr_brdf_clearcoat` and `shade_pbr_clearcoat_layered`; `Clustered*WGSL` (both storage-buffer and uniform-fallback variants) adds `cluster_light_radiance_clearcoat` and `shade_pbr_clustered_clearcoat_layered`; `ProbeIBLWGSL` and `IBLWGSL` add `evaluate_probe_ibl_clearcoat` and `evaluate_ibl_clearcoat`. Every helper gates coat evaluation behind `if (cc <= 0.0)` and delegates straight to the existing base function when clearcoat is zero, keeping uncoated draws bit-for-bit identical. When `cc > 0`, the coat uses a GGX specular lobe with `F0 = 0.04` on the geometric normal and attenuates the base direct, ambient, and IBL terms by `1 - cc * F_cc(N·V)` (emissive is unattenuated), matching `render3d.EvaluatePBR`, `ShadePoint`, and `ExtendedMaterialLitWGSL`.
- Lightmapped parts in `scenemodel.Renderer` draw through `render3d.NewPBRLightmapPipeline`, which binds `GPUMaterial` rather than `GPUExtendedMaterial` and does not carry clearcoat; clearcoat is documented as ignored on lightmapped parts.
- Transmissive parts in `scenemodel.Renderer` draw through the scene-local `TransPBRDrawUniform`, which appends `trans_params` after the PBR draw uniform at `render3d.PBRDrawUniformSize`; its WGSL struct therefore declares `ext_params` before `trans_params` so the transmission factor stays at the offset `encodeTransDrawUniform` writes it to (`TestTransDrawUniformWGSLPlacesTransParamsAfterPBRDrawUniform` pins this). The transmissive shader does not shade the coat, so clearcoat is ignored on transmissive parts as on lightmapped ones.
- The clearcoat spot-light paths sample the spot projector cookie as the uncoated paths do, so a coated surface under a projector spot keeps the cookie pattern.
- Clearcoat texture maps (`clearcoatTexture`, `clearcoatRoughnessTexture`, `clearcoatNormalTexture`) stay out of scope for follow-up work (see also [scenemodel glTF material maps](2026-11-29-scenemodel-gltf-material-maps.md)).

## Alternatives considered

- Packing `clearcoat` and `clearcoatRoughness` into `pbr_params.zw`: rejected because `scenemodel.Renderer` already repurposes `pbr_params.z` for `AlphaCutoff` and `pbr_params.w` for `DoubleSided`, and overloading those lanes would break cutout and double-sided draws.
- Using a scenemodel-local uniform block instead of extending `render3d.PBRDrawUniform`: rejected because `render3d.NewPBRDrawUniform` silently dropping `PBRMaterial.Clearcoat`/`ClearcoatRoughness` was a trap for all `LitPBRWGSL` callers, and adding one 16-byte `vec4<f32>` to the shared block fixes every `LitPBR*WGSL` pipeline (plain, fog, shadow, spot/point shadow, CSM, IBL, probe IBL, skinned, clustered, fallback) and `scenemodel.Renderer` together.
- Switching `scenemodel.Renderer` to `GPUExtendedMaterial` for every part: rejected because `scenemodel` uses per-draw `PBRDrawUniform` + clustered lighting + probe IBL + tone mapping in one pass; moving to `GPUExtendedMaterial` would multiply bind groups and duplicate the clustered/probe/tonemap pipeline before texture maps are even wired.

## Consequences

Car paint, lacquered surfaces, and Blender-exported glTF models with `KHR_materials_clearcoat` now render sharp specular coat highlights over rough or metallic bases in `scenemodel.Renderer` and `render3d.LitPBR*WGSL` across both full and `nsgotest.NoGPUCompute` profiles. Each per-draw uniform buffer grows by 16 bytes (208 to 224 bytes). Uncoated materials (`clearcoat: 0`) remain byte-identical, so no existing golden shifts. Lightmapped and transmissive parts ignore clearcoat until their shaders carry the coat, and clearcoat textures remain a follow-up.
