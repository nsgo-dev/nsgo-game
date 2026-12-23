### Added

- `sceneformat`, `scenemodel`: added built-in `gltfAnimation` component (`clip`, `loop`, `speed`, `autoPlay`, `startTime`) to pose 3D glTF models at build time (`startTime`) and advance default skeleton, node, morph, and pointer animations via `Built.StepAnimations(dt)` and `Built.SeekTime(t)` (#4819).
