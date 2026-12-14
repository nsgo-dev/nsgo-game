# Agent Note: Outline width per vertex from a vertex color or image channel

Status: implemented

## Problem

A `scenemodel.Material` had one `OutlineWidth`, and the inverted-hull pass ([material outlines](2026-12-06-material-outline-inverted-hull-3218.md)) extruded every vertex by it. Anime models need the width to vary: thin at eyes, mouth, fingertips and hair tips, and none at all along seams and creases such as welded wrists. VRM's MToon scales it by `outlineWidthMultiplyTexture`, and Kiln already writes a width multiplier into vertex colors, neither of which NSGo Game could use (#3947).

## Decision

`Material.OutlineWidthSource` names a vertex color channel, an image and its channel, or both; each factor multiplies `OutlineWidth` at the vertex in screen and world space alike, so the depth push shrinks with it. Material files set them as `outline.widthVertexChannel` and `outline.widthMap` (`texture`, `channel`, red by default).

- The vertex weights ride in the outline mesh itself: `smoothOutlineMesh` scales each smoothed normal to its weight, and `vs_outline` reads `length(normal)` back when the uniform's `params.z` says the material is weighted, so the vertex layout, the static, skinned and morph upload paths and their re-posing all stay as they were. A zero weight leaves a zero normal, which already extruded nothing.
- Because the weights depend on the material's channel, `meshResKey.outlineChannel` keeps meshes weighted by different channels, or not at all, in slots of their own; unweighted materials share meshes exactly as before.
- The image is sampled with `textureSampleLevel` in the vertex stage at the outline's UVs (the base color's UV set and transform), bound at bindings 3 and 4 of the outline material group with `r.white` standing in when there is none. The uniform grows from 32 to 48 bytes for the one-hot channel mask.
- `fs_outline` discards fragments whose interpolated width scale is 0, after its texture sampling so control flow stays uniform: a hull triangle with no width lies on the surface and would otherwise depth-fight the double-sided faces under it.
- The shader is the existing WGSL that `gpu.CompileWGSL` translates for Metal, Vulkan, D3D, GL and WebGPU; it declares no new functions, so Metal's declaration order is unaffected.

## Alternatives considered

- A second vertex buffer or the colored vertex layout for outline meshes: it would double the outline pipelines and touch every upload and posing path for a single float per vertex.
- Reading vertex colors from the part's colored mesh: that mesh has the unsmoothed normals, so hard-edged hulls would crack at corners.
- Sampling the width map per fragment: the width is an extrusion, which only the vertex stage can apply.

## Consequences

- Materials without a source encode zeros in the new uniform fields, keep their mesh slots, and draw exactly as before.
- The image must share the base color's UVs; a width map on another UV set, which MToon allows, is not read. MToon's `outlineWidthMultiplyTexture` maps onto `OutlineWidthSource` with channel `g` ([glTF VRMC_materials_mtoon import](2026-12-14-gltf-vrmc-mtoon-3904.md)).
- `render3d.ToonOutlineWGSL`, the standalone toon pipeline outside `scenemodel`, keeps a uniform width.
- Testing: `TestOutlineWidthVertexChannelThinsToNothing` renders a box whose vertex alpha is 1 on one half and 0 on the other, in screen and world space, static and skinned, and checks the alpha-0 side draws no outline pixels, a 0.4 channel draws fewer than the uniform width, and a channel at 1 matches it; `TestOutlineWidthMapChannel` does the same with solid width maps.
