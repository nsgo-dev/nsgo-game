### Fixed

- `scenemodel`: order external alpha and premultiplied 3D particle emitters passed to `Renderer.SetParticles3D` from farthest to nearest, preserving caller order for equal depths and additive blends (#3563).
