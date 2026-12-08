### Added

- `pkg/scenemodel`: `Environment.RequiresToneMapPass` reports whether a scene's color adjustments or LUT need a `PostTarget`, so a render loop can choose the HDR path by the same rule `RenderImage` uses (#3236).
