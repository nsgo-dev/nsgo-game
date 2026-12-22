### Added

- `render3d/lightbake`: `CameraRenderOptions` gains Cycles-style light-path settings for `RenderCamera`: per-type limits (`DiffuseBounces`, `GlossyBounces`, `TransmissionBounces`, `TransparentBounces`), `ClampDirect` and `ClampIndirect`, `FilterGlossy`, and `DisableReflectiveCaustics` and `DisableRefractiveCaustics` (#4623).
