### Added

- `sceneformat` and `scenemodel` add version 4 `environment.screenEffects` with a CPU `vignette` effect applied after tone mapping in `RenderImage` (on both its LDR and HDR paths), and `Renderer.ApplyScreenEffects` applies the same chain to a frame a custom render loop reads back.
