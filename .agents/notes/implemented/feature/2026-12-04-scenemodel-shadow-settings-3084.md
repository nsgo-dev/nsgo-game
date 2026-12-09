# Agent Note: scenemodel reads light shadow settings and shadow map sizes

Status: implemented

## Problem

`scenemodel.Renderer` built its directional and spot shadow maps at a fixed 512 texels and point faces at 256, and fitted the directional map to the bounds of every visible drawable. One large object, such as a 100 m ground, set the texel size for the whole scene, and nothing in a scene file or in `RendererOptions` could change it. The `shadow` block the scene format already validates ([scene light shadow settings](../architecture/2026-11-29-shadow-settings-1387.md)) was parsed and ignored. Shadow maps were also counted as 0 bytes in the renderer's fallback texture accounting, because `gpu.TextureFormat.ByteSize` reports 0 for depth formats.

## Decision

`RendererOptions.ShadowResolution` sizes the directional and spot maps and `RendererOptions.PointShadowResolution` each point face. Zero keeps the previous sizes, exported as `scenemodel.DefaultShadowResolution` (512) and `scenemodel.DefaultPointShadowResolution` (256), so existing scenes and goldens render unchanged. `NewRenderer` refuses a non-zero size that is not a power of two in `[render3d.MinShadowResolution, render3d.MaxShadowResolution]`, the range render3d's shadow maps accept, before allocating anything.

Each frame the renderer reads the `shadow` block of the first directional light, first point light, and up to `render3d.MaxShadowedSpotLights` (4) spot lights via `Built.shadowLights` (see [Multi-spot shadow atlas in render3d and scenemodel](2026-12-06-spot-shadow-atlas-3232.md)), keeping `Built.ShadowLights`'s signature unchanged. A zero field keeps the renderer default, because the format writes these fields with `omitempty` and cannot tell 0 from absent.

- `bias` and `normalBias` replace the depth and normal bias of the directional, spot and point maps; spot and point take them by overriding the uniforms the renderer encodes itself, since their configs are fixed at creation.
- `opacity` becomes the directional `Strength`; spot and point shadow uniforms have no strength.
- `maxDistance` clips the directional map's region to the scene bounds intersected with the cube of half-size `maxDistance` around the camera position, and sets `CasterPadding` to the full bounds' diagonal so occluders between that box and the light still cast. When nothing visible is within the cube the directional map is inactive for the frame. Receivers outside the fitted map are lit, which is what "casts no shadow beyond maxDistance" promises.

The fallback texture accounting counts depth textures at 4 bytes a texel.

## Region choice

The cube around the camera, not the camera frustum, bounds the `maxDistance` region. The cube's size does not depend on where the camera looks, so with `TexelSnap` the quantized extent, and so the texel size, stays fixed while the camera turns; it changes only as the clipped box crosses the scene's edge. The cost is texels spent behind the camera.

## Alternatives considered

- Fitting the map to the camera frustum clipped at `maxDistance`, as the issue proposed, gives up to roughly twice the texel density for a forward-looking camera, but its axis-aligned box changes size as the camera turns, so the texel size steps and shadow edges shimmer while looking around. A bounding sphere of the frustum slice (as `render3d.FitCascades` does) would fix that; it is the natural fit once cascades are wired in, and belongs with that change.
- Reading `cascades` through `render3d.CascadedShadowMap` would resolve the issue's remaining acceptance item, but it needs a second shader path, bind group layout and shadow pass in `scenemodel` and its own golden coverage; it is left for a follow-up so this change stays reviewable, and [scenemodel reads light shadow cascades](2026-12-09-scenemodel-shadow-cascades-3672.md) does it. `softness` has no matching render3d control beyond the two PCF kernels and is left unread too; both are documented as not read yet. [scenemodel reads light shadow softness](2026-12-09-scenemodel-shadow-softness-3672.md) reads it as the PCF tap spacing.
- Raising the default to `render3d.DefaultShadowResolution` (1024) would sharpen every scene but quadruple shadow memory and change existing renders; the default stays 512 and callers opt in.

## Consequences

A scene author can sharpen directional shadows with `maxDistance` and tune acne and darkness per light; an application can raise map sizes through `RendererOptions`. Fog volume light shafts sample the same directional map, so beyond `maxDistance` they are unshadowed too. `CasterPadding` stretches the depth range by the scene's diagonal, which lowers depth precision in very large scenes; `bias` is the knob when that shows as acne.

## Verification

`pkg/scenemodel/shadow_settings_test.go` checks the default and custom map sizes and the texture bytes they add, the rejected sizes, the per-kind bias, normal bias and opacity reaching the uniforms, a rendered shadow that opacity lightens, and that `maxDistance: 8` makes the map at least eight times denser and leaves a point 90 m away outside it.
