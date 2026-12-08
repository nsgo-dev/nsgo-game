### Fixed

- `scenemodel`: a glTF skin whose joint mirrors (a negative scale on one axis) draws, lights and casts shadows like a mesh mirrored by its node, instead of being culled or lit as its back face; a skinned part takes the winding of the joints carrying most of its weight (#3642).

### Added

- `render3d`: `DrawCasterWithWinding` on `DirectionalShadowMap`, `SpotShadowMap`, `PointShadowMap` and `SpotShadowAtlas` draws a caster with a given winding instead of the one its model matrix implies.
