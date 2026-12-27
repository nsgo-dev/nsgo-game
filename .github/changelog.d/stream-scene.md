### Added

- `scenemodel`: `RendererOptions.SceneUploader` uploads the scene a renderer starts with over several frames, and `Renderer.SceneReady` reports when it is drawn (#5215).
- `render3d`: `UploaderOptions.MaxDecodedBytes` limits the memory of decoded uploads that wait for `Uploader.Step` (#5215).

### Fixed

- `scenemodel`: an added drawable with `Instances` no longer draws without the textures that another `Add` is still streaming (#5215).
