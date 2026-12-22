# Agent Note: MASK base color mips preserve alpha-tested coverage

Status: implemented

## Problem

Runtime mip chains are built by `downsamplePixelsBoxInto` (`pkg/render3d/texture.go`), an area-weighted box filter that averages alpha linearly. For alpha-tested materials (`alphaMode: MASK`, material files' `alpha.mode: cutout`) averaging pushes thin opaque features below the cutoff as levels shrink, so foliage cards, billboard clouds, fences and hair cards thin out and disappear with distance, exactly where impostors and far LOD cards are seen (#4117). Since v0.7.0 the CPU renderer picks a mip level per 2x2 pixel block, so the software renderer shows the loss too.

## Decision

`render3d.TextureUpload.AlphaCoverageCutoff` opts a mipmapped RGBA8 texture into coverage preservation (Castaño, "Computing Alpha Mipmaps"): each level is box-filtered from the unscaled level above, as before, and then its alpha alone is multiplied by one scale so that the share of samples passing `alpha >= cutoff` matches level 0's. `render3d.MaskCoverageCutoff(mode, cutoff, baseAlpha)` returns the texture-alpha cutoff a material's test amounts to (`cutoff / baseAlpha` for `AlphaMask`, zero otherwise).

Coverage is measured on 4x4 bilinear samples per texel footprint, with half cells along the edges as a clamp-to-edge linear sampler reconstructs the texture, not on the texels themselves. A uniform scale cannot split texels of equal alpha (a 1-texel axis line becomes a column of alpha 128 at level 1), and a texel at the cutoff passes a point test while almost none of its filtered footprint does; the bilinear measure is continuous in the scale and follows what the GPU draws.

The fit is exact and linear in the level size: for each sample `passScale` solves the piecewise-linear blend `sum w_i * min(s * a_i, 255) >= cutoff * 255` for the smallest passing scale, the samples are counted into 1/256-wide scale buckets up to 256, and the bucket boundary whose cumulative count is closest to the target wins. Scale 1 wins ties, so a level the box filter already gets right is uploaded unchanged. Products are wrapped in `float64` conversions so fused multiply-add cannot change the bytes across architectures.

The synchronous upload (`uploadTextureLevels`), `GPUTexture.UpdatePixels` (the cutoff is stored on `GPUTexture`) and the `Uploader` (`packPixelTexture`) share `alphaCoverage`, so streamed, re-uploaded, CPU-rendered and GPU-rendered textures hold the same texels.

A valid cutoff on an RGBA8 texture overrides `TextureUpload.GPUMipmaps` in `UploadTexturePixels` and `UpdatePixels` (`uploadTextureWithOptions`): `gpu.Device.GenerateMipmaps` is a plain 2x2 box filter that cannot rescale alpha, so the chain is built on the CPU instead. `UpdateRegion` and `GenerateMipmaps` still regenerate GPU levels with the plain box filter, as documented on the field.

## Wiring

- `scenemodel`: `baseColorCoverage` gives the cutoff for a built-in `AlphaMask` material whose base color is mipmapped from a decoded image (not KTX2, not a custom shader, not alpha hash). It is part of `textureResKey` and `materialResKey`, so a texture shared by a cutout and an opaque material uploads twice and materials testing at different cutoffs do not share a bind group. It is chosen when the part is first acquired; a later runtime change of the cutoff keeps the chain built for the old one.
- `scenemodel` lightmapped parts: `setupHandleLightmaps` builds its own `render3d.Material` per material and uploads its own textures, so its base color upload takes `baseColorCoverage` too and is cached per (texture, cutoff); without it a baked foliage card would still thin out (`TestAlphaCutoutLightmappedDistantCardKeepsThinLines`).
- `render3d.UploadGLTFMaterials` / `UploadGLTFExtendedMaterials`: `gltfTextureKey.coverage` keeps a MASK material's mipmapped base color apart; `GLTFMaterialSet.Texture(image, srgb)` returns the box-filtered upload when there is one and otherwise the first coverage-preserving one. `UploadGLTFUnlitMaterial` sets the option on its single texture.
- KTX2 containers keep the levels they carry; `game assets` does not rescale alpha when it encodes mipmaps.

## Alternatives considered

- **Point-sampled coverage over an 8-bit alpha histogram**: one pass and a 256-entry search per level, an order of magnitude cheaper. It was implemented first and rejected: for 1-texel lines it cannot move level 1 off its doubled coverage (every line texel ties at 128), and the 128 it keeps renders almost invisible through a linear filter.
- **Bisection on the scale evaluating the bilinear coverage each step (NVTT)**: simple, but every step walks all samples again; solving each sample's threshold once and bucketing gives the exact answer in one walk.
- **Building each level from the scaled level above**: no extra buffer, but scaled alpha saturates at 255 and the error compounds down the chain; filtering the unscaled level keeps each level a true box filter of level 0.
- **Turning it on for every RGBA8 texture with alpha**: would change blended and opaque textures, whose mean alpha the box filter already preserves; only alpha-tested surfaces need coverage.

## Consequences

- Thin cutout features keep their silhouette with distance on both renderers: for 1-texel lines at a 0.5 cutoff, the rendered coverage of levels 1 to 3 stays within 1.5% of level 0 and the 8x8 level within 10%, where the box filter falls to zero by level 2 (`TestAlphaCoverageMipsKeepThinLines`, `TestAlphaCutoutDistantCardKeepsThinLines`).
- Opaque, blended, hashed and unmipmapped textures, and RG8/R8 formats, keep byte-identical mips; only alpha changes in a coverage-preserving level.
- Building a MASK chain costs more than the box filter: a worst-case 1024x1024 random mask is about 50 times slower (around 0.2 s), while textures with large uniform regions take the flat-cell shortcut. It runs once per upload, on the `Uploader`'s workers when streamed.
- Levels too small to draw the features (4x4 and below for 1-texel lines) only get the closest share a single scale reaches.
