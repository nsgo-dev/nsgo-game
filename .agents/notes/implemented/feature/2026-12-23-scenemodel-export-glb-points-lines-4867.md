# Agent Note: Export point clouds and line primitives in scenemodel.ExportGLB (#4867)

Status: implemented

## Problem

`scenemodel.Build` loads glTF `ModePoints` primitives into `Built.PointClouds` ([3D point cloud renderable and glTF ModePoints](2026-12-22-render3d-point-cloud-gltf-points-4257.md), [per-point size attributes](2026-12-23-scenemodel-gltf-point-sizes-4868.md)) and glTF `ModeLines`/`ModeLineStrip`/`ModeLineLoop` primitives into `Built.Lines`, but `scenemodel.ExportGLB` only consulted `Built.Drawables`. As a result, scenes containing point clouds or curve/line objects (such as Blender Point Cloud and Curves objects converted by headless-kiln with `_RADIUS`) lost those primitives on GLB export, and nodes holding only points or lines were pruned.

## Decision

- **Preserve custom attributes and material identity on build**: `PointCloudDrawable` and `LineDrawable` now retain `Custom map[string]render3d.VertexAttribute` (preserving `_RADIUS` on lines and any additional underscore-prefixed attributes on points/lines) alongside `MaterialID`, `HasMaterialID` (exported since [#5070](2026-12-24-scenemodel-points-lines-material-id-5070.md), so code can set them), and unexported `materialKey` and `materialName` from `appendMeshPoints` / `appendMeshLines` so exported point and line primitives share `ExportGLB`'s material deduplication cache with triangle parts while drawables without `HasMaterialID` emit their own materials without colliding on `MaterialID == 0`.
- **Node retention and multi-primitive export**: `glbExporter` indexes non-empty `Built.PointClouds` and `Built.Lines` by `*scene3d.Node`, counts them in `nodeHasGeometry` and `subtreeHasDrawable` so point-only and line-only nodes survive pruning and appear in fallback export roots, and emits them in both hierarchical and `Flatten: true` modes. On an unskinned, non-morphed node carrying both triangle parts and point/line primitives, all primitives are written on the same glTF mesh; on a skinned node (which splits its mesh to an identity root) the point/line mesh stays on the transform node; on a morphed triangle node (where glTF requires every primitive of a mesh to share the same morph targets) point/line primitives are placed on an identity child node (or matching-world-transform sibling under `Flatten`).
- **Attribute encoding and round-trip fidelity**:
  - `ModePoints`: writes `POSITION` (with `min`/`max`), optional `COLOR_0` (converting sRGB `Colors` to linear RGBA when `LinearColors` is empty), `_RADIUS` (`0.5 * effSize * Cloud.Sizes[i]`) when `SizeAttenuation` is true or `_SIZE` (`Cloud.Sizes[i]`) when false, any extra `Custom` attributes, and the material.
  - `ModeLines` / `ModeLineStrip` / `ModeLineLoop`: writes `POSITION` (with `min`/`max`), optional `COLOR_0`, optional `indices` (`UNSIGNED_SHORT` up to 65,535 vertices, else `UNSIGNED_INT`), `Custom` attributes (including `_RADIUS`), and the material.
  - Geometry accessors and meshes are deduplicated by SHA-256 content hash for deterministic output, and scenes without point clouds or lines produce byte-identical output to before.
- **Skip reporting**: hidden, disabled, empty, or detached `PointCloudDrawable` and `LineDrawable` entries are recorded in `ExportReport.Skipped` with `Kind: "point_cloud"` or `"line"`, honoring `IncludeHidden` and `NodeVisibility`.

## Alternatives considered

- **Folding point clouds and lines into `Built.Drawables` as triangle-like `Part` entries**: rejected because `Drawable.Parts` assumes `render3d.Mesh` triangle topology across rendering, picking, shadows, LOD simplification, and physics; keeping `Built.PointClouds` and `Built.Lines` separate and indexing them in `glbExporter` avoids invasive cross-package changes.
- **Always emitting a separate child node for point/line primitives**: rejected because a single glTF mesh natively supports mixed primitive modes, and round-tripping a multi-primitive glTF node should keep its primitives on the same node whenever glTF's morph-target rules permit it.

## Consequences

- **Benefits**: glTF models containing `ModePoints`, `ModeLines`, `ModeLineStrip`, and `ModeLineLoop` primitives (with `COLOR_0`, `_RADIUS`/`_SIZE`, custom attributes, and materials) round-trip cleanly through `scenemodel.Build` and `scenemodel.ExportGLB` in both hierarchical and flattened modes without post-processing patches.
- **Costs**: `PointCloudDrawable` and `LineDrawable` each add an exported `Custom` map field, and `glbExporter` maintains per-node slices and a content-hash cache for non-triangle primitives (zero allocation cost when a scene has none).
