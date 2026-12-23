# Agent Note: Radius for point and spot lights and spread for area lights in lightbake

Status: implemented

## Problem

Point and spot lights in `lightbake` were infinitesimal, so their traced shadows were hard at every distance, and area lights emitted over their whole half-space with no way to focus them. Cycles has a `radius` on the former and a `spread` on the latter (#4613). [Directional lights](2026-12-17-directional-light-angle-4040.md) already had an angular size.

## Decision

`sceneformat.LightDoc` takes `radius` (world units, point and spot, default 0) and `spread` (full angle in degrees in (0, 180], area, nil is 180), refused on other kinds; `lightbake.StaticLight` carries `Radius` and `Spread` in radians, where a zero `Spread` means pi so existing Go callers are unaffected. The rasterizer ignores both. `Bake`, `BakeLightProbeGrid`, `BakeTetrahedralProbes` and `RenderCamera` refuse values out of range. The code is in `pkg/render3d/lightbake/light_shape.go`.

- **Sphere lights** have radiance `Intensity / (pi * r^2)`, which gives an open surface exactly `Intensity * cos / d^2`, the irradiance without a radius, at any distance. Light sampling draws a direction uniformly over the cone the sphere fills, or over all directions from inside it, and `shapedLightsAlong` weights sampled rays that reach the sphere against that density by the power heuristic. It looks from the point that sampled the ray, even when the ray has since passed through surfaces that only blend, or a sphere cut by one would count twice. The range window, spot cone and cookie are evaluated from the center, at the shaded point in both strategies. The sample is expressed as an area sample so that `directLight` and its GPU batch stay one code path. Bakes estimate these lights in `sampleShapedLight` rather than in the loop of `sampleAreaLights`, because extra arithmetic there changes how the compiler fuses it and so the bits of every bake.
- **Spread** is a hard cone: inside it the radiance is what it was, outside it is zero. Light sampling draws from the part of the light whose cone reaches the shaded point (the clipped box around the circle the cone cuts in the light's plane) when that is smaller than the light, and both strategies take their density from the same region.
- **Combinations**: GPU traversal, shadows and shading, adaptive sampling, sample plans and random-walk subsurface need nothing special, since the lights go through the area light path. The `gpu.RayQuery` bake shader has no light shapes, so `canUseFullRayQueryBake` sends scenes with one to the CPU; `RenderCamera` only traces rays there and needs no fallback. The caustic map emits only from lights without a radius; a sphere light's caustics come from the traced paths that reach it, as an area light's do. With `TransmissiveShadows`, shadow rays carry sphere lights, area lights and emissive surfaces straight through glass, and a sampled direction seeks them straight along itself as well (`emittersThroughGlass`), so the two are weighed as without glass; a path that has only refracted since a surface sampled its direction does not add the emitter again (#5020). Giving the light samples full weight instead loses emitters in smooth reflections, whose rare bright samples are clamped. A reflection inside the glass, or a microsurface's later bounce, is on no shadow ray, so the path keeps adding emitters after those.
- **Defaults** draw the same random numbers and run the same arithmetic as before, and `LightmapSceneHash` writes the fields only when they change the light, so existing bakes stay current. Probes keep the center for their direct SH term, as they keep a sun's axis.

## Alternatives considered

- **Cycles' spread model**, a falloff linear in the tangent and normalized to constant power: a softer edge, but narrowing it brightens the axis, and #4613 asks for the on-axis irradiance to stay.
- **Uniform points on the sphere's surface**: simpler, but half of them face away and near points give unbounded weights.
- **Emitting caustic photons from the sphere**: less noise for small spheres, but the traced paths that reach the sphere through the same glass would have to be recognized and dropped, by the map's own rules for which surfaces and lobes it handles.

## Consequences

- **Benefits**: soft shadows that sharpen at contact and focused softboxes in bakes and `RenderCamera`, with no change to scenes that set neither.
- **Costs**: a sphere light costs a shadow ray per sample in bakes rather than one per texel. A very small sphere behind glass is noisy without `TransmissiveShadows`, where a light without a radius would use the caustic map.
- **Testing**: `light_shape_internal_test.go` checks penumbra profiles against the geometry, irradiance with and without a radius, that light sampling alone and combined with BSDF sampling agree, spread footprints and irradiance, light through and inside glass counted once, blended surfaces, random-walk subsurface, byte-identical defaults and GPU parity; `light_shape_test.go` in `sceneformat` covers parsing, validation, the hash and merging.
