# Agent Note: HLOD hand-off through visibilityRange parent

Status: implemented

## Problem

`visibilityRange.fade: dependencies` was documented as the HLOD hand-off mode but evaluated exactly like `self`, and nothing linked a proxy to the objects it replaces (#4086). Each part measured its distance from its own bounds, so a tool writing HLOD cells could only widen each child's range by its offset from the proxy: proxy and children overlapped near cell edges and children switched at different distances. Every faded object also discarded the same Bayer pixels, so two objects crossing one band left about half the pixels empty at its middle, and custom WGSL materials had no dither helper to apply the fade at all.

## Decision

- **Scene format**: `visibilityRange.parent` on an object names the proxy that replaces it. Validate requires `fade: dependencies` on both, a proxy `begin` above 0, no `end` or `endMargin` on the object (they are derived), an object `begin` no larger than the end of the proxy's begin band, and no cycle through parents; the cross-object checks run once a scene's instances are expanded, and Resolve prefixes a parent inside an instanced scene like `focusObject`.
- **Distance contract**: `render3d.VisibilityRange.LinkedTo(parent)` sets the object's end band to the parent's begin band. `DrawItem.VisibilityOrigins` names the points the begin and end bands are measured from; `scenemodel` measures every part and fur of a proxy or linked object from the centre of its whole object's bounds (`Node.WorldBounds` of its drawables), and a linked object's end band from the proxy's. The object's own begin band keeps its own centre, so a mid-level proxy in a nested hierarchy hands off to its own children from the point they measure from.
- **Dither contract**: a `fade: dependencies` item whose fade comes from its begin band (fading in) dithers the inverted pattern the LOD cross-fade of #4290 introduced, keeping `threshold >= 1 - fade`; the fading-out side keeps `fade > threshold`, so for fades f and 1-f every pixel is kept by exactly one side. `Queue` sets it as `ResolvedDraw.InvertDither`, which the renderers already encode in bit 31 of visibility.y. #4290 had also used `InvertDither` to mean "the second draw of an LOD cross-fade", which `scenemodel` gives its own uniform and skips for lightmapped meshes; `ResolvedDraw.LODSecondary` now carries that meaning, so an HLOD proxy fading in is neither given a second uniform nor skipped. While an item cross-fades between its LODs, their own complementary pair replaces the inverted visibility fade.
- **Custom shaders**: `VisibilityDitherWGSL` holds `visibility_dither_threshold` and `visibility_dither_discard(vis_dissolve, vis_y, frag_xy)` as `LightWGSL` declared them for #4290; `LightWGSL` includes it, a custom WGSL source that calls either without declaring one gets it prepended, and a Kage fragment stage with a `DrawLayout` discards through a renamed copy.

## Alternatives considered

- **`children: [paths]` on the proxy**: one list to edit per cell, but every child's derived range would depend on a field of another object, and merges of a cell's object list would conflict on one array instead of per object.
- **Let `render3d.Queue` link items by parent ID**: render3d users would get hand-offs without computing origins, but a parent is an object of many items with different IDs, and the queue would need an object grouping it does not have.
- **Invert the dither on the parent rather than on the side fading in**: simpler to state, but a mid-level proxy is a parent at its begin band and a child at its end band, so it and its own parent would dither the same pixels.
- **A second invert flag for visibility fades**: keeps #4290's `InvertDither` meaning untouched, but every renderer building a uniform from a `ResolvedDraw` would have to combine two flags that encode the same bit.
- **Prepend `VisibilityDitherWGSL` to every custom WGSL source**: simplest, but shaders that already copy `visibility_dither_threshold` (Kiln's impostor workaround) would stop compiling.

## Consequences

- **Benefits**: a proxy and its objects switch at one distance wherever each object sits in the cell, exactly one of them draws outside the band, and the band cross-fades without holes; scenes without `parent` measure and fade as before.
- **Costs and known limits**: an unlinked `fade: dependencies` object fading in now dithers the inverted pattern, which changes which pixels show but not how many. Kage materials with a `DrawLayout` now honor the visibility fade they used to ignore. A linked object's derived range is fixed at build time, so editing the proxy's range on its `Drawable` at run time does not move its objects' end band. A proxy cross-fading between its own LODs while it fades in does not dither the complement of its objects, since one item has no third pattern.

## Verification

- `go tool nsgo test ./pkg/render3d -run 'LinkedTo|VisibilityOrigins|InvertedDither|InstanceInverted|HLODFadeIn|ApplyVisibilityFade|OwnDitherThreshold'`: derived bands hand off with exactly one side drawn outside the band and complementary pixels inside it, queue items switch together only with origins set and never share an instance batch across patterns, a fading-in proxy is inverted without being an LOD secondary, the inverted bit renders complementary pixels on the software GPU, and WGSL and Kage custom materials dither per pixel.
- `go tool nsgo test ./pkg/sceneformat -run VisibilityRangeParent`: round trip, every validation error, instancing prefixes and a three-way merge.
- `go tool nsgo test ./pkg/scenemodel -run VisibilityParentHandOff`: a rendered cell shows the houses or the proxy outside the band and complementary pixels with no background inside it.
