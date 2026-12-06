# Agent Note: Material file UV scale and offset are applied per draw

Status: implemented

## Problem

A material file's `uv` block (`scale`, `offset`, `triplanar`) has parsed and validated since [material file maps](../architecture/2026-11-29-material-file-maps-1384.md), but `scenemodel` never read it, so `uv: {scale: [10, 10]}` passed `game check` and changed nothing. Built-in primitives and CSG shapes map 0..1 onto every face whatever the object's size, so a large floor stretched one copy of its texture.

## Decision

`scenemodel.Material.UVTransform` (a `render3d.UVTransform`, zero value the identity) carries `uv.scale` and `uv.offset` from `MaterialFromFile`; when the file sets either, the stored transform is normalized, so an unset scale is `[1, 1]`. A file without `uv` leaves it zero, so its `Material` compares equal to what it was before.

The transform is applied on the GPU per draw, never baked into mesh UVs, so primitive and CSG meshes stay shared by `MeshID` across materials:

- `render3d.PBRDrawUniform.UVTransform` is encoded after the visibility block (`PBRDrawUniformSize` grows from 192 to 208 bytes), and `scenemodel`'s shader prelude computes `uv * uv_transform.xy + uv_transform.zw` in `vs_main`, which every lit, linear, fallback and unlit variant shares. render3d's own `LitPBRWGSL` declares only the first 192 bytes and samples no texture, so it is unchanged; a larger binding than the declared struct is valid.
- `render3d.PBRLightmap.TextureUVTransform` is a second transform beside the lightmap atlas `UVTransform`, encoded as `tex_uv_transform` at the end of `PBRLightmapUniform` (176 to 192 bytes) and applied to UV0 in the lightmap vertex stage, so every material map and the normal-map derivatives see the same transformed coordinates.

Zero scale encodes as `{1, 1}` in both encoders and identity is `uv * 1 + 0`, which is exact in IEEE arithmetic, so materials without `uv` render bit for bit as before. A glTF model with a `material` override samples TEXCOORD_0 with the file's transform on top; a glTF's own `KHR_texture_transform` stays baked into its mesh UVs and is untouched. Material IDs are keyed by file path, so two files that differ only in `uv` already get different `MaterialID`s.

`uv.triplanar` is drawn through object-space box projection on the non-lightmapped path ([material triplanar](2026-12-06-material-uv-triplanar-3201.md)).

## Alternatives considered

- Baking the transform into the mesh UVs on the CPU, as `KHR_texture_transform` is: no shader or uniform change, but every material would need its own copy of a primitive or CSG mesh, breaking `MeshID` sharing and multiplying uploads.
- Packing scale and offset as half floats into the two spare words of the visibility block, keeping `PBRDrawUniformSize` at 192: no size change, but half precision loses offsets and large scales, and the packing would be a trap for the next field.
- Adding the transform to `render3d.Material`'s 80-byte uniform for the lightmapped path: it would reach every material pipeline that shares `MaterialBindingsWGSL`, while the per-draw `PBRLightmap` uniform already belongs to that one path.

## Consequences

Texture tiling and shifting work from plain material files on primitives, CSG shapes and overridden models, lit, unlit and lightmapped. Each per-draw uniform buffer is 16 bytes larger. Shaders that later sample the normal, ORM or emissive maps in `scenemodel.Renderer` must read them at the transformed `in.uv` to stay consistent. `pkg/scenemodel/material_uv_test.go` checks cell positions from above for scale, scale with offset, offset only and no `uv`, on a plane and a CSG slab and on a lightmapped plane, and `testdata/golden/material_uv_tiling.png` holds the repro; the existing goldens do not move.
