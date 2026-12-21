### Fixed

- `render3d/lightbake`: spot light projector cookies and `Up` roll orientation now propagate from `scenemodel.Built` into `StaticLight` and modulate spot light radiance across `RenderCamera` (CPU and hardware paths), `Bake` / `BakeScene` lightmaps, `BakeLightProbeGrid`, and caustic photon emission using `render3d.EvaluateSpotCookie`'s projection rules while keeping unprojected scenes bit-identical (#4449).
