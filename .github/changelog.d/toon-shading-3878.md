### Added

- `game/resource`: a material's `toon` block takes `smoothness` for soft band edges, `threshold` for the N·L of the first band edge and `shadowColor` for the hue of the darkest band and cast shadows (#3878).
- `game/sceneformat`: `materialOverlay: true` (scene version 4) keeps a model's or grid map's own glTF materials and textures and lays only the object's material file's shading, toon, outline and rim over them (#3878).

### Fixed

- `game/scenemodel`: cast shadows on toon materials no longer draw a ring of the middle band around their edge or stripe lit surfaces, as a shadow now caps a light's band instead of darkening N·L before banding (#3878).
- `game/scenemodel`: material outlines no longer draw rows of dashes across smooth surfaces of sculpted meshes with small folds (#3878).
