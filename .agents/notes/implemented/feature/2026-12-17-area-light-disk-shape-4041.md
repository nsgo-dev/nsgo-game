# Agent Note: Disk and ellipse area light shapes

Status: implemented

## Problem

Area lights were rectangles only ([rectangular area lights](2026-12-06-rectangular-area-lights-3230.md)). Round fixtures such as downlights, portholes and round windows had to be stood in for by a rectangle, which bakes square-cornered light pools and gives square highlights. Blender's area lights also come as Disk and Ellipse, so ported scenes lost the shape (#4041).

## Decision

`LightDoc.Shape` (`shape: rect|disk`, empty meaning `rect`) selects an area light's outline within `size`. `disk` is the ellipse inscribed in the size rectangle, so one value covers both Blender's Disk (equal sides) and Ellipse. `render3d.AreaShape` (`AreaShapeRect`, the zero value, and `AreaShapeDisk`) carries it on `render3d.AreaLight.Shape` and `lightbake.StaticLight.Shape`, and `AreaShape.Area` gives the emitting area, `pi * w * h / 4` for a disk. Intensity keeps its meaning as total power: radiance is `Intensity / Area`, so a disk and a rectangle of equal area and intensity put the same power on a plane under them.

- **Lightmap and camera tracer**: `sampleAreaLight` maps its two random numbers through Shirley and Chiu's concentric disk mapping, stretched to the ellipse, so a disk light draws the same two numbers per sample as a rectangle and scenes keep their random sequence. `areaLightsAlong` tests a ray against the ellipse, and the Range window is evaluated at the shape's closest point, which for an ellipse is the radial projection onto its edge (exact for a disk, close for an ellipse).
- **Rasterized paths**: `ClusterLightFromArea` and `NewAreaShadowAtlasTile` shade a disk as the rectangle of the same area and aspect ratio (each side times `sqrt(pi) / 2`), through `AreaLight.shadedSize`. The clustered record and the WGSL are unchanged.
- **Byte-identity for rectangles**: every rectangle path keeps its arithmetic (`shadedSize` returns `Width` and `Height` unscaled, `areaSize` is `Width * Height`), and `LightmapSceneHash` writes the shape only for `disk`, so `shape: rect` and an unset shape bake, rasterize and hash exactly as before.

## Alternatives considered

- **A separate `ellipse` value, as the issue suggested optionally**: matches Blender's menu, but `size` already holds two extents, so `ellipse` would duplicate `disk` with unequal sides and a scene could say the same thing two ways.
- **A disk LTC or an analytic disk form factor in the clustered shader**: exact round highlights in real time, but it adds a new light kind to `ClusterLightGPU` and the WGSL of every clustered and fallback layout. The issue allows approximating with the rectangle, and the bake, where the pool's shape matters most, is exact.
- **Shading a disk as its full bounding rectangle in the rasterizer**: no scaling, but the rectangle is `4 / pi` larger than the disk, so its pool would spread about 13% wider on each side than the baked one.

## Consequences

- **Benefits**: round fixtures bake round light pools, and a scene moves between a disk and a rectangle of equal area without relighting.
- **Costs and known limits**: a disk light's real-time highlight and light pool keep the equal-area rectangle's square outline. The editor has no shape control yet and draws every area light's gizmo as a rectangle; `shape` is edited in YAML.
- **Testing**: `TestBakeDiskAreaLightPoolIsRoundWithRectanglePower` bakes a plane under a disk and under a square of equal area: just past the disk's edge the disk's pool is as bright near a diagonal as near an axis (within 5%), the square's is over 1.5 times brighter near the diagonal, the total power on the plane agrees within 2%, and two bakes with different worker counts are identical. `TestAreaLightRectShapeMatchesUnset` requires `shape: rect` to bake identical files and rasterize identical pixels to an unset shape, and `disk` to change both; `TestAreaPointCoversShapeUniformly`, `TestAreaLightDiskShape`, `TestAreaLightShapeLightmapHash`, `TestMergeKeepsAreaLightShape` and the `TestAreaLightValidationAndRoundTrip` cases cover the sampler, the rectangle the rasterizer shades, the hash, merging and validation.
