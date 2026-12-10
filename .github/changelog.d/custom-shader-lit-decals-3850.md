### Added

- `game/scenemodel`: a custom `.wgsl` material that calls `scene_decals_draw` or `scene_decals` before its own lighting receives the scene's lit decals as its base color and normal, so they darken in its light and shadow instead of drawing at full brightness over it; shaders that do not call them are unchanged (#3850).
