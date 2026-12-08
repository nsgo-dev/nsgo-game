### Added

- `pkg/gltf`: Add `LoadOptions`, `DefaultMaxDecodedBytes`, `LoadWithOptions`, and `LoadFSWithOptions` so callers loading large trusted glTF/GLB scenes can raise the decoded-byte safety cap beyond the 128 MiB default.
- `pkg/scene3d`: Add `FPSController.LookAt`, `FPSController.MaxLookDelta`, and `NewFlyController` for free-fly 3D cameras with built-in protection against pointer-warp or focus-switch look spikes.
