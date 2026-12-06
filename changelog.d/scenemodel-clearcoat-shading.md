### Added

- `game/render3d`, `game/scenemodel`: `scenemodel.Renderer` and the `render3d.LitPBR*WGSL` pipelines shade a clearcoat GGX layer from material files' `clearcoat` and `clearcoatRoughness` and from glTF `KHR_materials_clearcoat` factors, across directional, clustered local and ambient or probe light; `render3d.NewPBRDrawUniform` now encodes every `render3d.PBRMaterial` field, growing `render3d.PBRDrawUniformSize` from 208 to 224 bytes. Lightmapped and transmissive parts ignore the coat (#3223).
