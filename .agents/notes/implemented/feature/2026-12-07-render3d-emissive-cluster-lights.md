# Agent Note: Spatial emissive mesh light extraction and budget selector for ClusteredLightSystem

Status: implemented

## Problem

`render3d.ClusteredLightSystem` bins and shades up to thousands of `ClusterLight` emitters across a `16x9x24` view-frustum grid, but callers loading large glTF scenes (such as night cityscapes where streetlights, paper lanterns, illuminated shopfronts, and lit apartment windows are authored as self-emissive triangle meshes rather than `KHR_lights_punctual` nodes) had no engine utility to convert emissive geometry into spatially merged `ClusterLight` emitters or to select and dim a per-frame Top-N active light budget by camera distance and circuit category.

## Decision

`pkg/render3d/emissive_cluster.go` bridges static emissive meshes directly into `ClusterLight` and `ClusteredLightSystem`:

- **Deterministic 3D voxel clustering (`ExtractEmissiveClusterLights`)**: validates `EmissiveMeshSource` inputs (`ErrInvalidEmissiveCluster`), filters surfaces below `MinLuminance` (Rec.709 linear luminance), transforms triangles to world space (flipping winding when `det(World) < 0` so outward normals remain consistent), and bins triangle centroids by `(Category, gx, gy, gz)` using `CellSize` and optional `CellSizeY`. Each cell accumulates area-weighted centroid, area-weighted linear RGB radiance, outward normal, max `Priority`, max explicit `Range`, and bitwise-OR `LightMask`, sorted deterministically by `(Category, gz, gy, gx)`. Each cell produces an `EmissiveLightCluster` containing a validated `ClusterLightPoint` whose chromaticity is `avgRadiance / peak`, intensity is `peak * sqrt(area) * IntensityScale` clamped to `[MinIntensity, MaxIntensity]`, range is derived via `clusterRange` clamped to `[MinRange, MaxRange]`, and position is optionally shifted along the outward normal by `NormalOffset` to prevent coplanar wall self-occlusion.
- **Zero-allocation importance budget selection (`EmissiveLightSelector` / `SelectBudgetedClusterLights`)**: scores active clusters around `Eye` by `nearBoost * Priority * effectiveIntensity / (1 + 0.003 * distSq)` with per-category intensity multipliers (`CategoryScale`, where `<= 0` mutes inactive circuits such as daytime building floors) and `MaxDistance` culling, returning up to `MaxLights` `ClusterLight` records ready for `ClusteredLightSystem.Update` / `UpdateCamera` with zero steady-state heap allocations.

## Alternatives considered

- **Introducing a separate GPU storage-buffer light shader alongside `ClusteredLightSystem`**: duplicates WebGPU/GLES3 fallback paths, light-mask evaluation, and PBR BRDF code already maintained in `pkg/render3d/clustered.go`. Emitting standard `ClusterLight` values reuses the existing `16x9x24` frustum grid and 16-light uniform fallback unchanged.
- **Emitting one `ClusterLight` per emissive triangle or glTF primitive without spatial voxel merging**: a single segmented neon sign, lantern garland, or multi-pane window can contain dozens of triangles within a meter, saturating per-cluster light-index caps (`MaxLightsPerCluster`) with redundant co-located point lights. Merging per `(Category, gx, gy, gz)` cell consolidates co-located geometry while keeping distinct categories (for example independent floor lighting circuits) separate.

## Verification

`pkg/render3d/clustered_test.go` covers option and source validation (`ErrInvalidEmissiveCluster`), luminance filtering, same-category voxel merging vs cross-category isolation, outward `NormalOffset` placement, `ClusterLight.Validate` compliance, `CategoryScale` muting and `MaxLights` importance ranking, `0 allocs/op` steady-state reuse on `EmissiveLightSelector.Select`, and end-to-end upload into `ClusteredLightSystem.UpdateCamera` on the software GPU.

## Consequences

- **Benefits**: turns arbitrary glTF/procedural emissive geometry into `ClusteredLightSystem` local lights without custom storage buffers or shaders, and lets scenes animate time-of-day lighting circuits via `CategoryScale` at zero per-frame allocations.
- **Costs**: approximates extended area emitters within a `CellSize` voxel as a single isotropic `ClusterLightPoint` (elongated neon tubes wider than `CellSize` split naturally across adjacent cells, but true LTC polygonal area-light specular is not modeled).
