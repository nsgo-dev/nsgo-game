### Fixed

- `postfx`: `KawaseDownEffect` keeps its outer taps on pixel centers when `Offset + 0.5` is a whole number (for example `NewBlurPipeline` at `Radius` 3 over 2 passes), so the downsample stays symmetric and draws the same on every GPU (#5104).
