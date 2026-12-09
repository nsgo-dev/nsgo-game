### Added

- `cutscene`: `SampleGLTFAnimation` reports the tracks it cannot export (`material.*`, `alpha`, `light.*`, `morph.*` and other non-transform properties, activation, animated FOV, actor anim3d states, dialogue, sound, music, signals, particle and custom clips) in the new `scenemodel.GLBAnimation.Skipped`, which `ExportGLB` adds to `ExportReport.Skipped` as `animation_channel` entries (#3765).
