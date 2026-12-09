# Agent Note: ExportGLB keeps the source names of path-loaded glTF materials

Status: implemented

## Problem

`ExportGLB` named a glTF material after `materialKey.doc.Materials[index].Name`, but `makeGLTFMaterialKey` keys a model loaded from a path by `modelPath` and index and leaves `doc` nil, so every material of a `model:` object, the normal case, was exported as `material_<MaterialID>` (nsgo-dev/nsgo-game#3764). Engines and DCC tools remap imported materials by name, so a scene round trip broke those overrides and made two models' materials indistinguishable.

## Decision

- `gltfObject.meshPartsSkinned` records the source glTF material's name on the part (`Part.materialName`), for path- and document-keyed models alike, and sidecar LOD parts copy it. `materialExportName` uses a material file's path first, then that name, then `material_<MaterialID>` for unnamed and default glTF materials.
- `glbExporter.uniqueMaterialName` gives a name an earlier exported material already took the first free `.001`, `.002`, ... suffix, the way Blender names duplicates, so names stay unique: the same model at two paths, two models with a material of the same name, or a local copy of a material file.
- The name stays out of `materialKey`, which identifies GPU resources across `Built` instances; it is data about the material, not part of its identity.

## Alternatives considered

- **Look the document up again at export time by `materialKey.modelPath`**: no new field, but the builder's document cache does not outlive `Build`, and `Built.Models` misses grid map mesh libraries, so the exporter would need the resolver and could reparse files.
- **Add the name to `materialKey`**: every part copy would carry it for free, but the key is compared to share materials and GPU resources, and a derived field there invites a future key built without it to split IDs.
- **Leave duplicate names as they are**: simplest, and glTF allows it, but importers that match by name merge or drop one of the two, which is the confusion the issue describes.

## Consequences

- **Benefits**: exported glTF-sourced materials carry their authoring names, and every exported material name is unique.
- **Costs and known limits**: which of two same-named materials keeps the bare name follows export order (document order), so reordering objects can move the suffix. The composite export golden changes only in its two glTF material names.

## Verification

`TestExportGLBKeepsGLTFMaterialNames` (`pkg/scenemodel/export_glb_test.go`) exports `crate.glb` at two paths, an unnamed-material and a material-less glTF and a box with a material file, reloads the GLB with `gltf.Load`, and requires `Wood`, `Brass`, `Wood.001`, `Brass.001`, the material file path, two `material_<ID>` fallbacks, unique names and byte-identical repeated exports; it fails before this change. `composite.glb` is regenerated with only `material_4`/`material_5` renamed to `Wood`/`Brass`, and Khronos `gltf-validator` 2.0.0-dev.3.10 reports no errors or warnings on it.
