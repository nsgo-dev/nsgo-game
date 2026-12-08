### Added

- `pkg/scenemodel`: `PostTarget` renders a scene through a linear HDR target with a sampleable depth texture and resolves it with `render3d.ToneMapPass`, so `environment.adjustments` (brightness, contrast, saturation) and its `.cube` or strip LUT reach the image; `RenderImage` takes this path when a scene sets `adjustments`, or always with `RenderImageOptions.HDR` (#3236).

### Changed

- `pkg/scenemodel`: under `RendererOptions.LinearOutput`, `Renderer.ClearColor` returns the linear `sky: color` color and `DrawSky` draws that sky at full float precision, so the background is graded like the geometry (#3236).
