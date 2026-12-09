### Fixed

- `game/render3d/lightbake`: `RenderCamera` bends a normal-mapped shading normal toward the geometric normal when its reflection would point below the surface, as Cycles does, so normal-mapped metal no longer renders black speckles where the map tilts; surfaces without a normal map render as before (#3801).
