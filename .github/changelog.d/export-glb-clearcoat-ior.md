### Added

- `game/scenemodel`: `ExportGLB` writes `KHR_materials_clearcoat` and `KHR_materials_ior`, and reports each material setting glTF cannot carry (toon, outline, rim, backlight, anisotropy, parallax, triplanar, alpha hash, blend, culling and depth overrides) as a `material_property` skip (#3902).
