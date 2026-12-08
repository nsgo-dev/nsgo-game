### Fixed

- `game/scenemodel`: an object mirrored by a negative scale (`scaleX: -1` on a primitive `mesh`, a CSG object or a glTF `model` or `modelNode`) no longer draws inside-out: `Renderer` draws a part whose world matrix has a negative determinant with clockwise-front-face variants of its scene and lightmap pipelines, created on the first mirrored part, so it shows its near faces, lights double-sided surfaces from the right side and casts the same shadow as the unmirrored object (#3202).
- `game/render3d`: `DirectionalShadowMap`, `SpotShadowMap` and `PointShadowMap` draw a caster whose model matrix has a negative determinant with a clockwise-front-face depth pipeline, created on the first such caster, so a mirrored caster culls the same faces as an unmirrored one instead of writing its far faces (#3202).

### Added

- `game/render3d`: `PBRLightmapPipelineOptions.Mirrored` creates a lightmap pipeline that takes clockwise triangles as front faces, for models mirrored by a negative scale (#3202).
