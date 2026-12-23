# Agent Note: Preserve glTF extra vertex color sets (COLOR_1..n) and MAT4 custom attributes

Status: implemented

## Problem

glTF 2.0 allows multiple vertex color sets per primitive (`COLOR_0`, `COLOR_1`, …) and matrix-typed underscore-prefixed custom attributes such as `MAT4` (for Blender `FLOAT4X4` mesh attributes), but `pkg/gltf` decoded only `COLOR_0` and `SCALAR`..`VEC4` custom attributes, `mesh3d.Mesh` (`render3d.Mesh`) carried only a single linear color set (`LinearColors`), and `scenemodel.ExportGLB` emitted only `COLOR_0` and `SCALAR`..`VEC4` custom attributes (#4853). Round-tripping Blender-exported GLBs through `scenemodel.Build` and `scenemodel.ExportGLB` silently dropped `COLOR_1..n` and `MAT4` custom attributes.

## Decision

Mirror the existing `TexCoords`/`ExtraUVs` and `Custom` attribute design across `gltf`, `mesh3d`, `render3d`, and `scenemodel`:

- **glTF decoding (`pkg/gltf`)**:
  - `gltf.Primitive.Colors [][]math3d.Vec4` holds every contiguous color set from `COLOR_0` onward (`Colors[0]` aliases `Colors0`, nil when `COLOR_0` is absent), decoding `VEC3` (alpha expanded to 1) and `VEC4` across `FLOAT`, normalized `UNSIGNED_BYTE`, and normalized `UNSIGNED_SHORT`, and validating count and finiteness on every set.
  - Underscore-prefixed custom attributes on primitives and `EXT_mesh_gpu_instancing` accept `AccessorMat4` alongside `SCALAR`..`VEC4`, decoded via `readFloats` into 16 column-major `float32` components per element.
- **CPU mesh representation (`pkg/mesh3d`, `pkg/render3d`)**:
  - `mesh3d.Mesh` (aliased by `render3d.Mesh`) and `render3d.SkinnedMesh` gain additive field `ExtraColors [][]math3d.Vec4` where `ExtraColors[i]` is `COLOR_(i+1)`, validated for count and finiteness and carried through `GenerateNormals`, `MergeMeshes`, `WeldVertices`, `ToNonIndexed`, `FlipWinding`, `Clone`, `SplitMeshSpatialXZ`, `SliceMesh`, and `TessellateMesh`.
  - `mesh3d.VertexAttribute.Validate` accepts `Components == 16` (`MAT4`) in addition to `1..4`, and `FlipWinding` swaps 16-component attributes alongside `1..4`.
- **Scene build & GLB export (`pkg/scenemodel`)**:
  - `scenemodel.Build` copies `COLOR_1..n` into `Mesh.ExtraColors` and carries them through flat-shading, lightmap expansion, and envelope skinning.
  - `scenemodel.ExportGLB` writes contiguous `COLOR_1..n` sets as `FLOAT` `VEC4` accessors after `COLOR_0` (reporting gaps and missing LOD sets as `"extra_color_set"` in `ExportReport.Skipped`, and hashing `ExtraColors` into `exportGeomKey`), and maps `Components == 16` in `vecAccessorType` to `gltf.AccessorMat4`.
  - `partColor0` also falls back to `Part.Mesh.LinearColors` when `Part.VertexColors` is unset so code-built meshes carrying `LinearColors` + `ExtraColors` export cleanly.

## Alternatives considered

- **Store `COLOR_1..n` as entries in `Mesh.Custom`**: Rejected because glTF 2.0 requires custom attributes to start with an underscore (`_`), so `COLOR_1` cannot be stored in `Mesh.Custom` without violating `Mesh.Validate` or inventing a synthetic prefix that breaks round-trips with standard glTF viewers and Blender.
- **Replace `LinearColors []math3d.Vec4` with `Colors [][]math3d.Vec4`**: Rejected because changing an existing exported struct field breaks `apidiff` compatibility and every caller reading `Mesh.LinearColors` or `Part.VertexColors`.
- **Add a separate `Mat4Custom` map on `Mesh`**: Rejected because `VertexAttribute` already stores arbitrary flat `[]float32` data parameterized by `Components`, so accepting `Components == 16` reuses validation, gathering, hashing, welding, subdivision, simplification, and GLB export without a parallel API.

## Consequences

- **Benefits**: Multi-color-set glTF/GLB assets (`COLOR_0..n`) and `MAT4` underscore-prefixed custom attributes round-trip losslessly through `gltf.Load`, `scenemodel.Build`, and `scenemodel.ExportGLB` while leaving single-color meshes and existing GPU upload layouts untouched.
- **Costs**: `Subdivide` and `SimplifyMesh` continue to drop `ExtraColors` (matching `ExtraUVs`), and GPU draw pipelines still bind only `COLOR_0`.
- **Verification**: Covered by unit and round-trip tests in `pkg/gltf/extra_colors_test.go`, `pkg/render3d/extra_colors_test.go`, and `pkg/scenemodel/export_glb_extra_colors_test.go`.
