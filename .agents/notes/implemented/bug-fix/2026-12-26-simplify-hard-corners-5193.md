# Agent Note: Collapse hard corners and band sides in render3d.SimplifyMesh

Status: implemented

## Problem

`SimplifyMesh` locked every vertex where three or more attribute sides meet and let a vertex on a hard edge collapse only along that edge ([the original classification](../feature/2026-12-06-lod-mesh-simplification-3211.md)). A box kept its 12 triangles at any ratio, and a hard-edged band could only lose vertices around its circumference, so its chords sank below the surface it lay on. A barrel with hoops and rivets (1,478 triangles) asked for 10% stopped at 31%, with the staves collapsed to pay for the features that could not be (#5193).

## Decision

`pkg/render3d/simplify.go` adds two feature collapses to the sliding ones, both ending at `v`:

- **Carry**: when `v` has no counterpart for a wedge of `u`, the wedge moves to `v` with its own normal, UV, colors and custom values. Nothing is interpolated across the edge. It takes the joints and weights of a wedge of `v`, because sides skinned apart at one position tear open when posed. `vtxCorner` marks the vertices off every border that can only leave this way.
- **Dissolve**: a border vertex may leave the open border for the hard edge that bounds its strip, which becomes the border. `markStrips` decides on the source mesh which open borders bound a strip: the triangles at a border vertex share one normal, every edge that leaves the border there ends on a hard edge, and the next vertex along the border shows the same. All other open borders are outline and never leave. `boundsStrip` then checks each collapse against the current triangles. `vtxBorderCorner` may only do this.

**Cost.** `evaluateDirection` prices both in the units of the quadrics, squared distance times area, with no weight to tune: the face quadrics at `v`, the squared distance each seam edge at `u` moves times its squared length (`creaseCost`), and, for a dissolve, the squared distance integrated over the surface the border gives up plus the same term for its two border edges (`dissolveCost`). The seam planes of `borderQ` are left out, since they come from whichever triangle is first in the fan and would price the same corner differently by triangle order. A border that a dissolve bares keeps the seam weight against leaving its face, which is what keeps a hoop round after its sides are gone.

**After a feature collapse** the neighborhood is classified again, because seams may have ended or merged there. Two parts that touch in one position form two fans (`singleFan`) and stay locked, or moving one would drag the other along. Every collapse at the rim of a large fan classifies its hub again, so `classifyVertex` and `singleFan` are linear in the triangles around a vertex; `simplifyMeshState.visits` counts that work for `TestSimplifyMeshLargeFan`.

**Clustered path.** Pass 1 budgets are proportional to cluster size, so a cluster full of small boxes would lose their corners while the ground beside it has triangles to spare. `clusterFeatureCap` samples edge costs over the whole mesh, and a cluster stops at its first feature collapse above the cap; Pass 2, which sees everything, decides on those.

## Alternatives considered

- **Price feature collapses with the existing seam planes (weight 16)**: no new cost terms. The barrel's distance to the source at 0.5 came out 1.8 times larger, and closed bands kept all their sides at 0.5 while the cylinder inside was destroyed.
- **Collapse edge pairs across a band only when both rims agree**: keeps rims parallel at every step. The cost order already takes a whole side before it takes stations around the band, and a pairwise rule would need to recognize bands.
- **Dissolve any border next to a seam**: one condition fewer. It ate the ends of open bands and moved the outline of charted terrain.
- **Judge a strip by each collapse alone**: no marks to carry through the clusters. #5197 shipped this, and faceted open sheets, where every inner edge is hard, lost up to a fifth of their ground area and all four corners; a sheet without normals lost its corners.
- **Require a closed border loop around a band**: simpler evidence. Hoops whose last column does not reuse the first one's positions are open sheets with a border across each end, so real bands would have failed it.
- **Skip feature collapses in Pass 1**: keeps it unchanged. Bands in dense meshes would then sink before the pass that could drop their sides, which is the original bug.

## Consequences

- **Benefits**: hard-surface parts reach their ratio down to 4 triangles for a closed part, and bands stay closed and outside what they wrap.
- **Costs**: UVs of a carried side stretch over the triangles it reaches. Meshes of many small charts, which used to stop early, now reach the target with their texture shifted near removed corners. A band whose bevelled sides have one normal per quad keeps them, since a faceted sheet looks the same there. Distinct parts are not aware of one another, so at low ratios a thin band can still dip into the surface under it where their vertices differ.
- **Verification**: `pkg/render3d/simplify_corners_test.go` covers boxes, bands, the outline of faceted and normal-free sheets, large fans, chart corners, touching parts, skinning, `LockBorder`, `MaxError` and the clustered path across worker counts, with closedness, winding and normals checked on each.
