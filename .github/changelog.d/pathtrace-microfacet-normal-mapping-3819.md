### Fixed

- `game/render3d/lightbake`: `RenderCamera` shades the specular, clearcoat and transmission lobes of a normal-mapped surface with microfacet-based normal mapping (Schüssler et al. 2017), so rough normal-mapped metal and plastic keep the brightness of the same surface without the map instead of losing up to 9% of it, as a lighter band, where the map tilts; the diffuse lobe keeps the rasterizer's relief, and surfaces without a normal map render as before (#3819).
