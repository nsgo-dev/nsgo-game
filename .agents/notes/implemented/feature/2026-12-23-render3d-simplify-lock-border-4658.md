# Agent Note: Lock open-border vertices in render3d.SimplifyOptions

Status: implemented

## Problem

`render3d.SimplifyOptions` (`pkg/render3d/simplify.go`) supported `Ratio`, `TargetTriangles`, and `MaxError`, but had no way to lock open-border vertices in place. By default, `classifyVertex` marks straight open-border vertices as `vtxBorder` with `simplifyBorderPlaneWeight` quadrics, allowing collapses along the border and locking only sharp corners (`simplifyCornerCosLimit`). Modular and tiled meshes (terrain chunks, wall segments, floor tiles) placed edge to edge develop T-junction cracks when one piece slides or collapses border vertices that its neighbor keeps (#4658).

## Decision

Add `LockBorder bool` to `render3d.SimplifyOptions` (`pkg/render3d/simplify.go`) and propagate it through `simplifyMeshState.lockBorder` across both single-pass and parallel clustered decimation (`pkg/render3d/simplify_parallel.go`):

- **Classification rule**: In `classifyVertex`, when `borderCount > 0` (the vertex touches at least one undirected open-border edge with `count == 1`) and `s.lockBorder` is true, return `vtxLocked` instead of `vtxBorder`. Interior vertices, attribute seam classification (`vtxSeam`), and non-manifold locks are unchanged.
- **Immutability on collapse**: Because `evaluateDirection` rejects any collapse where `ku == vtxLocked` and pins `newPos = pv` (`t == 1.0`) when `kv == vtxLocked`, open-border vertices never move, never disappear, and keep their original positions and attributes while interior vertices can still collapse onto them.
- **Parallel Pass 1 and Pass 2**: `simplifyClustered` copies `lockBorder` into both Pass 1 cluster states (`ls`) and the Pass 2 merged state (`merged`). Pass 1 inherits global `vtxLocked` kinds from the full-mesh classification, and Pass 2's `accumulateQuadricsAndClassify` re-locks every global open-border vertex via `merged.lockBorder` while unlocking cluster-only boundary vertices, preserving `GOMAXPROCS` determinism.
- **Default parity and validation**: When `LockBorder` is false (the zero value), `classifyVertex` takes the exact previous branch so output is byte-identical. `SimplifyOptions.Validate` accepts `LockBorder` alongside `Ratio`, `TargetTriangles`, and `MaxError`.
- **Target count trade-off**: Documented on `SimplifyOptions.LockBorder` that the reached triangle count may remain above the requested target when many vertices are locked, matching existing locked-corner behavior.

## Alternatives considered

- **Raise `simplifyBorderPlaneWeight` instead of locking**: Strongly penalizes border collapses, but still allows zero-error collapses along straight open-border segments, which removes shared edge vertices and creates T-junctions against adjacent tiles.
- **Lock open borders only in Pass 2**: Would allow Pass 1 clusters to collapse open-border vertices that are not on cluster seams before Pass 2 runs; propagating `lockBorder` into both Pass 1 and Pass 2 keeps single-pass and parallel behavior identical.

## Consequences

- **Benefits**: Callers such as modular LOD generators can use `render3d.SimplifyMesh` and `render3d.SimplifySkinnedMesh` with `LockBorder: true` to guarantee unchanged open-border geometry (outer perimeters and interior holes) while keeping attribute seam handling, interpolation, and tangent regeneration.
- **Costs**: One boolean field on `SimplifyOptions` and `simplifyMeshState`; meshes with a high ratio of border to interior vertices may stop above the requested target triangle count when `LockBorder` is enabled.
- **Verification**: `TestSimplifyMeshLockBorder` in `pkg/render3d/simplify_test.go` covers grid patches at multiple ratios, a mesh with an interior hole, `LockBorder: false` byte-identical regression, and `Validate()` combinations; `TestSimplifyMeshParallelLockBorder` in `pkg/render3d/simplify_parallel_test.go` verifies dense open patches and dense holed patches across worker counts 1/2/4/8 and `GOMAXPROCS`.
