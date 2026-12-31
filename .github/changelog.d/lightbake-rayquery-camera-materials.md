### Changed

- `lightbake.RenderCamera` traces whole paths on the ray-query device for the whole PBR material model, soft lights, alpha blending, depth of field, adaptive sampling and ray visibility, instead of shading such scenes on the CPU ([headless-kiln#3586](https://github.com/nsgo-dev/headless-kiln/issues/3586) by @houko)

### Added

- `lightbake.CameraRenderOptions.HardwareWholePaths` keeps scenes the device cannot trace whole on the CPU, and `CameraImage.FallbackReason` says why ([headless-kiln#3586](https://github.com/nsgo-dev/headless-kiln/issues/3586) by @houko)

### Fixed

- `lightbake.RenderCamera` no longer drops the reflections of sphere and narrowed area lights on objects with ray visibility flags such as `castShadow: off` ([headless-kiln#3586](https://github.com/nsgo-dev/headless-kiln/issues/3586) by @houko)
