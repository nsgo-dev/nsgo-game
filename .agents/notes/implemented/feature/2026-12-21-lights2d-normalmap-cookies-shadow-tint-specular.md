# Agent Note: Light Cookies, Shadow Tint, and Specular Maps in lights2d Normal-Map Shading

Status: implemented

## Problem

The flat light buffer in `pkg/lights2d/lights.go` shapes a light with `Light.Texture` and tints occluded regions with `ShadowColor`, but normal-mapped shading in `pkg/lights2d/normalmap.go` ignored both: a textured light lit a normal-mapped sprite as a plain round light (and a cookie-only light with `Radius` 0 not at all), and a fully occluded sample skipped the light, leaving the sprite at ambient beside a tinted floor (#4158). Normal-map shading was also diffuse only, with no input for the specular maps 2D pipelines bake next to normal maps.

## Decision

`shadeNormalMapWithNormals` (CPU) and `normalMapKageSource` (GPU) share one per-light model:

- **Cookie**: a light whose `Texture` can be sampled uses the bilinearly sampled, premultiplied cookie as a per-channel weight in place of the radial falloff and cone, at `u = (cos*dx + sin*dy - offX)/w + 0.5`, `v = (cos*dy - sin*dx - offY)/h + 0.5` with `w, h` from `textureDimensions`, the angle from `ConeAngle`, and `(offX, offY)` from `TextureOffset`, the inverse of `drawTexturedLight`'s transform. Add and subtract scale `Color` by the weight; mix composites the tinted cookie source-over, `lit*(1 - a*e) + Color*rgb*e`, as the light buffer's `drawPass` does. Culling and the shadow row use `effectiveReach`. Texels outside the cookie are transparent, and both paths sample texel centers at `floor(p - 0.5) + 0.5` so they agree texel for texel.
- **Shadow tint**: an occluded pixel blends toward `ShadowColor` by `(1 - vis) * shape * alpha` for point lights and `(1 - vis) * alpha` for directional lights, after the light's own contribution, matching `Scene.EvaluateAt`. `shape` is the radial and cone attenuation over `Radius` (or the reach when `Radius <= 0`), the shape the light buffer paints the tint with. The tint applies even where the normal faces away, since the light buffer is flat.
- **Specular**: `pow(max(0, N·H), shininess)` with `H` halfway between the light direction and the viewer at `(0, 0, 1)`, from `BlendAdd` lights only, weighted by the specular map's RGB times alpha and by visibility, and added on top of `diffuse*lit`. Inputs: `ShadeNormalMapSpecular`, `Scene.ShadeNormalMapSpecular`, and `NormalSprite.SpecularMap` / `Shininess`; `DefaultShininess` is 32.

## GPU layout

Kage gives three auxiliary images, and the GPU shadow maps (`2026-12-21-lights2d-gpu-shadowmaps-sdf.md`) already bind the 1D shadow atlas to `image2`:

- `image1` holds the normal map's rows followed, from row `SpecularRow`, by the specular map's. `NormalSprite.ensureGPUTextures` packs the two into one texture; normal reads stop at `SpecularRow`. `NormalMapPaint` takes a single `core.ImageSource`, so it has no specular input.
- `image2` gains a tint row after the shadow rows when any shadowed light has a `ShadowColor`: texel `i` holds point light `i`'s premultiplied tint and texel `32 + j` directional light `j`'s. `ShadowTintRow` is -1 otherwise, which reads as transparent. Keeping tints in the atlas avoids 36 more uniform vectors.
- `image3` holds **one** cookie per draw. Lights sharing that `Texture` (by `sameImageSource`) use it; `normalMapPaintInto` reports any other textured light as a conflict, and `NormalSprite.Draw` then shades on the CPU. `NormalMapPaint` callers get such lights untextured.
- `LightCookie[i]` is `(invW, invH, offX, offY)`; the shader derives the rotation from `LightConeFalloffBlend[i].x`, which now carries `ConeAngle` for every light, and the reach from the cookie rectangle as `effectiveReach` does. The uniform arrays total 180 vectors, under the GLES 3.0 minimum of 224.

The CPU path samples `Texture.Pixels` only. A URI, Data, Compressed, or Offscreen cookie shades there as an untextured light of `Radius`, while the GPU loads and samples it.

`NormalSprite`'s cache key covers `ShadowColor`, the cookie's `Pixels` identity, `Version`, size, `TextureScale` and `TextureOffset`, and the specular map and shininess; the shadow-atlas hash covers each shadowed light's reach, slot and `ShadowColor`.

## Alternatives considered

### Shadow tints as uniform arrays

A `vec4` tint per point and directional light is the direct encoding, but it adds 36 uniform vectors to the 180 the light arrays take, leaving almost nothing of the GLES 3.0 minimum of 224. Only shadowed lights can tint, and they already have atlas rows, so one extra atlas row carries the tints for free.

### A separate specular image

Binding the specular map to its own image slot needs a fourth auxiliary image once the shadow atlas and cookie take `image2` and `image3`. Packing it below the normal map costs one uniform and keeps the slots.

### Decoding non-Pixels cookies on the CPU

`image.Decode` on `Texture.Data` would let the CPU path match the GPU for embedded cookies, but it depends on which decoders the app imported and cannot cover URI or Offscreen sources, so the CPU path documents the gap instead.

### Nearest sampling

Kage's `imageNAt` is nearest-filtered, so sampling the nearest texel on both paths would be simplest, but scaled cookies (`TextureScale` > 1) would turn blocky where the light buffer's image draw filters them. Both paths filter bilinearly by hand instead.

## Consequences

- **Benefits**: a normal-mapped sprite under a window cookie or in a tinted shadow now matches the flat sprites and floor beside it on both paths, and Kiln-style previews built on `ShadeNormalMapWithOccluders` / `Scene.ShadeNormalMap` show cookies and tints; specular maps have an input on both paths.
- **Costs**: the shader samples four cookie texels per textured light, one tint texel per shadowed light, and carries 32 more `vec4` uniforms; the CPU loop computes visibility for back-facing pixels when a light has a tint; two different cookies on one sprite force the CPU path.
- **Verification**: `pkg/lights2d/normalmap_cookie_test.go` checks the cookie pattern, rotation, offset, scale, and color on a flat normal map, the tinted shadow against `EvaluateAt` for point and directional lights, the specular term, and renders the sprite through the shader and the CPU path with `nsgotest.Render`, requiring them to match within 6/255 with an offset cookie and specular map, and with tinted point and directional shadows away from shadow edges, where the GPU shadow map and the CPU raycast round differently.
