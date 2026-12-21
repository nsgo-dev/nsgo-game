---
title: lights2d
description: Light a 2D scene with point, spot and directional lights, shadows and normal maps.
group: 2D Games
order: 43
---

`game/lights2d` adds 2D lighting to NSGo canvases: a darkness overlay (the default) or an opt-in multiplied offscreen light buffer, point, spot, textured cookie, and directional lights with add/subtract/mix blend modes, per-layer light and shadow masks, exact and soft visibility-polygon shadows with shadow tinting, and GPU/CPU tangent-space normal-mapped sprite shading.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/lights2d"
```

## Overlay and multiplied light buffer

Create a `Scene` with an `Ambient` illumination color, `Lights`, and optional `DirectionalLights`, then draw it over your lit 2D world inside `Canvas.Draw`:

```go
torch := lights2d.NewLight(160, 120, 180, core.RGB(0xffc478))
torch.CastShadows = true
torch.ShadowSoftness = 8
torch.ShadowColor = core.RGBA(0x281048, 0.6)

flashlight := lights2d.NewLight(240, 140, 260, core.RGB(0xdcebff))
flashlight.ConeAngle = 0          // radians: 0 = +X, pi/2 = +Y
flashlight.ConeSpread = math.Pi / 3
flashlight.CastShadows = true

moonlight := &lights2d.DirectionalLight{
	Angle:       math.Pi / 6,
	Color:       core.RGB(0x5278b8),
	Energy:      0.4,
	MaxDistance: 200,
	CastShadows: true,
}

lighting := &lights2d.Scene{
	Ambient:           core.RGBA(0x141a2c, 0.85),
	Lights:            []*lights2d.Light{torch, flashlight},
	DirectionalLights: []*lights2d.DirectionalLight{moonlight},
}

// Inside Canvas.Draw, after drawing lit world layers:
lighting.Draw(d, worldBounds)
```

- **Overlay (`Mode: lights2d.Overlay`, the zero value and default)**: draws `Ambient` as a darkness tint with source-over followed by each light directly onto the canvas without an offscreen buffer, saving memory and fill rate on cheap devices. In `Overlay` mode, additive glows default to `core.CompositeLighter` when `Scene.LightComposite` is unset (`0`); assign `core.CompositeScreen` or call `lighting.SetLightComposite(core.CompositeSourceOver)` to customize it, and query the active op with `lighting.EffectiveLightComposite()`.
- **Multiplied light buffer (`Mode: lights2d.Multiply`, opt-in)**: `Scene.Draw` renders `Ambient` (as an opaque baseline light color scaled by its alpha, so a zero `Ambient` leaves everything outside the lights black) plus all active lights into a content-hashed offscreen light buffer (`core.OffscreenCanvas`) and composites it over the lit layers using `core.CompositeMultiply`. Colors tint accurately (a red light over a blue wall stays dark instead of turning pink-white), and static frames reuse the cached offscreen buffer without re-rendering. Set `Scene.BufferScale` (for example `0.5`) to render the light buffer at lower resolution on mobile GPUs. A scene built from `*.scene.yaml` keeps the `Overlay` default unless `lighting2d:` configures `mode: multiply`, `bufferScale`, or `lightComposite` (`SyncLights2D` preserves Go overrides until `Doc.Lighting2D` changes).
- **Point, spot, textured, and directional lights**:
  - `NewLight(x, y, radius, color)` creates an enabled omnidirectional light with `Intensity: 1` and quadratic `Falloff: 2`.
  - Setting `ConeSpread` in `(0, 2*math.Pi)` turns a light into a directional spotlight with smoothstep angular falloff around `ConeAngle` (approximated by 16 concentric nested radial-gradient wedges).
  - Setting `Light.Texture` replaces the analytic radial gradient with a cookie image centered at `(X, Y)` plus `Light.TextureOffset` (in light-local coordinates rotated by `ConeAngle`), tinted by `Color` and `Intensity`, and scaled by `TextureScale` (values `<= 0` default to `1`). Shadows are still cast from `(X, Y)`, independent of `TextureOffset`.
  - `DirectionalLight{Angle, Color, Energy, MaxDistance}` illuminates the entire viewport along `Angle` (radians: `0 = +X`, `pi/2 = +Y`) and extrudes parallel shadows up to `MaxDistance` (or the view diagonal when `<= 0`). `Disabled: true` turns a directional light off so zero-initialized struct literals are active immediately.
- **Blend modes (`Blend`)**: set `Light.Blend` or `DirectionalLight.Blend` to `BlendAdd` (default), `BlendSubtract` (darkens lit areas, clamped at `0`), or `BlendMix` (alpha-blends toward the light's color).
- Query exact CPU illumination at any world coordinate with `light.AttenuationAt(x, y)`, `scene.EvaluateAt(x, y)`, `scene.EvaluateAtMask(x, y, itemMask)`, or `scene.EvaluateAtRange(x, y, itemMask, rf)`.

| Before (`Mode: Overlay`) | After (`Mode: Multiply` light buffer) |
| --- | --- |
| ![Before: Overlay lighting](../../screenshots/lights2d-dungeon/before.png) | ![After: Multiply light buffer with soft colored shadows, cookie, directional, and subtract lights](../../screenshots/lights2d-dungeon/after.png) |

## Light and shadow masks per layer

Use 32-bit bitmasks to spare unlit layers or isolate lights and shadows per layer:

- **`scene.Layer.LightMask`** (defaults to `1` via `NewLayer`, `NewParallaxLayer`, or an unset struct literal): call `layer.SetLightMask(0)` to mark a layer explicitly **unlit** or `layer.SetLightMask(1 << 1)` to assign custom mask bits. `scene.Scene.DrawLit(d, drawLight)` draws the layers in their usual order: consecutive world layers with the same `EffectiveLightMask()` are lit together right after they draw, while unlit world layers (`EffectiveLightMask() == 0`) and `SpaceScreen` layers keep their place and are never lit. A run drawn above unlit content or an earlier run is lit in an offscreen surface (when the camera has a size), so the light pass does not darken what lies beneath.
- **`Light.ItemMask` / `DirectionalLight.ItemMask`**: `0` illuminates every lit layer; non-zero illuminates only layers/objects whose mask shares at least one bit (`Scene.DrawMask(d, bounds, mask)`).
- **Layer and Z range bounds (`RangeLayerMin`/`RangeLayerMax`, `RangeZMin`/`RangeZMax`)**: optional `*int` inclusive bounds on both `Light` and `DirectionalLight` (nil leaves that side open, so `0` and negative values are valid bounds; use `SetLayerRange` / `SetZRange` for convenience). Pass `lights2d.RangeFilter` to `Scene.DrawMaskRange` / `Scene.EvaluateAtRange` (or `scene.Scene.DrawLitRange` and `sceneformat.BuiltScene.Draw` / `DrawLayersLit` / `DrawLayersLitRange`) to bound lights to a depth range without consuming `ItemMask` bits.
- **`Light.ShadowMask` / `DirectionalLight.ShadowMask`** and **`Occluder.LightMask`**: an occluder's zero `LightMask` defaults to `DefaultLightMask` (`1`). A light with `ShadowMask == 0` tests every occluder; a non-zero `ShadowMask` tests only occluders whose effective `LightMask` shares a bit.
- In `*.scene.yaml`, set `lightMask` on layers and objects (scene `version: 4`; `0` leaves an object unlit and draws it right after its layer's light pass, such as emissive runes), and on `occluder2d` components (component `version: 2`). `BuiltScene.Draw` and the editor's lighting preview keep the layer order the same way `DrawLit` does.

## Visibility-polygon shadow casters, shadow color, and soft shadows

Populate `Scene.Occluders` from walls, pillars, fences, or tile colliders using `RectOccluder`, `PolygonOccluder`, `PolylineOccluder`, or `SegmentOccluder`:

```go
wall := lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 200, Y: 90}, Size: core.Size{Width: 48, Height: 64}})
wall.LightMask = 1
wall.CullMode = lights2d.CullCounterClockwise // illuminate the wall's front face while casting a shadow behind it

fence := lights2d.PolylineOccluder(
	core.Point{X: 80, Y: 180},
	core.Point{X: 140, Y: 180},
	core.Point{X: 160, Y: 210},
)

lighting.Occluders = []lights2d.Occluder{wall, fence}
```

- **One-sided occluder face culling (`Occluder.CullMode`)**: `CullDisabled` (default) treats every edge as double-sided; `CullClockwise` and `CullCounterClockwise` cull edges wound clockwise or counter-clockwise relative to the light in Y-down 2D coordinates across `VisibilityPolygon`, `Visible`, `EvaluateAt`, directional shadow quads, 1D shadow maps, and `NormalSprite`. On a clockwise-wound rectangle such as `RectOccluder`, `CullCounterClockwise` illuminates the wall's light-facing surface and interior while the back edges cast the shadow behind it (on a counter-clockwise polygon, use `CullClockwise`).
- **Open polyline occluders (`Occluder.Open` / `PolylineOccluder`)**: setting `Open: true` (or constructing with `PolylineOccluder`) omits the closing edge from the last vertex back to the first across all shadow, visibility, and SDF paths.

For a tilemap, a [`tileshape.View`](tileshape.md) merges solid cells and per-tile collision shapes into occluders that cast the same shadows with far fewer segments: assign `lighting.Occluders = view.Occluders()`, and again after the map changes.

- **Soft shadows (`ShadowSoftness`) and GPU 1D shadow-map filtering (`ShadowFilter`)**:
  - Set `Light.ShadowFilter` or `DirectionalLight.ShadowFilter` to `ShadowFilterPCF5` (5-tap weighted PCF) or `ShadowFilterPCF13` (13-tap Gaussian PCF), tuned by `ShadowFilterSmooth` (polar shadow-map texels per tap on `Light`, world points per tap on `DirectionalLight`; values `<= 0` default to `1`). Both use compact 16-bit RG8 1D shadow-distance textures sampled in Kage shaders for smooth, banding-free penumbras (with seamless `±π` wrap-around for point/spot lights and zero per-directional-light offscreen canvases), plus deterministic CPU fallback on `nsgo_noshader` builds. On `DirectionalLight` with `MaxDistance > 0`, each 1D column stores a single `[fStart, fEnd + MaxDistance]` shadow span (exact for single or overlapping walls; widely separated walls along the same ray merge into one span).
  - Legacy `ShadowSoftness` remains supported when `ShadowFilter` is `ShadowFilterNone` (7 offset visibility polygons on `Light`, 5 offset directions on `DirectionalLight`).
- **Colored shadows (`ShadowColor`)**: set `Light.ShadowColor` or `DirectionalLight.ShadowColor` to a non-transparent color to tint occluded regions inside the light's reach instead of leaving them black.
- **Disabling shadows globally**: set `Scene.DisableShadows` to skip occlusion for every light without touching each light's `CastShadows`, as a low quality preset does (`lights.DisableShadows = !preset.Shadows`, see [quality](quality.md)). `Draw`, `DrawMask`, `EvaluateAt`, `EvaluateAtMask`, `ShadeNormalMap`, and `NormalSprite` all honor it.

You can also call the visibility geometry helpers directly for stealth, line-of-sight, or fog-of-war checks:

| Helper | Purpose |
| --- | --- |
| `VisibilityPolygon(origin, radius, occluders)` | Returns the ordered 2D polygon visible from `origin` within `radius`. |
| `Visible(origin, target, occluders)` | Reports whether the segment from `origin` to `target` is unobstructed. |
| `LineOfSight(&occluders)` | Returns `Visible` against the occluders as an `ai.LineOfSight`, so they block AI perception too ([ai](ai.md#perception)). |
| `PointInPolygon(p, poly)` | Tests whether point `p` lies inside a visibility polygon. |
| `scene.BuildOccluderSDF(bounds, resolution)` | Builds an opt-in `*OccluderSDF` encoding exact signed distances to scene occluders (negative inside closed polygons, zero on edges, positive outside; unsigned for open segments). Query on CPU with `sdf.SampleSDF(x, y)` or bind `sdf.ImageSource()` (16-bit RG8 normalized by `sdf.MaxDist()`, alpha 255) in custom Kage shaders for raymarched soft shadows, 2D AO, or 2D GI. |

## Normal-mapped sprites (GPU Kage shader and CPU fallback)

Generate a sprite normal map from a grayscale height image with `texseam.Height` and `texseam.Normal`. Use `texseam.Clamp` for sprites so the blur and finite-difference samples do not wrap across opposite edges, and `texseam.GreenDown`, the screen-y-down green channel that `lights2d` decodes. The result uses `(128, 128, 255)` for a flat tangent-space normal. From the command line, `game tex -normal -sprite sprite.png` writes `<name>_normal.png` with the same clamped sampling and green-down channel.

Give 2D pixel art or painted sprites directional rim and bump highlights using a tangent-space normal map (`*image.NRGBA`):

```go
knight := lights2d.NewNormalSprite(diffuseImg, normalMapImg)
knight.X = 160
knight.Y = 120
knight.LightZ = 48 // default Z height when Light.Height <= 0

// Inside Canvas.Draw:
knight.Draw(d, lighting)
```

- **GPU Kage shader (default)**: `NormalSprite.Draw` shades the sprite on the GPU via `NormalMapShader()` and `Drawing.SetShader`, evaluating up to `MaxGPUNormalLights` (`32`) overlapping point/spot lights (respecting per-light `Height`, `ConeAngle`, `ConeSpread`, `Falloff`, `Blend`, `ItemMask`, and 1D shadow-map shadows with optional `ShadowFilterPCF5`/`ShadowFilterPCF13`) plus `MaxGPUDirectionalLights` (`4`) directional lights (including 1D linear shadow maps) in a single pass via a compact 1D shadow-distance atlas bound to `image2`, while uploading `Diffuse`, `NormalMap`, and shadow-atlas pixels only when they change or `Invalidate()` is called. Use `scene.NormalMapPaint(normalSrc, x, y, w, h, lightZ, itemMask)` to apply the same Kage shader to atlas sprites or `core.ImageSource` images directly.
- **Cookies, shadow tint, and specular**: a light's `Texture` cookie shapes and tints the normal-mapped light as it does the light buffer (`ConeAngle` rotates it, `TextureScale` scales it, `TextureOffset` shifts it), and occluded pixels blend toward `ShadowColor`. Set `NormalSprite.SpecularMap` (RGB times alpha sets the strength) and `Shininess` (default `DefaultShininess`, `32`) for a Blinn-Phong highlight from `BlendAdd` lights; `ShadeNormalMapSpecular` and `scene.ShadeNormalMapSpecular` take the same inputs on the CPU. The shader binds one cookie per draw, and the CPU path samples a cookie's `Pixels` only, shading a URI or data cookie as a plain light of `Radius`.
- **Automatic CPU fallback**: on builds where shaders are unavailable (`nsgo_noshader`), when `NormalSprite.PreferCPU` is `true`, when textured lights with different cookies reach the sprite, or when calling `NormalSprite.ImageSource(scene)` / `ShadeNormalMap` / `ShadeNormalMapWithOccluders` / `scene.ShadeNormalMap` / `scene.ShadeNormalMapMask` directly, `lights2d` runs the cached CPU path (matching hard raycast shadows and PCF5/PCF13 1D shadow-map filtering).

## Authoring lights and occluders in scenes

You can declare `ambientColor`, `lighting2d` (`mode: overlay | multiply`, `bufferScale` in `(0, 2]`, `lightComposite: lighter | screen | sourceOver`), layer and object `lightMask`, `light2d` version 2 components (point, spot, textured with `textureOffsetX`/`textureOffsetY`, directional, blend, shadow color/softness, height, item/shadow masks, and optional `rangeLayerMin`/`rangeLayerMax`/`rangeZMin`/`rangeZMax`), and `occluder2d` rect/polygon/polyline/tilemap shadow casters (with `lightMask`, `cullMode`, and `closed`) directly in `*.scene.yaml` files and preview them live with interactive viewport handles in [`game/editor`](editor.md#built-in-2d-lighting-and-occluder-components-887). Existing `version: 1` `light2d` and `occluder2d` components remain backward-compatible. `sceneformat.Build` turns them into `BuiltScene.Lights2D`, and `BuiltScene.Draw` lights each world layer according to its `LightMask` and any light layer/Z ranges while drawing unlit layers and unlit objects after the light pass.
