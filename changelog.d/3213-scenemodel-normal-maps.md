### Added

- `pkg/scenemodel`: `Renderer` shades normal maps from material files (`normalMap` with its `scale`) and glTF (`normalTexture`) in lit shading, through vertex tangents that `Build` copies from glTF `TANGENT` or generates for primitives, primitive shapes, CSG parts and grid map tiles, so normal maps also render on the software GPU (#3213).
