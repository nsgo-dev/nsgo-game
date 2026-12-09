# Agent Note: scenemodel reads light shadow softness

Status: implemented

## Problem

The scene format validates `shadow.softness` on a light, but `scenemodel.Renderer` did not read it, the last field [scenemodel reads light shadow settings](2026-12-04-scenemodel-shadow-settings-3084.md) left after [scenemodel reads light shadow cascades](2026-12-09-scenemodel-shadow-cascades-3672.md). A scene asking for softer shadows rendered like one without the field.

## Decision

`softness` is the spacing, in shadow map texels, between the taps of the 3x3 PCF filter every scenemodel shadow map already uses; 0 keeps 1, adjacent texels. `shadowPCFSpacing` scales the tap step each map's uniforms carry: `ShadowUniforms.TexelSize` for the single directional map, each spot tile's `InvResolution`, the point map's `InvFaceResolution`, and the new `render3d.CSMConfig.PCFSpacing`, which `CSMConfig.EncodeUniforms` multiplies into the cascades' `atlas_params.xy` and the CPU reference `evaluateCSMCascade` reads the same way. No shader changes, so a light without `softness` writes the same uniforms and renders the same bytes.

Taps spaced further apart compare the receiver with texels further from it, which on a receiver sloped toward the light lie nearer the light, so a softness above 1 showed acne. `shadowBiasScale` multiplies the depth and normal bias by the softness when it is above 1, and the single directional map, whose slope-scaled raster bias covers only adjacent texels, adds the extra spacing in world units to its normal offset. The cascades' depth pass has no slope-scaled bias at all, so their default normal offset is now at least 1.5 texels of the nearest cascade (`cascadeNormalBiasTexels`); a light's own `normalBias` still replaces it.

## Alternatives considered

- **A wider kernel (5x5 or Poisson disc) chosen by softness** — smoother wide penumbrae, but it needs new shader variants for every map type and more taps per fragment; spacing the existing nine taps needs only uniforms.
- **Softness in world units** — independent of the map's resolution, but the single map's texel size changes with the scene's bounds and every cascade's differs, so a world-space radius would have to be converted per cascade in the shader; texels match how render3d's PCF already works and the scene format leaves the unit open.

## Consequences

- **Benefits**: every shadow-casting light kind gets an adjustable penumbra with no new pipelines or bindings, and default output is unchanged.
- **Costs and known limits**: nine taps spaced more than about 2 texels apart can show as steps rather than a smooth gradient. The same softness blurs farther cascades and coarser maps over more world space. The larger bias above 1 lifts contact shadows slightly (peter-panning). The cascades' new texel-relative default normal bias changes the images of cascaded lights without a `normalBias` where the nearest cascade's texels exceed `render3d.DefaultCSMNormalBias` / 1.5.

## Verification

`pkg/scenemodel/shadow_softness_test.go` renders a cube's shadow on the software device from a directional light (single map, compared with the `shadow_softness_hard` and `shadow_softness_soft` goldens), a cascaded directional light, a spot light and a point light, each without and with `softness`, and checks that softness both darkens lit pixels outside the shadow and lightens shadowed pixels inside it. It also checks that the tap step in each map's uniforms scales by the softness and that 0 keeps one texel. `pkg/render3d/csm_pcf_spacing_test.go` checks `PCFSpacing`'s encoded tap step, the CPU reference's visibility near an occluder, and validation.
