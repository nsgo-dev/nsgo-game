### Added

- `lightbake`: `RenderCamera` path-traces sheen and subsurface, with `Material.Sheen` and `Material.Subsurface` taken from the part's material, matching `scenemodel.Renderer` under direct light (#3903).
- `scenemodel`: `ExportGLB` writes a solid subsurface as `KHR_materials_diffuse_transmission` with `KHR_materials_volume`, which loads back as the same radius, instead of reporting it as a dropped `material_property` (#3903).
