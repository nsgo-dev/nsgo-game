# Agent Note: Microfacet-based normal mapping for glossy lobes in path-traced camera renders

Status: implemented

## Problem

#3801 bent a normal-mapped shading normal in `lightbake.RenderCamera` until the mirror reflection of the view cleared the triangle (Cycles' `ensure_valid_reflection`). That removed the black patches, but the GGX lobe around the bent normal still straddles the triangle: sampled directions below it end the path and light samples below it are skipped. On #3801's furnace scene (white metal floor, 2x2 normal map tilted 60°, grey sky) the normal-mapped floor lost 0.7% of the flat floor's brightness at roughness 0.02, 5.4% at 0.1, 8.8% at 0.3 and 3.6% at 0.6, a lighter band wherever the map tilts (#3819). Rough normal-mapped metal and plastic are the common case in PBR assets.

## Decision

A normal-mapped camera path vertex is shaded by `microsurface` (`pkg/render3d/lightbake/normalmap_microfacet.go`), built in `cameraRadiance` when `shade` returns a normal other than the interpolated one. Unperturbed vertices keep the existing code path; `directLight` and `scatter` take a `*microsurface` that is nil for them, and a hash of every pixel's float bits for corner, room, four material spheres (metal, clearcoat, glass, emissive transmissive, with bounces and `DirectOnly`) and an area-light scene is identical before and after.

- **Glossy lobes on the microsurface**: the GGX specular, clearcoat and transmission lobes follow Schüssler et al. 2017. The surface under the interpolated normal `ng` is a microsurface of the perturbed facet `wp` and the tangent facet `wt`, a perfect mirror perpendicular to the surface. `lambdaP`, the projected-area share of `wp` seen from `v`, picks the facet the view reaches; a direction leaving `wp` escapes with probability G1 or reflects off `wt`. Mirroring in `wt` keeps a direction's height above `ng`, so nothing leaves below the triangle.
- **The random walk is followed, not truncated**: the paper keeps paths `v→p→l`, `v→p→t→l` and `v→t→p→l`. With a 60° tilt and a grazing view most of the energy goes downward off `wp`, and dropping it left the floor 8.5% dark even at roughness 0.02. `sample` follows a downward direction off `wt` back onto `wp` and scatters again, up to `maxMicrosurfaceBounces` (16) times.
- **Light sampling covers the closed-form paths only**: `evalCos` and `pdf` sum the four paths whose first reflection off `wp` goes upward (`paths`, including `v→t→p→t→l`). `sample` returns their density for a direction it drew along one of them, and 0 for a longer walk, so emitters those reach count in full and the two estimators together stay unbiased.
- **The diffuse lobe stays on the bent normal**: on the microsurface each diffuse facet receives the same irradiance whichever way it leans (the tangent facets mirror onto it what it does not catch), so the relief disappears from above and inverts under a grazing light: `TestRenderCameraNormalMapMatchesRasterizer` measured a profile correlation of −0.74 against the rasterizer. The diffuse lobe therefore shades with `ensureValidReflection(fn, v, wp)` as before, picked with the probability `newSurface` gives it there, and the glossy lobes' sampling probabilities are renormalized among themselves (`glossyShare`, `glossyPdf`).
- **Lobe split**: `pbrLobes` returns `render3d.EvaluatePBR`'s diffuse and glossy terms separately for the isotropic, rim-less materials the tracer builds. `TestPBRLobesSumToEvaluatePBR` checks that the two add up to `EvaluatePBR` on random materials and directions, so a change to `EvaluatePBR` that the split misses fails there.
- **Fallback**: a normal more than about 89° from `ng` (`minMicrosurfaceCos`), or a view below `ng`, keeps #3801's bent normal for every lobe.

## Alternatives considered

- **The whole BSDF on the microsurface, as the issue proposed**: energy conserving for every lobe and one model instead of two, but it removes or inverts normal-mapped diffuse relief, so the path tracer would stop matching the rasterizer it is the reference for, and #3819's acceptance keeps `TestRenderCameraNormalMapMatchesRasterizer` passing.
- **The paper's truncated three-path model**: closed-form evaluation for every path, so light sampling would cover all of it; but at 60° tilt and grazing view it loses 8.5% on a mirror-like floor, missing the 1.5% furnace target by far.
- **Keep the bent normal and widen the test tolerance**: no new code, but the loss grows with roughness (−8.8% at 0.3) and shows as banding on ordinary PBR assets.

## Consequences

- **Benefits**: on the furnace scene the normal-mapped floor is within 0.8% of the flat floor at roughness 0.02, 0.1, 0.3 and 0.6, with no dark pixels; the glossy microsurface returns the flat surface's albedo within 0.002 at roughness 0.02 and 0.1 for tilts up to 60°.
- **Costs and known limits**: a glossy wp reflects less specular relief than classic normal mapping (the ridged plane's relief is 0.815 against the rasterizer's 0.874, within the test's 10%). The diffuse lobe still loses the little energy its cosine lobe sends below the triangle. At higher roughness each scattering off `wp` loses what single-scattering GGX loses at its own angles, so the microsurface's albedo departs from a flat surface's (by up to about 0.13 at roughness 0.6 and a 60° tilt), as the flat surface's own albedo also falls short of 1. `compositeEffect` (lighter, multiply, screen surfaces) still shades with the raw mapped normal. A tilted normal changes the random-number sequence of the paths that hit it, so normal-mapped renders differ in noise from before.

## Verification

- `go tool nsgo test ./pkg/render3d/lightbake` runs `TestRenderCameraNormalMapKeepsReflectionsAboveSurface` (furnace at four roughnesses, 1.5%), `TestMicrosurfaceEvalAndPdfMatchSampling` (`evalCos` and `pdf` integrate to what `sample` draws, 2%), `TestMicrosurfaceConservesEnergy`, `TestPBRLobesSumToEvaluatePBR`, and the rasterizer-match tests `TestRenderCameraNormalMapMatchesRasterizer` and `TestRenderCameraMirroredNormalMapKeepsRelief`.
- Related: [metallic-roughness BSDF in path-traced camera renders](2026-12-09-lightbake-camera-pbr-bsdf-3759.md), whose shared-BRDF rule `pbrLobes` bends: it repeats `EvaluatePBR`'s arithmetic to split the terms, and the parity test is what keeps the copy from drifting.
