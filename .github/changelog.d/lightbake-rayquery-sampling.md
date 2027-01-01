### Changed

- `render3d/lightbake`: `RenderCamera` traces whole paths on ray-query devices with the Sobol sampler, environment sampling and its portals, `ClampDirect`, `ClampIndirect` and `FilterGlossy` too, instead of sending such renders to the CPU (#5304).
