# Agent Note: Carry Mesh.Custom attributes through SimplifyMesh and Subdivide

Status: implemented

## Problem

`Mesh.Custom` (underscore-named per-vertex attributes such as `_MASK` or `_WIND`, see [custom vertex attributes](2026-12-17-scenemodel-custom-vertex-attributes-4030.md)) survived glTF round-trips, `GenerateNormals` and `SplitMeshSpatialXZ`, but `Mesh.Subdivide` and `SimplifyMesh` dropped them. Asset generators keep shader masks out of `COLOR_0` (viewers tint the base colour with it), so every generated LOD (`scenemodel`'s `ratio` levels) or subdivided mesh lost its masks, and callers had to smuggle one attribute at a time through `LinearColors` (#4124).

## Decision

Both operations treat every custom attribute the way they treat `LinearColors` (see [linear vertex colors](2026-12-07-linear-vertex-colors-mesh-ops-3604.md)), whatever its `VertexAttributeFormat`:

- **Loop subdivision (`internal/loopsubdiv`)**: `Input.Custom` / `Output.Custom` are a slice of `Attribute{Components, Data}` in the caller's order; `mesh3d.Mesh.Subdivide` passes them in name order and rebuilds the map with each attribute's `Format`. They live in the per-corner attribute table, indexed like UVs and colours, so a custom value that differs between two vertices at one position is a seam that stays split while the geometry welds. Edge midpoints average in float64 and round once to float32; corner vertices keep their values bit for bit.
- **QEM simplification (`pkg/render3d/simplify.go`)**: `simplifyCustom` lays the attributes out in name order as one flat float64 block per wedge (`wedgeCustom`) and gives each source vertex an ID for its custom values (`normFloat32Bits`, so `-0 == 0`). That ID is a field of `wedgeKey`, so a custom discontinuity makes separate wedges, which the existing seam classification and synchronous seam collapse already handle. Collapses interpolate each component along `t` like `linearColor`, keeping values that agree at both ends exact; output values of `unorm8` / `unorm16` attributes are clamped to [0, 1] to absorb float rounding so the result still validates. `Ratio == 1` returns a deep copy.
- **Formats**: all three formats hold normalized or float values, so linear interpolation is meaningful for each; there is no integer format that would need nearest-corner carrying.
- `SubdivideSkinned` and `SimplifySkinnedMesh` are unchanged: `SkinnedMesh` has no `Custom` field.
- `scenemodel.ExportGLB` still reports `custom_attribute` for a LOD level lacking an attribute its level 0 has; generated levels no longer trigger it, caller-built ones still can.

## Alternatives considered

- **Carry integer-like data by nearest corner**: the issue suggests it for joint-like indices. No `VertexAttributeFormat` stores integers (glTF's non-normalized integer accessors load as floats), so a second code path would have no caller; values a caller wants kept discrete can be split per triangle so they form seams, which both operations keep.
- **Return a source-vertex weight map from both operations so callers interpolate their own streams**: covers any attribute without touching the core loops, but every caller (the LOD builder first) would re-implement seam-aware blending, and `SimplifyMesh` still would not see a custom discontinuity as a seam during collapse, which is the part that keeps masks from bleeding.

## Consequences

- **Benefits**: masks in custom attributes survive LOD generation and subdivision with float precision, deterministic output and intact seams, and `ratio` LODs export them.
- **Costs**: a mesh whose only per-corner data is `Custom` now goes through the attribute path of Loop subdivision, so its output keeps vertices with distinct source indices apart instead of welding them by position alone, as a mesh with UVs already did. Simplification spends one map lookup per source vertex to build the custom IDs.
- **Verification**: `pkg/render3d/subdivide_test.go` (`TestSubdivideCarriesCustomAttributes`) and `pkg/render3d/simplify_test.go` (`TestSimplifyMeshCarriesCustomAttributes`) check one entry per output vertex, values in the input range, exact corner values, seam preservation and determinism for float and unorm attributes.
