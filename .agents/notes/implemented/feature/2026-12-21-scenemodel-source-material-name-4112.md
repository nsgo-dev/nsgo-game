# Agent Note: Expose a built part's source glTF material name

Status: implemented

## Problem

`(*Part).MaterialExportName` folds `Material.Name`, the material file path, the source glTF material's name and the generated `material_<MaterialID>` into one string. Exporters to other formats, such as a USD writer naming `Material` prims, need the real glTF name and need to know when there is none so they can apply their own fallback and deduplication. From the folded string they could not tell the generated fallback from a glTF material really named `material_7`, nor a material file path from a glTF name (#4112).

## Decision

`pkg/scenemodel/export_glb.go` adds two read-only accessors beside `MaterialExportName`: `(*Part).SourceMaterialName` returns the unexported `materialName` that `Build` copies from the glTF material, and `(*Part).MaterialFile` returns `materialKey.file`. A glTF material with a `materialOverlay` file laid over it keeps its glTF name and reports no material file, because the overlay only changes shading and `MaterialExportName` already names it after the glTF material. `(*PartVariant).SourceMaterialName` does the same for a `KHR_materials_variants` variant, which already has its own `MaterialExportName`; a variant always draws a glTF material, so it needs no `MaterialFile`. `SourceMaterialName` of a part names its `Material`, which level 0 and the levels without their own material draw; `(*PartLOD).SourceMaterialName` names the material of a coarser level or `PartLOD.Extra` part that has its own, and is empty for a level that draws with the part's, so a caller can tell the two apart (#5164). `MaterialExportName` and the `ExportGLB` output are unchanged.

## Alternatives considered

- **Exported `Part` fields**: callers could overwrite them while the renderer's resource keys stay as `Build` set them, and every `Part` literal in code would grow two fields; the earlier note for #4038 rejected a writable field for the same reason.
- **Comparing `MaterialExportName` with `fmt.Sprintf("material_%d", MaterialID)`**: misnames a glTF material whose real name equals the fallback, which is the bug the issue reports.
- **Reporting the overlay file in `MaterialFile`**: would make the overlay case look like a replaced material to callers that branch on a non-empty path, while its name and identity still come from the glTF material.

## Consequences

- **Benefits**: exporters can name materials from the source without guessing, and keep `MaterialExportName` when they want the GLB name.
- **Costs**: more public methods whose meaning is tied to how `Build` assigns `materialName` and `materialKey.file`.
- **Testing**: `TestPartSourceMaterialName` builds named, look-alike `material_0`, unnamed and default glTF materials, replaced, local and overlaid material files, primitive shapes with and without a file, and a model with generated LODs, and checks both accessors on every part; `TestPartVariantSourceMaterialName` checks a named and an unnamed variant material, plain and under an overlaid material file; `TestPartLODSourceMaterialName` checks levels and extra parts.
