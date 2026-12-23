# Agent Note: Multi-point-light shadow atlas, soft shadow filtering (PCFSoft, PCSS, VSM), and tinted transmissive shadows

Status: implemented

## Problem

`render3d` and `scenemodel` supported only one shadow-casting `PointLight` at a time (`PointShadowMap` and `Limit: 1` in `scenemodel`), offered only `Hard` and 9-tap `PCF3x3` shadow filters (showing 3-step banding above `Softness > 2`, ignoring `DirectionalLight.Angle` for contact-hardening penumbras, and lacking blurred moment maps), and treated transmissive or colored transparent meshes as opaque black shadow casters. Meanwhile, the heaviest `scenemodel` pipeline families (clearcoat-mapped + normal-mapped + lit decals, lobe-mapped + normal-mapped + lit decals, and transmissive + lit decals) already occupy 16/16 fragment sampled textures on WebGPU, leaving zero spare texture slots in Group 1 when lit decals are active.

## Decision

We implement all three shadow capabilities across `pkg/render3d`, `pkg/sceneformat`, and `pkg/scenemodel` while preserving existing uniform byte sizes, backward compatibility with single-light APIs, and the hard `<= 16` WebGPU per-stage texture/sampler limit (building on [Multi-spot shadow atlas](2026-12-06-spot-shadow-atlas-3232.md) and [Directional light angular diameter](2026-12-17-directional-light-angle-4040.md)):

### Multi-point-light shadow atlas (`PointShadowAtlas`)

- `PointShadowAtlas` packs up to `MaxShadowedPointLights` (4) omnidirectional point lights (6 faces each) into a single 2D `FormatDepth32Float` atlas texture, reusing the existing Group 1 point-shadow bindings `(11, 12, 13)` with zero extra textures or samplers.
- Grid sizing adapts to `PointShadowConfig.MaxLights`: `1` light uses a `3x2` face atlas (byte-for-byte identical VRAM to `PointShadowMap`), `2` lights use `6x2`, and `3..4` lights use `6x4`, with per-tile `uv_rect` sub-rectangles and per-face UV clamping (`0.51 * inv_res`) to eliminate cross-face and cross-light bleeding.
- `LightRig.PointShadowTiles` packs per-slot tile indices (`-1` or `0..3`) into `HemiGround.W` and `HemiUp.W` with a normal float32 exponent prefix (`0x20000000 | bits`), keeping `LightUniformSize == 2368`. `ClusterLight.ShadowTile` extends `mask_pad.y` to `ClusterLightPoint` for clustered point shadows. `scenemodel` lifts `ShadowDiagnostics()`'s point-light limit from 1 to 4 and routes `ShadowedPointLights()` through `PointShadowAtlas`.

### Soft shadow filtering (`PCFSoft`, `PCSS`, `VSM`)

- **PCFSoft**: 16-tap rotated Vogel disk with per-texel interleaved gradient noise rotation, eliminating 9-tap stair-stepping at wide `Softness > 2` across directional, CSM, spot, and point shadows without extra bindings or screen-space derivatives.
- **PCSS**: portable comparison-only stratified blocker search (4 depth bands over an 8-tap rotated Vogel search disk) + penumbra width estimation driven by `DirectionalLight.Angle` (`DirectionalShadowConfig.LightAngle`, `CSMConfig.LightAngle`) or local `LightRadius` (`SpotShadowConfig.LightRadius`, `PointShadowConfig.LightRadius`) + 16-tap rotated Vogel PCF. Filter mode and PCSS scale pack into existing padding/filter floats so `ShadowUniformSize` (96), `CSMUniformSize` (416), `SpotShadowUniformSize` (96), `PointShadowUniformSize` (48), and `SpotShadowAtlasUniformSize` (464) stay unchanged.
- **VSM (`VSMShadowMap`)**: renders depth moments `(z, z^2)` into a portable `FormatRGBA16Float` target (NSGo does not expose `FormatRG16Float`, and 32-bit float textures are non-filterable on WebGPU), runs a 2-pass separable 9-tap Gaussian blur (`RecordBlur`) using two aligned uniform slots so H and V passes encode safely in a single submission, and evaluates Chebyshev's upper bound with configurable `MinVariance` and `LightBleedReduction`. In `scenemodel`, VSM replaces directional bindings `(5, 6, 7)` in-place (`+0` textures, `+0` samplers).

### Tinted transmissive shadows (`TransmissiveShadowMap`)

- `TransmissiveShadowMap` renders transmissive (`Transmission > 0`) and colored transparent casters into a `FormatRGBA16Float` target cleared to `(1, 1, 1, 1)` using multiplicative RGB blending (`BlendDst / BlendZero / BlendAdd`) and minimum caster depth in alpha (`BlendOne / BlendOne / BlendMin`), with optional read-only depth testing against the opaque directional shadow map.
- Fragment shaders sample `TransmissiveShadowWGSLAt` via manual 2x2 bilinear `textureLoad` with exact per-texel depth rejection (`t.a <= ref_depth`), requiring **zero samplers**, preventing casters behind a receiver from tinting surfaces in front of them, and preserving crisp smooth edges.
- Gated behind `sceneformat.ShadowSettings.Colored` / `scenemodel.RendererOptions.ColoredShadows` (zero GPU allocations, passes, or shader bindings when disabled). When both lit decals and colored shadows are enabled simultaneously, `scenemodel` drops an unused Group 1 texture pair (spot shadow, point shadow, or cookie atlas) so Group 1 stays `<= 6` textures and every pipeline family stays `<= 16` textures.

## Alternatives considered

- **Depth cubemap arrays for multi-point shadows**: rejected because NSGo cannot attach individual depth cubemap faces or bind `texture_depth_cube_array` portably across WebGL 2, GLES 3, software, and WebGPU backends.
- **`FormatRG32Float` or `FormatRG16Float` for VSM**: rejected because NSGo v0.7.0 does not expose `FormatRG16Float`, and `RG32Float` is neither linearly filterable nor blendable in WebGPU core without optional extensions; `FormatRGBA16Float` is linearly filterable and renderable across every backend.
- **Adding `TransmissiveShadowMap` unconditionally to Group 1**: rejected because worst-case `scenemodel` pipelines (clearcoat+normal+decals, lobe+normal+decals, transmissive+decals) already bind 16/16 fragment textures; gating allocation and dropping an unused Group 1 texture when combined with lit decals preserves the 16-texture ceiling and zero overhead when disabled.

## Consequences

- **Benefits**: Up to 4 simultaneous shadowed point lights in one atlas, banding-free wide soft shadows (`PCFSoft`), angle- and radius-driven contact-hardening penumbras (`PCSS`), blurred moment shadows with light-bleed reduction (`VSM`), and stained-glass RGB tinted shadows (`TransmissiveShadowMap`), all with CPU reference evaluators, JSON schema support, and verified WebGPU `<= 16` texture/sampler and `< 64 KiB` WGSL budgets.
- **Costs**: `PointShadowAtlas` with 3–4 active shadowed point lights renders up to `6x4` cube faces per frame and uses 4x the depth atlas memory of a single point light (1-light scenes remain `3x2` with zero extra VRAM). When lit decals, colored shadows, spot shadows, point shadows, and projector cookies are all simultaneously active in one scene, colored shadows yield to preserve the 16-texture WebGPU limit.
