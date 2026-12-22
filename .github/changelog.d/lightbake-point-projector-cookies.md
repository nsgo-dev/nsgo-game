### Fixed

- `render3d/lightbake`: point light cubemap and `.ies` projector cookies now reach `StaticLight` and shape point light radiance across `RenderCamera`, `BakeScene` lightmaps, light probes and caustic photons, matching `render3d.EvaluatePointCookie`, instead of being dropped from `bake: static` lights (#4448).
