# Agent Note: tracing single-sided materials from both sides

Status: implemented

## Problem

`DoubleSided` decided culling for the rasterizer and the path tracer alike. Blender keeps the two apart: its Backface Culling reaches only its rasterizers, so a scene imported from it lost faces in path-traced renders that Cycles shades (#5119).

## Decision

`IgnoreCulling`, off by default, is an option of the camera render and of the bakes. It makes the scene's single-sided materials double-sided on a copy of the scene, before triangles, emitters and GPU buffers are built from it, so every path sees the same sides.

`Material.unculled` remembers what the author set, for the code that reads "single-sided" as "bounds a solid": random-walk subsurface scattering, and the tetrahedral probes' test for being inside a wall. `RenderCamera` leaves transmissive materials alone, because it already traces both of their sides and a double-sided one means a thin sheet. Bakes trace them as opaque surfaces and include them.

## Alternatives considered

### A material flag

It would need a field in the scene format and in every importer, while the difference is one between renderers, not between materials.

### Testing the option where triangles are intersected

Emission, light sampling and the GPU shaders read the sides on their own, and each would need the option too.

## Consequences

- A single-sided emitter lights both sides with the option on, as an emissive face does in Cycles.
- A `BVH` keeps the sides it was baked with, so probe bakes that reuse one need the same setting.
