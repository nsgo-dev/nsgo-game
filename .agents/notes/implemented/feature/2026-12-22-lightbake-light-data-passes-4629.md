# Agent Note: Light passes, data passes and light groups in RenderCamera

Status: implemented

## Problem

`RenderCamera` returned only the finished image (#4629). Rebalancing a lamp or a reflection meant rendering again, and a compositor or denoiser had no depth, normals or albedo to work with.

## Decision

`CameraRenderOptions.Passes` and `LightGroups` select buffers that `CameraImage.Passes` returns. `pkg/render3d/lightbake/passes.go` holds the feature, and the tracer calls a recorder (`passPixel`) that is nil when nothing is asked for.

- **One set of paths**: the recorder only watches the paths of the image. It draws no random number, so `Pix` keeps its bytes and the passes add up to it.
- **Splitting what was added**: producers report their proportions by lobe and light group, and the final contribution, after throughput and clamps, is divided by them. Recording unclamped light per lobe would not add up to a clamped image.
- **Lobe shares**: at the first scatter each lobe gets its share of the BSDF in the chosen direction, not the whole path, because the path's weight already covers every lobe that could have sampled it. A microsurface weighs only the lobe it sampled, so there that lobe takes all.
- **Objects hidden from one kind of ray**: light sampling gives their light to the lobes that see them, but a continued path that reaches one still splits it by BSDF share, so a little of it can show in the other lobe's pass. The sum is exact.
- **Color** is the lobe's reflectance at the first hit, and `Direct` and `Indirect` are divided by it after averaging, as in Cycles. A channel with light but no color keeps the light with a color of 1, so reconstruction always holds.
- **Lobe kinds**: sheen and subsurface count as diffuse and clearcoat as glossy, which keeps three passes for every material. A photon caustic is indirect.
- **Data passes** take the first surface that is not composited over what lies behind it, and average over the samples that reach one, so depth does not mix with the sky; `Coverage` keeps the share. Indices take a majority, since their mean means nothing.
- **Light groups** are named by scene object in the options, not in the scene file, because they describe a render. Everything not listed goes to `Ungrouped`, so a forgotten lamp shows. The option is a pointer, so `CameraRenderOptions` stays comparable.
- **Per-goroutine tracer copies** carry the recorder, which leaves the tracer's signatures alone.
- **Default bits**: hooks that do arithmetic are not inlined and recompute products from their factors. On arm64 the compiler fuses a multiply and an add only when the product has one use, so sharing a product with a hook would change default renders.
- **GPU**: with `Hardware` and `HardwareShadows` shading stays on the host, and all passes work. `HardwareShading` returns lobes and lights already summed, so light passes and groups are an error there, while data passes work.
- **Other options**: adaptive sampling and sample plans average each pass over the samples of its pixel, caustic photons remember their light, and a random walk counts as diffuse.

## Alternatives considered

- **Rendering once per group or lobe**: no recorder, but the cost multiplies and clamps and adaptive sampling would break the sum.
- **Falling back to the CPU for `HardwareShading`**: it would silently drop the speed that was asked for.
- **Dividing by color per sample**: it is biased where a pixel mixes colors and does not reconstruct the image.
- **A light group field in the scene format**: a format change for a choice that varies per render.

## Consequences

- **Benefits**: relighting and compositing after rendering, and guides for a denoiser.
- **Costs**: light passes evaluate the BSDF again for each contribution at the first surface. Shadow catchers and light removed by a multiply surface appear in no pass.
- **Testing**: `passes_test.go` and `passes_scene_test.go` cover both sums, unchanged pixels and worker counts over scenes for each feature, groups against renders of their lights alone and against sources of one color each, lobes against the BSDF and against light sampling alone, depth and normals against the rasterizer's G-buffer, validation, plan replay and the GPU.
