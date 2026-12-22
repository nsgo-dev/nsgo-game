### Added

- `pkg/render3d`, `pkg/scenemodel`: added `UVTransform.Rotation`/`Center` (`TransformUV`, `Affine2x3`, `Matrix3`, `UVTransformFromGLTF`), per-slot `MaterialSlotUVs` with `TEXCOORD_0`/`TEXCOORD_1` (`UploadUV2Buffer`) preserved non-destructively during glTF import, and lazy-variant GPU/CPU support for `AlphaMap`, `BumpMap` + `BumpScale`, vertex `DisplacementMap` + `DisplacementScale`/`DisplacementBias`, `DetailFeature` maps, `AnisotropyFeature.FlowMap`, and per-material `EnvMap` + `EnvMapRotation` overrides via `SurfaceMapRenderer` and `scenemodel.Renderer` (#4265).
