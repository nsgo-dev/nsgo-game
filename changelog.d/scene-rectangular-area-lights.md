### Added

- `pkg/sceneformat`, `pkg/render3d`, `pkg/scenemodel`, `pkg/editor`: add rectangular area lights (`kind: area` with `size: [width, height]`) routed through `scenemodel.Built.SceneLights` and shaded on both clustered storage-buffer and 16-light uniform fallback paths using exact clipped-rectangle Lambertian diffuse form factors and Karis' representative-point specular, with `game check` validation and a 3D rectangle editor gizmo (#3230).
