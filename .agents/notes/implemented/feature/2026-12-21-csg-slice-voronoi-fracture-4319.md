# Agent Note: CSG runtime plane slicing and Voronoi mesh fracturing

Status: implemented

## Problem

`pkg/world3d/csg` supported BSP solid booleans (`Union`, `Subtract`, `Intersect`), and `pkg/scenemodel/deform.go` held only an unexported axis-aligned triangle splitter without capping. Destructible props, sword-sliced geometry, and dynamic physics debris needed an exported runtime API to cut closed `mesh3d.Mesh` and multi-material `csg.Result` geometry along arbitrary planes or a 3D Voronoi diagram into watertight capped shards with distinct interior material IDs, planar cross-section UVs, and volume/centroid/bounds metadata ready for `pkg/physics3d` rigid bodies (#4319).

## Decision

`pkg/world3d/csg/fracture.go` adds plane slicing (`SliceMesh`, `SliceResult`, `SliceOptions`) and Voronoi fracturing (`FractureVoronoi`, `FractureVoronoiResult`, `FractureOptions`, `FractureShard`, `GenerateVoronoiSites`):

- **Multi-material representation matches `csg.Result`**: `mesh3d.Mesh` has no per-triangle draw groups yet (#4258), while `pkg/world3d/csg` already carries multi-material geometry via `Result{Mesh mesh3d.Mesh, MaterialIDs []int}` (`SubMeshes`, `Shade`, `Volume`, `EncodeGLB`). `SliceMesh` and `SliceResult` return `(front, back Result, err error)`, and `FractureShard` carries `Mesh`, `MaterialIDs`, `Offset`, `Volume`, `Bounds`, `SiteIndex`, and a `Result()` helper. Interior cut faces receive `InteriorMaterialID`.
- **`float64` plane splitting with exact coplanar assignment**: `math3d.Plane` (`Normal·p + D = 0`) is normalized to `float64` (`w = -D/|Normal|`). Straddling triangles split via canonical endpoint ordering (`plane.splitEdge`) so adjacent faces compute bit-identical cut vertices while interpolating normals, UVs, and linear colors independently. Coplanar triangles assign to `back` when `faceNormal · planeNormal > 0` and to `front` when `< 0`, so tangent cuts emit zero duplicate faces and stepped concave cuts keep existing coplanar faces intact while capping only the open cross-section.
- **Boundary-edge loop extraction and hole-aware `float64` capping**: Each side welds on-plane vertices with a 27-neighbor 3D spatial hash (`posWelder`, eliminating grid-boundary split artifacts), cancels paired half-edges, and reverses remaining unmatched mesh boundary edges (`a -> b` to cap edge `b -> a`) into a right-handed tangent frame `(capU, capV, capNormal)` where solid material lies on the left. Pinch vertices are resolved by sharpest-left-turn (`cwTurn`), collinear boundary vertices are preserved to prevent T-junctions, loops are classified by even-odd nesting using strict ear-centroid interior sample points, and each outer loop with its direct holes is normalized to `[-1, 1]` before `bridgeHole` and `triangulateRing(..., clear=1e-3)`. Positive `clear` defers near-collinear ears along flat walls so `float32` rounding cannot flip sliver normals, while final cap vertices reuse the exact welded 3D boundary positions.
- **Unified `float64` Voronoi half-space clipping**: `FractureVoronoiResult` validates and deduplicates sites (preserving first `SiteIndex` and bounding count at `maxVoronoiSites = 1024`), sorts neighbors by ascending distance from each site, culls bisectors against the running shard AABB in O(1), and clips only the surviving `back` half-space in `float64` across all planes before converting once to `mesh3d.Mesh`. Volume and uniform-density centroid are computed via the shifted divergence theorem around the AABB center to avoid far-from-origin cancellation, and `MinShardVolume` defaults to `max(1e-18, |baseVol|*1e-9)` rather than world-coordinate scale.

This builds on [world3d CSG BSP](../architecture/2026-12-02-world3d-csg-bsp-1394.md) and [CSG polygon holes](2026-12-06-csg-polygon-holes-3206.md).

## Alternatives considered

- Implementing slicing and Voronoi fracturing via BSP booleans (`Solid.Intersect` with half-space boxes): reuses `bsp.go`, but building a BSP tree per plane or per Voronoi cell is slower, charges the `maxPolygonBudget` quadratically on curved meshes like tori/spheres, and introduces unnecessary splits across faces that never touch a bisector.
- Using a convex-only polygon clipper (`clipConvex` from `shell.go`) for Voronoi cells with a separate BSP fallback for concave meshes: duplicates clipping code and breaks on hollow or L-shaped meshes unless a convex pre-check gates the path. Direct half-space clipping with 2D multi-loop/hole capping handles convex, concave, hollow, and multi-component meshes through one code path and runs in milliseconds via distance-sorted AABB plane culling.
- Returning bare `mesh3d.Mesh` without `MaterialIDs`: would prevent callers from distinguishing exterior and interior cut surfaces until `#4258` lands in `pkg/mesh3d`. Returning `csg.Result` integrates directly with existing `SubMeshes`, `Shade`, and `EncodeGLB` APIs.

## Consequences

- Closed convex, concave, hollow, and multi-component meshes slice and Voronoi-fracture into watertight oriented 2-manifold outputs whose volumes sum to the input mesh across small and far-from-origin scales, with deterministic results and no new `go.mod` dependencies.
- Non-intersecting planes return an exact slice clone without rebuilding geometry when the input mesh is already indexed with normals and UVs.
- Input meshes must be closed for guaranteed watertight caps; open input chains are discarded gracefully without panicking.
- `pkg/world3d/csg/fracture_test.go` verifies directed half-edge watertightness, outward normals, cap UVs, volume conservation, multi-material preservation, non-overlapping Voronoi ownership, hollow torus multi-annulus cuts, scale extremes, determinism, and invalid/DoS inputs.
