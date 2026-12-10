# Agent Note: decal normal maps add relief through a 2x multiply pass

Status: implemented

## Problem

A scene decal's `normal` image was resolved into `scenemodel.Decal.Normal` but never sampled, so a dent, seam or footprint decal drew flat. Decals are a forward overlay: `scene3d.GPUDecalRenderer` draws clipped triangles over receivers that are already lit, so the pass has neither the receiver's material nor its lit color before lighting, and cannot simply relight the receiver with a perturbed normal.

## Decision

The decal pass estimates how much the normal map changes the receiver's diffuse light and scales the color already in the target by that ratio. A normal map bound with `GPUDecalRenderer.UploadNormalMapRGBA` (`pkg/scene3d/decal_gpu.go`) lazily creates a second pipeline from `decalReliefWGSL`; `DrawWithCamera` draws each run of batches whose `TextureID` has a map a second time right after its albedo. The fragment builds the tangent frame from `DecalVertex.Tangent` (the decal's local +X, set in `projectTriangle` in `pkg/scene3d/decal.go` and uploaded as a second vertex buffer only while a map is bound) and the vertex normal, sums the luminance of ambient plus each `DecalLight`'s radiance times max(N.L, 0) for the map's normal and the receiver's normal, and writes half of the ratio (clamped to 0..2, blended toward 1 by albedo alpha times vertex alpha) with 2x multiply blending (`dst*src + src*dst`), so 0.5 leaves the pixel unchanged and the target's alpha is kept. The display path raises the ratio to 1/2.2 because its target holds display-encoded color.

`scenemodel.Renderer` uploads `Decal.Normal` under the decal's texture ID in `setupDecals` and, in `prepare`, converts the frame's `LightRig` (ambient, directional, point, spot) and clustered local lights into `DecalLight`s through `writeDecalLights` (`pkg/scenemodel/renderer.go`); outside `ShadingLit` it writes no light, which makes the ratio 1.

## Alternatives considered

- **Bind scenemodel's scene light group and call render3d's PBR shading in the decal shader** — exact lights, but `scene3d` cannot import `render3d`, the decal shader would depend on scenemodel's large group(1) layout, and it still could not know the receiver's material or shadowing.
- **Tangent frame from screen-space derivatives** — needs no vertex data, but NSGo's software GPU returns zero for `dpdx`/`dpdy` (see the note at the top of `pkg/scenemodel/normalmap.go`), so headless renders would show no relief.
- **Per-decal tangent uniform** — avoids the second vertex buffer, but `DecalPool` decals share a `TextureID` while having different orientations, so the frame has to travel per vertex.
- **Plain multiply blending** — cannot brighten on an 8-bit target, where the source is clamped to 1; 2x multiply reaches a factor of 2.

## Consequences

- **Benefits**: normal-mapped decals show relief that follows the scene's lights in the display and HDR paths and on the software GPU; renderers without normal maps compile, upload and draw exactly what they did, and albedo-only scenes render byte-identically.
- **Costs and known limits**: the relief is an estimate of diffuse light only: shadows, light masks, spot cones, specular, image-based light and the receiver's own normal map are left out, and at most `MaxDecalLights` (16) lights count, directional ones first. Normal maps must be bound before `Upload`. In `ShadingLit`, decals the receiver's shader takes no longer use this pass: their normal map bends the shading normal inside the lit shaders ([lit decals](../bug-fix/2026-12-10-lit-decals-3829.md)); the relief pass remains for overlay decals (`unlit: true`, past the 64th, or on lightmapped, custom-shader and transmissive receivers).

## Verification

`TestGPUDecalNormalMapShadesRelief` in `pkg/scene3d/decal_test.go` checks the exact brightening and darkening of two tilted halves under one light and that a bound map without light leaves the image byte-identical; `TestDecalVertexTangentFollowsDecalX` checks the tangent follows UV.X. `TestRendererShadesSceneDecalNormalMap` in `pkg/scenemodel/decal_test.go` compares a dome normal map under a low sun with `testdata/golden/decal_normal_map.png`, checks the sunward slope is brighter and the far slope darker than without the map in the display and HDR paths, and that the unlit view ignores the map. Albedo-only decal scenes (lit, unlit, HDR, 4x MSAA) were rendered on main and on this branch and compared byte for byte.
