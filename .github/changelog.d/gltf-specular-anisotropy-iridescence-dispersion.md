### Added

- `game/gltf` reads `KHR_materials_specular`, `KHR_materials_anisotropy`, `KHR_materials_iridescence` and `KHR_materials_dispersion` into `Material.Specular`, `Anisotropy`, `Iridescence` and `Dispersion`, and `scenemodel.ExportGLB` writes all four back with their textures, so models keep these layers through a load and export; built glTF anisotropy now draws through `Material.Anisotropy` (#4088).

### Changed

- `scenemodel.ExportGLB` writes a material's anisotropy as `KHR_materials_anisotropy` instead of reporting it as a dropped `material_property`, and `Build` gives anisotropic parts the tangents glTF requires for it (#4088).
