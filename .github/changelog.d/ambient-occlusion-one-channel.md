### Changed

- `render3d`: `SSAOPass` and `GTAOPass` keep ambient occlusion in `R8Unorm` textures, a quarter of the memory. A shader that samples `AOTexture` finds the value in the red channel alone (#5214).
