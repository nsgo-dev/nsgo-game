### Added

- `pkg/scene3d`: add asymmetric frustum tangents, signed-angle helpers, custom matrix override on `Projection`, and converging off-axis `StereoCamera` for stereoscopic and XR rendering (#4296).
- `pkg/render3d`: add `StereoCompositePass` (`StereoSideBySide`, `StereoOverUnder`, `StereoAnaglyphRedCyan`, `StereoAnaglyphDubois`) for compositing dual-eye textures (#4296).
- `pkg/scenemodel`: add view-independent dual-eye frame preparation (`PrepareFrame`, `PrepareSceneFrame`, `PrepareStereoFrame`, `PrepareEye`, `PrepareStereo`, `FramePrepStats`) so skinning, morph targets, and shared shadows execute once per frame across both eyes (#4296).
