# Agent Note: 3D world-space Lensflare system with depth-buffer occlusion

Status: implemented

## Problem

`pkg/render3d` had no world-space light-attached lens flare renderer comparable to Three.js's `Lensflare` / `LensflareElement`. `AnimePostPass` only applies a screen-space 8-tap starburst to bright pixels, which cannot place optical ghost rings/hexes along the light-to-screen-center axis or smoothly attenuate flares as 3D scene geometry partially or fully occludes a light source across hardware and software GPU backends.

## Decision

Implement `Lensflare`, `LensflareElement`, `ProjectLensflare`, deterministic procedural sprite generators (`LensflareTextureImage`), and `LensflarePass` (`LensflareWGSL`) in `pkg/render3d/lensflare.go`:

- **World projection & axis layout**: `ProjectLensflare` projects finite point lights (`viewProj * vec4(pos, 1)`) and infinitely distant directional sun vectors (`viewProj * vec4(dir, 0)`, invariant to camera translation and avoiding far-plane precision loss) into NDC, UV, pixel coordinates, `[0, 1]` source depth (`1.0` forward-Z with `1e-6` default bias, `0.0` reversed-Z with `1e-7` default bias for directional flares), and smooth `EdgeFade` within `[1 - margin, 1]` so flares never sample out-of-viewport depth texels. Elements position at `lightNDC * (1 - Distance)` (`LensflareElementNDC`) as aspect-ratio-correct pixel-sized square quads rotated in isotropic pixel space before NDC scaling (`RotateToCenter` computes the angle in viewport pixel coordinates `atan2(-ndc.Y * vpH, -ndc.X * vpW)` so non-square aspect ratios stay aligned).
- **Portable multi-tap depth occlusion**: `LensflareWGSL` draws bufferless quads via `@builtin(vertex_index)` and evaluates a symmetric 13-tap disk aperture (center + 4 inner ring + 8 outer ring) against `texture_depth_2d` using `textureSampleLevel(lf_depth_tex, lf_depth_samp, suv, 0)` with half-texel UV clamping, honoring both forward-Z (`d >= src_depth - bias`) and reversed-Z (`d <= src_depth + bias`) plus a `has_depth` flag with a 1x1 dummy depth texture when `sceneDepth == nil`. `Draw` and `Encode` trust `cam.Projection.ReversedZ` for standard cameras (`!HasCustomMatrix`) and fall back to `LensflarePass`'s configured `ReversedZ` for custom matrices and `*WithViewProj`. `Encode` validates `dstColor` and `sceneDepth` before opening a color-only `LoadLoad` pass with no depth attachment so `sceneDepth` is never simultaneously bound as both render-pass depth attachment and sampled texture.
- **Same-encoder safety & resource lifecycle**: Per-element uniforms (`LensflareUniformSize` = 80 bytes) live in a dynamic-offset uniform buffer aligned to `max(256, dev.Limits().MinUniformBufferAlignment)` (128 initial slots; grows in a fresh child scope and defers old buffer/scope disposal until `BeginFrame()` when `frameStarted`, ring-cycles otherwise). Base resources sit in a child `baseScope`, and replaceable scene-depth and custom-texture bind groups sit in bounded caches (`8` depth / `32` element entries) that prune invalid entries before eviction and defer retired bind groups so unframed callers never close bind groups mid-encoder while avoiding cleanup accumulation on the parent scope (`nsgo-dev/nsgo#2339`). Procedural presets (`Glow`, `Ring`, `Hex`, `Starburst`, `128x128` linear RGBA8 with guaranteed zero outer borders) upload lazily on first use, and all GPU textures/buffers are tracked in `render3d.Resources()` under owner `"lensflare"` and untracked on idempotent `Close()` or owning scope disposal.

## Alternatives considered

- **Hardware GPU occlusion queries**: Rejected because NSGo's `gpu` package does not expose portable hardware occlusion queries across WebGL 2, OpenGL ES 3, and the headless software renderer, and query readback introduces 1–2 frames of latency. Sampling the scene depth texture directly in the fragment shader is zero-latency, deterministic, and portable across all backends.
- **CPU-side depth readback for occlusion**: Rejected because calling `Device.ReadTexture` on the scene depth buffer every frame stalls the GPU pipeline and fails on swapchain/unreadable targets.
- **Evaluating visibility in the vertex shader**: Rejected because sampling `texture_depth_2d` in the fragment shader is already verified across all NSGo backends (`post3d.go`, `ssr.go`, `fog_volume_pass.go`) and hits the same 13 L1-cached texels per flare without vertex-stage texture-unit limits.

## Consequences

- **Benefits**: Point lights and directional suns render smooth `[0, 1]` partial occlusion and multi-element additive ghosts on hardware and software backends in both forward-Z and reversed-Z pipelines, with zero per-frame allocations once textures/bind groups are cached.
- **Costs & limits**: Because depth sampling requires a single-sampled `texture_depth_2d`, MSAA render targets must pass either a single-sampled resolved/prepass depth texture or `nil` (disabling occlusion). Callers passing `Draw` directly into a custom render pass must ensure `sceneDepth` is not bound as that pass's depth attachment. Scene-model YAML light binding (`pkg/scenemodel`) is intentionally deferred to a separate change to avoid cross-PR conflicts in `pkg/scenemodel`.
