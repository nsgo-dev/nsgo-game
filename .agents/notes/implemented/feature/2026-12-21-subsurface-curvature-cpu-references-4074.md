# Agent Note: CPU references take the solid subsurface curvature from PBRMaterial

Status: implemented

## Problem

[2026-12-18-subsurface-wrap-curvature-3903.md](2026-12-18-subsurface-wrap-curvature-3903.md) scales a solid `subsurface` wrap by `radius` times the surface curvature in the feature shader and `RenderCamera`, but `render3d.ShadePoint`, `ShadeClusteredPoint` and their variants shade one point with no neighbours and kept the fixed 0.5 wrap of an unknown curvature. NSGo v0.7.0 computes 2x2 quad derivatives on the software device (nsgo#4198), so since the upgrade every rasterizer device wraps a sphere by its curvature, and each parity test that compares a curved mesh with the CPU references rescaled the reference's subsurface term by hand (#4074).

## Decision

- **Input**: `render3d.PBRMaterial.Curvature` is how far the unit normal turns per scene unit at the shaded point (1/R on a sphere). `ShadePoint*`, `ShadeClusteredPoint*` and the area-light lobe path wrap a solid subsurface by `SubsurfaceWrap(Subsurface.Radius, Curvature)`. Zero is a plain value, a flat surface, which does not wrap, as the rasterizer and `RenderCamera` shade a flat surface. `render3d.UnknownCurvature` (-1, any negative or NaN reads the same) keeps the fixed 0.5 wrap.
- **Uniforms**: `Curvature` never reaches `PBRDrawUniform` or `MaterialLobeUniform`; the shader takes the curvature from screen-space derivatives, as it takes the tangent.
- **Image-based light**: `EvaluateProbeIBLLobes` takes no curvature, since only the sign of the wrap (thin or solid) changes probe light.
- **Path tracer**: `lightbake.newSurface` copies its per-hit curvature into the `PBRMaterial` it shades with, so that material is a complete CPU reference input.
- **Tests**: the scenemodel parity checks pass the sphere's curvature (2 for radius 0.5) instead of rescaling the subsurface term, and the lightbake plane checks rely on the zero default. `TestSolidSubsurfaceSphereTerminatorAgreesAcrossDevices` renders one solid subsurface sphere on the software device, the hardware device and `RenderCamera` and matches `ShadePoint` at the sphere's curvature on each. The `material_subsurface` and lobe-map goldens already show the curvature wrap since the v0.7.0 upgrade regenerated them and need no change.

## Alternatives considered

- **Zero means unknown**: existing callers would keep the fixed wrap, but zero is also the curvature of a flat surface. A caller could not ask for the flat result without a sentinel for flatness, and a nearly flat surface would wrap by almost nothing next to an exactly flat one wrapping by half.
- **A curvature argument on each function**: the input would be explicit at every call, but `ShadePoint` has five public variants and `ShadeClusteredPoint` three, all taking `PBRMaterial` already, and `Tangent` already carries per-point geometry for anisotropy there.
- **A field on SubsurfaceFeature**: it would sit next to `Radius`, but `SubsurfaceFeature` is a material property that material files, glTF import and export and `MaterialLobeUniform` carry, while the curvature belongs to the shaded point.

## Consequences

- **Benefits**: a CPU reference of a curved solid-subsurface mesh matches the rasterizer and `RenderCamera` by setting one field, and the parity tests lose their hand corrections.
- **Costs and known limits**: callers that shade a solid subsurface through the CPU references without setting `Curvature` now get no wrap instead of half a wrap; they set the surface's curvature, or `UnknownCurvature` for the old result. `RenderCamera` still shows no wrap past the terminator of a closed mesh, whose own shadow rays block light from below the surface, so the cross-device test compares it only just before the terminator.
