# Agent Note: Scene object decals

Status: implemented

## Problem

Scene files accept `decal` records (`sceneformat.DecalDoc`) and `scene3d` already projects and draws box decals, but `scenemodel` ignored the records, so a text-authored scorch mark or road marking validated and then rendered nothing (#3197). `scene3d.GPUDecalRenderer` also fixed its pipeline to the surface format and single sampling, so it could not draw into the float HDR targets or MSAA passes `scenemodel.Renderer` uses.

## Decision

`Build` resolves `decal.texture` and `decal.normal` through the `ImageResolver` and records a `scenemodel.Decal` in `Built.Decals`. Its `scene3d.Decal` box is `decal.size` (a zero component counts as 1) scaled by the object; `near` and `far` trim the depth measured from the box's front (+Z) face, which moves the box center along local Z by an offset `Decal.WorldTransform` reapplies to the node's world transform; `layers: 0` becomes `scene3d.LayerAll`. A `near` that leaves no depth is a `decal.near` field error.

`Renderer` creates one `GPUDecalRenderer` with its color format, depth format, resolved sample count and `LinearOutput`, and uploads each texture once as straight-alpha RGBA8. `prepare` (behind `PrepareScene` and `Prepare`, which already return errors) projects the decals with `scene3d.ProjectDecalOntoReceiver` onto the parts of every active handle, skipping receivers that are hidden or disabled, outside the decal's `LayerMask` or the renderer's `SetLayerMask`, or whose world bounds miss the box, and returns `Upload` errors. It keeps a key per decal (the whole `scene3d.Decal` plus visibility) and per receiver part (node, part, world matrix, layer, visibility) and projects again only when a key, the receiver count or the layer mask changes, reusing one `DecalReceiverMesh` and the `DecalGeometry` capacity.

The decals are drawn at the end of `DrawOpaque`, so every caller of it draws them: `Draw`, both `RecordScene` paths, both fog-volume paths and `CaptureFrame`. Under `LinearOutput` the pipeline uses the `fs_main_linear` entry point of `DecalWGSL`, which decodes the sRGB texel and tint to linear color, so the post target's tone map and sRGB encode apply once.

## Alternatives considered

- Textured quads instead of projection: simplest to draw, but they do not wrap onto curved receivers, which the issue requires.
- `scene3d.ProjectDecal` against the built scene: it already filters by layer and visibility through the scene BVH, but built nodes carry no `DecalReceiver`, so it would have needed a receiver attachment (a second view of every mesh) on every drawing node, and it reprojects every query without a way to skip unchanged frames.
- Calling a separate `drawDecals` from each pass site: keeps `DrawOpaque` unchanged, but every new path that draws opaque geometry would have to remember it; the first version of this change missed the timed `RecordScene` path and both fog-volume paths that way.
- Converting texels to linear on the CPU for `LinearOutput`: no shader change, but 8-bit linear storage bands the dark range, which a float target is meant to keep.

## Consequences

- Scene decals render in every `Renderer` path, at any sample count, into display and HDR targets, and the `decal.texture`, `decal.normal` and `decal.near` failures name their field.
- Projection is CPU work proportional to the triangles of overlapping receivers; it runs only on frames where a decal or receiver changed, but a frame that moves a decal over a dense mesh pays the full projection, and `gpu.Device.WriteBuffer` copies the vertex and index bytes it queues, so such a frame allocates twice.
- Only the base `Built`'s decals are drawn; decals in a `Built` passed to `Renderer.Add` are not, and terrain chunks receive decals only in `ShadingLit`, through [lit decals](../bug-fix/2026-12-10-lit-decals-3829.md). Both are documented in `Built.Decals` and `docs/*/scenemodel.md`.
- `decal.normal` is resolved and kept on `Decal.Normal` but not sampled, since neither `scene3d.Decal` nor `DecalWGSL` supports normal maps yet.
- Decals stay unlit in this overlay: the texel and tint are drawn as authored. In `ShadingLit`, [lit decals](../bug-fix/2026-12-10-lit-decals-3829.md) moved them into the receivers' shaders, which also lets terrain receive them.
