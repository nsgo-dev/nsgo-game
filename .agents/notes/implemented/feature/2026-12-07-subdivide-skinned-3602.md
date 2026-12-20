# Agent Note: Skinned Loop subdivision (`SubdivideSkinned`)

Status: implemented

## Problem

`render3d.Mesh.Subdivide` (`pkg/render3d/subdivide.go`) smoothed static meshes via Loop subdivision but had no variant for `SkinnedMesh` (#3602). Callers smoothing low-poly skinned characters had to rebuild joint indices and weights from the `i / 4^levels` parent-triangle mapping and manually merge, truncate, and normalize influences, which easily introduces cracks along UV or normal seams when split vertices end up with divergent skin weights.

## Decision

`render3d.SubdivideSkinned(m SkinnedMesh, levels int) (SkinnedMesh, error)` (`pkg/render3d/subdivide.go`) extends `loopSurface` (`internal/loopsubdiv`) with an optional per-welded-vertex `skin []skinInfluence` slice so skinned subdivision shares the exact welding, topology, attribute interpolation, normal smoothing, triangle ordering, level bounds (`[1, MaxSubdivideLevels]`), and triangle budget (`MaxSubdivideTriangles`) of `Mesh.Subdivide` ([Loop subdivision for primitives and CSG roots](./2026-12-05-loop-subdivision-3208.md)).

- **Welded topological skin influences**: Input vertices that weld to the same topological position on the `1e-5` grid have their `NormalizeSkinWeights`-normalized influences averaged equally in deterministic input index order into one canonical `skinInfluence` per welded vertex. When emitting output vertices from `(weldedPos, attr)` pairs, every split vertex at a UV or normal seam reads the same welded `skinInfluence`, guaranteeing bit-identical `Joints` and `Weights` across seams and watertight deformation under `SkinVertex` and GPU skinning.
- **Loop stencil interpolation**: Each subdivision round interpolates `skin` on the welded graph with the exact same convex Loop weights applied to `pos` (Loop beta weights over interior neighbors via a flat CSR adjacency slab, 3/4–1/8–1/8 on smooth creases, fixed at corners and non-manifold junctions, 3/8–3/8–1/8–1/8 on interior edges, and 1/2–1/2 on boundary edges).
- **Canonical top-4 reduction**: A stack-allocated `skinAccum` (`[MaxSkinJoints]float64` plus touched-joint list) merges duplicate joints in `float64`, keeps the top four influences sorted by descending weight with deterministic ascending-joint-index tie-breaking, divides by the largest weight before summing to avoid overflow/underflow, normalizes via `NormalizeSkinWeights`, zeroes joint indices on zero-weight slots, and re-enforces ascending joint order if `float64`-to-`float32` rounding produces equal adjacent weights.
- **Contract parity**: Matches `Mesh.Subdivide` by rejecting `levels` outside `[1, MaxSubdivideLevels]` with `ErrInvalidMesh`, refusing invalid skin attributes via `SkinnedMesh.Validate` with `ErrInvalidSkin`, refusing oversized results with `ErrSubdivideTooLarge` before allocating, preserving `JointCount`, and leaving the input mesh unmodified.

## Alternatives considered

- **Interpolate skin weights per face-varying corner (`s.attr`) like UVs**: Simpler to bolt onto `subdivideAttrs`, but vertices split across a UV seam would only blend with neighbors on their own side of the seam (and would not unify slightly drifted input seam weights), causing cracks along UV seams during skeletal animation.
- **First-vertex-wins on welded seam vertices**: Avoids averaging during welding, but the seam's weights would arbitrarily depend on face/vertex ordering if input seam weights differed slightly due to exporter rounding; symmetric averaging over welded vertices is order-independent for identical weights and smooths minor drift.
- **Accept `levels == 0` as a deep clone**: Convenient for pipelines that pass `levels` directly without branching, but inconsistent with `Mesh.Subdivide(0)` (which rejects `levels < 1` with `ErrInvalidMesh`) and ambiguous about whether level 0 should canonicalize/weld skin weights or return raw unnormalized input. Keeping `[1, MaxSubdivideLevels]` matches `Mesh.Subdivide`.
- **Keep unbounded influence lists across levels and truncate only on output**: Slightly more exact when a multi-level stencil transiently touches >4 bones, but requires dynamic per-vertex allocations across levels; truncating to normalized top-4 per level stays zero-allocation per vertex and matches standard real-time 4-influence skinning pipelines.

## Consequences

- **Benefits**: Asset pipelines can smooth skinned meshes in one deterministic call while keeping every vertex weighted, every UV/normal seam bit-identically weighted and watertight when posed, and every attribute (`Positions`, `Normals`, `UVs`, `UV2s`, `Colors`, `LinearColors`, `Tangents`, `Indices`) identical to `Mesh.Subdivide`; `UV2s`, `Colors` and `Tangents` were dropped until [skinned mesh colors](../bug-fix/2026-12-09-skinned-mesh-colors.md). Static `Mesh.Subdivide` pays zero extra allocations when `s.skin` is nil.
- **Costs and known limits**: Coincident vertices within `1e-5` always share averaged weights, so intentionally separate overlapping parts that should move with different bones must be subdivided as separate `SkinnedMesh` values (same limitation as `Mesh.Subdivide` welding). Multi-level subdivision truncates to four influences at each round rather than only after the final round.

## Verification

`go tool nsgo check ./pkg/render3d/...` and `go tool nsgo test ./pkg/render3d/... -- -run 'Subdivide|Skin'` verify `TestSubdivideSkinned*` (`pkg/render3d/subdivide_skinned_test.go`): geometry parity with `Mesh.Subdivide` across levels 1–3, bit-identical seam weights and watertight `edgeUse == 2` after `SkinVertex` deformation with rotated/translated bones on a split-UV box with perturbed seam weights, exact Loop interior (7/16–3/16, 3/8–1/8) and boundary (3/4–1/8, 1/2–1/2, fixed corner) stencil weights, >4-joint merging with duplicate joints and ascending-index tie-breaking, non-indexed and all-zero-weight fallback, non-manifold/degenerate/extreme-weight stability, determinism, and `ErrInvalidMesh`/`ErrInvalidSkin`/`ErrSubdivideTooLarge` rejection.
