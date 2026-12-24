# Agent Note: ExportGLB shares byte-identical vertex and index accessors across meshes

Status: implemented

## Problem

`exportPartGeometry` in `pkg/scenemodel/export_glb.go` shares accessors only between parts with the same `geomCache` key, which starts with the `MeshID`, and `exportExtraGeometry` only between points or lines with identical geometry. Parts with different `MeshID`s got their own copy of every attribute and index list, even when the bytes were identical. Kiln writes multi-scene files with one `ExportGLB` call, and a .blend with three scenes whose meshes share their index buffer and UVs but not their positions grew from 7 accessors to 11 (nsgo-dev/nsgo-game#5036). Resized, mirrored or recolored copies of one shape hit the same case.

## Decision

- `addGeometryAccessor` writes every vertex attribute and index accessor of `exportPartGeometry`, `exportExtraUVs`, `exportExtraColors`, the vertex case of `writeCustomAttributes` and `exportExtraGeometry`. It keeps a map from a `hash/maphash` sum of the count, byte length and bytes to the accessors written with that sum, and on a hit compares component type, type, count, `normalized`, `min` and `max` bit for bit, the bufferView's target and `byteStride`, and the bytes already in the BIN chunk. Only a full match returns the earlier accessor, so a hash collision cannot merge different data.
- The whole accessor is shared, not just its bufferView: the exporter never interleaves, every accessor starts at offset 0 of its own view, and sharing the accessor also saves its JSON.
- Target and bounds are part of the match, so an index list never shares an `ARRAY_BUFFER` view and a `POSITION` never takes a `NORMAL`'s accessor, which has no bounds. The stride follows from component type, type and target today, and is compared so a future padded layout cannot share a tightly packed one.
- Morph deltas keep `addMorphDeltaAccessor`, and `EXT_mesh_gpu_instancing` attributes, skin matrices and animation data keep `addAccessor`, so their sharing and meshopt roles do not change.
- The bufferView is written only after the lookup misses, in the same order as before, and the first accessor written in document order owns the data, so the output stays deterministic and an export whose accessors are all distinct is byte-identical.

## Alternatives considered

- **An option to turn sharing off**: the issue asks for it by default, glTF lets any number of primitives read one accessor, and the importers in use (Blender, three.js, `gltf.Load`, Kiln, which deduplicated these files itself before) read shared accessors per primitive.
- **Merging with the morph delta cache**: a base attribute and a delta with the same bytes would share one accessor, and `gltf.CompressGLB` would then compress it with the lossless codec instead of its role's filter; one cache per kind keeps the roles apart for no measurable cost.
- **Sharing bufferViews between accessors of different counts or offsets**: only needed for interleaved or sub-range data, which this exporter does not write.

## Consequences

- **Benefits**: meshes that differ only in some attributes store the rest once; three quads in three scenes with the same normals, UV sets, tangents, colors, custom attribute and indices drop from 30 accessors to 12.
- **Costs and known limits**: one hash pass over each geometry accessor's bytes. When a shared accessor plays two meshopt roles, such as `NORMAL` in one primitive and a custom `VEC3` in another, `CompressGLB` falls back to the lossless codec for it; this needs identical bytes under two meanings and is correct either way. Default output changes for any scene with repeated geometry, so goldens whose meshes share data shrink.

## Verification

`TestExportGLBSharesIdenticalGeometryAccessors` (`pkg/scenemodel/export_glb_shared_accessors_test.go`) exports three quads with different `MeshID`s and materials, one per glTF scene, that differ only in `POSITION`, and requires every other attribute and the indices to be one accessor each, 12 accessors in all, every bufferView read once, and `gltf.Load` to return each mesh exactly; it fails on the previous exporter with 30. `TestExportGLBSharesIdenticalLineIndices` does the same for two code-built lines' indices. `TestExportGLBKeepsDistinctGeometryAccessors` keeps a UV array one ULP apart and a `NORMAL` with an earlier `POSITION`'s bytes separate, and `TestAddGeometryAccessorMatchesEveryField` (internal) checks that a change in component type, normalization, type, count, bounds (including -0 against +0), target, stride or one bit writes a new accessor.

Seven export goldens shrink, each only by meshes with different `MeshID`s and the same data now sharing it, and Khronos `gltf-validator` 2.0.0-dev.3.10 reports no errors or warnings on any: `composite.glb` (and `meshopt.glb`, its compressed form) 40 to 25 accessors, where the built-in box under the glass pane, the crate model and the grid map's crate tile, read from a second file, draw the same box, and the lid model and lid tile the same lid; `material_layers.glb` 10 to 6 and `variants.glb` 8 to 5, where the crate model's Crate and Lid are boxes of different sizes with the same normals, UVs and indices (and tangents in `material_layers.glb`); `morph_targets.glb` 12 to 8 and `morph_shared.glb` 15 to 11, two boxes with targets of their own on the same base; `scenes_skin_joints.glb` 11 to 7, an envelope-skinned box whose baked vertices equal a plain box's. The other seven goldens, whose accessors are all distinct, are unchanged, and the regenerated files are identical on macOS arm64 and x86_64.
