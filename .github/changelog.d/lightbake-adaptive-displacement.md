### Added

- `render3d/lightbake`, `resource`, `scenemodel`, `gltf`: true displacement in `RenderCamera` from a material's `displacement` map (height or tangent-space vector) or glTF's draft `KHR_materials_displacement`, diced adaptively in pixels or to a uniform edge length under a triangle budget (`CameraRenderOptions.Displacement`, `CameraImage.Displacement`) (#4618).
