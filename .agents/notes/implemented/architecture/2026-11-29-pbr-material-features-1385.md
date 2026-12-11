# Agent Note: PBR material feature flags

Status: implemented

## Problem

The renderer's material value had no common contract for advanced effects such as rim lighting, backlight, anisotropy, detail layers, parallax, fades, alpha hash or stencil outlines. Adding each shader variant independently would make validation and pipeline cache keys disagree, while stuffing every optional parameter into the base per-draw uniform would tax default materials that use none of them.

## Decision

`MaterialFeatures` groups optional feature blocks on `render3d.Material` (`RimFeature`, `BacklightFeature`, `AnisotropyFeature` with scalar `Strength` and tangent-plane `Rotation`, plus detail, height, fade, alpha hash and stencil blocks). Each block has explicit ranges and enum types, and `Validate` checks finite values, ordering, and any optional texture/sampler handles. The zero value disables every block, and `Enabled` gives pipeline selection a single feature-presence check.

For rim, backlight and anisotropy, the end-to-end scene path mirrors the contract without penalizing default draws:

- `resource.Material` exposes optional `rim`, `backlight` and `anisotropy` blocks (refused alongside `shader:`, cloned by `resource.Clone`, and merged field-by-field in `sceneformat`'s `syncLocalMaterial`).
- `scenemodel.Material` carries `Rim`, `Backlight` and `Anisotropy` values and includes them in `materialKey` so parts differing only in features never share a `MaterialID`.
- `render3d` exposes `MaterialFeatureUniform` (32 bytes, 16-byte aligned), `MaterialFeaturesWGSL` and `ClusteredFeaturesWGSL(fallback)` alongside matching CPU reference terms in `EvaluatePBR` and `ShadePoint*`. Because `scenemodel`'s vertex output has only world position, normal and UV, anisotropy derives the tangent frame per fragment from `dpdx`/`dpdy` of `world_pos` and `uv` in uniform control flow, falling back to world `+X` projected onto the surface (or `+Z` near `±X`) and rotating by `anisotropy.rotation`.
- `scenemodel.Renderer` selects a dedicated `featurePipelineBit` (bit 10, 1024, after `toonPipelineBit` = 512) in `ShadingLit` and binds `MaterialFeatureUniform`, followed by the sheen and subsurface `MaterialLobeUniform` as one `SceneMaterialFeatures` block ([sheen and subsurface](../feature/2026-12-12-material-sheen-subsurface-3903.md)), at `@group(3) @binding(8)` on a lazily created `featureTexLayout` (after the 8 PBR map texture/sampler bindings `0..7`), or at `@group(3) @binding(13)` on `featureNormalTexLayout` when combined with a normal map and height map (`8..12`), staying within WebGPU's 4-bind-group limit. Lazy pipeline arrays cover plain, vertex-colored (`COLOR_0`), normal-mapped, and colored+normal-mapped variants across storage-buffer and uniform-fallback clustered lighting, linear HDR output, SSAO, the 2×2 spot shadow atlas, spot projector cookies, and rectangular area lights, stripping unused clearcoat helpers so every shader variant stays under the 64 KiB WGSL source limit. Default parts keep `ShaderWGSL`, `fallbackShaderWGSL` and the 224-byte `PBRDrawUniform` unchanged; `ShadingUnlit`, auxiliary passes, unlit materials, `shading: toon`, transmissive parts, lightmapped parts and terrain ignore the fields.

## Alternatives considered

- Independent booleans and loose scalar fields would allow contradictory combinations and make cache-key construction error-prone.
- Adding feature parameters to `PBRDrawUniform` or branching inside `ShaderWGSL` would increase uniform bandwidth and shader complexity for every default material, violating the zero-cost rule.
- Binding `MaterialFeatureUniform` in a fifth bind group (`@group(4)`) would exceed NSGo/WebGPU's `MaxBindGroups = 4` limit; extending `@group(3)` on the feature variants' bind group layouts keeps the 4-group budget intact while leaving default materials on the base PBR texture layout.
- Requiring precomputed vertex tangents on `scenemodel` meshes would break primitives and glTF meshes without tangent attributes and widen `MeshVertexLayout`; screen-space derivatives with a deterministic world `+X` fallback match existing `material_ext.go` normal-mapping practice.

## Consequences

- Authors and headless tools can declare `rim`, `backlight` and `anisotropy` in `*.material.yaml` and render them identically across storage-buffer and `NoGPUCompute` uniform-fallback profiles with CPU reference parity, at zero cost to scenes that do not use them.
- Flow maps on `AnisotropyFeature`, as well as detail, height/parallax, distance fade, proximity fade, alpha hash and stencil outline/x-ray blocks, remain contract-only until future shader variants integrate them.
- Lightmapped parts and terrain do not compile feature variants and ignore `rim`, `backlight` and `anisotropy`.
