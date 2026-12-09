### Added

- `game/scenemodel`: `ExportGLB` writes animated assets. `ExportOptions.Animations` embeds sampled `GLBAnimation` clips (such as `cutscene.SampleGLTFAnimation`'s) as glTF animations, joints included, and `ExportOptions.Cameras` writes the scene's cameras; `ExportReport` counts both (#3693).

### Changed

- `game/scenemodel`: `ExportGLB` now writes `KHR_materials_unlit` and `KHR_materials_transmission`, and composes a standalone `RoughnessTexture` into a metallic-roughness map instead of skipping it (#3693).
