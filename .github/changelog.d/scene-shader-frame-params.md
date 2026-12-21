### Added

- `render3d`: custom materials with `CustomShaderDesc.Frame` read a `frame` uniform (`frame.time`, `frame.delta`, `frame.frame`) declared by `FrameWGSL` and bound through `FrameBuffer`, and `CustomMaterial.NewInstance` gives draws sharing one material their own parameter values (#4130).
- `scenemodel`: scene shader materials animate with `frame.time` as `Built.SeekTime` advances, objects carry their own values in the version 4 `shaderParams` field, and `Built.SetShaderParam` changes them at runtime (#4130).
