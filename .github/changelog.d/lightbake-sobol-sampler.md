### Added

- `render3d/lightbake`: `CameraRenderOptions.Sampler` selects `CameraSamplerSobol`, an Owen-scrambled Sobol sequence that lowers `RenderCamera`'s noise at equal samples per pixel; the default independent sampler renders byte-identically (#4628).
