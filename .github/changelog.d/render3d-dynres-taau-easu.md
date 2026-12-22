### Added

- `pkg/render3d`: temporal super-resolution (`DynamicResolutionTAAU`) and 12-tap edge-directed spatial upscaling (`DynamicResolutionEASU`) with optional 5-tap RCAS sharpening (`RCASSharpness`), depth retention (`KeepDepth`), Halton sub-pixel jitter helpers (`HaltonJitter2D`, `JitterPhaseCount`, `JitterOffset`, `ApplyJitter`), `MipLODBias()`, `ResetHistory()`, `BeginFrame()`, and `UpscaleTemporal` on `DynamicResolutionTarget` (#4398).
