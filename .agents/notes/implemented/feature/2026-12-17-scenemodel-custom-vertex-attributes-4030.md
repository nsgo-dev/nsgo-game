# Agent Note: Carry underscore-prefixed glTF vertex attributes through render3d.Mesh and ExportGLB

Status: implemented

## Problem

`ExportGLB` wrote a fixed attribute set (`POSITION` through `WEIGHTS_0`) and `render3d.Mesh` had nowhere to hold other per-vertex data, so glTF's application-specific attributes (names starting with an underscore, such as `_DIRT` or `_MASK`) were lost between loading a model and exporting it, and tools such as Kiln had to patch the exported GLB, matching vertices by world position, which breaks on instanced meshes with per-instance values and on skinned meshes (#4030).

## Decision

- **`render3d.Mesh.Custom`** is a `map[string]VertexAttribute`. A `VertexAttribute` holds `Components` (1 to 4) float32 values per vertex indexed like `Positions`, plus a `Format` (`float`, `unorm8`, `unorm16`) that only decides how a file stores it. Values stay float32 in memory so mesh operations need one code path; the format survives so a normalized byte mask is written back as bytes, not widened to floats.
- **`Mesh.Validate` refuses a name without a leading underscore**, since glTF reserves unprefixed names, along with bad component counts, lengths, non-finite values and normalized values outside [0, 1]. `ExportGLB` validates each part's mesh, so a bad name fails the export instead of writing an invalid file.
- **Loading**: `gltf.Load` decodes every underscore-prefixed SCALAR to VEC4 accessor into `gltf.Primitive.Custom` (matrix accessors stay in `Attributes` only), and `scenemodel.Build` converts them, mapping normalized `UNSIGNED_BYTE`/`UNSIGNED_SHORT` to the unorm formats and every other component type to float.
- **Mesh operations**: operations that only copy, reorder or duplicate vertices carry the attributes: `GenerateNormals` (smooth welding also keys on the custom values, so it never merges vertices that differ only there), `SplitMeshSpatialXZ`, lightmap corner expansion, deform cuts (interpolated), envelope-skin baking. `Subdivide` and `SimplifyMesh` interpolate attributes inside quadric and Loop machinery and drop them (since superseded: [carried through both](2026-12-21-custom-attributes-simplify-subdivide-4124.md)); `ExportGLB` reports a coarser LOD level missing an attribute its level 0 has as `custom_attribute`.
- **Export**: each attribute is written in name order as an accessor under its own name; unorm formats pad elements to a 4-byte stride (`byteStride`), as glTF requires of vertex attributes. The geometry cache key includes a hash of the attributes, so instances sharing a `MeshID` with different values get their own accessors. Related: [TEXCOORD_1 export](../bug-fix/2026-12-09-export-glb-texcoord1-3763.md).

## Alternatives considered

- **Storing raw bytes plus a glTF component type per attribute**: exact for every glTF component type, but every mesh operation would need per-type gather and interpolation code, and code-built meshes would have to encode bytes themselves. Float32 with three formats covers floats and normalized masks, the cases shaders use, and other types still load as their decoded float values.
- **Reporting unprefixed names in `ExportOptions.Report.Skipped` instead of refusing them**: keeps exports going, but a name such as `MASK` is a caller error that would silently vanish from the file; failing in `Validate` puts the error where the mesh is built.
- **Carrying attributes through `SimplifyMesh` and `Subdivide`**: both blend attributes inside their wedge and seam logic; adding a variable-width attribute there is a larger change than the issue needs, and the export report makes the loss visible.

## Consequences

- **Benefits**: a GLB with `_MASK` round-trips through `Build` and `ExportGLB` with identical values and component type, and a mesh built in code exports its attributes directly, per instance.
- **Costs and known limits**: GPU draw paths ignore `Custom`; Draco-compressed primitives do not carry it.
- **Verification**: `pkg/scenemodel/export_glb_custom_test.go` (`TestExportGLBRoundTripsCustomAttributes`, `TestExportGLBWritesCodeBuiltCustomAttributes`), `pkg/gltf/custom_attribute_test.go` (`TestLoadDecodesCustomAttributes`), and `pkg/render3d/vertex_attribute_test.go` (`TestMeshValidateCustomAttributes`, `TestGenerateNormalsKeepsCustomAttributes`, `TestSplitMeshSpatialXZKeepsCustomAttributes`) plus `ExampleVertexAttribute`.
