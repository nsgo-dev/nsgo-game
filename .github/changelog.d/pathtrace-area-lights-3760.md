### Fixed

- `lightbake`: `RenderCamera` and `game render -renderer pathtrace` light the scene with `kind: area` lights, which they dropped without a word, sampling the rectangle with a shadow ray per sample for soft shadows and the rasterizer's `radiance = intensity / area` convention; the new `LightArea` kind with `StaticLight.Right`, `Width` and `Height` carries them, and a light kind the tracer cannot evaluate now fails the render instead of being left out (#3760).
