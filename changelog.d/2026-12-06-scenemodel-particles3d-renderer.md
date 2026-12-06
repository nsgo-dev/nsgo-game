### Added

- `scenemodel`: `Renderer` draws live 3D billboard particle emitters from `Built.Emitters3D` (including `Renderer.Add` handles) in the transparent stage with depth testing, no depth writes, back-to-front per-emitter and cross-emitter depth ordering, `alpha`, `additive`, and `premultiplied` blends, sRGB-decoded material textures and flipbook frames, layer-mask and visibility filtering, and `RenderStats` particle counts; `Built.Emitter3D` looks up emitters by object ID (#3265).
- `assetcheck`: `game check` also validates `particles3d.file` in scene and instance overrides and skips `*.particles3d.yaml` from generic resource parsing (#3265).
