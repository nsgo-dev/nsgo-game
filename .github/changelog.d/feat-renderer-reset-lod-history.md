### Added

- `game/scenemodel`: `Renderer.ResetLODHistory` clears the LOD hysteresis history, so a frame renders the same pixels whether or not earlier frames were rendered on that renderer, and the docs list what `ResetVisibility` and `ResetLODHistory` each clear (#3656).
