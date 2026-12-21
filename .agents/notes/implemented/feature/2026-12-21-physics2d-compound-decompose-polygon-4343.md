# Agent Note: 2D Compound Shapes and Concave Polygon Decomposition

Status: implemented

## Problem

`pkg/physics` previously allowed only one primitive shape per `Body` or `RigidBody` (`Box`, `Circle`, convex `Polygon` with at most 8 vertices, `Capsule`, `Segment`, or `Chain`) (#4343). Multi-part 2D bodies — such as an L-shaped or U-shaped dynamic object with a real concave cavity, a chassis with attached sensor hitboxes, or a character carrying sub-fixtures with distinct friction, restitution, or collision layers — could not be represented without stitching multiple rigid bodies together via `WeldJoint` or falling back to a convex hull that seals off concave pockets.

## Decision

### Shape representation (`compound.go`, `shape.go`, `shape_convex.go`)

- `ShapeKind` adds `ShapeCompound`, and `Shape` carries `Compound *Compound` (mirroring `Chain *Chain`) so `Shape` remains comparable with `==` across `RigidBody` pose synchronization (`b.Shape == b.synced`) and snapshot code.
- `Compound` stores `Children []CompoundChild`. Each `CompoundChild` carries a local `Shape`, `OffsetX`/`OffsetY` (`float32`), `Angle` (`float32`), optional `Mass` or `Density`, explicit material overrides (`Friction`/`HasFriction`, `Restitution`/`HasRestitution`, matching `TileSurface` so `0` can override non-zero body defaults), `Sensor bool`, and `Layer`/`Mask` (zero inherits the parent body's layer/mask).
- `CompoundShape(children...)` flattens nested `ShapeCompound` children up to `MaxCompoundDepth` (8) and `MaxCompoundChildren` (256), distributes an explicit `Mass` on a nested compound child proportionally by solid child area (`c.Mass / subArea`), rejects empty or non-finite inputs, and deep-copies nested slices (`Chain.Points`) so callers cannot mutate a stored compound through aliased slices.
- `ComputeCompoundMassProperties(children, defaultDensity)` flattens solid children while strictly excluding `Sensor: true` children, resolves each child's mass (explicit `Mass`, else `Density * area`, else `defaultDensity * area`; using thin-rod rotational inertia `L^2/12` for explicit-mass `ShapeSegment` and length-weighted parallel-axis sums for `ShapeChain`), computes the combined center of mass, and sums rotational inertia about that center of mass using the parallel-axis theorem (`I = sum(I_i + m_i * |c_i - C|^2)`). `ensureLocal`, `prepareMass`, `Shape.Centroid`, and `Shape.MomentOfInertia` all share `compoundResolvedMassProps` so partially weighted compounds always keep matching mass, center of mass, and inertia.

### Solver, warm-start, CCD, queries, and kinematic `World` (`rigid*.go`, `world.go`, `shapecast.go`, `slide.go`, `area.go`, `xpbd.go`, `debugdraw.go`)

- `RigidBody` keeps a compound's local shape in `b.local` centered on its solid center of mass and writes the world-transformed `Shape` back after each step, matching `Polygon` and `Capsule`.
- Broadphase computes the union AABB across all children and aggregates per-child layers and masks (`bodiesMayCollide`) so any potentially colliding child pair passes broadphase even when a child overrides the body's own `Layer`/`Mask`. Bodies with at least one `Sensor: true` child enter the sensor-pair path alongside pure `RigidBody.Sensor` bodies.
- Narrowphase tests every eligible child pair (`childA × childB`) with per-child layer/mask filtering, per-child friction/restitution resolution, and sensor exclusion; `updateSensorEvents` emits `SensorEvent`s for sensor children against solid fixtures on other bodies without generating solid contacts.
- `rigidPairKey` extends to `(a, b, sub, childA, childB, feature)` so multi-fixture contacts between the same two bodies keep independent warm-start impulses across substeps and steps, matching the child-index warm-start pattern in [physics3d compound shapes](./2026-11-25-physics3d-compound-shapes.md) and preserving deterministic parallel island solving ([persistent broadphase and parallel islands](./2026-12-01-physics-persistent-broadphase-and-parallel-islands.md)).
- `rigid_ccd.go` sweeps each solid child independently with per-child supports, per-child `startBottom` for `TileOneWay`, and per-child layers while skipping `Sensor: true` children; `rigid_tiles.go` keeps distinct `childA` indices separate during coplanar tile manifold merging; `wakePostStep` also checks sleeping dynamic compounds held in `activeTree`/`sensorList` because of a sensor child.
- `World` and `RigidWorld` queries (`QueryPoint`, `QueryOverlap`, `Raycast`, `RaycastFirst`, `ShapeCast*`), `World.MoveAndSlide*`, `World.StepTriggers`, `Area` overrides, and `SoftWorld` XPBD particle collisions evaluate compound shapes per child, honoring per-child `Layer`/`Mask` (and `Friction`/`Restitution` in XPBD) while skipping `Sensor: true` children and keeping non-compound `MoveAndSlide` hot paths allocation-free. `ShapeCast*` also sweeps `Polygon` and `Capsule` shapes and hits polygon, capsule, segment and chain bodies through the hull sweep `MoveAndSlide` uses (box and circle pairs keep their analytic sweeps), where it used to report no hit for them. `DrawShape` draws every child in index order.

### Concave polygon convex decomposition (`decompose.go`)

- `DecomposePolygon(points []core.Point, radius float32) ([]Polygon, bool)` validates finiteness and non-negative radius, removes consecutive duplicate and interior collinear vertices, rejects fewer than 3 vertices, zero area, foldbacks, and any non-adjacent vertex or edge self-intersection, normalizes winding (accepting both CW and CCW simple polygons), triangulates via deterministic quality-scored ear-clipping, and runs Hertel-Mehlhorn diagonal removal capped at `MaxPolygonVertices` (8) vertices per convex piece. Every emitted piece is verified for strict convexity and positive area after float32 quantization.
- `ConcavePolygonShape(points, radius)` returns a single `ShapePolygon` when the cleaned simple polygon is already convex with at most 8 vertices, or a `ShapeCompound` of the decomposed `Polygon` pieces otherwise.

### Snapshots and cross-architecture determinism (`snapshot.go`)

- `SnapshotVersion` bumps from `6` to `7` (`Restore` remains backward-compatible with versions 1 through 6). `RigidContactSnapshot` persists `ChildA` and `ChildB`, and `cloneShape` deep-copies `Compound` shapes.
- Both `World.Restore` and `RigidWorld.Restore` validate all compound shapes (rejecting nested `ShapeCompound`, out-of-range `ChildA`/`ChildB`, and non-finite fields even on empty child shapes) and body fields before mutating world state, rejecting invalid snapshots atomically.
- `RigidWorld.Checksum()` hashes `childA`/`childB` only when non-zero, keeping all existing non-compound golden trajectories and checksums bit-identical.
- All arithmetic in `compound.go`, `decompose.go`, and touched solver paths wraps multiply-adds in explicit `float64(...)`/`float32(...)` conversions and uses `internal/detmath`, satisfying `TestNoFusedMultiplyAddOnArm64`.

## Alternatives considered

### Putting `Children []CompoundChild` directly on `Shape`

Embedding a slice directly on `Shape` (as in `pkg/physics3d`) avoids one pointer indirection on compound shapes. Rejected because `pkg/physics.Shape` is explicitly documented and used as a Go comparable value type (`==`) for pose-sync change detection (`b.Shape == b.synced`) and test assertions; adding a slice field would break comparability across `pkg/physics` and caller code. Using `Compound *Compound` matches `Chain *Chain` and preserves `==` comparability.

### Packing `childA`/`childB` into `rigidPairKey.sub`

Encoding child indices into the existing `sub int` field (used for chain segment indices and tile `(row, col)` coordinates) would keep `rigidPairKey` two words smaller. Rejected because a compound child can itself be a `Chain` or collide against a `TileGrid`, where `sub` is already occupied by the segment index or encoded tile coordinate; dedicated `childA` and `childB` fields keep every key dimension orthogonal and prevent collisions in the warm-start cache.

### Convex-hull fallback or Bayazit decomposition instead of ear-clipping + Hertel-Mehlhorn

Using `NewPolygon`'s convex hull for concave shapes cannot preserve concave cavities (such as U-cups or L-brackets), failing the core requirement. Bayazit's reflex-splitting algorithm adds Steiner points and complex visibility-edge special cases that are sensitive to floating-point degeneracies. Deterministic ear-clipping followed by Hertel-Mehlhorn diagonal merging guarantees termination on every simple polygon without introducing Steiner points, merges triangles cleanly into convex pieces up to `MaxPolygonVertices = 8`, and stays compact and FMA-free in pure Go.

## Consequences

- **Benefits**: 2D rigid bodies, kinematic `World` bodies, queries, raycasts, shape casts, CCD, and `MoveAndSlide` now support arbitrary multi-fixture and concave dynamic/static shapes with exact parallel-axis mass properties, per-fixture materials/layers/sensors, deterministic rollback snapshots, and identical results across `Workers=1` and `Workers>1` as well as amd64 and arm64.
- **Costs**: `Shape` grows by one pointer (`*Compound`), `rigidPairKey` and `rigidManifold` gain child index and per-child material fields, and `SnapshotVersion` increments to `7`. Non-compound bodies take fast paths in broadphase, narrowphase, `MoveAndSlide`, and `Checksum`, keeping single-shape overhead negligible.
- **Limitation**: `Shape` value equality (`==`) compares `Compound` by pointer identity (just like `Chain *Chain`), so two separately constructed identical compounds are distinct pointers until compared structurally or serialized. Scene-file (`pkg/sceneformat`) authoring for compound colliders is left to its own change so `pkg/physics` remains decoupled from scene schema edits.
