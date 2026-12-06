### Added

- `game/sceneformat`, `game/scenemodel`: add version-4 `skin` binding (`joints`, `radius`, `subdivisions`) on built-in `mesh` primitives and root `csg` objects with deterministic automatic bone-segment envelope weights, subdivided capsule/cylinder/box tessellation, `Built.Skins` inspection, and per-frame deformation in `scenemodel.Renderer` covering shadows, fog volumes, culling bounds, picking bounds, and cutscene IK/animation tracks (#3258).
