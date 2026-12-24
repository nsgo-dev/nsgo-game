# Agent Note: glTF material features in material files

Status: implemented

## Problem

`scenemodel.Material` carried per-texture UVs, the clear coat normal, the anisotropy texture, `KHR_materials_specular` and `KHR_materials_volume` from a glTF model, but `resource.Material` had no field for them, so a material file could not restyle such a model without losing them (#5066).

## Decision

1. **`textureUV` and `ormMapUV` are blocks beside the paths** rather than a second form of `texture` and `ormMap`, so both stay plain strings for every existing reader and file.
2. **Only the maps the renderer samples per slot take their own UVs**: `texture`, `ormMap`, `normalMap` and `emissiveMap`, mapped onto `Material.SlotUVs`. `Validate` refuses `uvSet` and `uv` on layer maps, because `SlotUVs` has no entry for them and ignoring the setting would be silent.
3. **A transform that changes nothing inherits the material's `uv`**, as `resolveMaterialSlotUVs` already treats an identity slot.
4. **`resource.Material.LayerMaps` lists the layer maps once**; dependency collection, thumbnails and asset checks read it, so a new layer map cannot be missed in one of them.
5. **`ExportGLB` resolves each core texture's transform through `resolveMaterialSlotUVs`**. It wrote the base color slot's transform on every texture before. Layer textures keep the material's transform. A texture on UV set 1 of a mesh without `TEXCOORD_1` is an error, as `UVTexCoord` already was.

## Alternatives considered

### Let `texture` and `ormMap` take a `TextureMap` form

Rejected because it changes the Go type of two exported string fields.

## Consequences

- **Benefits**: a material file can reproduce these glTF materials, and exporting an object drawn with one keeps them.
- **Costs**: a material with per-texture UVs draws through the surface-map pipeline, which has fewer features than the standard one, as for a glTF model.
- **Verification**: `TestMaterialFileDrawsLikeGLTFMaterial` renders one glTF quad per feature with its own material and with the matching file and compares every pixel; `TestExportGLBWritesMaterialFileGLTFFields` exports and rebuilds each; `TestMaterialGLTFFieldsRefuseBadValues` covers validation.
