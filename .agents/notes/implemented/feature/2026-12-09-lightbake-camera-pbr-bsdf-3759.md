# Agent Note: Metallic-roughness BSDF in path-traced camera renders

Status: implemented

## Problem

`lightbake.RenderCamera` ([path-traced camera renders](2026-12-05-lightbake-camera-path-trace-3244.md)) shaded every surface as Lambertian with albedo `(1 - metallic) * baseColor`, so metals rendered black, the clearcoat highlight was missing, and glass rendered as an opaque white ball (#3759). A reference render that gets most real assets wrong cannot serve as the rasterizer's ground truth.

## Decision

The camera path (`cameraRadiance` in `camera.go`, lobes in `bsdf.go`) is a separate path tracer from the bake path (`integrateTexel`, `traceIndirectPath`, probes), which is untouched.

- **Shared BRDF**: next-event estimation evaluates `render3d.EvaluatePBR` itself (diffuse weighted by `1 - F`, GGX with Schlick Fresnel and height-correlated Smith visibility, the clearcoat layer, roughness clamped at 0.045), so a surface under one light matches the rasterizer by construction rather than by a second implementation that could drift. `lightbake.Material` gains `Clearcoat`, `ClearcoatRoughness`, `Transmission` and `IOR`, filled by `partMaterial`.
- **Sampling**: `newSurface` picks the diffuse, specular, clearcoat or transmission lobe in proportion to the luminance of the energy each carries at the view angle; GGX lobes sample visible normals (Heitz 2018). A reflection sample is weighted by `EvaluatePBR * n.l / pdf`, with the pdf summed over all reflection lobes, so the lobe choice does not bias the estimate. Lights and emissive surfaces that a reflection sample reaches are weighted against light sampling by the power heuristic. Light sampling takes the whole weight at the last vertex, which samples no further direction. Refraction samples are never light-sampled, so emitters they reach count in full.
- **Area lights become visible to secondary rays** (`areaLightsAlong`), because a mirror or glass must show them; camera rays still pass through them, as the rasterizer draws no emitter.
- **Transmission**: on a front face, the transmitted weight is the rasterizer's `(1 - metallic) * transmission * coat attenuation * (1 - F) * baseColor`, refracted through a GGX visible normal with `ior` (0 means 1.5) and weighted by Smith G1 of the refracted direction. A transmissive mesh is double-sided in the camera BVH and is treated as the boundary of a solid. A back-face hit is the inside of that boundary, a dielectric interface that reflects by exact Fresnel (including total internal reflection) or refracts out. The base color tints once, on entry. The solid-angle compression factor (eta squared) is left out because it cancels for a path that enters and leaves a solid.
- **Clamping**: contributions after a diffuse-lobe sample are clamped at `maxIndirectClamp` as before; specular and refraction chains are not, since a mirror's reflection of an area light is brighter than the clamp.
- **Bakes stay diffuse**: a lightmap stores irradiance that the runtime multiplies by `(1 - metallic) * baseColor`, which is view-independent, and the runtime adds specular from its own lights and IBL. The light helpers shared with bakes (`punctualLight`, `sampleAreaLight`, `pickEmissive`) keep the exact arithmetic and random-number order, and a hash of every `BakeScene` output file for the baked room (directional and probes on) is identical before and after.

## Alternatives considered

- **A second GGX implementation inside lightbake**: no dependence on `render3d`'s exported shading function, but two copies of the BRDF would drift, and parity with the rasterizer is the point of the reference render. `lightbake` already imports `render3d`.
- **Delta (perfectly smooth) mirror and glass lobes**: exact for roughness 0 and cheaper per sample, but the rasterizer clamps roughness at 0.045, so a delta lobe would render sharper highlights than the rasterizer, and MIS would need a separate path for delta lobes.
- **Specular in bakes**: metals and glass would bounce light onto neighbors in lightmaps, but it adds noise to every bake and changes every existing lightmap for a view-dependent effect that a lightmap cannot store.
- **Shadow rays that pass through transmissive surfaces, dimmed by their transmission**: lit floors under glass without waiting for caustic paths, but the light would arrive unrefracted at the wrong place, which a reference render should not invent.

## Consequences

- **Benefits**: metals, plastics, clearcoats and glass render plausibly and match the rasterizer's direct shading; reflections and refraction come from the scene itself.
- **Costs and limits**: only base color textures are read (no metallic-roughness, normal, occlusion, emissive or transmission maps), and anisotropy, rim, backlight, alpha and volume absorption are not modeled. Glass shadows fill in with noisy caustics, because light reaches a surface through glass only along sampled paths. The existing goldens `pathtrace_corner.png` and `pathtrace_room.png` change: default materials (roughness 1, F0 0.04) now have specular and Fresnel-weighted diffuse, and the random sequence differs.
- **Testing**: `camera_internal_test.go` checks a plane under one directional light against `EvaluatePBR` within 1e-4 for a rough dielectric, gold, a clearcoat and half-transmissive glass. `bsdf_internal_test.go` checks a white-furnace metal on a plane (within 1% of a numerical integral of `EvaluatePBR`) and a sphere (within 2%) for roughness 0.1 to 1 head-on and 0.5 at 60 degrees, a glass ball lens that swaps a red and blue backdrop, and the Fresnel and refraction helpers. `camera_test.go` compares gold, plastic, clearcoat and glass spheres under one directional light with the rasterizer: sphere-to-wall luminance and red-to-green ratios agree within 5% (measured within 1.2%), and the area-light floor comparison tightens from 7% to 4%. The determinism test's scene gains a gold and a glass sphere.
