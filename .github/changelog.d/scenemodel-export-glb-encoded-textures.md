### Changed

- `game/scenemodel`: imported PNG, JPEG, and WebP textures keep their original encoded bytes in `Texture.Encoded`, and `ExportGLB` writes unmodified PNG, JPEG, and WebP (via `EXT_texture_webp`) bytes unchanged instead of re-encoding them as PNG (#4820).
