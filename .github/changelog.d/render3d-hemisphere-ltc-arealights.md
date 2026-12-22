### Added

- `render3d`, `sceneformat`, `scenemodel`: add `HemisphereLight` two-color sky/ground ambient fill across `LightRig`, WGSL/CPU shading, `environment.hemisphere`, and `light.kind: hemisphere` (#4272).
- `render3d`, `sceneformat`, `scenemodel`: upgrade real-time area lights with Heitz LTC specular for rectangles and analytical elliptical disks, add `AreaShapeTube` and `AreaShapeSphere` shapes, add `TwoSided` emission, and support mip-filtered `Projector` textures on area lights (#4272).
