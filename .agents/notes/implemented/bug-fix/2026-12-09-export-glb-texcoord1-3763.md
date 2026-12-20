# Agent Note: ExportGLB writes a mesh's second UV set as TEXCOORD_1

Status: implemented

## Problem

The glTF loader reads `TEXCOORD_1` into `render3d.Mesh.UV2s`, which lightmaps sample, but `ExportGLB` wrote only `TEXCOORD_0`, and did not report the drop, so a model's lightmap UVs vanished on a scene round trip and a caller generating a second UV set could not deliver it in a GLB (nsgo-dev/nsgo-game#3763).

## Decision

- `exportPartGeometry` writes `UV2s` as a `VEC2` float `TEXCOORD_1` accessor when the mesh has both UV sets for every vertex. It sits in the geometry accessors cached per `MeshID`, so parts drawing the same mesh share it like the other attributes; lightmap sidecars that assign UV2s already give the part a unique `MeshID`.
- glTF numbers `TEXCOORD_n` sets from 0 without gaps, so a mesh with `UV2s` but no `UVs` keeps neither and `exportDrawableMesh` records a `texcoord_1` entry per part in `ExportReport.Skipped`.
- Meshes without `UV2s` produce the same bytes as before; the export goldens do not change.
- `EncodeGLB` wraps `ExportGLB` since nsgo-dev/nsgo-game#4179 ([EncodeGLB as an ExportGLB wrapper](../simplification/2026-12-20-encodeglb-exportglb-wrapper-4179.md)), so it writes `TEXCOORD_1` the same way.

## Alternatives considered

- **Write the second set as `TEXCOORD_1` beside a generated zero `TEXCOORD_0`**: keeps the UV2s, but a reload would see first-set UVs the mesh never had and sample its base color texture at one texel.
- **Write the second set as `TEXCOORD_0` when the first is missing**: valid glTF, but the reloaded mesh would carry the lightmap unwrap as its texture UVs, so the drop would be hidden rather than reported.

## Consequences

- **Benefits**: lightmap unwraps and other second UV sets survive `ExportGLB`, and the one case that cannot be written is reported.
- **Costs and known limits**: exported meshes with a second UV set grow by eight bytes per vertex. Baked lightmap textures are still omitted and reported as `lightmap`.

## Verification

`TestExportGLBWritesTexCoord1` (`pkg/scenemodel/export_glb_test.go`) places a glTF quad with distinct `TEXCOORD_0` and `TEXCOORD_1` twice, exports it, and requires one shared mesh whose reloaded `TexCoords1` equals the source's exactly, a deterministic export and no `texcoord_1` entry; with the UVs removed from the built parts it requires no texture coordinates and one `texcoord_1` entry per object. It fails before this change. Khronos `gltf-validator` 2.0.0-dev.3.10 reports no errors or warnings on the exported quad, and the export goldens are unchanged.
