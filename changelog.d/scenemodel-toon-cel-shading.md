### Added

- `game/scenemodel`: material files with `shading: toon` now draw with cel shading in `Renderer` (`Material.Shading`, `MaterialToon`, `ToonShading`): each directional, point, spot and clustered light's diffuse term, times its shadow, is quantized into `toon.bands` steps (2 to 8, 0 meaning 3), ambient and light-probe irradiance stay unbanded, and `toon.rim` adds a Fresnel silhouette rim, on clustered and uniform-buffer fallback devices, mirrored parts and vertex-colored models (#3217).
