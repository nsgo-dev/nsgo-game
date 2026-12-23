# Agent Note: Per-point size attributes on glTF ModePoints (#4868)

Status: implemented

## Problem

`pointCloudFromGLTFPrimitive` in `pkg/scenemodel/point_cloud.go` read only `POSITION`, `COLOR_0`, and `Indices` when ingesting glTF `ModePoints` primitives into `Built.PointClouds`. Although `render3d.PointCloud` already supported per-point `Sizes` multipliers ([3D point cloud renderable and glTF ModePoints](2026-12-22-render3d-point-cloud-gltf-points-4257.md)), glTF point clouds exported from DCC tools such as Blender and headless-kiln (`_RADIUS`) rendered with one uniform screen-space point size, forcing callers to replace points with sphere meshes to preserve authored radii.

## Decision

`pointCloudFromGLTFPrimitive` and `appendMeshPoints` in `pkg/scenemodel/point_cloud.go` ingest optional scalar custom attributes on glTF `ModePoints` primitives for both indexed and non-indexed geometry:

- **`_RADIUS` (object-space radius, Blender / headless-kiln convention)**: takes precedence when both `_RADIUS` and `_SIZE` exist on a primitive. Each point's radius is multiplied by `2` to store its object-space diameter in `render3d.PointCloud.Sizes`, and `PointCloudDrawable` is configured with `Size: 1` and `SizeAttenuation: true`. Because `PointsQuadWGSL` computes `world_diam = (Size * Sizes[i]) * model_scale`, points render at their authored world-space diameter scaled by the node transform, and `preparePointClouds` expands frustum-culling bounds by `0.5 * Size * MaxPointSize() = maxRadius`.
- **`_SIZE` (per-point size multiplier)**: stores each point's scalar value directly in `render3d.PointCloud.Sizes` while preserving `Size: render3d.DefaultPointSize` and `SizeAttenuation: false`, matching `render3d.PointCloud.Sizes` semantics.
- **Validation and sanitization**: non-`SCALAR` accessors (including matrix attributes that `pkg/gltf` leaves in `Primitive.Attributes` without decoding into `Primitive.Custom`) and count mismatches against `POSITION` return explicit load errors, matching `COLOR_0` validation. Non-finite (`NaN`, `±Inf`), negative, and float32-overflow values clamp to `0` via `sanitizePointSize` so degenerate DCC points are safely culled without failing the entire model load.
- **Unchanged default**: primitives with neither `_RADIUS` nor `_SIZE` leave `Cloud.Sizes` nil with `Size: render3d.DefaultPointSize` and `SizeAttenuation: false`.

## Alternatives considered

- **Storing raw radius in `Cloud.Sizes` with `PointCloudDrawable.Size = 2`**: rejected because `PointCloudDrawable.Size` is documented as a point diameter (or diameter scale), so callers resetting `Size = 1` would unexpectedly halve every authored radius. Storing `2 * radius` in `Cloud.Sizes` keeps `Size = 1` as a natural 1x scale factor.
- **Adding a custom attribute name field to `BuildOptions`**: rejected as premature API surface; supporting the standard `_RADIUS` (world-space radius) and `_SIZE` (size multiplier) conventions directly covers Blender, headless-kiln, and generic glTF exporters without requiring scene-load configuration.
- **Rejecting negative or non-finite `_RADIUS`/`_SIZE` values as hard load errors**: rejected because DCC point-cloud generators (such as Blender Geometry Nodes) can emit `0` or negative radii to hide individual points; clamping via `sanitizePointSize` keeps those points invisible (`eff_size <= 0`) while rendering the rest of the cloud.

## Consequences

- **Benefits**: glTF `ModePoints` assets carrying `_RADIUS` or `_SIZE` render per-point sizes automatically on both indexed and non-indexed primitives without sphere-mesh workarounds, and frustum culling accounts for world-space point radii via `SizeAttenuation`.
- **Costs**: `_RADIUS` and `_SIZE` are mutually exclusive per primitive (`_RADIUS` wins if both are present), and non-standard custom attribute names are not mapped automatically without explicit post-processing.
