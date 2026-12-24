### Added

- `scenemodel`, `render3d`: `Renderer` draws `KHR_materials_specular` and `KHR_materials_iridescence` (factors, colors, thin film and their textures) on lit parts through a specular-layer variant of the lobe-mapped feature pipeline that matches `lightbake`'s BSDF, with `render3d.EvaluatePBRSpecularLayer` and `EvaluateProbeIBLSpecularLayer` as CPU references; parts without either extension keep their pipelines and pictures (#5008).

### Fixed

- `render3d`: `Material.Validate` accepts a `KHR_materials_iridescence` thickness minimum above the maximum, which glTF allows and which inverts the thickness map, and the optical and specular-layer uniforms keep the inverted range instead of collapsing it (#5008).
