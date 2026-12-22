# Agent Note: render3d post-FX quality upgrades (mip-chain Bloom, normal-aware GTAO, SMAA)

Status: implemented

## Problem

Three core built-in post-processing passes in `pkg/render3d` had visual-quality limitations compared to modern reference implementations (#4284):

1. `BloomPass` in `pkg/render3d/post3d.go` only ran single-resolution 9-tap separable Gaussian blur (`BlurPasses`), causing concentric ringing at wide radii, specular firefly flickering on bright sub-pixel HDR highlights, and no selective bloom mask input.
2. `SSAOPass` always reconstructed normals from depth finite differences (introducing faceting on curved or stepped geometry), lacked horizon-based Ground Truth Ambient Occlusion (GTAO), and composited `HalfRes: true` AO via plain bilinear sampling (`fs_ssao_composite`), producing dark halos across foreground/background depth discontinuities.
3. Single-sampled anti-aliasing only offered `FXAAPass` (`AAMode` lacked `"smaa"`), which softens fine high-frequency textures such as checkerboards and thin UI-adjacent detail.

## Decision

Upgrade `BloomPass` and `SSAOPass` in place while adding `GTAOPass` and `SMAAPass` as standalone and `PostComposer`-compatible `PostPass` stages:

- **Progressive mip-chain Bloom (`pkg/render3d/bloom_pyramid.go`, `pkg/render3d/post3d.go`)**:
  - Keep `BloomModeGaussian` as the zero-value default of `BloomConfig.Mode` so existing callers and golden renders (`post3d_bloom.png`) stay byte-identical.
  - Add `BloomModePyramid` (`DefaultPyramidBloomConfig`) running a 13-tap Jimenez (CoD:AW) prefilter + downsample chain across `MipLevels` (default 5, clamped to usable viewport mips) with optional 5-group Karis luminance-weighted averaging (`KarisAverage`) on mip 0 to suppress HDR specular fireflies, followed by a 3x3 tent-filter (`FilterRadius`) additive upsample chain in shader code (`upRT[i]` avoiding hardware float blending for WebGL 2 / GLES 3.0 portability without `EXT_float_blend`).
  - Add selective bloom masking (`BloomPassOptions.MaskTexture`, `SetMaskTexture`, `ApplyWithMask`) to both Gaussian and Pyramid extraction paths using a 1x1 white fallback texture when unmasked.
- **Normal-aware `GTAOPass` and bilateral half-res upsampling (`pkg/render3d/gtao.go`, `pkg/render3d/post3d.go`)**:
  - Upgrade `SSAOPass`'s `fs_ssao_composite` so `HalfRes: true` performs 2x2 depth-aware joint bilateral upsampling with sky cutoff and nearest-depth fallback on thin silhouettes, while leaving full-res compositing unchanged for golden parity.
  - Add `GTAOPass` implementing Jimenez SIGGRAPH 2016 cosine-weighted horizon-angle integration (`SliceCount`, `StepsPerSlice`, `FalloffStart`, `Bias`, `Power`), accepting an optional view-space normal texture (`n * 0.5 + 0.5` matching `SSRPass` and `PixelatedPass`) with edge-preserving depth-reconstructed normal fallback, Jimenez cubic `MultiBounce` colored AO approximation, joint depth+normal bilateral denoise and half-res upsampling, standard-Z plus finite and infinite `ReversedZ` (`Far = +Inf`), and direct `PostPass` implementation (`Execute`, `Resize`, `BeginFrame`, `ApplyCamera`).
- **3-pass `SMAAPass` and `AASMAA` (`pkg/render3d/smaa.go`, `pkg/render3d/aa.go`, `pkg/sceneformat/scene3d.go`)**:
  - Add `AASMAA` (`"smaa"`) to `AAMode` along with `UsesSMAA`, `ParseAAMode`, and `AAMode.Validate`, and accept `"smaa"` in `sceneformat.EnvironmentDoc.Antialiasing` (updating `docs/public/schemas/scene.v4.json`).
  - Implement `SMAAPass` with all three SMAA 1x passes (luma or max-RGB color edge detection with local contrast adaptation, blending weight calculation, and neighborhood blending) using deterministically generated pure-Go Area (`160x560` `FormatRG8Unorm`) and Search (`66x33` `FormatR8Unorm`) LUT textures uploaded at init with no external binary assets, single-gamma hardware sRGB output handling, alpha preservation, `SMAAQualityLow`/`Medium`/`High`/`Ultra` presets, and direct `PostPass` implementation.
- **NSGo v0.7.0 GPU and scope invariants**:
  - All new passes and pyramid bloom paths reject nil/lost devices and disposed scopes, isolate GPU allocations and `render3d.Resources()` tracking inside `runInScope`/`ownedChildScope`, back per-pass uniforms with aligned dynamic-offset rings returning `(buf, offset, err)`, defer-retire replaced targets/buffers/bind groups until `BeginFrame()`/`Close()`, allocate replacement targets transactionally before retiring old ones on `Resize`, validate texture dimension/sample count/usage/depth aspect (rejecting `FormatStencil8` for depth), and never pass `texture_depth_2d` as a WGSL function parameter.

## Alternatives considered

- **Using hardware additive blending (`LoadLoad` + `BlendAdd`) for bloom pyramid upsampling**: Avoids allocating `upRT[0..N-2]` render targets, but blending onto `FormatRGBA16Float` requires `EXT_float_blend` on WebGL 2 / OpenGL ES 3.0 and is not guaranteed across all portable targets. Performing `high + tent(low)` in the upsample fragment shader into small mip targets (~0.33x framebuffer memory) works identically on every backend.
- **Shipping binary PNG/raw blobs for SMAA AreaTex and SearchTex**: Matches upstream C++ SMAA headers directly, but violates this repository's plain-text/no-unnecessary-binary principle and inflates module zip size. Generating the exact 160x560 RG8 analytical trapezoid coverage table and 66x33 R8 superincreasing bilinear-bit search table deterministically in pure Go takes under 2 ms once per process and adds zero binary assets.
- **Replacing `BloomModeGaussian` as the default bloom mode**: Would give pyramid bloom out of the box, but breaks existing `post3d_bloom.png` golden parity and changes visual output for callers relying on single-resolution Gaussian radius/pass tuning. Keeping `BloomModeGaussian` as the zero-value default with `DefaultPyramidBloomConfig()` preserves full backward compatibility.

## Consequences

- **Benefits**: Pyramid bloom renders smooth wide halos across 4–6+ mip levels without concentric ringing, suppresses single-pixel HDR specular fireflies via Karis averaging, and isolates glow to masked objects; normal-aware GTAO removes depth-derivative faceting and supports multi-bounce colored AO plus standard/reversed/infinite-Z depth; bilateral half-res upsampling eliminates dark edge halos in both `SSAOPass` and `GTAOPass`; `SMAAPass` smooths diagonal stair-stepping while preserving crisp high-frequency checkerboard detail far better than `FXAAPass`.
- **Costs and constraints**: `BloomModePyramid` allocates `2*N - 1` small mip render targets (only created lazily when `Mode == BloomModePyramid`); `SMAAPass` allocates ~181 KB of static LUT textures (`AreaTex` + `SearchTex`) plus two full-res `RGBA8Unorm` intermediate targets (`edgesRT`, `weightsRT`); all three passes rely on callers invoking `BeginFrame()` (or `PostComposer.BeginFrame()`) for steady-state retirement draining, with a bounded unframed retirement cap (`32`) as a safety net.
- **Verification**: Covered by `pkg/render3d/postfx_upgrades_test.go` (pyramid wide-halo monotonicity vs Gaussian, Karis firefly suppression vs uniform patch preservation, selective mask isolation in both modes, half-res bilateral halo elimination in `SSAOPass` and `GTAOPass`, normal-aware GTAO faceting reduction, multi-bounce colored crevice lift, standard-Z + finite/infinite reversed-Z parity, `AAMode` / `ParseAAMode` / `sceneformat` `"smaa"` schema validation, deterministic SMAA LUT geometry, diagonal edge smoothing, checkerboard sharpness vs `FXAAPass`, isoluminant `SMAAEdgeColor`, alpha preservation, sRGB single-gamma parity, `PostComposer` execution, mid-encoder ring growth, `core.Scope` owner-capture survival, and zero `ResourceSummary()` leaks), alongside `go tool nsgo check`, `GOOS=js GOARCH=wasm go build`, `staticcheck`, `gameschema -check`, `changelog check`, `internal/repocheck`, and `.agents/notes` verification scripts.
