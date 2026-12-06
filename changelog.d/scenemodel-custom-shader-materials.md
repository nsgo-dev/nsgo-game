### Added

- `game/scenemodel`: material files naming a `.wgsl` or `.kage` `shader` and typed `params` now load through `ShaderResolver` (`Assets.Shader`) into `Material.Shader` (`*CustomShader`), compile-check during `Build` with `*sceneformat.FieldError` diagnostics, and draw through `render3d.CustomMaterial` in `Renderer` and `RenderImage` with reference-counted pipeline and bind-group sharing; `localMaterial: true` gives an object its own copy (#3220).
