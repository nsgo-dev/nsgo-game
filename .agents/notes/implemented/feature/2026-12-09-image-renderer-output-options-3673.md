# Agent Note: ImageRenderer transparent background, scene antialiasing, linear readback and stats

Status: implemented

## Problem

`scenemodel.ImageRenderer` (and `RenderImage`, built on it) is the documented headless way to render a built scene, but it always cleared to the opaque sky or background color, ignored `environment.antialiasing` although it owns its target, returned only the tone-mapped RGBA8 image, and dropped the `render3d.RenderStats` that `PrepareScene` returns. A consumer needing any of these had to re-implement the direct/HDR/SSR/DOF/region recording (nsgo-dev/nsgo-game#3673).

## Decision

All additions are opt-in or follow the scene, and a scene without `antialiasing` renders byte-identically:

- `RenderImageOptions.TransparentBackground` clears to color 0 (transparent black) instead of `Renderer.ClearColor`, and sets the renderer's unexported `hideSky`, which makes `DrawSky` (including the transmission background's sky) draw nothing. Shaders already write alpha 1 for opaque surfaces and the tone map keeps `src.w`, so alpha is straight on both paths.
- `RenderImageOptions.Antialiasing` (`""` takes the scene) resolves to a `render3d.AAMode`. FXAA runs the CPU `render3d.ApplyFXAA` on the copied RGBA8 frame after the tone map and before screen effects, which is where a display-referred FXAA belongs and keeps the result deterministic. The msaa modes set the sample count only when `MSAA` is 0; the software device has 1 and 4 samples, so both map to 4, and a scene with SSR or a depth of field camera keeps 1 because those passes read single-sampled targets.
- `ImageRenderer.RenderLinear(cam)` records the HDR frame as usual, then reads back the texture the tone map reads (after SSR, DOF and bloom) with `gpu.Device.ReadTexture` and decodes RGBA16F (or the RGBA8 fallback) into a `LinearImage`. `ImageRenderer.ToneMap()` exposes `PostTarget.ToneMap()` so a caller can reproduce the RGBA8 frame on the CPU. `recordHDR` returns that texture for this.
- `ImageRenderer.LastStats()` keeps the stats of the last `PrepareScene`.

## Alternatives considered

1. **A 16-bit display-referred readback on the direct path**: the issue lists it. Not done because the direct path draws into an RGBA8 swapchain, so a 16-bit result would only widen 8-bit values; producing real 16-bit output needs a second render target format on that path. `RenderLinear` returns an error there and points callers to `HDR`.
2. **GPU `render3d.FXAAPass` instead of `ApplyFXAA`**: closer to a real-time path. Rejected because the frame is already on the CPU after readback, and the CPU reference is what the acceptance compares against, so applying it directly is exact by construction.
3. **Premultiplied alpha output**: friendlier to some compositors. Rejected as the default because opaque pixels are identical either way and straight alpha is what `image.RGBA` users and PNG expect; the doc states which.

## Consequences

- **Benefits**: offline pipelines get transparent renders, the scene's AA choice, linear float output and per-frame stats from the one API that matches `RenderImage` pixel for pixel.
- **Costs**: scenes that set `environment.antialiasing` now render differently through `RenderImage` and `game render` than before (the changelog says so). FXAA over a `Region` reads the region's own edge at its border, so region tiles with FXAA can differ from the full frame there.
