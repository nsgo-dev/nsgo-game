# Agent Note: Prefiltered KTX2 cubemaps for reflection probes

Status: implemented

## Problem

A scene's `reflectionProbe.cubemap` accepted only a Radiance `.hdr` or `.pic` image, which `scenemodel.Build` prefiltered into GGX roughness mips on every load with constants nobody outside the package could read. Probes shipped at full float precision without mips, every load paid the CPU prefilter, and offline bakers that already assemble prefiltered KTX2 cubemaps could not reference them, because `pkg/ktx2` wrote neither cubemaps nor float formats (#4085). The [editor probe note](./2026-11-25-editor-reflection-light-probes.md) had rejected KTX2 probes for that missing support.

## Decision

- **`.ktx2` probes load as-is**: `sceneformat` accepts `.hdr`, `.pic` and `.ktx2` (`IsReflectionProbeCubemapPath`). `scenemodel` reads a `.ktx2` probe through the existing `KTX2Resolver` with `render3d.DecodeCubemapKTX2` and takes its mip levels as the roughness levels, roughness 0 at level 0 to 1 at the last, without prefiltering or resizing; `ReflectionProbe.Cubemap` is then level 0, sharing `Prefiltered`'s faces. Only RGBA16F and RGBA32F cubemaps are accepted; an 8-bit or 2D file wraps `render3d.ErrInvalidCubemap`.
- **The load-time prefilter is exported**: `scenemodel.PrefilterReflectionProbe(cube, opts)` with `DefaultReflectionProbePrefilterOptions()` (base at most 32, at most 5 levels, 16 samples) is the one function `.hdr` loading calls, so an offline baker reproduces the runtime chain exactly and writes it with `render3d.EncodeCubemapKTX2`. The sky IBL prefilter in `environment.go` keeps its own constants.
- **`pkg/ktx2` writes cubemaps and floats**: `FormatRGBA16F` (VK 97) and `FormatRGBA32F` (VK 109) with a signed-float RGBSDA DFD, BT.709 primaries and linear transfer; `EncodeFloat` and `EncodeFloatCubemap` take caller-built mip chains of `FloatImage`, refuse non-finite channels and saturate half floats at ±65504 with round-to-nearest-even, matching `render3d`'s upload conversion so a probe uploads the same half floats from either file. `EncodeCubemap` writes 8-bit and block cubemaps. All encoders share `assembleContainer`, so `Encode`'s bytes are unchanged.
- **Cubemaps decode per face**: `Decode` stays 2D-only and points to `DecodeCubemap`, which keeps each level's six faces contiguous in `Level.Data` and sets `Texture.Faces`; `FaceData`, `DecodeFaceRGBA` and `DecodeFaceFloat` read one face. Whole-level methods (`DecodeLevelRGBA`, `Transcode`, `TranscodeLevel`, `NewTranscoder`) refuse cubemaps, so a caller written for 2D textures never uploads six faces as one. BasisLZ/ETC1S cubemaps are refused. `Validate` now requires `faceCount` 1 or 6, square cubemaps, and sizes each level's bytes by its faces and layers.
- **Editor bakes follow the path**: `BakeReflectionProbe3D` writes the `.hdr` strip as before, or the prefiltered RGBA16F KTX2 when the probe's path ends in `.ktx2`; `assetcheck` decodes either.

## Alternatives considered

- **BC6H probes**: the issue lists BC6H as optional. It needs a BC6H encoder and a CPU decoder for devices without BC6H sampling and for `HDRCubemap`, far more code than the two float formats; RGBA16F already removes the load-time prefilter, which is the cost the issue is about.
- **Letting `Decode` return cubemaps**: one entry point, but every existing caller (`render3d.LoadKTX2`, the launcher viewport, asset tools) treats `Levels[i].Data` as one 2D image and would silently upload six faces as one. A separate `DecodeCubemap` keeps that assumption true.
- **Prefiltering `.ktx2` probes again on load**: would accept unfiltered KTX2 cubemaps too, but re-runs the cost the change removes and makes the file's mips meaningless.

## Consequences

- **Benefits**: probes ship with their mip chain at half precision and load without CPU prefiltering; external bakers reference their own files; `.hdr` and `.pic` probes behave as before.
- **Costs and known limits**: a `.ktx2` probe's mips are trusted as roughness levels, so a file with a generic box-filtered chain shades too sharp at high roughness. No `game tex` flag writes float or cubemap KTX2 yet; tools call the Go API. 8-bit cubemaps decode but cannot be probes.
- **Verification**: `pkg/ktx2/cubemap_test.go` round-trips RGBA16F (plain and ZLIB) and RGBA32F cubemaps with mips through `Validate` and `DecodeCubemap` exactly, and 8-bit and BC7 cubemaps against their 2D encodings; `float_internal_test.go` round-trips every finite half float. `pkg/scenemodel/probes_ktx2_test.go` checks that a `.hdr` load equals `PrefilterReflectionProbe` with defaults, that a `.ktx2` probe keeps a deliberately non-prefiltered chain unchanged, and that a sphere renders within 2/255 per channel whether its probe comes from the `.hdr` or the KTX2 made from it.
