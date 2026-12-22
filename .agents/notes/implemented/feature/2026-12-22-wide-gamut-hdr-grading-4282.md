# Agent Note: Wide-gamut and HDR display color management, extended grading, and .3dl LUT loader

Status: implemented

## Problem

`render3d.ToneMapPass` and `ApplyToneMap` hardcoded Rec.709/sRGB primaries and `[0, 1]` SDR transfer encoding, ignoring NSGo v0.7.0's swapchain color spaces (`DisplayP3`, `ExtendedLinearSRGB`, `HDR10PQ`, `HDR10HLG`). In addition, `ColorAdjust` and `sceneformat.ColorAdjustDoc` lacked linear white balance (`Temperature`, `Tint`), 3-way `Lift`/`Gamma`/`Gain`, `HueShift`, and Autodesk `.3dl` LUT loading.

## Decision

We extend `render3d` color management, `ToneMapPass`, `ColorAdjust`, `sceneformat.ColorAdjustDoc`, and `scenemodel` with full CPU/GPU parity while preserving 100% backward compatibility for existing sRGB scenes and goldens (building on [Render 3D color grading, 2D strip LUTs, auto exposure, and SSR](2026-12-02-render3d-color-lut-autoexp-ssr.md)).

### Color space resolution and no-double-gamma invariant

- `render3d.ColorSpace` adds `ColorSpaceAuto` (zero value), `ColorSpaceLinearSRGB`, `ColorSpaceSRGB`, `ColorSpaceLinearDisplayP3`, `ColorSpaceDisplayP3`, `ColorSpaceExtendedLinearSRGB` (scRGB where `1.0` is the SDR reference white, as `gpu.ColorSpaceExtendedLinearSRGB` defines it; the Apple backend's `kCGColorSpaceExtendedLinearSRGB` EDR surface uses the same scale, so emitting `PaperWhiteNits / 80` would brighten diffuse white about 2.5x), `ColorSpaceHDR10PQ` (BT.2020 + SMPTE ST 2084 PQ normalized to `10000 nits`), and `ColorSpaceHDR10HLG` (BT.2020 + ARIB STD-B67 HLG).
- `ToneMapPass` resolves `ColorSpaceAuto` from `dev.SurfaceColorSpace()` (`ColorSpaceFromGPU`) and target format (`ResolveColorSpace`), falling back to `ColorSpaceSRGB` if a scRGB swapchain renders to a non-float intermediate or PQ/HLG targets a format narrower than 10-bit (`dstFmt != FormatRGB10A2Unorm && !dstFmt.IsFloat()`), while honoring explicit `OutputColorSpace` overrides.
- In `PostComposer`, a `ColorSpaceAuto` `ToneMapPostPass` that writes into a ping-pong or history target emits SDR sRGB even on an HDR surface, so FXAA, lens and `ShaderPass` stages see display-encoded values rather than PQ, HLG or linear scRGB. When the chain ends display-referred and the destination resolves to scRGB, PQ or HLG, the composer routes the last stage through an LDR target and `fs_blit_encode` linearizes it (sRGB or the tone map's power-law `Gamma`) and encodes it with the tone map's `PaperWhiteNits` and `MaxLuminanceNits`, matching what the tone map would emit for values in `[0, 1]`; history copies the pre-encode texture. Highlights above paper white are lost in this path because the intermediate is SDR; a tone map that writes the destination directly keeps them.
- Whenever `targetFormat.IsSRGB()` is true, `ColorSpaceSRGB` resolves to `ColorSpaceLinearSRGB` and `ColorSpaceDisplayP3` resolves to `ColorSpaceLinearDisplayP3`, so the shader performs gamut conversion in linear light and hardware applies the sRGB OETF exactly once without double gamma.
- For HDR targets, tone-mapping operators anchor shadows and midtones to `PaperWhiteNits` (`DefaultPaperWhiteNits = 203`) across all `MaxLuminanceNits` (`DefaultMaxLuminanceNits = 1000`) values and smoothly extend highlights up to `peakRatio = MaxLuminanceNits / PaperWhiteNits` (`hdr_shoulder_extra` C1 rational shoulder above linear `0.5` for ACES and AgX, extended rational shoulder for Neutral and Reinhard) instead of clipping at `1.0`. `ColorSpaceExtendedLinearSRGB` preserves signed wide-gamut values (`< 0.0`) under `ToneMapNone` and `ToneMapReinhard` while clamping to `[-peakRatio, peakRatio]`.

### Extended grading and uniform layout

- `ColorAdjust` adds zero-neutral `Temperature` (`[-1, 1]`), `Tint` (`[-1, 1]`), `Lift` (`[-1, 1]^3`), `Gamma` (`[-1, 1]^3`), `Gain` (`[-1, 4]^3`), and `HueShift` (degrees in `[-180, 180]`). Go's zero `ColorAdjust{}` remains an exact identity no-op.
- White balance runs in linear Rec.709 before tone mapping using CAT02 LMS gain multipliers precomputed on the CPU (`WhiteBalanceLMSCoeffs`), eliminating divisions and trig from WGSL.
- 3-way `Lift`/`Gamma`/`Gain` (`c = pow(clamp(c*(1+gain)+lift, 0, 1), 1/max(1+gamma, 0.01))`) and Rodrigues `HueShift` around `(1,1,1)/sqrt(3)` (precomputed `cos`/`sin`) run in display-space `apply_color_adjust` alongside `Brightness`, `Contrast`, `Saturation`, and LUT blending; on HDR outputs with active display grading or LUT, grading normalizes by `max(maxChannel, 1.0)` and restores HDR headroom afterward.
- `ToneMapUniformSize` grows from 80 to 160 bytes using 16-byte-aligned `vec4<f32>` fields while preserving bytes `[0..79]` and zero-allocation `AppendToneMapUniforms`.
- `sceneformat.ColorAdjustDoc` adds YAML fields with strict finite/range validation, full 3-way merge support in `mergeColorAdjust`/`colorAdjustEqual`, and a custom `MarshalYAML` that omits zero `[3]float32` triples so existing YAML output remains byte-identical; `scenemodel.Build` forwards all fields, `scenemodel.Assets.LUT` loads `.3dl` alongside `.cube` and strip images (refusing `ImageResolver` fallback for `.3dl`), and `refs.IsAssetPath` and `assetcheck` recognize and validate `.3dl` LUT assets.

### Autodesk `.3dl` LUT loader

- `Parse3DLLUT`, `Load3DLLUT`, and `Load3DLLUTFS` parse Autodesk/Lustre `.3dl` files (`#` comments, optional `3DMESH` and `Mesh <inPower> <outBits>` headers, optional 1D shaper grid lines, and 10/12/16-bit integer entries) into `*CubeLUT`.
- `.3dl` entries arrive in blue-fastest order (R outermost, G middle, B innermost) and are transposed into `CubeLUT`'s red-fastest order (`b*N*N + g*N + r`) on load so CPU `Sample` and GPU 2D strip textures agree identically.

## Alternatives considered

- **Using multiplier-1.0 defaults for `Gamma` and `Gain`**: rejected because Go's zero value `[3]float32{0, 0, 0}` would collapse output to black or divide by zero unless callers always initialized defaults. Offset-from-neutral (`1 + Gain`, `1 / max(1 + Gamma, 0.01)`) makes `ColorAdjust{}` an exact identity no-op.
- **Applying display-space grading after output gamut conversion (in Display-P3 or Rec.2020)**: rejected because `.cube`/`.3dl` LUTs and Rec.709 saturation weights are authored in sRGB/Rec.709; running grading in working sRGB space before gamut conversion preserves artist intent across every display target.
- **Separate post-processing pass for color space conversion**: rejected as the general path because it would allocate an extra full-resolution render target and fail to avoid double gamma when pairing grading with hardware sRGB targets; fusing conversion into `ToneMapPass` keeps resolution single-pass. `PostComposer` adds the encode blit only when display-referred passes follow the tone map on an HDR destination, where PQ or linear values in the intermediate would break those passes.

## Consequences

- **Benefits**: Wide-gamut Display-P3, scRGB, and HDR10 PQ/HLG displays render accurately with verified CPU/GPU parity across `RGBA8Unorm`, `RGBA8UnormSRGB`, `RGB10A2Unorm`, and `RGBA16Float` targets (including headless `nsgotest.Start` swapchain negotiation); artists gain linear white balance, 3-way color wheels, hue shift, and `.3dl` LUTs directly in scene YAML with 3-way merge, `refs`, and `assetcheck` support.
- **Costs**: `ToneMapUniformSize` increased from 80 to 160 bytes (documented under `Changed` in the changelog). Display-space grading (`Brightness`, `Contrast`, `Lift`/`Gamma`/`Gain`, `HueShift`, `Saturation`) and 3D LUTs still operate in `[0, 1]` working sRGB, clamping negative wide-gamut channels while preserving HDR peak headroom above `1.0`.
