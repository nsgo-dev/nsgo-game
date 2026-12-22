### Added

- `pkg/render3d`: wide-gamut and HDR output color space management (`ColorSpace`, `ColorSpaceFromGPU`, `ResolveColorSpace`, `ResolveOutputColorSpace`, Display-P3 and Rec.2020 gamut conversion matrices, SMPTE ST 2084 PQ and ARIB STD-B67 HLG transfer functions) with automatic `gpu.Device.SurfaceColorSpace()` adaptation, HDR highlight roll-off (`PaperWhiteNits`, `MaxLuminanceNits`), and no-double-gamma handling on hardware sRGB targets (#4282).
- `pkg/render3d`, `pkg/sceneformat`, `pkg/scenemodel`: extended color grading controls (`Temperature`, `Tint` linear CAT02 LMS white balance, zero-neutral 3-way `Lift`/`Gamma`/`Gain`, and `HueShift`) and Autodesk/Lustre `.3dl` 3D LUT loading (`Parse3DLLUT`, `Load3DLLUT`, `Load3DLLUTFS`) with CPU/GPU parity and `scene.v4.json` schema updates (#4282).

### Changed

- `pkg/render3d`: expanded `ToneMapUniformSize` from 80 to 160 bytes to carry output color space, HDR luminance parameters, white balance LMS gains, 3-way lift/gamma/gain, and hue rotation while keeping `AppendToneMapUniforms` zero-allocation (#4282).
