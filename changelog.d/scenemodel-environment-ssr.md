### Added

- `scenemodel`: draw `environment.ssr` screen-space reflections via `Renderer.HasSSR` and `Renderer.RecordPost` (with a depth-tested opaque view-space normal+roughness pass honoring material `roughness`, `roughnessMap` and `ormMap` G, `Environment.ForQuality`, viewport resize, zero steady-state allocations, and single-sampled MSAA validation), wired into `scenemodel.RenderImage` (direct and HDR `PostTarget` paths) and the editor 3D viewport (#3240).
