### Changed

- `pkg/scenemodel`: `RenderImage` returns an error when `environment.ssr` is enabled with `MSAA` above 1, ahead of the single-sampled SSR step it does not draw yet (#3240).
