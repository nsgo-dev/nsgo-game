### Changed

- `pkg/scenemodel`: a build decodes the textures of its glTF models on all cores before it makes the objects, which takes most of the time out of loading textured scenes (#5351).
- `pkg/render3d/lightbake`: `CameraImage.ToneMap` runs on all cores (#5351).
