# Agent Note: Texture slide in mesh simplification

Status: implemented

## Problem

`render3d.SimplifyMesh` ordered and bounded collapses by the surface alone. On a flat surface every collapse is free, so where a UV seam ends or several meet, a side of the removed vertex moved the whole length of an edge with its old UV and pulled the picture along, and `MaxError` did not hold it back (#5296). Painted faces broke first: a dark wedge over an eye while the head still had triangles to spare.

## Decision

- Each wedge carries a `uvQuadric` (`pkg/render3d/simplify_uv.go`): over the triangles it took in, the area-weighted squared object-space distance between the vertex and the place where the source has the wedge's UV. It is a quadric in position and UV, zero for a mapping that is affine across the surface, and adds up over collapses and clusters like the face quadric.
- The slide is added to the cost that orders collapses and, averaged over the area, counts against `MaxError`. There is one bound, since a caller that searches for the error which meets a budget would otherwise let the picture go first.
- A vertex inside a chart takes the UV that slides least at its new position. On a seam the UV follows the edge, so no chart samples beyond its border by more than the seam moves.
- A side without a counterpart at the vertex that stays keeps its UV, unless another side had the same UV and does have a counterpart: across a hard edge inside a chart the UV goes on.
- With `MaxError`, the border between charts may move at most twice that far from where the source has it, measured by the seam planes already in `borderQ`. A border that moves makes a chart show what its texture holds past its edge, which the slide cannot see.
- A collapse that turns a triangle over in the texture is refused where it is about to be executed, not where candidates are priced.
- A mesh without UVs has no `uvQuadric` and must keep its output bit for bit.

## Alternatives considered

- **Compare with the current mesh at each collapse and keep nothing**: needs no memory, but many small slides add up unseen, which is what happens when a caller asks for one triangle within an error.
- **A separate bound for the slide**: lets a caller trade one for the other, but every existing caller of `MaxError` would keep breaking pictures until it sets the new one.
- **Hold chart borders to `MaxError` itself**: keeps the painted eye as well, but the seams then take so many triangles that the body of the test character got worse than before the change at 8,000 triangles.
- **Leave chart borders unbounded**: the best shape, but an eyelash that lies on a tooth of a chart is cut off with the tooth.

## Consequences

- Painted details stay in place, and textured meshes with `MaxError` can keep more triangles than before where their charts are small.
- `UV2s`, colors and normals are still interpolated without a cost of their own.
- A textured mesh costs 176 bytes more per wedge while it is simplified.
