### Added

- `pkg/render3d`, `pkg/scenemodel`: arbitrary world-space clipping planes (`ClipPlane`, `ClipPlanes`, `GPUClipPlanes`, `Renderer.SetClipPlanes`, and `Material.ClipPlanes`) supporting union and intersection modes, lazy zero-overhead shader variants, and optional fragment-stage shadow clipping via `ClipShadows` (#4263).
