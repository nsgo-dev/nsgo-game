### Added

- `game/scenemodel`, `game/quality`: resolve `environment.glow` into `Environment.Bloom` / `Environment.HasBloom` (with `quality.Preset.Bloom` / `AllowBloom()` gating in `Environment.ForQuality`), extend `PostTarget` with `HasBloom` / `ApplyBloom`, and run `render3d.BloomPass` on an HDR target before `render3d.ToneMapPass` in `Renderer.RecordScene` (with `Renderer.Resize` and `Close` lifecycle management, MSAA and local fog volume support) and `RenderImage` (#3237).

### Changed

- `game/sceneformat`: `GlowDoc.Intensity`, `GlowDoc.Threshold` and `GlowDoc.SoftKnee` are now optional `*float32` pointers so omitted fields take `render3d.DefaultBloomConfig` defaults while explicit zero values are preserved, with updated schema, validation, clone and three-way merge support (#3237).
