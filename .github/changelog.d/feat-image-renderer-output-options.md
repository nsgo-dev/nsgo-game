### Added

- `game/scenemodel`: `RenderImageOptions.TransparentBackground` clears to transparent black and skips the sky for compositing; `RenderImageOptions.Antialiasing` overrides the scene's `environment.antialiasing`, which `RenderImage` and `ImageRenderer` now honor (FXAA through `render3d.ApplyFXAA`, msaa modes as the sample count when `MSAA` is 0); `ImageRenderer.RenderLinear` reads back the HDR path's linear float color before the tone map, with `ImageRenderer.ToneMap` giving the options that map it; and `ImageRenderer.LastStats` returns the last frame's `render3d.RenderStats` (#3673).

### Changed

- `game/scenemodel`: a scene with `environment.antialiasing: fxaa`, `msaa2x` or `msaa4x` now renders anti-aliased through `RenderImage` and `game render` instead of ignoring the setting (#3673).
