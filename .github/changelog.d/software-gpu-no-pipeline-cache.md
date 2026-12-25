### Fixed

- `scenemodel`: `NewRenderer` no longer attaches a pipeline cache to the software GPU, which never reads it, so software renders such as `RenderImage` stop translating every pipeline into each native backend's shader language and the package's tests run in half the time (#5144).
