# Agent Note: 3D volumetric NavVolume (SVO) and full 3D spherical ORCA local avoidance

Status: implemented

## Problem

Navigation and local avoidance in `pkg/pathfind3d` and `pkg/ai` previously supported only 2.5D grounded movement:

1. `pkg/pathfind3d.NavMesh` and `pkg/pathfind3d/navbake3d` discard faces steeper than `MaxSlope` and build 2.5D heightfields, leaving no 3D volumetric pathfinding for flying, underwater, or zero-G agents traversing vertical shafts, overhangs, or open 3D spaces.
2. `pkg/ai.ORCASolver` only projected `ORCAAgent3D` onto the horizontal XZ plane (`SolveXZ` / `StepXZ`), so aerial and underwater crowds could not compute vertical (`Y`) avoidance velocities to pass above or below neighbors and 3D obstacles.

## Decision

### Sparse Voxel Octree navigation (`pathfind3d.NavVolume` + `navbake3d` builders)

- `pkg/pathfind3d/navvolume.go` implements `NavVolume` as a flat-arena Sparse Voxel Octree (`nodes []navVolNode`) with recycled 8-child node blocks (`freeBlocks []int32`) and hard memory/depth guards (`MaxNavVolumeDepth = 10`, `DefaultNavVolumeMaxNodes = 1 << 18`, returning `ErrNavVolumeNodeLimit` when exceeded).
- Open regions collapse into coarse free leaves while obstacle boundaries subdivide down to `VoxelSize`, inflated by `AgentRadius` (L-infinity axis-aligned clearance) via AABB expansion, 13-axis float64 SAT triangle-box intersection (skipping degenerate zero-area triangles), occupancy predicates (`BuildNavVolume`), or 3-state classifiers (`BuildNavVolumeClassified` with `NavVolumeCellState`) for coarse solid early-out. Padding octants outside non-cubic `Bounds` are marked blocked so agents cannot escape `Bounds`.
- `pkg/pathfind3d` stays free of `pkg/physics3d` and `pkg/gltf` imports to preserve the lean dependency boundary enforced by `internal/repocheck`; `pkg/pathfind3d/navbake3d/navvolume.go` exposes `BakeNavVolume` (from `Geometry`) and `BakeNavVolumeFromPhysicsWorld` (using `physics3d.Shape.Bounds()`, strict-depth `physics3d.TestShapes`, recursive `ShapeCompound` child trigger/layer filtering, and O(1) coarse containment early-out across all 8 `physics3d` primitive shape kinds plus trimeshes, heightfields, and bounded voxel colliders).
- Incremental dirty-region updates (`UpdateRegion`, `UpdateRegionBoxes`, `UpdateRegionTriangles`, `SetBlockedBox`) visit only subtrees intersecting the dirty box, free replaced child subtrees before reallocating, snap obstacle pruning outward to voxel boundaries so boundary-straddling obstacles are preserved, skip zero-volume face-touching boxes without bumping `Revision()`, recycle freed 8-child blocks, collapse uniform subtrees on both success and `ErrNavVolumeNodeLimit` unwind, and bump `Revision()`.
- `Raycast` clips the segment to `Bounds` and re-parameterizes onto the clipped interval before zero-allocation top-down parametric slab traversal in sorted front-to-back child order (preventing tunneling on long rays targeting far outside `Bounds`), skips octree padding nodes outside `Bounds` so `Bounds.Max` face rays match `IsFree`, and rejects interior edge/corner pinches (`0 < tMin < 1`) between diagonally touching blocked voxels.
- `NearestFreePoint` nudges clamped coordinates inward using `math.Nextafter32` (falling back to `leafCenter`) so `IsFree(pt)` holds even at large float32 coordinates (`>= 2048 * VoxelSize`).
- `FindPath`, `FindPathWithOptions`, and `NewNavVolumeSearch` (implementing `pathfind.IncrementalSearch` for `pathfind.PathQueue`) run deterministic Lazy Theta* over face-adjacent octree leaves (re-parenting to best closed neighbor when `Raycast` fails and re-queueing `goalLeaf` if re-parenting worsens its `f`-score) followed by raycast-verified 3D string-pulling, and materialize the final `Result()` on terminal transitions so subsequent `NavVolume` mutations never read stale node IDs. Because `stateIdx` is lookup-only (never iterated) and neighbor/heap ties break deterministically by face order and node index, stepped `NavVolumeSearch` matches one-shot `FindPathWithOptions` bit-for-bit.

### Full volumetric 3D spherical ORCA (`pkg/ai/orca3d.go`)

- Extends `ai.ORCASolver` without altering existing 2D (`Solve`/`Step`) or 2.5D XZ (`SolveXZ`/`StepXZ`, see [ai-orca-avoidance](./2026-11-25-ai-orca-avoidance.md)) APIs by adding `Solve3D`, `SolveAgent3D`, `Step3D`, `Prepare3D`, and `SolveIndex3D`, along with `ORCAObstacle3DVolume` (`NewORCASphereObstacle`, `NewORCACapsuleObstacle`, `NewORCAAABBObstacle`).
- Implements the exact RVO2-3D 4-level half-space linear program (`linearProgram1D` on line intersection, `linearProgram2D` on plane intersection, `linearProgram3D` over 3D half-spaces inside the speed sphere, and `linearProgram4D` minimum-penetration fallback preserving static obstacle planes as hard constraints).
- Constructs 3D spherical velocity obstacle tangent planes (cutoff sphere + 3D cone surface via orthonormal meridian basis), cylindrical cross-section VOs along capsule shafts with spherical endcaps, and separating rounded-box hyperplanes for AABBs (plus nearest-face escape when starting inside an AABB).
- Breaks head-on 3D symmetry reciprocally via `antisymmetricRight3D(pHat)` (`pHat × (0,1,0)`, switching to `pHat × (0,0,1)` when `|pHat.y| >= 0.99`) so facing pairs along any axis—including pure vertical Y—receive exact opposite world deflections.
- Reuses 3D spatial hash buckets, candidate heaps, plane buffers, and obstacle buffers on `ORCASolver` for deterministic, input-order-independent results and `0 allocs/op` steady-state stepping.

## Alternatives considered

1. **Importing `pkg/physics3d` directly into `pkg/pathfind3d` for a single `BuildNavVolumeFromPhysicsWorld` function**: rejected because `pkg/pathfind3d` intentionally avoids depending on `pkg/physics3d` (and `navbake3d` already bridges `physics3d`, `scene3d`, `gltf`, and `pathfind3d`). Placing the physics and `Geometry` volume bakers in `pkg/pathfind3d/navbake3d` matches `Bake` / `BakeTile` and keeps `pkg/pathfind3d` lightweight.
2. **Dense 3D voxel grid instead of a Sparse Voxel Octree**: rejected because even a modest 128×128×128 world allocates over 2 million cells and forces A* to expand thousands of open-air voxels, whereas an SVO collapses open regions into large leaves and bounds memory explicitly via `MaxNodes`.
3. **Modifying `SolveXZ` / `StepXZ` to switch dynamically to 3D via a config flag**: rejected because grounded navmesh callers (`pathfind3d.NavCrowd`) rely on `SolveXZ` guaranteeing `Vel.Y == 0` and preserving `Pos.Y`, and `ORCAObstacle3D` only represents 2D vertical wall segments. Dedicated `Solve3D` / `Step3D` / `ORCAObstacle3DVolume` methods keep 2.5D and volumetric 3D contracts explicit and backwards-compatible.

## Consequences

- **Benefits**:
  - Enables collision-free 3D flying, underwater, and zero-G pathfinding through multi-floor shafts, overhangs, and narrow gaps with smooth raycast-verified paths, localized dynamic updates, and shared `PathQueue` scheduling.
  - Resolves full 3D multi-agent collisions (including vertical crossing, head-on Y approaches, and 3D sphere/capsule/AABB static obstacles) with `0 allocs/op` steady-state execution and bit-identical permutation determinism.
- **Costs**:
  - `ORCASolver` carries four additional reusable 3D scratch slice headers (zero backing memory allocated unless 3D volumetric methods are called).
  - `NavVolumeSearch` invalidates cleanly to `SearchFailed` if the underlying `NavVolume` mutates (`Revision()` changes) while an incremental search is in flight, requiring callers to re-submit after dynamic obstacle edits.

## Verification

- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./pkg/pathfind3d/... ./pkg/ai/... -- -race` verifies sparse SVO compression, multi-floor shafts/overhangs, narrow-gap `AgentRadius` clearance, triangle/predicate/physics3d bakers, diagonal-pinch raycast rejection, zero-alloc `Raycast`, `NearestFreePoint`, incremental updates with node recycling, `PathQueue` incremental parity, OOM `MaxNodes` guard, head-on 3D ORCA on all axes, vertical over/under avoidance, 24-agent 3D sphere swap, static sphere/capsule/AABB obstacles, LP4 fallback, permutation determinism, and `0 allocs/op` steady-state 3D ORCA.
- Verified with `go tool nsgo check`, `staticcheck`, `gameschema -check`, `changelog check`, `internal/repocheck`, and all three note verification scripts.
