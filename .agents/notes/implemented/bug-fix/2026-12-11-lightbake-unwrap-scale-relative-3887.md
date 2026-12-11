# Agent Note: lightbake UnwrapMesh tolerances relative to mesh size

Status: implemented

## Problem

`lightbake.UnwrapMesh` ran chart growth, vertex welding and overlap tests in world units against fixed tolerances: a projected doubled area of at most `1e-7` refused a triangle, chart extents were floored at `1e-4`, positions were welded on a `1e-4` grid, and `trianglesOverlap2D`, the spatial hash and normal weighting used `1e-5`, `1e-6` and `1e-10` floors. A part authored in metres with millimetre detail fell below them, so every triangle became its own chart (a 32x32 grid scaled to 0.001 unwrapped into 2048 charts instead of 1), and overlap tests lost precision on small triangles. Callers worked around it by scaling meshes to about one unit per triangle before unwrapping (#3887).

## Decision

`unwrapMesh` scales world positions by `unwrapUnitScale`, the power of two nearest the inverse of the mesh's mean edge length (exponent clamped to ±60), and divides `texelsPerUnit` by the same factor, before welding and chart growth. Every tolerance in the pipeline is therefore relative to triangle size without touching the individual constants.

- A power of two keeps the scaling exact, so chart texel extents (`extent * texelsPerUnit`) are bit-identical to the unscaled computation, and a mesh whose mean edge length is already in `[0.707, 1.414)` takes the factor 1 and unwraps bit for bit as before; the brute-force equivalence in [2026-12-08-lightbake-unwrap-spatial-hash-3616.md](2026-12-08-lightbake-unwrap-spatial-hash-3616.md) still holds because both paths see the same scaled positions.
- The factor is skipped when the divided `texelsPerUnit` would not be finite.
- `TestUV2UnwrapIndependentOfMeshScale` unwraps a smooth grid and the sphere primitive at scales 1, 0.01 and 0.001 and requires the same grid size, chart rectangles and triangle membership, and UV2s within `1e-4`.

## Alternatives considered

### Scale each threshold by the mean edge length (or its square)

This is the issue's proposal and touches only the two constants it names. It leaves the welding grid, the overlap epsilon and the spatial hash floor absolute, which still break on sub-millimetre triangles, and it changes every mesh's behavior near the thresholds instead of only meshes far from unit size.

### Normalize by the exact mean edge length

Dividing by the mean itself makes scales differ only by rounding, but it perturbs every coordinate of every mesh, so `ceil(extent * texelsPerUnit)` can step by a texel on extents that are exact integers today and existing layouts shift.

### Floor the chart extent by the texel size

Packing already clamps each chart to `minChartTexels`, so any extent floor below `minChartTexels / texelsPerUnit` leaves the layout unchanged; the floor only needs to be non-zero, which the relative scale provides.

## Consequences

- Meshes far from unit scale unwrap like their unit-scale versions, and callers no longer need to rescale before unwrapping.
- Equivalence across scales is up to the factor's rounding to a power of two: two scales map to normalized sizes within a factor of 1.41 of each other, so tolerances differ by at most that factor, which only matters for near-degenerate triangles.
- The mean edge length costs one pass over the triangles.
