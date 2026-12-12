# Agent Note: Screen outlines take a pixel scale for supersampled renders

Status: implemented

## Problem

A `space: screen` outline is sized in pixels of the target `scenemodel.Renderer` draws into ([material outlines](2026-12-06-material-outline-inverted-hull-3218.md)). A caller that supersamples, rendering at N times the output size and downsampling, got outlines N times thinner in the output, and outlines under one output pixel broke into dashes (#3915). Kiln worked around it by multiplying every screen outline's `OutlineWidth` for the life of a session and restoring it afterwards.

## Decision

`RendererOptions.OutlinePixelScale` multiplies every screen outline's width, mirroring the `pixelScale` that `Camera.DepthOfField` takes for blur; a non-positive or non-finite value means 1, so the zero value keeps existing output. The renderer writes the resolved scale into the `z` component of the outline viewport uniform, which was 0 and unused, and `vs_outline` multiplies the width by it in the screen branch only, so the depth push (in outline widths) scales with it and world outlines are untouched. No bind group, buffer size or pipeline key changes.

## Alternatives considered

- Scaling `Material.OutlineWidth` per part, as Kiln did: it mutates the caller's materials, has to be undone, and misses parts added after the scale is applied.
- Reporting a smaller viewport to the outline shader: the shader also uses the viewport to turn the projected normal into a screen direction and to size the depth push, so a fake viewport would skew outlines on non-square targets.
- A `Renderer.SetOutlinePixelScale` setter: supersampling is fixed for a renderer's lifetime in every caller known today, and an option needs no per-frame state; a setter can be added later without breaking the option.

## Consequences

- Supersampled renders keep outline coverage within a few percent of a 1x render once the scale equals the supersampling factor, without touching materials.
- The scale applies to every screen outline the renderer draws; a caller mixing supersampled and native-resolution targets needs one renderer per scale.
- Testing: `TestMaterialOutlinePixelScaleSupersampling` box-filters 2x and 3x renders of a toon sphere with a 1.5 px outline and checks the darkened area is within 10% of the 1x render (about 4% off in practice), and that it drops well below without the scale (about 47% and 30% of 1x at 2x and 3x).
