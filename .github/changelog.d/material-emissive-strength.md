### Added

- `game/resource`: material files take `emissiveStrength`, which multiplies `emissive` and the emission map like glTF's `KHR_materials_emissive_strength`, so a surface glows past 1 for bloom without a dummy emission map, and `scenemodel` exports and imports it through that extension (#4249).
