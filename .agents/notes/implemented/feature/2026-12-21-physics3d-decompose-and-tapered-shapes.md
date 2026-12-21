# Agent Note: Physics 3D Concave Mesh Convex Decomposition and Tapered Primitives

Status: implemented

## Problem

Dynamic 3D collision authoring in `pkg/physics3d`, `pkg/physics3d/physics3dgltf`, and `pkg/sceneformat` had two shape gaps (#4375):

1. `pkg/physics3d/convex.go` only built a single convex hull (`NewConvexHull`/`ConvexHullFromMesh`). Dynamic and kinematic concave props (archways, L-brackets, bowls, furniture, vehicles) collapsed into a single convex hull that sealed cavities and openings.
2. `ShapeKind` lacked analytic `TaperedCapsule` (distinct `RadiusA`/`RadiusB`) and `TaperedCylinder` (covering exact `Cone` when one radius is 0), forcing tapered limbs, funnels, projectiles, and cones to approximate curved surfaces with multi-vertex hulls.
3. `shapecast.go` (`ShapeCastShape`, `World.ShapeCast`, `TriMeshCollider.ShapeCast`, `HeightfieldCollider.ShapeCast`) only validated and swept boxes, spheres, capsules, and compounds, leaving convex hulls, cylinders, and the new tapered primitives unsupported.

This builds on [convex hull and cylinder shapes](2026-11-25-physics3d-convex-hull-and-cylinder-shapes.md) and [compound shapes](2026-11-25-physics3d-compound-shapes.md) under the pure-Go, cross-architecture FMA-free determinism contract.

## Decision

### Deterministic volumetric convex decomposition (`pkg/physics3d/decompose.go`)

- `DecomposeMesh(positions []math3d.Vec3, indices []uint32, opts DecomposeOptions) ([]ConvexHull, error)` implements pure-Go V-HACD with configurable `MaxHulls` (default 16, max 64), `MaxVerticesPerHull` (default `DefaultHullVertices`, max `MaxHullVertices`), `Resolution` (default 24, range 4..64), `Concavity` (default 0.01), and `MinVolumeRatio` (default 0.001).
- Input triangles are voxelized with an exact 13-axis triangle-AABB SAT test (`triOverlapsBox`) whose voxel half-extents carry a `1e-9 * max(vs, 1)` tolerance so triangles lying exactly on grid planes are never dropped by 1-ULP rounding, followed by 6-connected exterior flood-fill from a 1-voxel padded border so closed solid walls retain interior volume while cavities (bowl interiors, archway openings) remain open.
- Convex inputs (`relConcavity <= opts.Concavity`) and `MaxHulls == 1` return the exact mesh `ConvexHull` directly without voxel quantization.
- Non-convex inputs iteratively split disconnected 6-connected voxel components and recursively partition the highest-concavity part along the best axis-aligned plane minimizing `(cLeft + cRight) / totalSolidVol + 0.05 * balance`, without stopping on zero immediate concavity drop (which is required so closed rings and hollow bowls take their first symmetry cut before subsequent cuts open the cavity).
- When a part has more disconnected components than the remaining hull budget, the largest components become parts and every further component above the `MinVolumeRatio` sliver threshold joins the kept part whose integer voxel-bounds center is nearest. `MaxHulls` therefore widens a hull rather than dropping solid pieces, which would otherwise get no collision at all (a fence or shelf of props with more pieces than `MaxHulls`, or a comb whose teeth separate after a cut).
- A post-split merge pass recombines co-convex neighbor parts (such as split archway lintels) when the merged concavity stays within `opts.Concavity` and added concavity stays within `0.5 * opts.Concavity`.
- Final hulls are built by clipping the original mesh triangles against each part's assigned voxels (`clipTriangleToAABB`) plus strictly interior voxels on internal cut planes, keeping output hulls flush with original mesh surfaces without voxel staircasing bloat (falling back to clamped voxel corners only when clipped triangles in an open thin-shell part are coplanar).
- `CompoundFromMesh` wraps the recentered hulls into a `ShapeCompound` with each child's `Offset` set to its hull centroid and local `Hull.Center` zeroed. `physics3dgltf.BodyShapeOptions` adds opt-in `DecomposeConcave` and `DecomposeOptions`.

### Analytic `TaperedCapsule` and `TaperedCylinder` (`pkg/physics3d/tapered.go`, `gjk.go`, `shapecast.go`)

- `ShapeTaperedCapsule` and `ShapeTaperedCylinder` append to `ShapeKind` after `ShapeCompound` so existing enum values and serialized snapshots remain backward-compatible. `Shape` stores `TaperedCapsule` and `TaperedCylinder` with `omitzero` JSON tags, and `hashShape3D` hashes both kinds deterministically.
- `TaperedCapsule` (`A`, `B`, `RadiusA`, `RadiusB`) represents `conv(Sphere(A, RadiusA), Sphere(B, RadiusB))`. When `|RadiusA - RadiusB| >= |B - A|` or `|B - A| <= 1e-12`, `analyzeTaperedCapsule` reduces the shape cleanly to the enclosing sphere; equal radii map to `cvxSegment`; distinct non-swallowed radii use a 3D teardrop core with `margin = min(RadiusA, RadiusB)` so GJK resolves shallow contacts without EPA.
- `TaperedCylinder` (`A`, `B`, `RadiusA`, `RadiusB`) represents a circular frustum with flat caps and covers exact right circular cones (`VerticalCone`, or either radius equal to 0). Its `feature` function emits a 16-sided disc polygon for positive-radius caps, a single apex point for zero-radius cone tips, and a 2-point lateral generator segment when resting on its slanted side.
- Volume, centroid, and 3x3 inertia tensors are computed analytically in FMA-free float64 via exact polynomial solids-of-revolution integrals (`sphereZoneMoments` and `frustumMoments`), feeding `compound.go`, `world.go`, and `area.go` (buoyancy volume and exact point containment).
- Exact raycasts (`RaycastTaperedCapsule`, `RaycastTaperedCylinder`) test caps, spheres, and conical walls while rejecting the phantom second nappe and handling axial apex rays directly.
- `shapecast.go` extends `shapeValid`, `sweepPrimitiveVsPrimitive3D`, and `sweepShapeVsTriangleDisjoint3D` with GJK conservative advancement plus bisection (`sweepCvxVsCvx3D`) for `ShapeConvexHull`, `ShapeCylinder`, `ShapeTaperedCapsule`, and `ShapeTaperedCylinder`.

### Scene format schema (`pkg/sceneformat/physics.go`, `pkg/sceneformat/physics_3d_shapes.go`)

- `collider3d`, `collider3d.shapes`, and `trigger3d` add `"taperedCapsule"`, `"taperedCylinder"`, and `"cone"` to their shape enums, add `topRadius` (matching existing CSG `radius`/`topRadius` naming), and add `decompose`, `maxHulls`, `concavity`, and `resolution` for automatic convex decomposition in `buildConvexHull3D` and `buildConvexNodeHull3D`.
- Both builders go through `cachedCompoundFromMesh`, which memoizes `CompoundFromMesh` by a SHA-256 of the scaled mesh and options (64 entries, oldest evicted first) and hands out cloned compounds. The editor rebuilds every collider shape for its physics overlay each frame through `ExtractPhysicsDebug3DAtWithResolver`, and decomposition takes about 0.3 s at resolution 24 and about 9 s at 64.

### Consumers (`pkg/editor`, `pkg/online/netplay/lagcomp`)

- The editor's `drawPhysicsShape3D` outlines tapered shapes and every compound child, `ColliderHandles3D` adds height handles plus `radius` and `topRadius` rings (height first, so it wins the pick when a zero top radius puts its ring on the apex), and `FitCollider3DToBounds` fits cones and keeps a frustum's radius ratio.
- `lagcomp` interpolates both tapered kinds endpoint by endpoint like capsules and cylinders, and `isValidQuery3D` accepts them as query shapes and compound query children.

## Alternatives considered

### Building final decomposed hulls directly from raw voxel corners

Using voxel corners directly skips the final triangle-clipping pass and simplifies `decompose.go`. However, any mesh wall not aligned to a voxel boundary extends up to one full voxel width into cavities and outside the mesh, requiring higher resolutions (32–48) to keep narrow doorways and bowls clear. Clipping original triangles to assigned voxels runs once over the input triangles after splitting finishes and keeps walls flush with the mesh at resolution 24.

### Representing `Cone` as a separate `ShapeKind`

A dedicated `ShapeCone` kind would avoid zero-radius checks in `TaperedCylinder`, but cones and frustums share identical support, bounds, frustum-moment inertia, raycast, and feature logic. Representing cones as `TaperedCylinder` with one radius equal to `0` (plus the `VerticalCone` constructor and `"cone"` YAML alias) halves the narrowphase and snapshot switch surface while keeping exact cone geometry.

### Supporting tapered shapes only through convex hull tessellation

Approximating tapered capsules and cones with 16–32 vertex `ConvexHull` shapes would avoid adding two `ShapeKind` variants. However, rolling tapered capsules and cones would bump across polygonal facets, raycasts and buoyancy volumes would suffer facet sag, and each instance would allocate a `hullGeom`. Analytic support functions and closed-form raycasts/moments give exact curved contacts with zero heap allocation.

## Consequences

- **Benefits**: Concave dynamic meshes (L-brackets, archways, hollow bowls) automatically decompose into bounded convex hulls whose cavities admit smaller bodies while preserving deterministic mass/inertia and save/restore checksums; tapered capsules, frustums, and exact cones provide analytic contacts, raycasts, shapecasts, buoyancy, and YAML authoring; and `ShapeCast` now supports all convex primitives including hulls and cylinders.
- **Costs**: `DecomposeMesh` allocates a transient voxel grid (`(Resolution+2)^3` bytes, ~18 KB at default resolution 24, ~287 KB at max resolution 64) during hull construction, and `Shape` grows by the inline `TaperedCapsule` and `TaperedCylinder` value fields (64 bytes total).
