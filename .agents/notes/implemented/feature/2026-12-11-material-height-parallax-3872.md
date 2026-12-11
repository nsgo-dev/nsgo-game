# Agent Note: Parallax occlusion mapping from a material file's heightMap

Status: implemented

## Problem

`render3d.HeightFeature` was declared and validated but no shader read it, and `*.material.yaml` had no field for a height map, so baked and procedural texture pipelines could only fold their height into the normal map and walls and floors lost the depth parallax gives (#3872).

## Decision

- **Format**: `heightMap` is an object like `normalMap`: `texture` (height in red, white at the surface, black deepest), `scale` (depth in repeats of the textures it shifts, after `uv.scale`; nil is 0.05, 0 turns it off), `minLayers` and `maxLayers` (0 is 8 and 32, at most 128). A depth in texture repeats keeps the relief proportional to the texture whatever the mesh's size or tiling.
- **Shading**: `render3d.ParallaxOcclusionWGSL` declares `parallax_occlusion_uv`, steep parallax with linear interpolation between the last two steps, whose step count goes from `minLayers` head on to `maxLayers` at grazing angles and whose slope is limited to 8 so grazing rays do not shift by whole tiles. The including shader supplies `parallax_height(uv)`, sampled with `textureSampleLevel` because the march breaks out of its loop in non-uniform control flow.
- **Pipelines**: a height map needs the tangent frame a normal map needs, so it rides on the normal-mapped pipelines (`normalmap.go`) instead of adding a pipeline bit. Their bind group gains the height map and its sampler at bindings 11 and 12 (`mat_features` moves to 13 in the feature variant), and `NormalMapParams` carries the depth and layer counts in `yzw`. A part with a height map and no normal map binds `r.white` at normal scale 0, which leaves the normal unperturbed; a normal map without a height map binds `r.white` as the height and skips the march, so its output is unchanged. The march runs first in the fragment stage and every map, the normal map included, is read at the shifted UVs. The view vector comes from the vertex tangent frame, never from derivatives, so the software GPU and hardware draw the same.
- **Surfaces that ignore it**: unlit, toon, transmissive, lightmapped, triplanar and terrain parts, and the path tracer (`lightbake`), which shades its own normal maps. `ExportGLB` does not write it, as glTF has no height map, and reports it as a `material_property` skip.

## Alternatives considered

- **Pack the height into the normal map's alpha**: no new bindings, but it needs CPU composition of two images that may differ in size or be KTX2, and changes what `Material.NormalTexture` holds, which `ExportGLB` writes out.
- **A separate parallax pipeline bit**: keeps the normal-mapped bind group as it was, but doubles the lazily compiled lit, colored and feature pipeline arrays for one optional map.
- **`heightMap` as a path plus a top-level `heightScale`, as the issue proposed**: shorter, but every other map with a control (`normalMap`, `emissiveMap`) is an object holding its texture and controls.

## Consequences

- **Benefits**: a carved floor with an all-black height map matches the plain floor lowered by its depth within the test's tolerance (no more than 2% of floor pixels off by more than 8 per channel), which pins the shift's direction and size (`TestParallaxMatchesSunkenFloor`); `heightMap.scale: 0` draws exactly as no height map, with and without a normal map.
- **Costs and known limits**: the silhouette stays flat and there is no self-shadowing. The march samples mip level 0, which aliases on minified distant surfaces. Each normal-mapped material's bind group carries two more entries even without a height map.

## Verification

- `go tool nsgo test ./pkg/scenemodel -- -run 'Parallax|HeightMap|NormalMap'`: `TestParallaxMatchesSunkenFloor`, `TestParallaxRendersThroughRenderer` (64x36 golden `parallax_bricks`), `TestBuildCarriesHeightMap` and the normal map goldens, unchanged.
- `go tool nsgo test ./pkg/resource` (`TestMaterialHeightMap*`, format conformance on `testdata/parallax.material.yaml`) and `go run ./tools/gameschema -check`.
- Related: [decal normal map relief](2026-12-09-decal-normal-map-relief-3702.md), [skinned normal map tangents](../bug-fix/2026-12-08-skinned-normal-map-tangents.md).
