### Added

- `scenemodel`: `Renderer` draws live 3D billboard particle emitters from `Built.Emitters3D` (including `Renderer.Add` handles) in the transparent stage with depth testing, no depth writes, `alpha` (back-to-front sorted), `additive`, and `premultiplied` blends, optional material textures and flipbook frames, layer-mask and visibility filtering, and `RenderStats` particle counts; `Built.Emitter3D` looks up emitters by object ID (#3265).
- `assetcheck` & `refs`: `game check` validates referenced `*.particles3d.yaml` files at the scene `particles3d.file` field (including overrides), and `game mv` rewrites `particles3d.file` in scenes, overrides, and prefabs (#3265).
