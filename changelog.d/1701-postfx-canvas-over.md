### Added

- `game/postfx`: `Over` and `OverScreen` now compile and run fused WGSL shader chains over `core.Canvas` subtrees and the whole surface for all non-textured built-in effects (`Bloom`, `CRT`, `LensDistortionEffect`, `VignetteEffect`, `FlashEffect`, `ShakeEffect`, `ColorVisionEffect`), while custom Kage effects and textured palette effects await NSGo Kage shader-effect support (#1701).
- `game/postfx`: `Effect.MaxSampleOffset` and `Chain.MaxSampleOffset` compute and validate the capture margin needed by multi-sample passes such as `ShakeEffect` and `Bloom`, wired automatically into `Over` and `OverScreen` (#1701).
- `examples/starburst`: adopts `postfx.Over` with `ShakeEffect` and `FlashEffect` around the arena canvas while keeping the HUD outside the effect and touch controls responsive (#1701).
