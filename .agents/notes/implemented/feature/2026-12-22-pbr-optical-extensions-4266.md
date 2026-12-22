# Agent Note: Real-time physical PBR optical extensions (#4266)

Status: implemented

## Problem

`render3d` previously supported base glTF 2.0 metallic-roughness PBR, clearcoat, thin-surface optical transmission, sheen, and diffuse subsurface scattering, while `scenemodel.Material.Volume` (`ThicknessFactor`, `ThicknessTexture`, `AttenuationDistance`, `AttenuationColor`) was parsed from glTF and preserved for export but ignored during real-time transmissive shading. Real-time materials lacked Beer-Lambert volumetric absorption, screen-space IOR refraction offsets, `KHR_materials_specular` dielectric F0/F90 modulation, Belcour & Barla `KHR_materials_iridescence` thin-film interference, and `KHR_materials_dispersion` 3-tap chromatic refraction. Adding these directly to the base PBR uniform block or default pipeline would penalize standard opaque materials and risk exceeding WebGPU's 16 sampled textures and 16 samplers per fragment stage limit or NSGo's WGSL source budget.

## Decision

Implement the four optical extensions as opt-in feature blocks on `render3d.MaterialFeatures`, backed by dedicated lazily compiled optical pipeline variants in `pkg/render3d`, matching pure-Go CPU reference evaluators, and direct volume absorption/refraction wiring in `pkg/scenemodel/transmission.go`:

- **Opt-in feature contracts (`pkg/render3d/material_features.go`, `pkg/render3d/material_features_shade.go`)**:
  - Add `VolumeFeature`, `SpecularFeature`, `IridescenceFeature`, and `DispersionFeature` to `MaterialFeatures` with glTF 2.0 validation in `MaterialFeatures.Validate()`.
  - Pack all optical scalar parameters into a 64-byte `MaterialOpticalUniform` (`Encode` scrubs IEEE NaN/Inf and stores inverse attenuation distance `0` for infinite/disabled absorption so `+Inf` never reaches GPU uniforms).
  - Leave `MaterialUniforms`, `ExtendedMaterialUniforms`, `PBRDrawUniformSize`, and `MaterialFeaturesWGSL` untouched so standard PBR draws incur zero extra cost.
- **Standalone opt-in optical GPU pipeline & CPU references (`pkg/render3d/material_optical.go`)**:
  - Provide `OpticalMaterialDefaults`, `GPUOpticalMaterial`, `NewOpticalMaterialPipeline`, and `OpticalBRDFWGSL` with bindings `19..28` in `MaterialGroup` (group 1) for thickness, specular, specularColor, iridescence, and iridescenceThickness maps. Across Camera (0), OpticalMaterial (14), Light (1), and TransmissionBackground (1), the fragment stage uses exactly 16 sampled textures and 16 samplers, staying within WebGPU's minimum limits.
  - Wrap all `dev.Create*`, `trackGPUResource`, and `trackRawGPUPipeline` calls inside `runInScope` / `ownedChildScope`, thread `Retained` into every buffer and pipeline descriptor, and emit linear output automatically when `ColorFormat.IsSRGB()` to prevent double gamma.
  - Expose CPU reference evaluators (`BeerLambertAttenuation`, `RefractRay`, `RefractionUVOffset`, `DispersionIORs`, `DielectricSpecularF0F90`, `EvalIridescence`, `EvaluateOpticalPBR`, `EvaluateOpticalMaterial`) matching the WGSL math for pixel-level parity testing.
  - Extract `ext_sample_transmission_bg_uv` in `pkg/render3d/material_ext.go` (`TransmissionBackgroundWGSL`) so single-tap refracted and 3-tap dispersed lookups share roughness filtering and sRGB decoding without duplicating sampling code.
- **Scene-model transmissive volume wiring (`pkg/scenemodel/transmission.go`, `pkg/scenemodel/dynamic.go`, `pkg/scenemodel/optical_features.go`)**:
  - Extend `sceneTransDrawUniformSize` to `render3d.PBRDrawUniformSize + 32` (`trans_params` + `volume_attenuation`) while keeping `trans_params` at byte offset `render3d.PBRDrawUniformSize`.
  - Add `thickness_tex`/`thickness_samp` at group 2 bindings `16`/`17` (bringing the transmissive fragment stage to 15 sampled textures, or 16 with lit decals, and 13 samplers).
  - Acquire a transmissive material's linear 2D `ThicknessTexture` during `acquireMaterial` into `sharedMaterial.thickness` (keyed in `materialResKey.thickness`, awaited by `texturesReady`, and released in `releaseMaterialTextures`), so `rebindTransPartDraw` binds it during `Prepare` with zero GPU creation or bind-group teardown inside `DrawTransmissive`.
  - Apply Beer-Lambert attenuation and screen-space IOR refraction offset (guarded by `transmission > 0.0`, with a fast 1-tap no-offset path when `thickness <= 0`) directly in the transmissive shader while keeping all variants (including lit decal variants) well within NSGo's 256 KiB WGSL source limit (~80 KiB per variant) and preserving declaration-before-use ordering and the `withSceneDecalsWGSL` anchor.

## Alternatives considered

- **Expanding `GPUExtendedMaterial` / `ExtendedMaterialBindGroupLayout` in place**: Rejected because adding 64 bytes of uniforms and 5 texture/sampler pairs to every clearcoat or thin-transmission material would bloat existing extended pipelines and break callers asserting `ExtendedMaterialUniformSize == 112`.
- **Packing the 5 optical textures into a single `texture_2d_array` in `render3d`**: Considered for lower binding count, but glTF allows distinct per-slot UV wrap/filter samplers and mixed linear (`thickness`, `specular`, `iridescence`) vs sRGB (`specularColor`) formats. Keeping individual bindings in the opt-in optical layout preserves exact glTF sampler and sRGB hardware-decode fidelity while fitting within WebGPU's 16-texture / 16-sampler limit.
- **Approximating iridescence with a polynomial rainbow lookup instead of Belcour & Barla (2017)**: Rejected because the two-harmonic Fourier spectral sensitivity integral (`evalSensitivity` + `XYZ_TO_REC709`) is already compact, runs once per fragment from `NdotV`, and matches the Khronos `KHR_materials_iridescence` specification directly.

## Consequences

- **Benefits**: Standard PBR and `GPUExtendedMaterial` pipelines keep identical uniform sizes, layouts, and shader byte counts. Opt-in optical materials gain physically based Beer-Lambert glass absorption, screen-space refraction, chromatic dispersion, dielectric specular tinting/suppression, and thin-film iridescence with tight CPU-vs-GPU parity (`<= 4/255` sRGB). Existing glTF assets using `KHR_materials_transmission` + `KHR_materials_volume` automatically render Beer-Lambert absorption and refraction in `scenemodel.Renderer`.
- **Costs and limits**: The opt-in `GPUOpticalMaterial` pipeline with both `LightLayout` and `TransmissionLayout` uses all 16 fragment-stage texture slots, leaving no spare texture slot in that specific variant without packing maps into an array. In `scenemodel`, transmissive shaders with lit decals also sit at 16 sampled textures. Chromatic dispersion and screen-space refraction operate on the single opaque scene background snapshot (thin-slab single-interface approximation) rather than multi-bounce ray tracing.
