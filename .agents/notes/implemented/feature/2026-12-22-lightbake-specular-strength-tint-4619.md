# Agent Note: Specular strength and tint in the camera path tracer

Status: implemented

## Problem

`lightbake.Material` fixes a dielectric's reflectance by `IOR` alone, so fabric, skin and stylised materials that weaken or tint their highlight with `KHR_materials_specular` trace with the wrong one (#4619).

## Decision

- **`Material.Specular` is a `MaterialSpecular{Enabled, Factor, Color}`**, matching `scenemodel.MaterialSpecular` so `partMaterial` copies it directly and `decodeKTX2Textures` decodes `SpecularTexture` and `SpecularColorTexture`. `Enabled` lets the zero value mean glTF's defaults, factor 1 and white, instead of a surface without reflection. The two textures sit beside it, as every other lobe's do, and are refused without `Enabled`.
- **Active inputs take their own code path.** `specular.go` holds the Fresnel term, evaluation and lobe weights; a surface whose textured inputs come out as the defaults runs the previous code unchanged, so it renders the same bits.
- **The base loses the largest channel of the dielectric reflectance**, as the extension specifies, so a red highlight does not leave a cyan base. The metal share of a half-metallic surface keeps losing its own channel each, which makes the model continuous with the default one, whose three channels are equal for a dielectric.
- **`specular.go` reads GGX and sheen off `render3d.EvaluatePBR`** by shading a white metal, whose Fresnel term is 1, rather than copying the formulas, so a change to the rasterizer's lobes reaches both paths.
- **Every boundary of glass uses the same inputs**: refraction in, the exact Fresnel split on the way out, straight shadow rays and caustic photons. The exact term is mapped from the range [F0, 1] onto the tinted one. Total internal reflection stays total at any factor, since no direction is left to refract into.
- **`photonCos` pins the rounding of the photon weights.** On arm64 the compiler fuses one product of an inlined `Dot`, and which one depends on the whole of `traceCausticPhoton`, so any edit there shifted the last bit of every render with caustics. An explicit conversion fixes the choice it made before; amd64 does not fuse and renders the same either way.
- **`HardwareShading` falls back to the CPU** for a scene with active inputs, as it does for random-walk subsurface, while the GPU keeps tracing rays. The other GPU modes, adaptive sampling and sample plans shade on the host and need nothing.
- **The specular lobe keeps a small sampling weight** (`minSpecularShare` of its grazing reflectance), because a black color reflects nothing head-on but still reflects at an angle, which an unsampled lobe would lose.

## Alternatives considered

- **`Specular float32` and `SpecularColor` with 0 read as 1**: the shorter spelling the issue proposes, but factor 0, a surface with no highlight, is the main use and would be impossible to write.
- **A field on `render3d.PBRMaterial`**: `EvaluatePBR` would then serve both paths, but it documents parity with the WGSL shaders, which gain specular inputs with #4266; adding it to one side first would break that contract.
- **Teach the GPU lighting pass**: its fixed records have no room for a tinted F0 and a grazing term without widening them for every material.
- **Clamp the furnace to 1 at grazing views**: glTF's layering takes Schlick's term at the half vector and returns more than arrives there with or without the extension: at 80 degrees and roughness 0.5, 8.5% more by default and 9.3% more for a black color, whose base loses the least. Correcting it for active inputs only would make them jump away from the defaults.

## Consequences

- `RenderCamera` reads `KHR_materials_specular` factors and textures (including KTX2) from `scenemodel.Material` via `partMaterial` and `decodeKTX2Textures` for both opaque and transmissive meshes; default values take the unchanged code path and render byte-identically.
- An active surface evaluates `EvaluatePBR` once for GGX, once more for a clearcoat and twice more for sheen.

## Verification

`specular_internal_test.go` covers the defaults' bits, a factor a millionth below 1 against the default through every option, `EvaluatePBR` layer by layer, the sphere highlight, white furnaces for an opaque plane and a glass ball, the reflection and tint on the way out of a glass box against their closed form, light against BSDF sampling with and without a normal map, textures, shadow rays and photons, worker counts, plan replay, the GPU modes and refusals. `camera_maps_internal_test.go` (`TestPartMaterialSpecular`, `TestDecodeKTX2TexturesNamesTheTexture`) and `material_inputs_test.go` (`TestRenderCameraGLTFSpecular`) verify `scenemodel.Material` and glTF `KHR_materials_specular` plumbing into `RenderCamera`.
