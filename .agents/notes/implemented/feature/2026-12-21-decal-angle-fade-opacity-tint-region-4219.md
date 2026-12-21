# Agent Note: scene decals take angle fade, opacity, tint and an atlas region

Status: implemented

## Problem

A scene `decal` record could set its texture, normal map, size, depth range and layers, but not the angle fade, opacity or color `scene3d.Decal` already supports, and neither the record nor `scene3d.Decal` could pick one cell of an atlas (#4219). Rule-placed set dressing (Kiln's `kiln decals`) therefore needed one image per variant and left every decal at the default 60 to 85 degree fade, so a box over a corner could not be tuned.

## Decision

`sceneformat.DecalDoc` gains four optional fields, all omitted from the encoded file when unset: `angleFade *[2]float32` (degrees, `0 <= start <= end`, `0 < end <= 90`), `opacity *float32` (0 to 1, a pointer so `opacity: 0` survives a round trip and can be faded in by game code), `tint string` (a CSS color through `core.ParseColor`) and `region *[4]float32` (`u, v, width, height` inside the unit square, positive size, with a 1e-5 tolerance for decimal edges such as 0.3 + 0.7). `validateDecalLook` reports each failure at its own field path, and `cloneScene3D` deep-copies the three pointers.

`scenemodel.buildDecal` maps them onto `scene3d.Decal`: angles to radians in `AngleFadeStart` and `AngleFadeEnd`, `Opacity`, `tint` to `Albedo` (a fully transparent black tint, whose `core.Color` is the zero value `Albedo` reads as white, sets `Opacity` to 0 instead), and `Region`. The tint is `Albedo`, which every decal path already multiplies into the texture and whose alpha already scales opacity; `scene3d.Decal` gets no separate `Tint` field.

`scene3d.Decal.Region` is applied once, where each path turns the box coordinate into a texture coordinate, and `Decal.EffectiveRegion` falls back to the whole texture for a value it cannot use:

- `projectTriangle` writes region-mapped UVs and the region into `DecalVertex.Region`, a CPU-side field like `DecalVertex.Tangent` that `AppendVertexData` does not encode.
- `GPUDecalRenderer.Upload` rewrites, in the uploaded bytes only, the UV of each vertex of a batch whose region is smaller than the texture, mapping the region onto itself shrunk by half a texel of the larger texel of the batch's albedo and normal map (`insetRegionUVs`). Without it, linear filtering at a cell's edge blends half of the neighbouring cell, which on a sheet of one-texel cells tints the whole decal.
- The lit shaders get the region as a sub-rectangle of the decal's atlas rectangles (`regionRect` in `writeSceneDecals`); `scene_decal_fetch` already clamps half a texel inside the rectangle it is given, so the WGSL is unchanged.
- `lightbake.RenderCamera` clamps the same way in `cameraDecal.regionUV`, so path-traced decals match the rasterized ones.

## Alternatives considered

- **A `Tint` field on `scene3d.Decal`, as the issue proposed** — it would read as the obvious name, but it would multiply into the same color as `Albedo` on every path, leaving two fields with one meaning and an order question between them.
- **Godot's single 0-1 normal fade instead of `[start, end]` degrees** — one number is shorter, but `scene3d.Decal` already stores a start and end angle, and degrees match the issue's acceptance wording and Unity's projector settings.
- **Plain `[2]float32` and `[4]float32` with a zero default, like `DecalDoc.Size`** — fewer pointers, but `go.yaml.in/yaml/v3` never omits an array, so every decal record, including the editor's, would gain `angleFade: [0, 0]` and `region: [0, 0, 0, 0]`; pointers with `flow` follow `Path3DDoc`'s and the probes' optional vectors.
- **Pass the region to the overlay shader and clamp per fragment** — exact clamping like the lit path, but it needs a second always-bound vertex stream or a change to the exported `DecalWGSL`, `DecalVertexStride` and `DecalVertexLayout`; the half-texel remap in `Upload` keeps that contract and differs from clamping by at most half a texel of stretch.

## Consequences

- One texture now serves many decals of different cells, colors and strengths in scene files, and corner fades are tunable per decal; existing records and files encode byte-identically, since every new field is omitted when unset.
- `GPUDecalRenderer` reads texture sizes at `Upload`, so a texture rebound after `Upload` keeps the previous inset until the next `Upload`, as normal maps already require. Geometry without batches, or batches whose `TextureID` has no bound texture, is uploaded unchanged.
- Callers that build `DecalVertex` values by hand leave `Region` zero, which `Upload` treats as the whole texture.
- `TestDecalLookFieldsRoundTripAndValidate` (sceneformat), `TestDecalRegionMapsUVsIntoTheCell` and `TestGPUDecalRegionSamplesOnlyItsCell` (scene3d), `TestSceneDecalRegionDrawsOneCell`, `TestSceneDecalOpacityAndTint` and `TestSceneDecalAngleFade` (scenemodel, on the unlit overlay, the lit shaders and the `unlit: true` overlay in lit shading) and `TestRenderCameraAppliesDecalRegion` (lightbake) cover the issue's three acceptance cases. The record's model is described in [scene object decals](2026-12-04-scene-object-decals.md).
