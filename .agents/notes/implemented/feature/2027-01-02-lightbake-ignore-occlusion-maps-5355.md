# Agent Note: path tracing without occlusion textures

Status: implemented

## Problem

An occlusion texture stands for shadows that a rasterizer's sky light lacks. `RenderCamera` applies it as the rasterizer does, although its paths find the same shadows in the geometry. A map baked from that geometry is therefore counted twice, and where it is close to 0 the surface loses all light but that of the lamps and turns black (#5355).

## Decision

`CameraRenderOptions.IgnoreOcclusionMaps`, off by default, clears the occlusion textures on a copy of the scene before its geometry and textures are prepared, so the CPU and the GPU shaders need no code of their own. It is part of what a prepared `CameraScene` compares before it reuses its geometry.

## Alternatives considered

### Never apply the textures in `RenderCamera`

It is what Cycles does. But a texture can hold occlusion that the geometry lacks, such as the pores of a flat wall, and renders that are compared with the rasterizer's rely on it. A caller knows which kind it has; the renderer cannot tell.

### Let the caller clear the textures

Callers of `RenderCameraImage` pass a built scene, whose materials are not theirs to change, and a changed material makes a prepared scene build everything anew.

## Consequences

- With the option a render leaves out occlusion that exists only in a texture.
- Bakes never read occlusion textures, so they need no such option.
