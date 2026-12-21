# Agent Note: Built scenes keep KHR_materials_variants and ExportGLB writes them

Status: implemented

## Problem

`pkg/gltf` loads `KHR_materials_variants` (`Document.Variants`, `Primitive.VariantMappings`), but `scenemodel.Build` kept only each primitive's default material, so materials and textures only a variant used never reached `Built`, and `ExportGLB` wrote no variants (nsgo-dev/nsgo-game#4077). Tools that edit and re-export a model lost its team colors and skins and had to re-insert the extension by hand.

## Decision

- `Part.Variants` holds a `PartVariant` (index into `Built.Variants`, `Material`, `MaterialID`) for each variant the primitive maps, ordered by variant index. `gltfObject.partVariants` builds each variant material with `gltfMaterial`, so it gets a `MaterialID` from the same key as a default material and shares the ID when both use it. With `materialOverlay`, the overlay's shading is laid over each variant material too. With a replacing material file, `Part.Variants` is nil, because every variant would draw that file.
- `Built.Variants` is a scene-wide list. `builder.variantIndices` registers all of a document's variants the first time one of its primitives has mappings. The n-th variant of a name in a document maps to the n-th entry of that name, so one model keeps its own list, duplicate names included, and models that name variants alike share entries. Variant extras are kept.
- Variant materials count in `Built.Materials` and `Renderer` never draws them: it reads only `Part.Material`, so no GPU material is made for them.
- `ExportGLB` writes each part's variants as the primitive's `mappings`, one per exported material in order of its first variant, through the same `exportMaterial` cache keyed by `MaterialID`. It also adds the mappings to the mesh-sharing signature. The root `variants` list (all of `Built.Variants`, so indices stay stable) and `extensionsUsed` are written only when an exported primitive has mappings, so other scenes export byte-identically. Out-of-range or repeated variant indices on a part, and a variant material whose `UVTexCoord` names a UV set the mesh lacks, are export errors, as that check already is for the part's own material.
- `PartVariant.MaterialExportName` names variant materials by the same rule as `Part.MaterialExportName` (shared `materialExportName`).

## Alternatives considered

- **Keep `Built.Variants` per model (`Model.Variants`) and index per document**: it would match `gltf.Document` exactly, but `ExportGLB` writes one glTF file with one root list, and parts built in code or by grid maps have no model entry. A scene-wide list with name sharing lets "team red" across several models switch together in viewers.
- **Merge variants by name only**: simpler, but a model with two variants of the same name would lose one on export, so the n-th-of-name rule keeps one model lossless.
- **Write the root list whenever `Built.Variants` is non-empty**: lossless for unmapped variants of exported models too, but terrain foliage or hidden objects could then add the extension to a file whose primitives map nothing.
- **Pick the active variant at build or draw time** (the issue's optional part): it needs a scene-format field or a renderer API that swaps GPU materials and pipelines per part. That is a separate feature, so it is not done here.

## Consequences

- **Benefits**: loading a model with variants and exporting it keeps the variants, per-primitive mappings, variant-only materials and textures, and extras. Variants set in code export the same way.
- **Costs and known limits**: `Build` now decodes the textures of variant-only materials, which costs time and memory even though nothing draws them. A variant material reads the part's UVs, which follow the default material's base color texture's UV set and transform, as the default material's other maps already do. `EncodeGLB` still writes no variants.

## Verification

`pkg/scenemodel/export_glb_variants_test.go` builds `crateGLB` with two variants (one with extras), a variant-only material and texture, and a material shared by two primitives' mappings. It checks `Built.Variants`, `Part.Variants`, `Built.Materials` and the reloaded export's mappings, materials, texture and extras, and that re-exporting the re-imported export leaves everything but the nodes byte-identical. It also covers replacing and overlay material files, code-authored variants, and invalid indices. `variants.glb` joins the export goldens, and Khronos `gltf-validator` 2.0.0-dev.3.10 reports no errors or warnings on it. The existing goldens are unchanged.
