### Added

- `game/sprite`, `game/scene`: added custom per-sprite/per-batch GPU shaders (`Sprite.Shader`, `Batch.Shader`), wired 4x5 `ColorMatrix` (`Sprite.ColorMatrix`, `Batch.ColorMatrix`, `ColorMatrix.Mul`, `ColorMatrix.Paint`, `ColorMatrixProgram`), routed `Sprite.Effect` in `Batch.Draw` through GPU `EffectProgram()` via `Drawing.SetShader` (with URI-only atlas support and CPU fallback), and added composable padded 2D `Filter` / `FilterStack` (`DropShadowFilter`, `GlowFilter`, `BlurFilter`, `ColorMatrixFilter`, `ChainFilter`) attachable to `Sprite`, `Batch`, and `scene.Layer` (#4333).
