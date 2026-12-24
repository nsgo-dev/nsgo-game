### Added

- `game/input`: `Actions.PointerLocked` reports whether the platform still holds the pointer lock (#5093).

### Changed

- `game/render3d`: `ViewportRenderer.RenderEncoder` takes the device from the encoder and no longer has a device parameter (#5093).
- `game/render3d`: shader-graph `vec3` params use WGSL's `vec3<f32>` layout, so a following scalar packs into their last 4 bytes (#5093).

### Fixed

- `game/render3d`: a custom material may declare a float, int or bool parameter right after a `ParamVec3` (#5093).
- `game/render3d`: retained `MaterialDefaults` keep both material layouts through a device loss without any material, and `Valid` covers the unlit layout (#5093).
- `game/render3d`: `LoadKTX2` uploads sRGB ETC2 textures compressed and transcodes sRGB Basis textures to ETC2 on ETC2 devices instead of decoding them to RGBA8 (#5093).
- `game/sound`: a mixer resumes music as soon as the platform allows audio, without waiting for an input action (#5093).
- `game/screen`: `CanFullScreen` follows the platform's report instead of guessing from the form factor (#5093).
