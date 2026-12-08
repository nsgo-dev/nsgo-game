### Added

- `scenemodel`: draw `environment.ssr` screen-space reflections via `Renderer.HasSSR` and `Renderer.RecordPost` (with a depth-tested opaque view-space normal+roughness pass honoring material `roughness`, `roughnessMap` and `ormMap` G, `Environment.ForQuality`, viewport resize, zero steady-state allocations, and single-sampled MSAA validation), wired into `scenemodel.RenderImage` (direct and HDR `PostTarget` paths) and the editor 3D viewport (#3240).

### Changed

- `scenemodel`: `Build` loads a material file's `roughnessMap` into `Material.RoughnessTexture`, so a missing or unreadable roughness map is now a build error, and `NewRenderer` refuses a scene with `environment.ssr` enabled when `SampleCount` is above 1 (#3240).
