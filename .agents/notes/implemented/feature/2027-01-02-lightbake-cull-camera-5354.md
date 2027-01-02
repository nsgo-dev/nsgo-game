# Agent Note: culling for the camera alone

Status: implemented

## Problem

A ray that leaves one layer of single-sided surfaces meets the next from behind. Culled for every ray, shells of fur, hair cards and leaves let light through all their layers, and a white coat rendered at 1.4 times its brightness in Cycles (#5354). [`IgnoreCulling`](2026-12-25-lightbake-ignore-culling-5119.md) stops those rays and also shows the camera what the rasterizer never draws: the inside of a model whose faces are turned the wrong way looks like a sound surface.

## Decision

`CameraRenderOptions.CullCamera` narrows `IgnoreCulling` to the rays that carry light. Triangles that `IgnoreCulling` unculled keep a mark, and only camera rays pass their backs, including those that go on straight through blended and masked surfaces.

On a ray-query device a mesh with the mark gets two instances in the TLAS: one that only camera rays see and that culls, and one for all other rays that does not. The shader is the same as before.

## Alternatives considered

### Change what culling means for every render

It is what most callers want, but it would change the pixels of every scene with open single-sided surfaces, and bakes and the rasterizer's shadow maps, which follow the material's sides, would no longer agree with the default render.

### A cull flag for each trace call in the shader

The camera shader traces from one loop for all kinds of rays, and its compile time on some drivers is already counted in seconds. Instance masks need no new code there.

## Consequences

- A marked mesh takes a second instance, not a second BLAS.
- `CullCamera` without `IgnoreCulling` changes nothing.
