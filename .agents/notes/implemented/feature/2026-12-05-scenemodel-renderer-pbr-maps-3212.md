# Agent Note: scenemodel.Renderer samples metallic-roughness, occlusion and emissive maps

Status: implemented

## Problem

`scenemodel.Build` already carried a glTF material's or material file's metallic-roughness, occlusion and emissive textures into `scenemodel.Material` ([glTF material maps](2026-11-29-scenemodel-gltf-material-maps.md), [material file maps](../architecture/2026-11-29-material-file-maps-1384.md)), but `Renderer`'s main lit and unlit passes bound only the base color texture, so textured metal and rough surfaces rendered as flat scalars and an emissive map had no effect (#3212). A material file's `metallicMap` and `roughnessMap` were parsed and then ignored.

## Decision

- The material bind group at `BaseColorGroup` holds four texture/sampler pairs in binding order: base color (0, 1), metallic-roughness (2, 3), occlusion (4, 5) and emissive (6, 7). A missing texture binds the renderer's 1x1 white texture and default sampler, so one layout serves every material and there are no pipeline variants. Foliage pipelines use the same layout.
- `materialResKey` includes the texture keys of the three maps, so two materials that share a canonical key (the same model path and index, or a manual `MaterialID`) but differ in their maps get bind groups of their own. `textureResKey` includes the color space, so one image used as sRGB color and as linear data uploads twice.
- `sharedMaterial` holds and releases every texture and sampler it uses; with an `Uploader`, the material stays pending until all its textures are uploaded, and the last upload binds it.
- Metallic-roughness and occlusion upload as linear data, emissive as sRGB, as in the baked-lightmap branch.
- The lit shader samples all four textures in uniform control flow before the cutout `discard`: roughness is `pbr_params.y * mr.g`, metallic is `pbr_params.x * mr.b`, `ao = 1 + strength * (occ.r - 1)`, emission is `emissive * emissive_texel`. Occlusion applies to the rig's ambient term (by adding `ambient * base * (ao - 1)` to `shade_pbr_clustered_layered`'s result) and to `evaluate_probe_ibl`, never to direct light, as glTF defines it. The unlit shader samples the emissive texture. The fallback shaders share the same fragment bodies.
- The occlusion strength travels in `visibility.w` of the per-draw uniform as f32 bits (`encodeDrawUniform`), a lane `render3d.PBRDrawUniform.Encode` leaves zero (`visibility.z` carries `ObjectID`). It is 0 when the material has no occlusion texture.
- A material file's `metallicMap` and `roughnessMap` are composed at build time into one linear glTF metallic-roughness image (roughness's red into green, metallic's red into blue, 255 where a map is absent), cached by both paths in `fileTexKey`. Both must be PNG or JPEG of one size; otherwise `Build` fails with a `sceneformat.FieldError` at the offending field of the material file, wrapped in the one at the scene's `material` field. `resource.Parse` rejects `ormMap` combined with either. `game check` (`pkg/tooling/assetcheck`) reports a KTX2 map and a size mismatch with the same messages, so a project that passes the check builds. Composition reads the decoders' concrete image types (`*image.Gray`, `*image.NRGBA`, `*image.RGBA`, `*image.YCbCr`) directly and goes through `image.Image.At` only for other types, because `At` allocates per pixel and took seconds on a 4K pair.

## Byte-identical renders without maps

A material without these maps samples the white texture, whose texels are exactly 1.0, so `metallic * 1`, `roughness * 1` and `emissive * 1` are exact, the occlusion strength 0 makes `ao` exactly 1, and the added ambient term is exactly 0. The existing goldens therefore do not change; this must hold for any later change to these formulas (for example, writing `mix(1.0, occ.r, strength)` with a non-zero strength default would break it).

## Alternatives considered

- **A per-material uniform buffer for the occlusion strength.** It keeps `PBRDrawUniform` untouched, but adds a buffer and binding per material for one float; the unused lane is what the issue itself suggests.
- **Applying occlusion by passing `ao` into `shade_pbr_layered`.** That function is render3d's shared lighting code used by many pipelines; changing its signature for one caller was out of scope, so the scenemodel shader corrects the ambient term after the call instead.
- **Uploading `metallicMap` and `roughnessMap` as two textures and combining them in the shader.** It needs two more bindings and a second sampling path in every shader variant; composing at build time keeps one metallic-roughness texture, the same shape a glTF material and `ormMap` have. KTX2 inputs are refused for this reason, since composing them would need decoding.

## Consequences

- glTF props and material files with ORM and emissive maps render with per-texel metalness, roughness, baked occlusion and limited emission in the main passes and in the editor's viewport.
- Every material bind group binds four textures; materials without maps cost three extra bindings of the shared white texture, not extra memory.
- The map values multiply the material's `metallic` and `roughness`. A material file's `metallic` defaults to 0, so a `metallicMap` or `ormMap` shows only with `metallic` set; the docs say so rather than defaulting `metallic` to 1 when a map is set, which would give an omitted field a meaning that depends on other fields and differ from glTF, where the factor and the texture also multiply.
- Normal maps (#3213) are still not sampled. The helmet test compares against renders of the same scene with the maps changed rather than against `render3d.GPUMaterial`, because `GPUMaterial` applies the normal map and a different light model, so a pixel comparison is not meaningful until #3213 lands.
- `visibility.w` is now taken; a future render3d use of that lane must move the occlusion strength.
