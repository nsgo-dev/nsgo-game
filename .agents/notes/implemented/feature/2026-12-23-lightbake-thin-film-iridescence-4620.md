# Agent Note: Thin-film iridescence in the camera path tracer

Status: implemented

## Problem

`RenderCamera` reflects with a plain Fresnel term, so soap bubbles, oil slicks, anodised metal and coated lenses, which `KHR_materials_iridescence` describes, trace without their interference colors (#4620).

## Decision

- **`Material.Iridescence` is a `MaterialIridescence{Factor, IOR, ThicknessMinimum, ThicknessMaximum}`**, matching `scenemodel.MaterialIridescence` so `partMaterial` copies it directly and `decodeKTX2Textures` decodes `IridescenceTexture` and `IridescenceThicknessTexture`. Factor 0 and thickness 0 both mean no film and keep the previous code path and bits.
- **The film sits in the specular layer.** `specularLayer` joins it to `MaterialSpecular`, and evaluation, sampling, refraction, straight shadow rays and caustic photons read both through the hooks #4619 added. The film lies over the reflectance the specular inputs leave, as `render3d.EvaluateOpticalPBR` does on main.
- **The reflectance is the extension's**: Belcour and Barla's model with Schlick's term at both faces, evaluated at the half vector, and what lies below loses the strongest channel.
- **Each output channel takes its own phase.** The extension's sample code applies the per-channel phase of a colored base to the XYZ integrals and then mixes them, which gives wrong colors when some channels of the base reflect less than the film and others more. Gray bases come out the same.
- **The result is clamped to [0, 1]**, because interference colors leave the RGB gamut and an unclamped channel would return more light than arrives.
- **Diffuse light also loses what the film reflects at the view angle.** A film's reflectance is not monotonic, so subtracting only the half vector's share, as the extension does, returned 1.2% more light than arrives head-on at roughness 0.15 and 41% more at 80 degrees. With the larger of the two shares no furnace of a wholly covered surface exceeds 1. The cost is a base that is somewhat darker than the extension's under rough films, and a term that is not reciprocal, like the clearcoat's.
- **The way out of glass uses the cosine outside.** A lossless stack reflects the same share from both sides along one refracted path, so entry and exit agree and total internal reflection stays total.
- **Sampling weights do not trust the film at the view angle alone.** Its reflectance rises and falls with the angle, so the specular lobe weighs at least what it would without the film and never less than `minSpecularShare` of the film's factor, and the lobes below keep at least `minBaseShare`.
- **`HardwareShading` falls back to the CPU** for a scene with a film, as for active specular inputs. The other GPU modes, adaptive sampling, sample plans, caustics and random-walk subsurface work with it.

## Alternatives considered

- **Call `render3d.EvalIridescence`**: it reached main after this branch's base, does not clamp above 1 and has the phase mix-up above. Once both are on main the two can share one corrected function.
- **Exact Fresnel per polarization, as in the paper**: closer to a real film, but it departs from the extension and from the Schlick term every other lobe here uses.
- **Transmit the complementary color**: physical for a clear film, but the extension takes the strongest channel from every channel below, and #4619 already does.

## Consequences

- `RenderCamera` reads `KHR_materials_iridescence` factors and textures (including KTX2) from `scenemodel.Material` via `partMaterial` and `decodeKTX2Textures` for both opaque and transmissive meshes; factor 0 or thickness 0 takes the unchanged code path and renders byte-identically.
- Without a film, or where one covers only part of the surface, glTF's layering still returns more light than arrives at grazing views of an opaque dielectric, as the note of #4619 records.
- A film thinner than a few nanometers still reflects at grazing angles, since the extension applies Schlick's term to its upper face whatever its IOR; only thickness 0 means none.

## Verification

`iridescence_internal_test.go` covers the bits at factor 0, spheres and a thickness sweep against the Airy reflectance integrated over the spectrum, numbers worked out from the extension's formulas, white furnaces for opaque planes and glass balls, both sides of a glass boundary, light against BSDF sampling with and without a normal map, textures, shadow rays and photons, worker counts, plan replay, the GPU modes and refusals. `camera_maps_internal_test.go` (`TestPartMaterialIridescence`, `TestDecodeKTX2TexturesNamesTheTexture`) and `material_inputs_test.go` (`TestRenderCameraGLTFIridescence`) verify `scenemodel.Material` and glTF `KHR_materials_iridescence` plumbing into `RenderCamera`.
