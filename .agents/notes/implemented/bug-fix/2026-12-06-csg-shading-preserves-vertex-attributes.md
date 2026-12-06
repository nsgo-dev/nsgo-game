# Agent Note: Preserve CSG vertex attributes during shading

Status: implemented

## Problem

`csg.Result.Shade` rebuilt a temporary mesh with only positions, normals, UVs, and indices. `render3d.Mesh` also carries optional colors, tangents, and lightmap UV2 attributes, and `GenerateNormals` preserves those arrays while rebuilding vertex topology. CSG shading therefore silently discarded valid per-vertex data before the mesh reached rendering or export.

## Decision

`Result.Shade` clones Colors, Tangents, and UV2s into the temporary mesh alongside the existing attributes. Both flat unrolling and smooth crease splitting then carry each attribute through the topology changes using `GenerateNormals`' existing attribute handling.

## Alternatives considered

None. The normal-generation API already defines the required attribute-preservation behavior, so the narrow fix is to pass the attributes into it.

## Consequences

Shaded CSG results preserve optional vertex colors, tangents, and lightmap UVs for renderers and GLB export. The temporary mesh still owns cloned slices, so shading remains non-mutating. A regression test covers flat and smooth modes and verifies attribute lengths and values.
