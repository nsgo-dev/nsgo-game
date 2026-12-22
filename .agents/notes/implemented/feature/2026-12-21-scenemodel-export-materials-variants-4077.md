# Agent Note: Built scenes keep KHR_materials_variants and ExportGLB writes them

Status: implemented

## Problem

`pkg/gltf` loads `KHR_materials_variants` (`Document.Variants`, `Primitive.VariantMappings`), but `scenemodel.Build` kept only each primitive's default material, so materials and textures only a variant used never reached `Built`, and `ExportGLB` wrote no variants (nsgo-dev/nsgo-game#4077). Tools that edit and re-export a model lost its team colors and skins and had to re-insert the extension by hand.

## Decision

- Keeping variants is opt-in through `BuildOptions.MaterialVariants`, which `game export` (`internal/gamecli/export.go`) and the editor's GLB export (`pkg/editor/bake_export_3d.go`) set. Without it `partVariants` returns nil before touching a variant material, so `Build` decodes no variant-only texture and cannot fail on one.
- `Part.Variants` holds a `PartVariant` (index into `Built.Variants`, `Material`, `MaterialID`) for each variant the primitive maps, ordered by variant index. `gltfObject.partVariants` builds each variant material with `gltfMaterial`, so it gets a `MaterialID` from the same key as a default material and shares the ID when both use it. With `materialOverlay`, the overlay's shading is laid over each variant material too. With a replacing material file, `Part.Variants` is nil, because every variant would draw that file.
- `Built.Variants` is a scene-wide list. `builder.variantIndices` registers all of a document's variants the first time one of its primitives has mappings. The n-th variant of a name in a document maps to the n-th entry of that name, so one model keeps its own list, duplicate names included, and models that name variants alike share entries. Variant extras are kept.
- Variant materials count in `Built.Materials` and `Renderer` never draws them: it reads only `Part.Material`, so no GPU material is made for them.
- `ExportGLB` writes each part's variants as the primitive's `mappings`, one per exported material in order of its first variant, through the same `exportMaterial` cache keyed by `MaterialID`. It also adds the mappings to the mesh-sharing signature. The root `variants` list (all of `Built.Variants`, so indices stay stable) and `extensionsUsed` are written only when an exported primitive has mappings, so other scenes export byte-identically. Out-of-range or repeated variant indices on a part, and a variant material whose `UVTexCoord` names a UV set the mesh lacks, are export errors, as that check already is for the part's own material.
- The part's mesh UVs are baked from the default material's base color `TextureRef` (`uvRef`). `partVariants` leaves out a variant material, other than the default one, whose base color texture has another effective UV set or transform (`sameUVSource`), records it on `Part.droppedVariants`, and `ExportGLB` reports it at LOD level 0 as `material_variant`. Writing the difference as a relative `KHR_texture_transform` is not done: composing a transform with the inverse of another can need shear, which the extension cannot hold.
- `PartVariant.MaterialExportName` names variant materials by the same rule as `Part.MaterialExportName` (shared `materialExportName`).

## Alternatives considered

- **Keep `Built.Variants` per model (`Model.Variants`) and index per document**: it would match `gltf.Document` exactly, but `ExportGLB` writes one glTF file with one root list, and parts built in code or by grid maps have no model entry. A scene-wide list with name sharing lets "team red" across several models switch together in viewers.
- **Merge variants by name only**: simpler, but a model with two variants of the same name would lose one on export, so the n-th-of-name rule keeps one model lossless.
- **Write the root list whenever `Built.Variants` is non-empty**: lossless for unmapped variants of exported models too, but terrain foliage or hidden objects could then add the extension to a file whose primitives map nothing.
- **Keep variants on every `Build`**: the first version did, but every game that only draws a model with skins or team colors then decoded textures nothing draws (eight 2048x2048 skins are about 128 MB of RGBA) and failed to load when a variant-only texture was missing. Building variant materials lazily in `ExportGLB` would need the glTF document and material IDs at export time, so the option is used instead.
- **Pick the active variant at build or draw time** (the issue's optional part): it needs a scene-format field or a renderer API that swaps GPU materials and pipelines per part. That is a separate feature, so it is not done here.

## Consequences

- **Benefits**: loading a model with variants and exporting it keeps the variants, per-primitive mappings, variant-only materials and textures, and extras. Variants set in code export the same way.
- **Costs and known limits**: with `BuildOptions.MaterialVariants`, `Build` decodes the textures of variant-only materials, which costs time and memory even though nothing draws them, and fails when one cannot be loaded. A variant whose base color texture reads another UV set or transform than the default material's is dropped and reported; a variant's other maps read the part's UVs, as the default material's other maps already do. `EncodeGLB` still writes no variants.

## Verification

`pkg/scenemodel/export_glb_variants_test.go` builds `crateGLB` with two variants (one with extras), a variant-only material and texture, and a material shared by two primitives' mappings. It checks `Built.Variants`, `Part.Variants`, `Built.Materials` and the reloaded export's mappings, materials, texture and extras, and that re-exporting the re-imported export leaves everything but the nodes byte-identical. It also covers replacing and overlay material files, code-authored variants, invalid indices, `Build` without the option (no variants, and a broken variant-only texture does not fail it), and a variant whose base color texture has another `KHR_texture_transform` (dropped and reported as `material_variant`). `variants.glb` joins the export goldens, and Khronos `gltf-validator` 2.0.0-dev.3.10 reports no errors or warnings on it. The existing goldens are unchanged.
