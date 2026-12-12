# Agent Note: Toon smoothness, threshold and shadow color, with cast shadows capping the band

Status: implemented

## Problem

A cel-shaded character drawn through `scenemodel` showed two artifacts that its material file could not fix. Supersedes the banding rule of [scenemodel toon cel shading](2026-12-06-scenemodel-toon-cel-shading-3217.md), which multiplied each light's N·L by its shadow visibility and then quantized the product.

- Band edges were hard steps at fixed N·L = 1/bands, 2/bands and so on, so the terminator followed every small wobble of a sculpted or marching-cubes mesh's normals and stair-stepped. `render3d.ToonMaterial` already had `BandSmoothness` and `ShadowColor`, but the material format's `toon` block offered only `bands` and `rim`.
- Shadow visibility multiplied N·L before banding, so a filtered shadow's penumbra stepped through every band between the surface's own and the darkest, drawing a ring of the middle band around each cast shadow, and shadow-map texels slightly below full visibility on a lit surface cut stripes into its band. The workaround was turning shadows off on toon characters.

## Decision

The `toon` block gains three keys, mapped by `MaterialFromFile` onto `scenemodel.ToonShading`:

- `smoothness` (0 to 0.5, default 0): `render3d.ToonQuantizeBand`'s smoothness, in bands on each side of an edge.
- `threshold` (-1 up to but not including 1, a pointer so unset differs from 0): the N·L of the first band edge. N·L is remapped linearly so that edge falls at the threshold and the last at 1, then quantized; unset keeps the even spacing from 1/bands, so existing materials draw as before.
- `shadowColor` (CSS color, default black): each light contributes `light * mix(shadowColor, 1, band)`, as `render3d.EvaluateToon` tints its bands, so the darkest band and cast shadows take a hue instead of only the ambient light. Faces turned away from a light receive the shadow-color share of it too, so under a key, fill and back rim light the rim light's share lands across the lit front (#3916).
- `shadowColorKeyOnly` (default false): only the key light, the first directional light of the rig (the renderer puts shadow casters first), keeps the shadow-color share; every other light adds `light * band`, nothing where it does not reach. `toonTint` is the CPU reference of the shader's `sm_toon_tint`. The default stays every light, as `render3d.EvaluateToon` and the existing goldens have it.

A light's band is `min(band(N·L), smoothstep(0.5 - w, 0.5 + w, shadowVisibility))` with `w = 0.1 + 0.8 * smoothness`: the shadow only caps the band, at its half-visibility contour. `toonBand` in `pkg/scenemodel/toon.go` is the CPU reference of the shader's `sm_toon_band`.

### Draw uniform layout

A toon part draws without clearcoat and transmission (`drawsToon` excludes transmissive parts, and the toon shader shades no coat), so its draw uniform's `ext_params` carries `toonExtParams`: the linear shadow color in `xyz` and the smoothness in `w`. `visibility.w` (`toonDrawParams`) holds the band count minus 1 in bits 0-2 (2 to 8 fit in 1 to 7), `shadowColorKeyOnly` in bit 3, the rim as a 12-bit unorm in bits 4-15 and the threshold, mapped from [-1, 1], as a 16-bit unorm in bits 16-31. Only the toon shader reads these fields of a toon part: the lightmap pipeline reads its own material uniform, and SSR reads roughness from `pbr_params.y`. The specular controls sit in normal_matrix's fourth column ([toon specular](2026-12-12-toon-specular-angel-ring-3914.md)).

## Alternatives considered

- A ramp texture (`render3d.ToonMaterial.RampTexture`): the most general control, but it needs a new texture binding and bind group layout for the toon pipelines and a texture path in the material format; threshold, smoothness and shadow color cover the cel looks asked for.
- Banding `min(N·L, shadowVisibility)` with the band smoothness: simpler, but the shadow's penumbra still steps through the middle bands, and visibility just below 1 still drops a top band whenever N·L is near its edge.
- A per-material uniform buffer for the toon parameters: room for more controls, but a new binding in every toon pipeline for six floats that fit in fields toon parts leave unused.
- Shadow color on the brightest light rather than the first directional one: picking it per fragment would let the key switch across a surface, and per frame would let animating a light's intensity flip which light carries the shadow color; the first directional light is the one whose cast shadow the renderer draws.
- Shadow color on the key light alone as the new default: closer to what artists expect, but it would change every existing multi-light toon render and its goldens.
- Threshold as a non-pointer with 0 meaning unset: 0, the terminator, is the value cel looks most often want.

## Consequences

- Toon materials without the new keys render as before, apart from cast shadows: their penumbra no longer draws middle bands, and a lit surface is no longer striped by partial shadow-map visibility.
- The shadow edge is the 50% contour of the filtered shadow, so it is never softer than smoothness allows; a wider PCF kernel moves it rather than blurring it.
- The rim strength is quantized to 12 bits instead of 16.
- Testing: `TestToonBand` pins the reference (default edges equal `render3d.ToonQuantizeBand`, the moved edge, smoothness, and the shadow cap); `TestToonDrawParams` pins the packing; `TestToonTint` pins the per-light tint; `TestToonShadowColorKeyOnlyGolden` checks that a back rim light leaves the front of a key-lit sphere unchanged with `shadowColorKeyOnly` and changes it without; `TestToonControlsGolden` checks the shadow-colored darkest band against `render3d.EvaluateToon`, the lit area the threshold adds and the blend smoothness makes; `TestToonCastShadowLeavesNoBandRing` counts the middle band around a cast shadow on a three-band floor (1 pixel, 36 before).
