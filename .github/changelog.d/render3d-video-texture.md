### Added

- `game/render3d`: `VideoTexture` 3D video playback surface with pure-Go `VideoFrameSource` (`FrameSequenceSource`, `CallbackFrameSource`), GPU NV12/I420 BT.709/BT.601 YCbCr-to-RGB conversion, standalone `Update` and in-frame `UpdatePass`, optional GPU mipmap generation, zero-copy external `*gpu.Texture` wrapping (`ImportExternalTexture`), and `EquirectangularSkyboxPipeline` for 360-degree equirectangular video skyboxes (#4312).
