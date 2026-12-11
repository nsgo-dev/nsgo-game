### Fixed

- `game/render3d/lightbake`: `UnwrapMesh` measures its tolerances against the mesh's mean edge length, so a millimetre-scale mesh unwraps to the same charts and layout as the same mesh at metre scale with `texelsPerUnit` scaled inversely, instead of a chart per triangle (#3887).
