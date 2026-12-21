# Agent Note: Solid subsurface wrap scaled by radius and curvature

Status: implemented

## Problem

A solid `subsurface` wrapped light past the terminator by a fixed half width whatever its `radius`, so `radius` only switched thin against solid and a wax candle, a grape and a flat slab of the same material scattered alike (#3903). [2026-12-12-material-sheen-subsurface-3903.md](2026-12-12-material-sheen-subsurface-3903.md) deferred the scaling because NSGo's software rasterizer evaluated screen-space derivatives as zero.

## Decision

- **Width**: `render3d.SubsurfaceWrap(radius, curvature)` is `min(radius * curvature, 1)` for a solid surface, `curvature` being how far the unit normal turns per scene unit (1/R on a sphere), so the wrap is the angle light travelling `radius` under the surface turns through, capped at half-Lambert. A flat surface does not wrap. A negative or NaN curvature means unknown and keeps the fixed 0.5; a thin surface stays -1. `material_subsurface_wrap_curved` is its WGSL twin, and `material_subsurface_wrap(radius)` calls it with an unknown curvature, so other includers keep their behavior.
- **Raster**: the feature shader takes `length(fwidth(N)) / length(fwidth(P))` of the interpolated normal and world position in uniform control flow, before any discard, and passes -1 where `fwidth(P)` is zero, which is every pixel on a device without derivatives. The lobe-mapped variant scales the radius by the thickness map before the same call. The CPU references (`ShadePoint`, `ShadeClusteredPoint`, `EvaluateProbeIBLLobes`) shade one point with no neighbours and keep the unknown-curvature wrap. [2026-12-21-subsurface-curvature-cpu-references-4074.md](2026-12-21-subsurface-curvature-cpu-references-4074.md) since gives them the curvature as `PBRMaterial.Curvature`.
- **Path tracer**: `RenderCamera` reads the curvature from the hit triangle's vertex normals, for a solid subsurface only, as the RMS principal curvature: the Frobenius norm over sqrt(2) of the in-plane map from position change to unit-normal change. That is 1/R on a sphere and 0.707/R on a cylinder whatever its tessellation, and it is the raster ratio's value for a surface facing the camera; the raster ratio itself moves between the principal curvatures with the view, which a per-triangle value cannot follow. and carries it in an unexported `lightbake.Material` field into `newSurface`, so the CPU and GPU lighting paths and the microsurface walk use the same wrap.
- **NSGo version**: v0.6.0, which this module pins, still returns zero derivatives on the software device; nsgo#4198 (quad derivatives) is fixed upstream but unreleased. Until the bump, software renders, the goldens and the CPU references keep the fixed wrap, and hardware renders and `RenderCamera` scale it; #4074 tracks the bump, the golden and parity regeneration and a curvature input for the CPU references.

## Alternatives considered

- **Keep waiting for an NSGo release with nsgo#4198**: no device would disagree, but the path tracer and hardware renders, which have the curvature today, would keep ignoring `radius`, and a pre-release dependency bump needs the maintainer's approval.
- **A curvature vertex attribute**: device-independent, but it touches every mesh path, vertex layout and pipeline for one optional lobe.
- **Read zero curvature as unknown too**: flat-plane tests against `ShadePoint` would not move, but a nearly flat surface would wrap by almost nothing next to an exactly flat one wrapping by half, a jump inside one smooth mesh.
- **Pass the curvature to the CPU references through `PBRMaterial`**: they would follow the path tracer, but a field whose zero value must mean unknown breaks the plain-value convention of the struct, and the raster parity they serve is with the software device, which has no curvature yet.

## Consequences

- **Benefits**: `radius` controls how far a solid surface scatters in hardware raster renders and `RenderCamera`, which agree on spheres and, for other surfaces, where the raster sees them face on.
- **Costs and known limits**: `RenderCamera` and hardware raster renders of a solid subsurface differ from software raster renders and `ShadePoint` until #4074. When the NSGo bump lands, the software device turns the scaling on, so the `material_subsurface` and lobe-map goldens and their `ShadePoint` parity checks on spheres need the wrap at the sphere's curvature. Flat-shaded meshes have zero curvature inside each face, so they do not wrap in the path tracer, while the raster spikes at face edges.

## Verification

- `go tool nsgo test ./pkg/render3d -- -run 'SubsurfaceWrap'`: `SubsurfaceWrap` over thin, flat, curved, saturated and unknown cases, and `material_subsurface_wrap_curved` on the software GPU matching it.
- `go tool nsgo test ./pkg/render3d/lightbake -- -run 'TriangleCurvature|SolidSubsurfaceWrapsByCurvature|SheenAndSubsurface|LobeMaps|CameraGPULighting'`: a triangle's curvature is 1/R on a sphere, 1/(R sqrt(2)) on both triangles of a cylinder quad at 1 and 8 height segments, and 0 flat-shaded; a surface curved about Y lit from just behind stays dark with a small radius and matches `ShadePoint` with the scaled wrap with a large one, while a flat plane stays dark; the flat-plane `ShadePoint` comparisons use no wrap; the GPU lighting path matches the CPU on a flat and a bent sheet.
- `go tool nsgo test ./pkg/scenemodel -- -run 'TestSolidSubsurfaceWrapsByCurvatureOnHardware|HardwarePipelines|Lobe'`: on the hardware device a sphere of radius 0.5 with radius 1 and 0.02 matches `ShadePoint` with wraps of 1 and 0 just past the terminator, and fails with the fixed wrap; every feature variant still compiles on hardware.
