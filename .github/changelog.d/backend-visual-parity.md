### Added

- `game/gametest`: cross-GPU backend visual parity helpers (`CompareImages`, `DefaultBackendParityTolerance`, `CompositeParityDiff`, `AssertBackendParity`, `OpenHardwareRenderer`, and `NSGO_REQUIRE_HARDWARE_GPU` / `NSGO_PARITY_DIFF_DIR`) with RMSE, PSNR, windowed SSIM, blank-frame rejection, and side-by-side diff artifact output (#4439).
- `game/scenemodel`: 7-scene procedural 3D backend visual parity corpus (`BackendParityCorpus`, `TestBackendVisualParity`) and WebAssembly Chromium WebGPU/WebGL 2 parity harness wired into `.github/workflows/nightly.yml` (#4439).
