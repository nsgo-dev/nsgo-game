### Changed

- The game layer, the tools module, every project template and the sample games build against NSGo main at b271391 (v0.7.1-nightly.20261220.0.20261222004926-b271391cc141) and nsgo-tsx main at 5e834a8, so a project that tracks both main branches can use the game layer again (#4553, #4653). The templates require the game commit that does so; the release step repins them to the released game version.

### Fixed

- `game/input`: `DeviceTracker.Attach` builds with NSGo main's `View.OnWheel`, returns the chained wheel handler's answer, and with no handler lets the scroll views around the view take the scroll (#4553).
- `game/scene3d`: `GPUDecalRenderer.UploadTextureRGBA` and `UploadNormalMapRGBA` keep their own copy of the pixels, so a caller may reuse its buffer as soon as they return now that NSGo's `WriteTexture` takes its bytes over (#4553).
- `game/render3d`: `UploadTexture2DArray` and `GPUTexture2DArray.UpdateLayer` keep their own copy of compressed layer bytes, so a caller may reuse its buffer as soon as they return (#4553).
- `game/render3d`: a `GPUBoneTexture` updated more than once before the frame is submitted, as when several skinned characters share one bone texture, keeps each upload's pose instead of drawing every character with the last one, and the GPU morph weights do the same, now that NSGo's `WriteTexture` takes its bytes over (#4553).
- `game/sceneformat`, `game/scenemodel`, `game/resource`, `game/gameui` and the other packages that read CSS colors from game data refuse `currentColor` and `color-mix()` over it as on NSGo v0.7.0, instead of passing validation and then panicking or drawing an unrelated color once NSGo main's `core.ParseColor` accepts them (#4553).
