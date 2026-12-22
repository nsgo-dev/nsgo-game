### Added

- `pkg/scene`: offscreen 2D `SubViewport` (render texture) with optional `*core.Scope`-backed `*core.OffscreenImage` lifecycle, `Filter`, `UpdateMode`, `ClearColor`, `Shader`, `Render`/`RenderScene`/`RenderSceneLit`, `ImageSource`, `Draw`, and `ToLocal`/`ToWorld` coordinate mapping (#4327).
- `pkg/scene`: per-viewport `Scene`, `DrawLit`, and isolated `Shader` hooks on `SplitViewport` for multi-scene and 2D-lit `SplitScreen` rendering and input routing (#4327).
- `pkg/screen`: `ModeKeepWidth`, `ModeKeepHeight`, and fixed-resolution `StretchViewport` mode (`StretchMode`, `ViewportSmoothing`) for pixel-grid-locked rendering (#4327).
