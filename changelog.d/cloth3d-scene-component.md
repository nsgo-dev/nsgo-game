### Added

- `pkg/sceneformat`, `pkg/scenemodel`, `pkg/render3d`: add the built-in `cloth3d` scene component backed by `physics3d.SoftWorld` with deterministic fixed-step `SimulateTo(t)` playback, static `collider3d` and CSG collision support, and in-place GPU vertex buffer updates (`GPUMesh.UpdateVertices`) in `scenemodel.Renderer` (#3268).
