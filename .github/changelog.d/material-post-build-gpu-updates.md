### Fixed

- `scenemodel`: `Renderer` draws sheen, anisotropy, rim, backlight and subsurface changes made after `Renderer.Add`, such as `KHR_animation_pointer` clips through `ApplyPointers`, per instance, and switches a part to the feature pipeline when one of them appears (#5009).
