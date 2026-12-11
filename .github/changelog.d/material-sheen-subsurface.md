### Added

- `resource`, `scenemodel`: material files take `sheen` (`color`, `strength`, `roughness`) and `subsurface` (`amount`, `color`, `radius`), which `scenemodel.Renderer` shades as a Charlie sheen layer and as diffuse transmission or wrapped scattering (#3903).
- `gltf`, `scenemodel`: `KHR_materials_sheen`, `KHR_materials_diffuse_transmission` and `KHR_materials_volume` load into `gltf.Material` and become a part's `Sheen` and `Subsurface`; `scenemodel.ExportGLB` writes sheen and a thin subsurface back and reports a solid subsurface as a dropped `material_property` (#3903).
- `render3d`: `SheenFeature`, `SubsurfaceFeature`, `MaterialLobeUniform`, `PBRMaterial.Sheen` and `Subsurface`, and `_lobes` variants of the feature shading WGSL (#3903).

### Changed

- `render3d`: `MaterialFeaturesWGSL` and `ClusteredFeaturesWGSL` declare the `_lobes` shading functions, and the existing feature functions call them with sheen and subsurface off; their signatures and output are unchanged (#3903).
