# Agent Note: Expose a built part's material export name

Status: implemented

## Problem

`ExportGLB` names each material with an unexported rule: `Material.Name`, else the material file's path, else the source glTF material's name, else `material_<MaterialID>`. The material file path lives in the unexported `materialKey`, so code holding a `*Built` could not tell which name a part's material gets in the exported file. Kiln's per-material tools select parts by material name and could only match `material_<ID>` for a YAML material file without a name, while the exported GLB showed its path (#4038).

## Decision

`pkg/scenemodel/export_glb.go` turns the rule into the exported method `(*Part).MaterialExportName`, and `exportMaterial` calls it, so the naming rule stays in one function and the accessor cannot drift from the exporter. The method returns the name before `uniqueMaterialName` adds a `.001` suffix: that suffix depends on export order across the whole file, which a single part cannot know. `ExportGLB` output is unchanged.

## Alternatives considered

- **An exported `Part.MaterialFile` field filled from `materialKey.file`**: callers would have to repeat the four-step fallback and would drift when it changes; a field is also writable, while the key it mirrors is set only by `Build`.
- **Returning the uniqued name**: requires running the export traversal, and the same part could get different names in different exports depending on what else is exported.

## Consequences

- **Benefits**: tools select parts by the material names `kiln inspect` shows for the exported file, including material files without a `name`.
- **Costs**: the fallback order is now public API; changing it changes both the export and the method together.
- **Testing**: `TestPartMaterialExportNameMatchesExportGLB` builds a YAML scene with named, unnamed and default glTF materials and an unnamed material file and requires the set of `MaterialExportName` values to equal the exported material names; `TestExportGLBNamesCodeBuiltMaterials` checks code-built names before the suffix.
