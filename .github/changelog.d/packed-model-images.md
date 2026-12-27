### Added

- `scenemodel`, `render3d`: `Assets.KeepImagesPacked` keeps the pictures of glTF models packed as `render3d.EncodedImage` and decodes at most three at a time for their upload, so a scene no longer holds them decoded next to its textures (#5212).
