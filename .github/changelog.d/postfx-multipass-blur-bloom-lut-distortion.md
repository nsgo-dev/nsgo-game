### Added

- `game/postfx`: add multi-pass `Pipeline` execution with `Effect.Barrier` and `Effect.ResolutionScale`, separable Gaussian/Dual-Kawase blur (`BlurEffect`, `BlurPasses`, `NewBlurPipeline`), mip-chain 2D `BloomPipeline`, `ColorMatrixEffect`, 2D-strip/Hald-CLUT `ColorLUTEffect`, and active `DistortionEffect` supporting all four `DistortKind` modes (#4332).
