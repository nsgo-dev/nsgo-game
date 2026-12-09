# Agent Note: ImageRenderer transparent background, scene antialiasing, linear readback and stats

Status: implemented

## Problem

`scenemodel.ImageRenderer` (and `RenderImage`, which wraps it) returned only an opaque, 8-bit, display-referred `*image.RGBA` (#3673). A headless caller could not get a transparent background, the scene's `environment.antialiasing` was ignored even though the image renderer owns its target, the HDR path's linear frame was resolved to RGBA8 and thrown away, and the `render3d.RenderStats` of `Renderer.PrepareScene` were discarded. Each gap pushed callers to drive the software device and `Renderer` themselves and copy the direct/HDR/SSR/DOF/region recording.

## Decision

All four are additive, and a scene that sets none of them renders byte for byte as before (every existing golden is unchanged):

- `RenderImageOptions.TransparentBackground` makes `ImageRenderer.clearColor` return `core.RGBA(0, 0)` for every scene pass and sets the unexported `Renderer.skipSky`, which turns `DrawSky` into a no-op and `HasSky` false, so every path that draws the sky (direct, HDR, fog volumes, transmission background, timed split passes) skips it without a new exported Renderer API. Alpha survives because the tone map, SSR composite, depth of field bokeh, bloom composite, `render3d.ApplyFXAA` and the postfx CPU reference all pass the source alpha through. Alpha blending (`gpu.BlendAlpha`) over a zero clear yields premultiplied color, which is what `image.RGBA` means, so the output is documented as premultiplied.
- `RenderImageOptions.Antialiasing *render3d.AAMode` overrides `Built.Environment.Antialiasing`; nil means the scene's mode. A pointer is used because `render3d.AANone` is the zero value and an override to none must be expressible. `fxaa` runs the CPU `render3d.ApplyFXAA` with `DefaultFXAAOptions` on the tone-mapped frame before screen effects, which makes the acceptance check (`fxaa` equals `ApplyFXAA` of the `none` render) exact. MSAA modes set 4 samples only when `MSAA` is 0, and fall back to 1 when SSR, fog volumes, smoke domains or a depth of field camera need a single-sampled target, so a scene's antialiasing choice never turns a renderable scene into an error. `RenderImage` validates a copy of the options so `MSAA` 0 reaches `NewImageRenderer` unnormalized.
- `ImageRenderer.RenderLinear(cam)` / `RenderSceneCameraLinear()` return a `*LinearImage` (`[][4]float32`, top row first) read with `gpu.Device.ReadTexture` from the texture `PostTarget.ResolveTexture` would tone-map: after SSR, depth of field and bloom, before the tone map. `recordHDR` returns that texture. The decoder handles `FormatRGBA16Float` (half floats) and the `FormatRGBA8Unorm` fallback of `render3d.HDRTarget`.
- `ImageRenderer.LastStats()` returns the stats `PrepareScene` produced for the last frame, region camera included.

## Alternatives considered

- **A 16-bit display-referred readback on the direct path**, as the issue suggests: the direct path draws into the software swapchain, which is always 8-bit bytes, so a real 16-bit result needs a second offscreen RGBA16F target and a renderer compiled for that color format, duplicating every pass of `recordDirect`. Widening the 8-bit frame would only pretend to add precision. `RenderLinear` returns an error on the direct path naming `RenderImageOptions.HDR` instead.
- **`RenderImageOptions.LinearOutput` changing what `Render` returns**: keeps one method, but `Render` returns `*image.RGBA`, which cannot hold values above 1, so a separate method with its own return type is needed anyway.
- **The GPU `render3d.FXAAPass` instead of `ApplyFXAA`**: stays on the device, but needs a sampled single-sampled intermediate on both paths and only matches the CPU reference approximately; the image renderer already post-processes the read-back frame on the CPU for screen effects.
- **An exported `Renderer.SetDrawSky(bool)`**: would serve other callers, but no other caller asked for it; the unexported field keeps the Renderer API unchanged and can be exported later.

## Consequences

- **Benefits**: offline pipelines can composite over another background, honor the scene's AA, keep linear HDR frames for EXR or 16-bit output, and report draw statistics without leaving the API that matches `RenderImage` pixel for pixel. `render_image_output_test.go` pins each acceptance item, with a 32x24 golden for the transparent render.
- **Costs**: a scene that already declared `antialiasing: fxaa` or an MSAA mode renders differently through `RenderImage` (that was the bug). FXAA over a `Region` clamps at the region's edge, so the outermost pixels can differ from a full render. Bloom can leave glow in pixels with alpha 0. The direct path has no linear readback.
