### Fixed

- `game/particles`, `game/scenemodel`: 3D billboard particles shade in linear light and encode for the target as sprites do, so they match sprites under glow, on non-sRGB swapchains and on sRGB targets; `ParticlePipelineOptions.LinearOutput` selects linear output for HDR targets (#4558).
- `game/particles`: `BlendPremultiplied` takes straight `Color` and `AlphaCurve` input and the particle, mesh and trail shaders premultiply, so premultiplied particles fade out (#4558).

### Changed

- `game/particles`: callers of `NewParticlePipeline` that draw into a linear HDR target must set `ParticlePipelineOptions.LinearOutput`, and `BlendPremultiplied` emitters that baked premultiplied RGB into `Color` should switch to straight colors (#4558).
