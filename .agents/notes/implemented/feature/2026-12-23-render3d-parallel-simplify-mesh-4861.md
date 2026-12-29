# Agent Note: Parallel deterministic SimplifyMesh for dense meshes

Status: implemented

## Problem

`render3d.SimplifyMesh` and `render3d.SimplifySkinnedMesh` (`pkg/render3d/simplify.go`) executed Garland–Heckbert QEM edge collapse on a single core. On dense meshes (hundreds of thousands to millions of triangles, such as GPU-extracted sculpt isosurfaces), decimation dominated end-to-end runtime while other CPU cores remained idle, with hot spots in `evaluateDirection` and `candidateHeap.down` (#4861).

## Decision

Dense-mesh simplification (`liveTris >= 16384` and `targetTris < liveTris`) runs a two-pass spatial-clustered parallel QEM pipeline (`pkg/render3d/simplify_parallel.go`) while small meshes keep the zero-overhead single-pass path:

- **Worker-count-independent spatial partitioning**: The cluster count `K` (a power of 2 in `[4, 256]`) is a pure function of `liveTris`, never of `GOMAXPROCS` or worker count. Triangles are partitioned by a median-split KD-tree on triangle centroids with a strict total order `(centroid[axis], triIndex)`, and each leaf cluster's triangle IDs are sorted in ascending original index order.
- **Parallel preprocessing**: Non-degenerate triangle filtering runs in contiguous chunks concatenated in ascending chunk order. Face quadric accumulation and vertex classification (including border/seam constraint quadrics) run vertex-parallel over `posTris[p]` in ascending triangle-index order with no cross-vertex writes, producing identical floating-point sums regardless of worker count.
- **Pass 1 (parallel per-cluster decimation)**: Vertices shared across multiple clusters are marked `vtxLocked` in their local cluster state so their positions and wedges stay immutable (`t == 1.0`). All `K` clusters decimate independently in parallel toward proportional targets with a margin (`pass1Margin >= K` when possible) so Pass 1 never overshoots `targetTris` and preserves a global refinement budget, but never below `simplifyClusterTrisPerBorder` (4) triangles for each vertex locked on the cluster's border. Quadrics absorbed into locked cluster-boundary vertices are tracked per cluster as explicit deltas (`deltaFaceQ`, `deltaFaceArea`, `deltaBorderQ`).
- **Deterministic merge and Pass 2 (global seam pass)**: Surviving clusters are merged in ascending cluster order `0..K-1`, accumulating cluster-boundary quadric deltas in ascending cluster order to conserve total quadrics. Cluster-boundary vertices are then unlocked via parallel re-classification (`addBorderQuadrics = false`), the Pass 2 initial collapse heap is populated in parallel over read-only vertex blocks concatenated in ascending block order, and Pass 2 finishes to the exact `targetTris` or `MaxError` bound.
- **Rounds for low targets**: Locked borders grow with the source's density, not with the target, so below about 4 triangles per locked vertex a proportional share leaves a cluster its rim and nothing inside (#5246: a 77,980-triangle body lost its ears at 4,000 triangles). Clusters held at that floor leave more to the next pass; when the merged mesh is still at least 16,384 triangles and has lost a quarter or more, it is clustered again, with fewer clusters and so fewer locked vertices, and only then finished globally.
- **WASM and attribute safety**: The implementation uses only pure-Go `runtime`, `sync`, and `sync/atomic`, shares the read-only `sourceTriBVH` for `MaxError` bounds across both passes, and preserves all existing attribute, seam, open-border, and skinning semantics.

## Alternatives considered

- **Tie cluster count `K` to `runtime.GOMAXPROCS(0)`**: Avoids running clustered decomposition when `GOMAXPROCS == 1`, but makes cluster boundaries—and therefore the output mesh—depend on core count, violating cross-machine and `GOMAXPROCS` determinism.
- **Parallel batching of independent collapses on one global mesh**: Avoids a two-pass seam merge, but still suffers from global heap cache misses and requires complex conflict-graph / maximal-independent-set synchronization per round, whereas spatial clusters fit in L2/L3 cache and scale cleanly across cores with zero lock contention.
- **Stop every cluster at a whole-mesh cost cap, as feature collapses are**: needs no floor, and its surfaces are as close as the floor's. The cap comes from the source's edges, while the cost of a collapse grows with what was collapsed before it, so clusters stop early and the global pass does most of the work: a 270,000-triangle mesh took three to four times as long on 8 workers, close to the single pass.
- **A floor of 2, 3, 6 or 8 triangles per locked vertex**: 2 and 3 leave a tenth more RMS distance to the source in the middle and up to twice as much on the 270,000-triangle mesh at 0.1. 6 and 8 are closer by up to 15% at some ratios and further at others, for more work in the global pass.

## Consequences

- **Benefits**: Dense-mesh decimation scales across CPU cores with bit-identical output across worker counts (`GOMAXPROCS=1, 2, 4, 8, ...`) and improves cache locality even on a single core; small meshes (< 16,384 triangles) incur zero clustering overhead.
- **Costs**: Dense meshes pay a lightweight KD-tree partition and Pass 1-to-Pass 2 merge step, and output topology on dense meshes differs slightly from the former single-pass global order while maintaining comparable geometric error and exact target triangle counts.
- **Verification**: `pkg/render3d/simplify_parallel_test.go` verifies bit-identical output across worker counts 1, 2, 4, and 8 (both via `simplifyCoreWithWorkers` and `runtime.GOMAXPROCS`) on dense UV spheres, open planes with linear/custom attributes, seam-heavy cubes, `MaxError` bounds, and skinned meshes, plus quality parity against the unclustered single-pass baseline, down to 200 triangles of 17,328 (`TestSimplifyMeshParallelLowTargets`). `BenchmarkSimplifyMeshDense` in `pkg/render3d/simplify_test.go` measures multi-core scaling on 100k and 300k triangle meshes.
