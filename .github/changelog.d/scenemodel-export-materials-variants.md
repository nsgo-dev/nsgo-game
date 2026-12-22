### Added

- `game/scenemodel`: `BuildOptions.MaterialVariants` keeps glTF `KHR_materials_variants` mappings on `Part.Variants` and `Built.Variants`, with their variant-only materials, and `ExportGLB`, `game export` and the editor's export write them back; a variant whose base color texture reads other UVs than its part's mesh carries is reported as `material_variant` (#4077).
