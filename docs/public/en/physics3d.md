---
title: physics3d
description: Shapes, raycasts, rigid bodies, joints, ragdolls and a character controller in 3D.
group: 3D & Real-Time
order: 103
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/physics3d"
```

Compact, deterministic 3D collision detection, raycasting, rigid-body dynamics, and a kinematic character controller written in pure Go.

`World.Substeps` defaults to 4 and advances gravity, contacts, joints, and positions in smaller deterministic steps, each running `SolverIterations` solver passes. Set it to a positive value to choose another count. Breakable joints are checked once after the last substep against the largest per-substep reaction, so `ReactionForce` and `ReactionTorque` stay in Newtons and N*m. `World.EnablePositionCleanup` (off by default) adds four non-linear joint position passes after the last substep. Both settings are stored in `WorldSnapshot` version 5; older snapshots restore with the default substep count and cleanup off. The deterministic long-chain checks cover 20- and 40-link hanging and swinging chains plus a 100:1 end-mass chain, and measure peak stretch throughout the run so transient drift cannot hide behind a stable final pose.

## Architectural Decision (#180)

`physics3d` uses **option (a)**: a self-contained, zero-cgo Go implementation built only on the Go standard library.

Why pure Go instead of wrapping a C/C++ physics engine (such as Jolt, Bullet, or PhysX):

- **Every NSGo target compiles out of the box**: macOS, Windows, Linux, iOS, Android, and WebAssembly build with a plain `go build` / `go tool nsgo check` — no C/C++ toolchains, per-platform static libraries, or Emscripten/Wasm glue.
- **No FFI overhead**: Queries, raycasts, rigid-body steps, and character moves operate directly on Go values with zero cgo boundary crossings.
- **Bit-for-bit determinism**: Stepping a `World` with fixed durations from `gameloop.Loop` runs broadphase, narrowphase, impulse solving, and positional correction in a fixed body and contact order with no map-order iteration or wall-clock input.

The scope is intentionally focused: boxes (axis-aligned or oriented), spheres, capsules, convex hulls, cylinders, tapered capsules, tapered cylinders and cones, and compound shapes assembled from child colliders, static triangle meshes (`TriMeshCollider`, added with `World.AddTriMesh`), heightfields (`HeightfieldCollider`, added with `World.AddHeightfield`), and voxel grids (`VoxelCollider`, added with `World.AddVoxelCollider`) that collide with bodies and the character controller, exact overlap, raycast, and voxel sweep queries, rigid bodies with linear and angular dynamics, joints, ragdolls, and a capsule character controller. Single-primitive bodies use a scalar (isotropic) inertia, while compound bodies compute a combined `CenterOfMass` and 3×3 symmetric `InvInertiaTensor` (`SymMat3`) from their solid children via the parallel-axis theorem. Contacts between boxes, spheres and capsules use one representative point per collider pair; a pair that involves a convex hull or a cylinder gets up to four points spread over the touching area.

## Coordinate Convention

`physics3d` uses a right-handed, Y-up coordinate system (`+X` right, `+Y` up, `+Z` toward the viewer). `NewWorld()` sets default gravity to `(0, -9.81, 0)`.

## Shapes, Overlaps, and Raycasts

Eight primitives and a compound assembly are wrapped by the tagged `Shape` value (`BoxShape`, `SphereShape`, `CapsuleShape`, `ConvexHullShape`, `CylinderShape`, `TaperedCapsuleShape`, `TaperedCylinderShape`, `TriMeshShape`, `CompoundShape`):

- `Box` — box defined by `Center` and `HalfExtents` (or constructed via `BoxFromMinMax(min, max)`). It is axis-aligned unless the wrapping `Shape` sets `Rot`, which orients it about its `Center`. `Shape.Transformed(pos, rot)` and `Body.WorldShape()` keep a rotated body's box oriented, so overlap tests, raycasts and debug drawing see its real corners; `Shape.Bounds()` returns the enclosing AABB for broad-phase use.
- `Sphere` — `Center` and `Radius`.
- `Capsule` — line segment from `A` to `B` swept by `Radius` (or `VerticalCapsule(center, radius, height)`).
- `ConvexHull` — a convex polyhedron for props such as rocks, debris, furniture, wedges and low-poly vehicle hulls, built once by `NewConvexHull(points, maxVertices)` and then shared, read-only, by every shape and body that uses it. Its vertices are relative to `Center`, and the wrapping `Shape`'s `Rot` turns it about `Center` as it does a box.
- `Cylinder` — a solid cylinder with flat caps whose axis runs from `A` to `B`, of the given `Radius` (or `VerticalCylinder(center, radius, height)`), for barrels, wheels and pillars. A cylinder whose `A` and `B` coincide or whose `Radius` is not positive has no volume, and collisions, raycasts and areas ignore it.
- `TaperedCapsule` — the convex hull of a sphere of `RadiusA` at `A` and a sphere of `RadiusB` at `B` (or `VerticalTaperedCapsule(center, radiusA, radiusB, height)`), for limbs and tapered projectiles.
- `TaperedCylinder` — a frustum with flat caps of `RadiusA` at `A` and `RadiusB` at `B` (or `VerticalTaperedCylinder(center, radiusA, radiusB, height)`); a zero radius gives an exact cone (`VerticalCone(center, radius, height)`).
- `TriMesh` — a BVH-accelerated concave triangle mesh for kinematic and dynamic bodies, built once by `NewTriMesh(vertices, indices)` or `TriMeshFromMesh(positions, indices)` and wrapped in `TriMeshShape`. Kinematic triangle-mesh bodies are cheap (their BVH is queried against convex bodies in O(log N + k) per pair, imparting accurate linear and angular surface velocity). Dynamic concave triangle-mesh bodies use a GImpact-style approach: their world-space BVH refits in O(N) whenever the body moves or rotates, overlapping pairs emit deterministic per-triangle contacts (including triangle-vs-triangle contacts via dual-BVH traversal against other moving or static meshes), and inertia is computed from signed volume (closed meshes) or area-weighted surface shells (open meshes) unless overridden via `SetInertia`/`SetInertiaTensor`. Because dynamic concave meshes refit O(N) triangles per move and generate per-triangle contacts, keep dynamic mesh triangle counts modest (tens to a few hundred triangles) or prefer convex hulls / convex decomposition for large high-poly moving meshes.
- `ShapeCompound` — multiple `CompoundChild` colliders (`Box`, `Sphere`, `Capsule`, `ConvexHull`, `Cylinder`, `TaperedCapsule`, `TaperedCylinder`, `TriMesh`, or nested `ShapeCompound`) on one rigid body, each with its own local `Offset` and `Rot`, optional `Mass` or `Density`, and optional per-child `Trigger`, `Layer`, and `Mask`.

### Convex hulls

`NewConvexHull` builds the hull with quickhull: it starts from a tetrahedron of extreme points and adds the point furthest outside the hull until none is left or the hull has `maxVertices` vertices (`DefaultHullVertices`, 64, for a limit of 0 or less, at most `MaxHullVertices`, 256, and at least 4, the fewest vertices a hull with volume has, for a limit of 1 to 3). When the limit stops it early, the hull keeps the most prominent corners and lies inside the full hull. Points inside the hull or within a small tolerance of a face are dropped, and coplanar triangles are merged into polygon faces, so a cube gives 8 vertices and 6 square faces. The result depends only on the points and their order, so the same input always gives the same hull. Points that do not span a volume (fewer than four, all on a plane or a line, or not finite) return `ErrDegenerateHull`.

`ConvexHullFromMesh(positions, indices, maxVertices)` builds a hull from a triangle mesh, using only the vertices the indices reference, so a glTF primitive's or a `render3d.Mesh`'s `Positions` and `Indices` go in as they are:

```go
doc, _ := gltf.LoadFS(assets, "rock.gltf")
prim := doc.Meshes[0].Primitives[0]
hull, err := physics3d.ConvexHullFromMesh(prim.Positions, prim.Indices, 32)
if err != nil {
	return err
}
// Move the hull's centroid to the body's origin, so the body rotates about its center of mass.
hull = hull.Recentered()
pos := hull.Center
hull.Center = physics3d.Vec3{}
rock := world.AddBody(physics3d.NewDynamicBody(physics3d.ConvexHullShape(hull), pos, 40))
```

A hull reports its `Vertices`, `Faces` (vertex indices counter-clockwise seen from outside), `FaceNormals`, `Edges`, `Volume`, `Centroid` and `InertiaTensor(mass)` for uniform density. A body's inertia comes from the hull's exact tensor (the mean of its principal moments, as the scalar inertia above), and a cylinder's from the solid-cylinder formula.

### Convex decomposition

One hull seals a concave prop's openings. `DecomposeMesh(positions, indices, opts)` splits a triangle mesh into several hulls instead (a deterministic voxel-based approximate convex decomposition), and `CompoundFromMesh` wraps them into a `ShapeCompound` for one body. `DecomposeOptions` sets `MaxHulls` (default 16, at most 64), `MaxVerticesPerHull`, `Resolution` (voxels along the longest axis, default 24, 4 to 64), `Concavity` (default 0.01) and `MinVolumeRatio` (pieces below this fraction of the solid volume, default 0.001, are dropped). A convex mesh or `MaxHulls` 1 returns the exact single hull. A mesh with more separate pieces than `MaxHulls` merges each extra piece into the hull of the nearest kept one rather than leaving it without collision. Decomposition takes from milliseconds to seconds, so build it once at load time; `sceneformat` caches results by mesh content and options.

### Compound shapes

`CompoundShape(children...)` combines several `CompoundChild` colliders onto a single rigid body so furniture, vehicles, or characters with separate hitboxes move and rotate as one body without fixed joints:

```go
leg := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.06, Y: 0.4, Z: 0.06}})
top := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.75, Y: 0.05, Z: 0.35}})
tableShape := physics3d.CompoundShape(
	physics3d.CompoundChild{Shape: top, Offset: physics3d.Vec3{Y: 0.85}, Mass: 3},
	physics3d.CompoundChild{Shape: leg, Offset: physics3d.Vec3{X: -0.69, Y: 0.4, Z: -0.29}, Mass: 1.5},
	physics3d.CompoundChild{Shape: leg, Offset: physics3d.Vec3{X: 0.69, Y: 0.4, Z: -0.29}, Mass: 1.5},
	physics3d.CompoundChild{Shape: leg, Offset: physics3d.Vec3{X: -0.69, Y: 0.4, Z: 0.29}, Mass: 1.5},
	physics3d.CompoundChild{Shape: leg, Offset: physics3d.Vec3{X: 0.69, Y: 0.4, Z: 0.29}, Mass: 1.5},
)
// Passing mass 0 derives total mass, CenterOfMass, and InvInertiaTensor from the children.
table := world.AddBody(physics3d.NewDynamicBody(tableShape, physics3d.Vec3{}, 0))
```

- **Mass, center of mass, and inertia**: `ComputeCompoundMassProperties` (called automatically by `AddBody` and `Body.RecomputeMassProperties`) computes combined `Mass`, local `CenterOfMass`, and the 3×3 symmetric `InvInertiaTensor` (`SymMat3`) from all non-trigger children via the parallel-axis theorem. Children can specify explicit `Mass` or `Density`; passing a positive `mass` to `NewDynamicBody` distributes or scales child masses to match. `Body.WorldCenterOfMass()` returns the world-space center of mass, and `Body.ApplyImpulseAtPoint(impulse, worldPoint)` applies linear and angular impulses about it.
- **Bounds and queries**: `Shape.Bounds()` encloses every child. Contacts (`ContactEvent.ChildIndexA`/`ChildIndexB`), raycasts (`RaycastHit.ChildIndex`), and overlaps (`OverlapHit.ChildIndex`) test every child and report its zero-based child index (`-1` for non-compound bodies and static colliders).
- **Per-child triggers and layers**: setting `CompoundChild.Trigger = true` turns that child into a sensor volume (such as a head hurtbox on a solid character body) that emits `OnTrigger` events without applying impulses, blocking character controllers or CCD sweeps, or contributing to mass and inertia. Optional `CompoundChild.Layer` and `Mask` override the parent `Body.Layer` and `Body.Mask` when non-zero.

Overlap tests return a `Contact` whose unit `Normal` points from `B` toward `A` (the direction to translate `A` by `Depth` to separate the shapes):

- `TestBoxBox`, `TestOrientedBoxBox` (separating axis theorem over the 15 face and edge axes), `TestSphereSphere`, `TestCapsuleCapsule`, `TestBoxSphere`, `TestBoxCapsule`, `TestSphereCapsule`, and `TestShapes(a, b)`, which handles oriented boxes.
- `TestShapes` tests every pair that involves a convex hull or a cylinder, against any other shape, with GJK for the distance and EPA for the penetration depth and normal, in float64 and a fixed iteration order, so the same shapes always give the same contact. `Point` is the center of the touching area (a face resting on a face reports the middle of the overlap, not a corner). The same test runs against each triangle of a `TriMeshCollider` and a `HeightfieldCollider`, and against voxel colliders.
- When a capsule's segment passes through a box, `TestBoxCapsule` takes the axis of least penetration over the box faces and the edges crossed with the segment, so moving the box by `Normal*Depth` clears the whole capsule. Crossing capsules, and a sphere centered on a capsule's axis, get a normal perpendicular to the axes rather than an arbitrary one.
- `world.QueryOverlap(shape)` returns all overlapping bodies in deterministic insertion order.
- `ClosestPoints(a, b)` measures how far apart two shapes are: it returns the point of `a` and the point of `b` nearest each other and their distance, which `TestShapes` does not report for separated shapes. Every pair of spheres, capsules, boxes (axis-aligned or oriented), convex hulls, cylinders, tapered capsules, and tapered cylinders is measured with GJK in float64, exact to about `1e-6` of the shapes' size and deterministic; a compound shape is measured child by child and the nearest child wins. Overlapping shapes, where `TestShapes` reports `Hit`, return `overlap` true, distance 0 and the contact `Point` as both points; shapes that only touch return distance 0 and `overlap` false. A shape with nothing to measure (an empty compound, a degenerate cylinder or hull) returns `+Inf`.
- `world.ClosestPoint(p, maxDist)` and `world.ClosestPointWith(p, ClosestPointOptions{...})` query the nearest surface point (`ClosestPointHit`) across all bodies (all 8 shape kinds), `TriMeshCollider`s, `HeightfieldCollider`s, and `VoxelCollider`s using broadphase distance branch-and-bound traversal (`TriMeshCollider.ClosestPoint`, `HeightfieldCollider.ClosestPoint`, and `VoxelCollider.ClosestPoint` are also available directly). When `p` lies inside a solid shape or solid voxel, `Inside` is `true`, `Distance` is `0`, `Point` is projected onto the nearest outer surface, and `Normal` is the outward unit normal.

Raycasts test a `Ray{Origin, Dir, MaxDist}` against standalone shapes (`RaycastBox`, `RaycastSphere`, `RaycastCapsule`, `RaycastConvexHull`, `RaycastCylinder`, `RaycastTaperedCapsule`, `RaycastTaperedCylinder`, `RaycastShape`) or cast a segment through a world (`world.Raycast(from, to)`, `world.RaycastFirst(from, to)`, `world.RaycastLayer`, `world.RaycastFirstLayer`, `world.RaycastWith`, `world.RaycastFirstWith`), returning `RaycastHit` entries sorted by ascending `T` in `[0, 1]` with world-space `Point`, `Distance`, and outward unit `Normal`. Legacy `Raycast` / `RaycastFirst` / `RaycastLayer` treat a ray starting inside a shape as a `T == 0` hit (`Normal = -Dir`) and test both sides of mesh triangles; `RaycastWith` and `RaycastFirstWith` accept `RaycastOptions` (`LayerMask`, `HitFromInside`, `BackfaceCulling`, `IgnoreTriggers`, `IgnoreBody`, `IgnoreBodyID`, `ExcludeBodies`), defaulting `HitFromInside` to `false` so rays starting inside any shape or solid voxel pass out without a `T == 0` self-hit and enabling one-sided mesh/heightfield culling with `BackfaceCulling: true`.

### Shape Casts and Motion Testing

Sweep any `Shape` (`Box`, `Sphere`, `Capsule`, `ConvexHull`, `Cylinder`, `TaperedCapsule`, `TaperedCylinder`, or `ShapeCompound`) with a `Quat` orientation from `origin` along displacement `delta` against bodies, triangle meshes (`TriMeshCollider`), heightfields (`HeightfieldCollider`), and voxel colliders (`VoxelCollider`), accelerated by the world's broadphase trees:

- `world.ShapeCast(shape, origin, rot, delta)` returns the earliest `RaycastHit` (`Body`/`TriMesh`/`Heightfield`/`Voxel`, `ChildIndex`, `T`, `Distance`, `Point`, `Normal`); `world.ShapeCastAll(...)` returns all hits sorted by ascending `T` with the same deterministic tie-breaking order as `Raycast` (`Body` < `TriMesh` < `Heightfield` < `Voxel`, then ascending ID and `ChildIndex`). Compound bodies are tested per child with per-child `Layer` and `Trigger` filtering.
- Use `world.ShapeCastLayer(shape, origin, rot, delta, mask, ignore)` and `ShapeCastAllLayer` for `LayerMask` filtering and excluding a `*Body`, or `ShapeCastWith` / `ShapeCastAllWith` (`ShapeCastOptions`) to also exclude `IgnoreBodyID`, `ExcludeBodies`, or triggers (`IgnoreTriggers`).
- Standalone helpers `ShapeCastShape(moving, delta, target)`, `TriMeshCollider.ShapeCast(shape, delta)`, and `HeightfieldCollider.ShapeCast(shape, delta)` test individual colliders directly. Sphere, box/OBB, and box-triangle pairs use exact analytic sweeps (Minkowski sums and moving SAT); capsule, convex-hull, cylinder, and tapered pairs use float64 conservative advancement (`<= 1e-4`). Initial overlaps return `T == 0`, `Distance == 0`, and the `TestShapes` separation normal.
- `world.TestMotion(shape, from, rot, delta, TestMotionOptions{...})` runs a non-mutating motion sweep (never modifying `World` or any `Body`) returning `TestMotionResult` with `SafeFraction` (backed off by at least `Margin`), `UnsafeFraction`, `Travel`, `Remainder`, optional initial-overlap depenetration (`Recovery` / `Recovered` when `opts.Recovery` is `true`), and rest contact geometry (`Body`/`TriMesh`/`Heightfield`/`Voxel`, `ChildIndex`, `Point`, `Normal`, `Depth`).

```go
// Third-person camera spring arm that pulls forward before clipping a wall.
cameraProbe := physics3d.SphereShape(physics3d.Sphere{Radius: 0.25})
camPos := pivot.Add(armDelta)
if hit, ok := world.ShapeCastLayer(cameraProbe, pivot, physics3d.QuatIdentity(), armDelta, physics3d.LayerAll, playerBody); ok {
	camPos = pivot.Add(armDelta.Scale(hit.T))
}
```

## Rigid Bodies

A `World` holds static (`Static: true` or zero mass) and dynamic `Body` values and advances them in `Step(dt)` using velocity-first symplectic Euler integration (with implicit midpoint gyroscopic Euler torque), deterministic collision detection with multi-point contact manifolds, per-point warm-started iterative impulse solving with symmetric block LCP normals and 3D Coulomb friction, non-linear Gauss-Seidel positional correction, and automatic sleeping for settled bodies.

```go
world := physics3d.NewWorld()
world.AddBody(physics3d.NewStaticBody(
	physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 1, Z: 20}}),
	physics3d.Vec3{Y: -1},
))
crate := world.AddBody(physics3d.NewDynamicBody(
	physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
	physics3d.Vec3{Y: 3},
	1.0,
))

loop := &gameloop.Loop{
	Update: func(dt time.Duration) {
		world.Step(dt)
		_ = crate.Pos
	},
}
```

### Inertia tensors, gyroscopic motion, and per-body overrides

Every dynamic `Body` computes a body-space inverse inertia tensor (`InvInertiaTensor SymMat3`) from its `Shape`, `Mass`, and `CenterOfMass`: exact diagonal principal moments for axis-aligned boxes, spheres, capsules, and cylinders, and full symmetric tensors (including the parallel-axis shift) for offset, rotated, convex-hull, and compound shapes. At each step the solver, all seven built-in `Joint3D` types, and `game/vehicle3d` rotate `InvInertiaTensor` into world space (`Body.WorldInvInertiaTensor()`), and free angular motion integrates Euler's gyroscopic torque term ($I\dot{\omega} + \omega \times (I\omega) = 0$) via an energy-conserving implicit midpoint update so asymmetric spinning bodies (such as a plank spun near its intermediate principal axis) exhibit realistic Dzhanibekov flips while symmetric cubes remain stable.

Override mass distribution per body when needed:

- `Body.SetInertia(diag Vec3)` sets diagonal body-space principal moments $(I_x, I_y, I_z)$ directly (zero axes lock rotation about that axis; `DiagSymMat3` constructs a diagonal `SymMat3`).
- `Body.SetInertiaTensor(inertia SymMat3)` sets a full symmetric body-space inertia tensor and inverts it into `InvInertiaTensor`.
- `Body.SetCenterOfMass(localCOM Vec3)` shifts the local center of mass and recomputes `InvInertiaTensor` about the new pivot unless inertia was explicitly overridden.
- `Body.RecomputeMassProperties()` clears custom inertia and center-of-mass overrides and restores the shape-derived defaults.
- `LockRotation` keeps a dynamic body from rotating, and `AllowedDOFs` locks individual world-space linear or angular axes (`LockLinearX`/`Y`/`Z`, `LockAngularX`/`Y`/`Z`, `LockLinearAll`, `LockAngularAll`, `LockAll`, `DOFsPlaneXY`, `DOFsPlaneXZ`; zero `DOFsAll` leaves all six axes unlocked and combines cleanly with `LockRotation`). Inputs that are not finite (a NaN velocity or mass) fall back to defaults in `AddBody`, and a kinematic body without mass stays kinematic.
- Continuous forces and torques: `Body.ApplyForce`, `Body.ApplyForceAtPoint`, and `Body.ApplyTorque` accumulate world-space forces and torques (`Force()`, `Torque()`, `ClearForces()`) that integrate smoothly across every substep of `World.Step`, wake sleeping dynamic bodies, honor `AllowedDOFs`, and clear automatically when `Step` returns.
- Static/kinematic conveyor surfaces: set `SurfaceVel` and `SurfaceAngularVel` on `Body` or `TriMeshCollider` to impart virtual surface velocity during rigid-body friction and XPBD soft-body surface friction without moving the static collider itself.

### Contact manifolds, warm starting, and stacking

Face-to-face collisions generate persistent multi-point contact manifolds rather than a single contact point:

- **Box-box and convex hull / cylinder faces**: Sutherland-Hodgman face clipping produces up to 4 contact points with persistent feature IDs and per-point penetration depths, reduced deterministically to maximize support area.
- **Capsule on face**: capsules resting on boxes, convex hulls, cylinder caps, or triangles clip the centerline segment against the reference face prism to produce up to 2 contact points (collapsing to 1 when standing upright on an end cap).
- **Per-point warm starting and friction**: each manifold point tracks its own accumulated normal and tangent impulses across steps (matched by feature ID first, then local-space proximity). Normal impulses for 2–4 point manifolds are solved simultaneously with a regularized float64 active-set Cholesky LCP so flat faces never incur corner-order tipping torque, followed by per-point 3D Coulomb friction and planar non-linear Gauss-Seidel positional/angular correction.

Contact impulses act at each contact point, so friction makes a sliding sphere roll, a flat box rests without rocking, and a box standing on an edge tips over onto a face.

### Contact and trigger events

`World.Step` tracks overlapping body pairs (per child for compound shapes) across steps and dispatches deterministic `ContactEnter`, `ContactStay`, and `ContactExit` transitions to `World.OnContact` (for solid contacts) and `World.OnTrigger` (for trigger bodies or trigger compound children). `World.ContactEvents()` returns the events from the most recent step — plus any `ContactExit` events emitted by `RemoveBody` — in the exact order callbacks observed them.

Solid contacts with `TriMeshCollider`, `HeightfieldCollider`, and `VoxelCollider` ground and level geometry produce the same events with `BodyB` nil: `ContactEvent.TriMesh`, `Heightfield`, or `Voxel` names the collider, `Feature` the deepest touched triangle, heightfield cell triangle, or voxel, and `Normal` points from the collider toward `BodyA`. Each body (or compound child) and collider is one contact however many triangles or voxels it touches; it keeps emitting `ContactStay` while the body sleeps on it and ends on the `Step` after the collider is removed. Events are ordered by `BodyA`, with its body pairs before its static-collider contacts.

Two optional pre-solve hooks run deterministically on the main goroutine (identical across `Workers=1` and `Workers>1`):

- `World.ShouldCollide func(a, b *Body) bool`: called in canonical ID order (`a.ID <= b.ID`) before narrowphase across contacts, triggers, sleep wakeups, and CCD sweeps; returning `false` suppresses collision and trigger overlap for that pair.
- `World.PreSolve func(*PreSolveContact)`: called once per active solid contact manifold (and CCD hit) in deterministic contact order before warm-starting and solving; callbacks may call `c.Disable()` or override `Friction`, `Restitution`, and `TangentVel` (sanitized for non-finite or out-of-range values) for the current substep.

Solid `ContactEnter` and `ContactStay` events carry `NormalImpulse` and `TangentImpulse` (N*s), the normal and friction impulse the solver applied to the pair over the whole step, summed over every manifold point and substep and including restitution and continuous-collision impacts. `BodyA` received `Normal*NormalImpulse + TangentImpulse` and `BodyB` the negation, so a body dropped from height h onto the ground reports about m*sqrt(2gh)*(1+restitution) on impact. Both are zero on `ContactExit`, on trigger events, and for resting pairs the solver skipped (both bodies static, kinematic, or sleeping, or a kinematic or sleeping body on a static collider).

Calling `World.RemoveBody` from inside `OnContact` or `OnTrigger` is supported:

- Every pair involving the removed body that is currently active (its `ContactEnter` has already been delivered) emits `ContactExit` immediately in deterministic key order before `RemoveBody` returns.
- Any remaining queued `ContactEnter`, `ContactStay`, or `ContactExit` events for the removed body in the same `Step` are suppressed, so no pair ever receives an event after its `ContactExit` or an orphan `ContactExit` without a prior `ContactEnter`.
- `World.ContactEvents()` records the immediate `ContactExit` events at the point they fired and omits suppressed events, matching callback delivery order.

### Physics materials

Attach a shared `*PhysicsMaterial` (`Friction`, `StaticFriction`, `Restitution`, `FrictionCombine`, `RestitutionCombine`, `LinearDamping`, `AngularDamping`) to `Body.Material`, or copy its values onto a body with `Body.ApplyMaterial(mat)`. When `Body.Material` is non-nil, contact resolution and velocity damping read the material's clamped surface properties directly (`Friction >= 0`, `Restitution` in `[0, 1]`, non-negative damping), so editing a shared material takes effect across every body referencing it—including across `World.Save` and `World.Restore`. Shared `*.physics.yaml` files from [`game/resource`](resources.md#physicsmaterial) apply to 3D bodies with `mat.ApplyTo3D(body)`. `Body`, `TriMeshCollider`, `HeightfieldCollider` and `VoxelCollider` carry the same `StaticFriction`, `FrictionCombine` and `RestitutionCombine`: a contact whose surfaces barely move against each other when its friction solve starts holds up to the combined static coefficient, and slides with `Friction` once it breaks loose (a `StaticFriction` below `Friction` acts as `Friction`). `CombineAverage`, `CombineMin`, `CombineMultiply` and `CombineMax` replace the default geometric-mean friction and larger-value restitution, and the larger mode of the two surfaces wins, as in PhysX and Unity. `World.IgnoreStaticCollision(body, colliderID)` and `AllowStaticCollision` turn collision between one body and one static mesh, heightfield or voxel collider off and on, such as a door and the frame mesh it is hinged to.

Static `TriMeshCollider` and `HeightfieldCollider` instances also support per-triangle and per-cell materials via `Materials []*PhysicsMaterial` paired with `TriangleMaterials []uint16` (indexed by `Triangles` index) or `CellMaterials []uint16` (row-major `cz*(Cols-1) + cx`). Contact manifolds, CCD impacts, and XPBD soft-body surface contacts use each struck triangle or cell's clamped `Friction` and `Restitution`, falling back to the collider's scalar `Friction` and `Restitution` whenever `Materials` is empty or an index is missing, `nil`, or out of range. `RaycastHit`, `ClosestPointHit`, `TestMotionResult`, and `OverlapHit` expose `MaterialIndex` (`-1` when no per-triangle or per-cell material applies, or the caller-defined index when `TriangleMaterials`/`CellMaterials` is populated without `Materials`). `NewTriMeshColliderWithMaterials` takes one `TriangleMaterials` entry per input triangle and drops the entries of the degenerate triangles it skips.

A compound child's `CompoundChild.Material` gives contacts on that part of a body its own `Friction` and `Restitution` (nil uses the body's), so one static level body can carry an ice patch beside concrete. `PhysicsMaterial.Name` labels a surface such as `"ice"` for footstep and impact lookups: `RaycastHit.Material()` returns the struck child's, body's, triangle's or cell's material, and `Body.ChildMaterial(ContactEvent.ChildIndexA)` looks one up for a contact.

### Island sleeping

Dynamic bodies sleep by island rather than one at a time. Each step builds islands from solid contacts and joints (static, kinematic, and trigger bodies never link islands), and an island falls asleep together only once every body in it allows sleep (`Body.AllowSleep`) and stays below `World.SleepLinearThreshold` (`DefaultSleepLinearThreshold`, 0.05 m/s) and `World.SleepAngularThreshold` (`DefaultSleepAngularThreshold`, 0.05 rad/s) — with residual penetration within 5 mm — for `World.TimeToSleep` (`DefaultTimeToSleep`, 0.4 s). Zero, negative, NaN, or infinite values on those `World` fields fall back to the defaults.

An awake dynamic body is never solved against a sleeping one: any new or persisting solid contact from an awake dynamic body (at any speed) wakes the entire touched island before velocity integration and solving, keeping warm-start resting impulses intact for sleeping stacks. A sleeping island also wakes when a kinematic body (moving by velocity or by setting `Pos`/`Rot` directly) or moved static body touches or is jointed to it, when a body in it is woken directly (`Wake`, `ApplyImpulse`, `ApplyAngularImpulse`, `ApplyImpulseAtPoint`, non-zero velocity or pose edits, or clearing `Body.AllowSleep`), when an active joint motor/spring drives it, when a contact ends (its support moved away), when a `VoxelCollider` block near it changes solidity or disappears under it, and on `WakeInBox` or the removal of bodies, meshes, heightfields, voxel colliders, or joints.

- Set `World.DisableSleep = true` to keep every body awake (waking any already-sleeping bodies on the next `Step`).
- Set `Body.AllowSleep = false` (or `Body.SetAllowSleep(false)` on a zero-initialized `Body` literal before `AddBody`) to keep a specific dynamic body and its contact/joint island awake while unrelated islands still sleep (`NewDynamicBody` and `AddBody` default `AllowSleep` to `true`).

Ordinary stacks (such as a 10-box uniform tower) settle cleanly and stand without residual drift from multi-point manifolds and per-point warm starting alone. Scoped shock propagation stays active only for vertical support columns (within about 45° of `-Gravity`) that contain a large upper-to-lower mass ratio (`> 4:1`, such as a 100 kg box on 1 kg boxes) or more than 12 stacked dynamic bodies, making one bottom-up pass that treats the lower body as immovable and keeps overlap near 1 mm. A body still sunk more than 5 mm into a neighbor does not fall asleep, and a sleeping body pushed deeper than 1 cm wakes, so sleeping never freezes an overlap in place. With zero gravity there is no "up" and the shock pass is skipped.

A shape that ends up below a heightfield's surface is pushed out upward, by the depth measured along the upward triangle normal, so it clears the surface in one correction rather than by the shallower distance to the nearest point underneath. A shape beside a cell, such as one at the foot of a step touching the plateau's edge, keeps the depth of its own contact, so it is not lifted onto the plateau.

A dynamic body whose linear and rotational motion carries any point of its core farther than half its smallest dimension in one step—or any body with `Body.Bullet = true` on every step—is swept from its start pose to its end pose (with rotation interpolated) using GJK conservative advancement against static, kinematic, and sleeping bodies, triangle meshes, heightfields, and voxel colliders, with no sample cap. Bodies with `Body.Bullet = true` are swept against awake dynamic bodies too, interpolating both bodies across the step; non-bullet dynamic bodies are not swept against each other. On impact, the body (and a moved dynamic target it struck) is placed at the earliest time of impact minus a small separation gap, its approach velocity is removed with restitution, any sleeping target island is woken, and body-body impacts emit `ContactEnter`. Static surfaces the body already rests on at the start of the step—and coplanar static pieces lying wholly behind them—do not stop the sweep, so fast bodies slide cleanly across tiled, mesh, heightfield, and voxel floors.

### Broadphase

`World` accelerates body-pair detection, raycasts (`Raycast`, `RaycastFirst`, `RaycastLayer`, `RaycastFirstLayer`, `RaycastFirstLayerFilter`, `RaycastWith`, `RaycastFirstWith`), shape casts (`ShapeCast`, `ShapeCastAll`, `ShapeCastLayer`, `ShapeCastAllLayer`, `ShapeCastWith`, `ShapeCastAllWith`), motion tests (`TestMotion`), nearest-surface queries (`ClosestPoint`, `ClosestPointWith`), overlaps (`QueryOverlap`, `OverlapLayer`), CCD sweeps, `WakeInBox`, and `CharacterController` queries with separate deterministic static and dynamic AABB trees:

- **Separate static and dynamic trees**: static non-trigger bodies, `TriMeshCollider`s, and `HeightfieldCollider`s live in the static tree (each triangle mesh and heightfield stays as a single broadphase entry, backed by its own internal BVH or grid), built top-down for tight spatial partitioning so stationary level geometry costs almost nothing until something moves near it. Dynamic, kinematic, and trigger bodies live in the dynamic tree with fattened AABBs, predictive displacement expansion, and SAH-minimizing rotations so sleeping or slowly moving bodies rarely update the tree. Unchanged resting sleeping bodies skip per-substep tree queries and narrowphase checks while carrying their solid active contact records forward bit-identically.
- **Deterministic order**: candidate pairs are sorted into body insertion order and raycast/overlap tie-breaking follows the same deterministic rules as a linear scan, so trajectories, events, and query hits remain bit-identical to a brute-force pass.
- **Parallel island solving**: setting `World.Workers` to a value greater than 1 solves independent constraint islands (connected components of awake dynamic bodies linked by contacts or joints) concurrently during both velocity and positional solver phases. Because islands operate on disjoint bodies, contact spans, and joints, results are bit-identical to `Workers <= 1`, and `Workers` is excluded from `Checksum` and snapshots.
- **Automatic sync**: `AddBody`, `RemoveBody`, `AddTriMesh`, `RemoveTriMesh`, `AddHeightfield`, `RemoveHeightfield`, `Restore`, and `Step` maintain the broadphase automatically. For deformable or animated static meshes, call `TriMeshCollider.UpdateVertices(positions)` (or mutate `Triangles` and call `TriMeshCollider.Refit()`) to refit the internal BVH bottom-up in O(N) time and zero allocations without rebuilding tree topology, update broadphase bounds in every attached `World`, and wake sleeping bodies overlapping the padded union of old and new bounds via `WakeInBox`. If you mutate a body's `Pos`, `Rot`, `Shape`, `Static`, or `IsTrigger` fields directly and run `Raycast*`, `ShapeCast*`, `TestMotion`, `ClosestPoint*`, or overlap queries before the next `Step`, call `world.SyncBroadphase()` first.

## Voxel Colliders

`VoxelCollider` (created with `NewVoxelCollider(grid)` and added with `World.AddVoxelCollider`, or adapted from `game/voxel` via `voxel.NewCollider(w)` / `w.Collider()`) collides bodies, `CharacterController`, CCD, and world raycast/overlap queries directly against any `VoxelGrid` without building a triangle mesh:

- **Direct queries**: `QueryBlocks`, `TestShape`, `CollectContacts`, `Raycast` (3D Amanatides & Woo DDA, accelerated when the grid implements `VoxelBoundsGrid`), and `Sweep` (exact Minkowski-sum swept AABB for axis-aligned boxes; sub-stepped binary-search TOI for spheres, capsules, and oriented boxes) visit solid voxels in deterministic `(y, z, x)` order.
- **Internal-seam filtering**: faces occluded by adjacent solid blocks are filtered out so crates, spheres, capsules, and characters never snag on flat voxel floor or wall seams.
- **Instant edit reflection & wakeup**: block changes take effect immediately with zero rebuild. Grids implementing `VoxelEditNotifier` automatically call `NotifyBlockChanged` / `NotifyReset` (which wake nearby sleeping bodies and stacked contacts via `World.WakeInBox`), while plain `VoxelGrid` implementations still wake bodies whose voxel support disappears on the next `World.Step`.

## glTF, GridMap, and Heightmap Colliders

Build static level geometry directly from glTF scenes, `world3d` GridMaps, and standard Go heightmap images without manually unpacking vertices or cell boxes; the glTF builders live in `game/pkg/physics3d/physics3dgltf`, so importing `pkg/physics3d` alone links no model loader:

- **glTF triangle meshes**: `physics3dgltf.NewTriMeshFromPrimitive(prim, worldMat)`, `NewTriMeshFromMesh(mesh, worldMat)`, and `NewTriMeshFromNode(doc, nodeIdx)` build BVH-accelerated `*TriMeshCollider` values from indexed or non-indexed `Triangles`, `TriangleStrip`, and `TriangleFan` primitives, applying full node world transforms and flipping winding automatically when the transform has a negative determinant.
- **glTF collider conventions (`-colonly` & `extras.collider`)**: `physics3dgltf.AddColliders(world, doc, opts)` and `BuildColliders(doc, opts)` recognize collider node name suffixes (`-col`, `-colonly`, `-boxcol`, `-boxcolonly`, `-spherecol`, `-spherecolonly`, `-capsulecol`, `-capsulecolonly`, `-convcol`, `-convcolonly`, case-insensitive and tolerating Blender `.001` duplicate numbering) as well as `node.Extras` (`{"collider": "box" | true | {"shape", "draw", "only", "trigger", "tag", "center", "halfExtents"|"size", "radius", "height", "friction", "restitution", "surface", "layer", "mask"}}`). Primitive box and capsule colliders preserve full node rotation as oriented boxes and rotated capsules; `-convcol` / `-convcolonly` build a static `ConvexHull` body (a `TriMeshCollider` when the mesh spans no volume), capped by `ColliderOptions.MaxHullVertices`. Each node is its own static body; `BuildBodyShape(doc, nodes, opts)` instead gathers nodes, placed in a body's frame, into one shape (a `ShapeCompound` when there are several) for a body that moves, turning triangle-mesh nodes into hulls with `ConcaveAsHull`; a node's `friction`, `restitution` and `surface` become its children's `CompoundChild.Material`, or its triangles' entries in `ConcaveMaterials` and `ConcaveTriangleMaterials`, with `BodyShapeOptions.Friction` and `Restitution` (nil for the body defaults 0.5 and 0) filling in what it leaves unset. Visual renderers filter out collider-only nodes with `doc.DrawableNodes()` or `node.IsDrawable()` in [`game/gltf`](3d-models-blender.md#collision-nodes--colonly-and-extrascollider). Call `Colliders.RemoveFromWorld(world)` when unloading a streamed level.
- **glTF rigid bodies (`KHR_physics_rigid_bodies`)**: `physics3dgltf.AddPhysics(world, doc, opts)` and `BuildPhysics(doc, opts)` build what a model's draft `KHR_physics_rigid_bodies` extension declares (collider geometry named by `mesh`, as the draft does since January 2026, or by `node`, as earlier exports do), with `KHR_implicit_shapes` boxes, spheres, capsules, cylinders and planes: one dynamic or kinematic body per `motion` node with its authored mass, center of mass, inertia, velocities and gravity factor, holding the colliders and triggers of its subtree; static bodies or triangle meshes for colliders and triggers under no motion; a `SixDOFJoint` per joint with its limits (soft when they have a stiffness) and drives; friction and restitution from physics materials, and a layer bit per collision system named by collision filters (`Physics.CollisionSystems`). A node with a collider name suffix or `extras.collider` keeps that collider, and a model without the extension gives exactly what `BuildColliders` gives. Each `Physics.Bodies` entry names its node, so write the body's `Pos` and `Rot` back to that node after a step; `doc.PhysicsRigidBodies()` in `game/gltf` returns the parsed extension, and `gltf.SetPhysicsRigidBodies` writes one into a `.glb` while keeping the rest of the file as it was.
- **Greedy 3D box merging & `GridMap` bodies**: `MergeBoxes(boxes, eps)` greedily merges adjacent axis-aligned boxes along X, then Z, then Y within tolerance `eps` (default `1e-4`), preserving the exact solid volume in deterministic order. On a [`world3d.GridMap`](world3d.md#modular-3d-gridmap), `grid.AddCollidersToWorld(world, opts)` extracts cell `ColliderBoxes` and merges adjacent cells into minimal static bodies (set `DisableMerge: true` to emit one body per box).
- **Heightfields from `image.Image` & live terrain editing**: `NewHeightfieldFromImage(img, HeightfieldImageOptions{...})` builds a `*HeightfieldCollider` from any 8-bit/16-bit grayscale or color `image.Image` (`HeightmapLuminance`, `HeightmapRed`, `HeightmapGreen`, `HeightmapBlue`, `HeightmapAlpha`), with configurable `CellSize` or `WorldWidth`/`WorldDepth`, `MinHeight`/`MaxHeight`, `Origin`, `FlipZ`, and optional `(Cols, Rows)` resampling (`Bilinear: true` for smooth interpolation). For an existing `world3d.Heightmap`, call `hm.Collider()`. Each cell defaults to `HeightfieldDiagonalAnti` (`(cx+1, cz) -> (cx, cz+1)`) matching `world3d.Heightmap` (set `Diagonal = HeightfieldDiagonalMain` for `(cx, cz) -> (cx+1, cz+1)`). Per-cell carved holes (`SetHole`, `IsHole`, `HasHoles`, `SetHoleMask`, `HoleMask`, `ClearHoles`) omit cells from `HeightAt`, raycasts, shape casts, closest-point queries, rigid bodies, `CharacterController`, CCD, and `SoftWorld`. After mutating `Heights` or `Holes` in place (or via `UpdateRegionData`), call `hf.UpdateRegion(c0, r0, c1, r1)` to recompute bounds, refresh broadphase proxies, and wake overlapping sleeping dynamic bodies via `World.WakeInBox` without recreating the collider.

```go
doc, err := gltf.LoadFS(assetsFS, "levels/courtyard.glb")
if err != nil {
	return err
}
levelCols, err := physics3dgltf.AddColliders(world, doc, physics3dgltf.ColliderOptions{})
if err != nil {
	return err
}
// Render only visual nodes (skips -colonly / draw:false collider nodes):
for _, nodeIdx := range doc.DrawableNodes() {
	drawGLTFNode(doc, nodeIdx)
}

hf, err := physics3d.NewHeightfieldFromImage(heightImg, physics3d.HeightfieldImageOptions{
	WorldWidth: 64,
	MinHeight:  -2,
	MaxHeight:  18,
})
if err == nil {
	world.AddHeightfield(hf)
}
_ = levelCols
```

## Gravity Scale and Area Volumes

`Body` and `CharacterController` each support a per-entity `GravityScale` (initialized to `1` by `NewDynamicBody` and `NewCharacterController`; use `SetGravityScale(0)` for weightless objects or negative values to invert gravity).

Any trigger body (`Body.IsTrigger = true`) can configure `Body.Area` (`AreaSettings`) to override gravity, linear/angular damping, and fluid buoyancy/drag for overlapping dynamic bodies during `World.Step` and for `CharacterController.Move`:

- **Gravity modes & priority**: set `GravityMode` to `AreaOverrideCombine`, `AreaOverrideReplace`, or `AreaOverrideAdd` ordered by `Priority` (higher priority first, deterministic insertion-order tie-breaking). Supports both directional `Gravity` and radial `PointGravity` toward `GravityPoint` with `GravityStrength`, `GravityFalloff` (`GravityFalloffNone`, `GravityFalloffLinear`, `GravityFalloffInverse`, `GravityFalloffInverseSquare`), and `GravityUnitDistance`.
- **Damping overrides**: `LinearDampingMode` / `LinearDamping` and `AngularDampingMode` / `AngularDamping` override body damping using the same priority and combine/replace/add rules.
- **Buoyancy and fluid drag**: set `FluidDensity` (kg/m³) to apply Archimedes buoyancy from the submerged fraction of each body's bounds so a body with density `Mass / Volume` settles at submerged fraction `(Mass / Volume) / FluidDensity`, alongside `FluidLinearDrag`, `FluidAngularDrag`, and optional `FluidVelocity` current.
- **Area shapes**: an area can be any shape. A point is inside a convex hull or a cylinder area by its exact shape, not its bounds, and a hull's or cylinder's buoyant volume is its own (`ConvexHull.Volume`, or πr²h).
- **Queries & characters**: call `world.GravityAt(point)` or `world.AreaEffectAtShape(shape, layer, mask)` to inspect the resolved field. `CharacterController.Move` automatically applies overlapping area gravity and Archimedes buoyancy (from `CharacterController.Mass` when it is positive, scaled by `CharacterController.GravityScale`), fluid drag, and linear damping, reporting `SubmergedFraction`, `InFluid`, and `FluidVelocity` on both the controller and `MoveResult`; `CharacterController.EffectiveGravity(world)` reports the active gravity vector.

```go
water := physics3d.NewStaticBody(
	physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 5, Z: 20}}),
	physics3d.Vec3{Y: -5},
)
water.IsTrigger = true
water.Area = physics3d.AreaSettings{
	FluidDensity:     1000,
	FluidLinearDrag:  5.0,
	FluidAngularDrag: 2.0,
}
world.AddBody(water)
```

## Joints and Ragdolls

`World.AddJoint` solves `DistanceJoint`, `BallJoint`, `SwingTwistJoint`, `HingeJoint`, `SliderJoint`, `FixedJoint`, `SixDOFJoint`, `GearJoint`, `RackAndPinionJoint`, `PulleyJoint`, and `PathJoint` in deterministic insertion order:

- `NewHingeJoint` takes the hinge axis in body A's local space and stores the same world axis in body B's local space from the bodies' current rotations, so bodies with different orientations hinge around one world axis. `HingeJoint.Angle` is tracked across steps, so a hinge that keeps turning reports angles past ±π and `MinAngle`/`MaxAngle` can span more than one turn. Optional spring and position drives (`DriveTargetAngle`, `DriveStiffness`, `DriveDamping`, `DriveMaxTorque`) pull a hinge smoothly toward a target angle (for self-closing doors or active joints), alongside velocity motors (`MotorTargetVel`, `MotorMaxTorque`).
- `SliderJoint` supports optional linear spring and position drives (`DriveTargetPos`, `DriveStiffness`, `DriveDamping`, `DriveMaxForce`) in addition to limits and velocity motors.
- `DistanceJoint` is slack while its distance is inside `[MinDistance, MaxDistance]`; `Stiffness` and `Damping` soften the limits, so for a spring with rest length `L` set both limits to `L`.
- `SwingTwistJoint` constrains a ball-and-socket pivot with a four-quadrant asymmetric elliptic swing cone (`SwingMin1`, `SwingMax1`, `SwingMin2`, `SwingMax2`) and an independent twist range (`MinTwist`, `MaxTwist`), readable via `SwingAngles()` and `TwistAngle()`, plus optional 3D angular velocity motors (`MotorTargetVel`, `MotorMaxTorque`) and shortest-arc target-orientation PD spring drives (`DriveTargetRot`, `DriveStiffness`, `DriveDamping`, `DriveMaxTorque`) solved before limits for active ragdolls. `BuildRagdoll` uses `SwingTwistJoint` for non-hinge limbs (shoulders, hips, spine, head) and `HingeJoint` for elbows, knees, and bones with an explicit `HingeAxis`; `SkeletonJoint` accepts optional asymmetric swing limits, `TwistLimit` / `MinTwist` / `MaxTwist` (defaulting to ±π/4 twist when `SwingLimit > 0` so limbs cannot spin freely around their own axis), per-bone active-ragdoll drive overrides (`DriveStiffness`, `DriveDamping`, `DriveMaxTorque`), and partial-simulation `Group` names.
- `Ragdoll` supports four simulation modes (`RagdollKinematic`, `RagdollDynamic`, `RagdollBlended`, and physically driven `RagdollActive` using `HingeJoint` and `SwingTwistJoint` angular PD springs plus configurable mass-scaled root PD springs that disable cleanly when leaving `RagdollActive`), per-bone and partial-body controls (`SetBoneMode`, `BoneMode`, `SetSubtreeMode`, `SetGroupMode`), bone lookup and hit impulses (`BoneIndex`, `BodyByName`, `ApplyBoneImpulse`, `ApplyBoneImpulseByName`), settled-pose detection (`IsSettled`), and get-up recovery (`RecoveryRootPose` detecting `RagdollFacingUp` vs `RagdollFacingDown` with ground raycasting or explicit `GroundHeight`, plus `WriteLocalPose`, `BlendIntoPose`, and `BlendIntoLocalPose` for pop-free crossfades into `anim3d.Pose`).
- `SixDOFJoint` configures each of the 3 linear (`Linear[0..2]`) and 3 angular (`Angular[0..2]`) axes independently via `AxisConfig`: `Mode` (`AxisFree`, `AxisLocked`, `AxisLimited` with `Min`/`Max` and optional `LimitRestitution`, `LimitStiffness`, `LimitDamping`), passive spring `Stiffness`/`Damping`, and `Drive` (`DriveNone`, `DrivePosition`, `DriveVelocity`) toward `TargetPos`/`TargetVel` clamped by `MaxForce`.
- `GearJoint` (`NewGearJoint`) couples two body rotation axes by `Ratio` (`AngleA() + Ratio * AngleB() = 0`), `RackAndPinionJoint` (`NewRackAndPinionJoint`) couples pinion rotation to rack translation (`RackTranslation() = Ratio * PinionAngle()`), `PulleyJoint` (`NewPulleyJoint`) routes a weighted cable (`LengthA() + Ratio * LengthB()`) over two fixed world sheaves (`WorldAnchorA`, `WorldAnchorB`) within `[MinLength, MaxLength]`, and `PathJoint` (`NewPathJoint` / `NewPathJointFromCurve` from any `math3d.Curve3D` such as `*math3d.CurvePath3D`) constrains a body anchor along an open or closed 3D polyline with optional `PathRotationFree` / `PathRotationTangent` / `PathRotationFull` orientation locking, tangential motor, position spring drive, and arc-length limits.
- Limited joints (`HingeJoint`, `SliderJoint`, `BallJoint`, `SwingTwistJoint`, `SixDOFJoint` `AxisConfig`, `PulleyJoint`, and `PathJoint`) support optional bouncy limits (`LimitRestitution` in `[0, 1]` when `LimitStiffness == 0`) and soft spring limits (`LimitStiffness > 0`, `LimitDamping >= 0`); zero values keep rigid zero-restitution limits.
- Every built-in joint reports its last-step world-space `ReactionForce()` (N) and `ReactionTorque()` (N·m) applied to `BodyB`, and supports optional `BreakForce` and `BreakTorque` thresholds. When a joint exceeds either threshold during `World.Step`, it is marked `Broken()`, removed from the world before positional correction, wakes dynamic bodies, and is reported deterministically in `World.JointBreakEvents()` and `World.OnJointBreak`.

## Character Controller

`CharacterController` moves a kinematic capsule (`Pos` at the feet, `Radius`, `Height`) through a `World` via `Move(world, wishMove, dt)`:

- Walks across flat ground and glides smoothly up and down slopes up to `MaxSlopeAngle` (default 45°), with configurable `UpDirection` (default `(0, 1, 0)`, supporting spherical `PointGravity` worlds), independent `FloorSnapLength` (default `0.35`, decoupled from `StepHeight`), `FloorStopOnSlope`, `FloorConstantSpeed`, and `SlideOnCeiling`.
- Prevents climbing slopes steeper than `MaxSlopeAngle` and slides down them under gravity.
- Automatically steps up stairs up to `StepHeight` after verifying headroom clearance, forward progress, and a walkable landing tread.
- Checks overhead and wall clearance before resizing (such as standing up from a crouch) with `CanResize(world, radius, height)` and `TryResize(world, radius, height)`.
- Stops cleanly and slides tangentially along vertical walls without penetration, reporting encountered contacts in `MoveResult.SlideCollisions` (`SlideCollision`).
- Applies mass- and approach-velocity-aware contact-point impulses (`ApplyImpulseAtPoint`) to dynamic bodies walked into up to `PushForce` / `MaxPushForce` newtons (when both are 0 they block like static walls), and applies downward weight from `Mass` onto dynamic `GroundBody` floors (such as seesaws and buoyant rafts). `Mass` defaults to 0, which turns off this weight, buoyancy, and `MaxPushForce`-only pushing; set it (for example to 70 kg) to opt in.
- Tracks fluid immersion (`SubmergedFraction`, `InFluid`, `FluidVelocity`) and applies Archimedes buoyancy from `Mass` inside overlapping fluid `AreaSettings` triggers.
- Tracks the supporting body (`GroundBody`), its velocity at the contact point (`GroundVelocity`), and its per-step yaw rotation (`GroundYawDelta`) in both `CharacterController` and `MoveResult`.
- Carries the character by the exact linear and angular motion of kinematic or dynamic ground bodies each step — rotating the capsule around the platform pivot without drift and adding `GroundYawDelta` to `Yaw` when `ApplyPlatformYaw` is enabled (the default in `NewCharacterController`).
- Configures velocity inheritance on jump or walk-off via `PlatformOnLeave`: `PlatformLeaveAddVelocity` (default, inherits full ground velocity), `PlatformLeaveAddUpwardVelocity` (inherits horizontal and upward velocity while ignoring downward motion), or `PlatformLeaveDoNothing` (drops platform velocity).
- Resolves moving kinematic bodies (sliding doors, walls, lifts) that sweep into the capsule by pushing it out along the separating normal, and reports `Crushed` in `MoveResult` (and `CharacterController.Crushed`) when squeezed between opposing surfaces with no valid depenetration.

```go
cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0}, 0.3, 1.8)
cc.PlatformOnLeave = physics3d.PlatformLeaveAddUpwardVelocity
loop := &gameloop.Loop{
	Update: func(dt time.Duration) {
		res := cc.Move(world, physics3d.Vec3{X: 3.5}, dt)
		_, _, _ = res.Pos, res.GroundBody, res.Crushed
	},
}
```

The controller is not a body in the `World`, so dynamic bodies do not collide with it on their own. To let them, add a kinematic body that follows `Pos` and set `IgnoreBodyID` to its ID.

## Debug Drawing

`game/pkg/physics3d/physics3ddebug` keeps the `core.Drawing` debug overlay separate from `pkg/physics3d` so headless servers can import `pkg/physics3d` without linking NSGo.

`physics3ddebug.DrawWorld`, `DrawBody`, `DrawShape`, `DrawCharacter`, `DrawContact` and `DrawRaycast` draw collider wireframes, contacts and rays onto a `core.Drawing` through a view-projection matrix, styled by `physics3ddebug.DebugStyle`; `physics3ddebug.DrawLine3D` draws one segment and `physics3ddebug.Project` projects a world-space point into a `core.Bounds` viewport. Convex hulls draw every hull edge in `HullColor`, cylinders draw a ring around each cap and four side lines in `CylinderColor`, and compound shapes draw every child in its primitive's color (with `DrawWorld` marking contacts per colliding child pair); `physics3d.ConvexHullEdges` and `physics3d.CylinderEdges` return those segments for other renderers. Release builds compile them to no-ops.

Segments are clipped to the camera frustum before projection. `viewProj` is a `math3d.Mat4`, and by default the near plane is clip `z >= 0`, which matches `math3d.Perspective`, `math3d.Ortho` and the `render3d` cameras (`[0, 1]` depth), as `render3d.ProjectSegment` does. For an OpenGL-style `[-1, 1]` projection, such as `math3d.PerspectiveNO` or `math3d.OrthoNO`, set `DebugStyle.DepthNO` (and use `physics3ddebug.DrawLine3DNO` and `physics3ddebug.ProjectNO` for single segments and points): it clips at `z >= -w`. Setting it for a `[0, 1]` orthographic camera, whose `w` is 1 everywhere, draws colliders behind the camera.

```go
viewProj := math3d.Perspective(fovY, aspect, near, far).Mul(math3d.LookAt(eye, target, math3d.Vec3Up()))
physics3ddebug.DrawWorld(d, viewProj, viewport, world, physics3ddebug.DefaultDebugStyle())
```

## Ropes, Cloth, and Soft Bodies (XPBD)

`SoftWorld` simulates 3D ropes, cloth meshes, and tetrahedral soft bodies using deterministic Extended Position-Based Dynamics (XPBD):

- **Particles & constraints**: `Particle` (`Pos`, `Vel`, `InvMass`, `Radius`, `Friction`, `Restitution`, `Pinned`, `Layer`/`Mask`), bilateral & unilateral `DistanceConstraint` (`AddDistance`, `AddTether`, with optional `BreakStretch`, `MaxForce`, and `Broken`), singularity-free dihedral `BendingConstraint` (`AddBending`), tetrahedral `VolumeConstraint` (`AddVolume`), closed-mesh global volume & gas `PressureConstraint` (`AddPressure`), and polar-decomposed `ShapeMatchingConstraint` (`AddShapeMatching`).
- **Two-way rigid-body attachments & collisions**: `AttachBody` couples particles to dynamic or kinematic `*Body` instances at local anchors (`Compliance == 0` for rigid pins, `> 0` for elastic tethers), returning linear and angular reaction impulses to the attached body and waking sleeping bodies automatically. When `SoftWorld.World` contains dynamic rigid bodies, particle-body contacts also exchange equal-and-opposite mass-weighted linear, angular (`WorldInvInertiaTensor`), Coulomb friction, and restitution impulses, honoring `LockRotation` and `AllowedDOFs` locks and waking sleeping bodies automatically (e.g., a dynamic sphere rebounding off a pinned cloth trampoline).
- **Collisions & layer filtering**: setting `SoftWorld.World` collides particles against non-trigger `Body` shapes (oriented boxes, spheres, capsules, convex hulls, cylinders, compounds), `TriMeshCollider`, and `HeightfieldCollider`, respecting `Layer`/`Mask` filtering.
- Enable `SoftWorld.SelfContact` to separate positive-radius particles within one world. Layer masks apply. Bilateral distance constraints exclude adjacent pairs. Pinned and rigidly attached particles stay fixed during separation. For fast folds, enable `SoftWorld.SweptSelfContact` to test particle paths within each substep. It works independently of `SelfContact`. Both modes can miss triangle crossings between particles.
- Set `ClothConfig.MeshSelfContact` to register grid triangles in `SoftWorld.ContactTriangles`. Surface constraints test crossing paths within each substep and ignore shared indices. They cost extra solver passes and do not untangle existing overlaps or handle persistent coplanar motion. Increase substeps for tight folds.
- `Particle.Wind` adds local wind acceleration to `SoftWorld.Wind` in world coordinates, and `Particle.Damping` adds linear damping to `SoftWorld.Damping`. Grouped scene cloths use them to keep their individual wind and damping in a shared world.
- `SoftWorld.AeroSurfaces` exposes triangle surfaces (`ClothGrid.Triangles()` for a cloth) to wind. With positive `AeroSurface.Drag` or `Lift`, `Wind` is an air velocity in m/s and each triangle feels drag along its normal and lift across the flow from the air relative to its own velocity, using `AirDensity`; otherwise `Wind` is an acceleration. `Turbulence`, `TurbulenceFrequency`, `TurbulenceScale` and `Seed` add smooth seeded gusts sampled at `SoftWorld.Elapsed`, the simulated time `Step` advances, so restore `Elapsed` with the particles to replay a run.
- **Parallel CPU XPBD (`SoftWorld.Workers`)**: setting `SoftWorld.Workers >= 1` enables deterministic greedy graph-colored constraint sweeps (`ColorDistanceConstraints`, `ColorBendingConstraints`, `ColorVolumeConstraints`, preventing particle and attached-body conflicts inside each color batch; the solver uses their `SkipPinned` variants, which let constraints share pinned particles, so tethers to one pin take one batch) together with parallel per-particle prediction, world collision resolution, velocity derivation, and `ComputeVertexNormals` (accumulating incident faces in canonical triangle order). `Workers == 1` and `Workers > 1` produce bit-for-bit identical particle positions, velocities, normals, and `SoftWorld.Checksum()` values (`Workers <= 0` keeps the legacy sequential sweep order).
- **Opt-in GPU compute XPBD (`game/pkg/physics3d/gpuxpbd`)**: `gpuxpbd.NewGPUSoftSim` runs visual-only high-vertex cloth and soft-body XPBD in WGSL compute shaders (`predict`, graph-colored `solve_distance` and `solve_bending`, `collide`, `update_vel`, and smooth vertex normal packing) directly into a renderable GPU vertex buffer (`VertexBuffer()`, `VertexBufferLayout()`) with zero per-frame CPU readbacks. Both GPU and CPU fallback paths solve particles with their own `Wind` and `Damping` (`SetParticleWind` changes the wind each step), distance/tether and dihedral bending constraints, kinematic pins (`SetPinnedPositions`, matching a pinned particle driven by an `AnchorConstraint`), and analytic sphere/plane and static triangle-mesh colliders (`Options.MeshColliders`, `SetMeshColliders`) with Coulomb friction, staying within 1 mm of a `SoftWorld` on small fixtures (1 cm over a mesh). Tetrahedral `Volumes`, `Pressures`, `ShapeMatchings`, tearing by `BreakStretch`/`MaxForce`, self contact, `AeroSurfaces`, `Anchors` (use `SetPinnedPositions` for pinned particles), and `SoftWorld.World` rigid bodies, heightfields and attachments remain CPU-only. When `dev == nil` or `dev.SupportsCompute()` is false, it falls back automatically to a CPU `SoftWorld`; `Close()` is idempotent. Keeping `gpuxpbd` in its own subpackage preserves `pkg/physics3d`'s zero-NSGo headless guarantee.
- **Animated anchors**: `AddAnchor(particle, anchor, normal, maxDistance)` adds an `AnchorConstraint` that keeps a free particle within `MaxDistance` of an animated anchor (negative for no limit) and, with `Backstop`, in front of the plane `BackstopDistance` behind the anchor against `Normal`; a pinned particle moves with its anchor. Set `Anchor` and `Normal` to the pose at the end of each step before `Step`, which moves them there from the previous step's pose across its substeps; `SnapAnchors` restarts them from the current pose after a teleport or reset. Scene mesh cloths use them to follow a skinned garment.
- **Builders, tearing & scene authoring**: `AddRope(RopeConfig)` builds 3D ropes (with optional `BreakStretch`/`MaxForce` snapping); `AddCloth(ClothConfig)` and `AddTearableCloth(ClothConfig)` build triangulated cloth grids (`ClothGrid.Index(col, row)`, `ClothGrid.Triangles()`) with `TearableMesh` topology splitting (`TearEdge`, `TearBrokenConstraints`) that removes triangles spanning broken edges, updates `ContactTriangles` and `Bendings`, and duplicates pinch vertices with mass conservation; `AddSoftBox(SoftBoxConfig)` builds an 8-vertex, 5-tetrahedron deformable cube; `AddTetMesh(positions, tets, TetMeshOptions)` builds arbitrary validated volumetric tetrahedral meshes with automatic positive orientation and boundary surface extraction; `AddPressureMesh(positions, tris, PressureMeshOptions)` builds inflatable closed triangle meshes; `AddShapeMatching(particles, ShapeMatchingOptions)` attaches polar-decomposed rest-shape stiffness that recovers cleanly from inverted or collapsed states; `Edges()` returns unbroken structural wireframe segments, and `physics3ddebug.DrawSoftWorld(d, viewProj, viewport, sw, style)` renders them (no-op in `-tags release` builds). To author soft bodies declaratively in version 4 `*.scene.yaml` files (`softBody3d:` with `pressure`, `shapeMatching`, `tetMesh`, or `cloth` mode), attach `ObjectDoc.SoftBody3D` and bind a `*scenemodel.Built` to a `*physics3d.World` via `scenemodel.BuildSoftBodies(built, world)`. For cloth integrated directly into `scenemodel.Renderer`, see the built-in `cloth3d` component ([`scenemodel`](scenemodel.md#cloth-simulation-cloth3d)).

```go
world := physics3d.NewWorld()
world.AddBody(physics3d.NewStaticBody(
	physics3d.SphereShape(physics3d.Sphere{Radius: 1.0}),
	physics3d.Vec3{Y: 1.0},
))

sw := physics3d.NewSoftWorld()
sw.World = world
sw.AddCloth(physics3d.ClothConfig{
	Origin:      physics3d.Vec3{X: -1.1, Y: 2.25, Z: -1.1},
	Width:       2.2,
	Height:      2.2,
	Cols:        10,
	Rows:        10,
	PinTopLeft:  true,
	PinTopRight: true,
})

// Inside gameloop.Loop.Update:
world.Step(dt)
sw.Step(dt)
```
## Snapshots, Rollback, and Cross-Architecture Determinism

`World` supports full state snapshots, deterministic FNV-1a 64-bit checksums, and cross-architecture determinism across amd64 and arm64:

- **`Save() / Restore(snap) / Checksum()`**: `World.Save()` captures all public and private solver state into a versioned `WorldSnapshot` (`SnapshotVersion` 13; `Restore` also reads version 1 through 12 snapshots), including gravity, solver iterations, `Substeps`, `EnablePositionCleanup`, and sleep settings (`DisableSleep`, `SleepLinearThreshold`, `SleepAngularThreshold`, `TimeToSleep`), a deduplicated `Materials` table referenced by `BodySnapshot.MaterialIndex`, `BodySnapshot.ChildMaterialIndices`, `TriMeshSnapshot.MaterialIndices`, and `HeightfieldSnapshot.MaterialIndices` so shared `*PhysicsMaterial` identity survives serialization, bodies (with their full shape, including a `ConvexHull`'s geometry, `Cylinder`, and `ShapeCompound` children, `CenterOfMass`, `InvInertiaTensor`, custom center-of-mass/inertia override flags, `AllowedDOFs`, `SurfaceVel`, `SurfaceAngularVel`, pending `Force`/`Torque`, `AllowSleep`, `Bullet`, private sleep timers, gravity-scale flags, residual depth, previous interpolation poses, and voxel resting state), sorted per-child multi-point (up to 4 points with feature IDs and local offsets) warm-start contact impulse cache, active contact/trigger pair sets, last-step contact and joint-break events (including compound child indices, contact impulses, and static-collider contacts), ignored body pairs and body-static collider pairs, all 11 built-in `Joint3D` types (`DistanceJoint`, `BallJoint`, `HingeJoint`, `SliderJoint`, `FixedJoint`, `SwingTwistJoint`, `SixDOFJoint`, `GearJoint`, `RackAndPinionJoint`, `PulleyJoint`, `PathJoint`, including unwrapped angle/path state, drives, soft/bouncy limit state, and last reaction impulses), plus `TriMeshCollider` (with `SurfaceVel`, `SurfaceAngularVel`, `TriangleMaterials`, and indexed vertex topology for `UpdateVertices`), `HeightfieldCollider` (with `CellMaterials`), and `VoxelGrid` collider bindings.
- **JSON-serializable plain text**: `WorldSnapshot` marshals cleanly with `encoding/json` (no `encoding/gob` or custom binary layout).
- **In-place pointer, material & callback preservation**: `Restore` updates existing `*Body` (matched by `ID`), `Joint3D`, and collider instances in place when possible, rebuilds the broadphase trees deterministically, and preserves gameplay pointers, `Body.UserData` (excluded from snapshots and `Checksum()`, left `nil` on newly allocated bodies), shared `*PhysicsMaterial` pointers whose values still match the snapshot (and keeps snapshotted shared materials shared when restoring into a fresh `World`, without mutating caller-owned materials whose values diverged), and world callbacks (`OnContact`, `OnTrigger`, `OnJointBreak`, `ShouldCollide`, `PreSolve`).
- **Cross-architecture determinism**: all stepped 3D integration, broadphase, narrowphase (GJK/EPA/SAT, OBB, mesh/heightfield, voxel), sequential impulse solver, joint, area, and `vehicle3d` suspension/tire paths avoid arm64 FMA contraction and FMA-using standard library transcendentals, ensuring bit-identical trajectories and `Checksum()` values on amd64 and arm64.

```go
snap := world.Save()
hash := world.Checksum()

// Serialize to plain-text JSON (or store in a netplay.SimState rollback buffer):
raw, _ := json.Marshal(snap)

var restored physics3d.WorldSnapshot
_ = json.Unmarshal(raw, &restored)
if err := world.Restore(restored); err != nil {
	return err
}
_ = hash
```

## Authoring in scene files

3D physics bodies, colliders, triggers, joints, and ragdolls can be authored directly in `*.scene.yaml` files with the built-in `body3d`, `collider3d`, `trigger3d`, `joint3d`, `collisionIgnore3d`, `ragdoll3d`, and `ragdollBone3d` components from [`sceneformat`](editor.md#built-in-physics-components-817), using 3D gravity, solver iterations, and named collision layers defined under `physics:` in [`game.yaml`](project.md). A `trigger3d` can also define an area volume with `areaPriority`, gravity override fields (`gravityMode`, `gravityX/Y/Z`, or `pointGravity` with `gravityPointX/Y/Z`, `gravityStrength`, `gravityFalloff` and `gravityUnitDistance`), linear/angular damping overrides, and fluid density, drag, and velocity fields. Point-gravity coordinates are local to the trigger and are transformed to world space when the scene is built, and `gravityUnitDistance` is multiplied by the trigger's largest absolute axis scale. `body3d` supports `static`, `dynamic`, `kinematic`, and `trigger` kinds, `vx`/`vy`/`vz` and `angVx`/`angVy`/`angVz`, `bullet`, `allowSleep`, per-axis locks (`lockLinearX`/`Y`/`Z`, `lockAngularX`/`Y`/`Z`), conveyor surface velocities (`surfaceVelX`/`Y`/`Z`, `surfaceAngVx`/`Y`/`Z`), `layer`/`mask`, `physicsMaterial` / `material` paths, and on dynamic bodies a local `centerOfMass` (scaled with the object) and principal `inertia` moments with an optional `inertiaRotation`, replacing the uniform-density values derived from the colliders (all three at `[0, 0, 0]` keep the derived values); `collider3d` supports `box`, `sphere`, `capsule`, `cylinder`, `taperedCapsule` and `taperedCylinder` (`radius` at the bottom, `topRadius` at the top), `cone`, `convex` and static `trimesh` from the object's model or mesh, and static `heightfield` from a `*.terrain.yaml` file, with local `offsetX`/`offsetY`/`offsetZ` and `rotX`/`rotY`/`rotZ`. `joint3d` connects two non-trigger 3D bodies (at least one dynamic) named by object IDs `bodyA` (empty uses the joint object itself) and `bodyB` (with instanced IDs such as `door_1/door` resolved automatically). An empty `bodyB` anchors a dynamic `bodyA` to the world at the joint's frame, and a `bodyB` naming an object with only a static `trimesh` or `heightfield` collider anchors to the world too while, unless `collideConnected` is true, `bodyA` stops colliding with that collider; `gear`, `rackAndPinion`, `pulley`, and `path` still need a `bodyB` body. It supports `hinge`, `ball`, `slider`, `fixed`, `distance`, `swingTwist`, `sixDof`, `gear`, `rackAndPinion`, `pulley`, and `path` kinds with local `anchorX`/`anchorY`/`anchorZ`, normalized `axisX`/`axisY`/`axisZ` (defaulting to `+Y` for `hinge`, `swingTwist`, `gear`, and `rackAndPinion` pinion, `+X` for `slider`), `axisB` and `ratio`, `limits`/`min`/`max`, optional soft/bouncy limits (`limitRestitution`/`limitStiffness`/`limitDamping`), `minDistance`/`maxDistance`/`stiffness`/`damping`, pulley sheaves and rope bounds (`anchorB`, `pulleyAnchorA`, `pulleyAnchorB`, `minLength`, `maxLength`), path waypoints and orientation (`pathPoints`, `pathClosed`, `pathRotation`, `localForward`, `localUp`), `motorTargetVel`/`motorTargetVelVec`/`motorMax`, `driveTarget`/`driveTargetRot`/`driveStiffness`/`driveDamping`/`driveMax`, swing-twist bounds (`swingMin1`, `swingMax1`, `swingMin2`, `swingMax2`, `minTwist`, `maxTwist`) with an optional local swing plane axis `planeX`/`planeY`/`planeZ` that `swingMin1`/`swingMax1` limit rotation around (orthogonalised against the twist axis, and derived from it when omitted or all zero), three-element `linear` and `angular` axis lists for `sixDof`, `breakForce`, `breakTorque`, and `collideConnected`. `collisionIgnore3d` turns off collision and trigger detection between the 3D bodies named by `bodyA` (empty uses the object itself) and `bodyB` (required, instanced IDs resolved like `joint3d`), which both keep colliding with everything else, such as ragdoll limbs that touch at rest; give each pair its own object, and an unknown body fails the build. `sceneformat.BuildPhysics(built, gameProject.PhysicsSettings(), lib)` populates `physics3d.World` (`Bodies3D`, `TriMeshes3D`, `Heightfields3D`, `Joints3D`) in deterministic document order, resolves named `layer` and `mask` lists, applies `*.physics.yaml` files, removes and rebuilds joints and ignored pairs as their objects are removed or re-added at runtime, removes broken joints from `Joints3D` while emitting the `break` signal on live joint objects (dropping the signal safely if the joint object was already removed), and keeps body poses synchronized with `BuiltScene` and the editor's Play mode. In the 3D editor viewport, switch to `Gizmo3DCollider` (`shift+c`) to drag collider size handles as single undo steps or press **Fit to Model Bounds** (`Editor.FitCollider3DToBounds`) to match a collider to its model's bounds.

A `body3d` object without a `collider3d` takes its shape from its glTF model's collider nodes when it has any (the nodes `modelNode` selects, scaled with the object), instead of the default unit box: box, sphere, capsule and convex nodes become one shape, a compound when there are several, so a concave prop decomposed into `-convcolonly` hulls falls and collides as one body. Triangle-mesh nodes stay a static `TriMeshCollider` on a `static` body and become hulls on any other kind. A node's `extras.collider.friction`, `restitution` and `surface` apply to its own part of the body, with the body's `friction` and `restitution` (or its `physicsMaterial`) filling in what the node leaves unset, so a crate slides across a level's icy node and stops on its gravel node. Collider nodes under a skin joint are left out of the shape; `scenemodel.BuildPhysics` makes them hitboxes that follow the animated joint ([per-bone hitboxes](3d-models-blender.md#collision-nodes--colonly-and-extrascollider)), also when the object has a `collider3d`. Set `body3d.modelColliders: false` to keep the box and make no hitboxes. The model is loaded through the resolver; without one that loads models the box is kept. A `convex` collider, trigger or compound entry with `decompose: true` becomes a compound of hulls from `DecomposeMesh`, tuned by `maxHulls`, `concavity` and `resolution`. To write a compound by hand, list box, sphere, capsule, cylinder, taperedCapsule, taperedCylinder, cone and convex shapes, each with its own size, offset, rotation and `isTrigger`, under `collider3d.shapes`; `collider3d`'s own offset and rotation then place the whole list, and a convex entry's `node` hulls just that glTF node of the object's model:

```yaml
collider3d:
  version: 1
  shapes:
    - {shape: convex, node: Cup-left-convcolonly}
    - {shape: convex, node: Cup-right-convcolonly}
    - {shape: box, width: 2, height: 0.2, depth: 1, offsetY: 0.1}
```

On the 3D render path ([`scenemodel`](scenemodel.md#3d-physics)), call `scenemodel.BuildPhysics(built, gameProject.PhysicsSettings(), resolver)` directly on a `*scenemodel.Built` without constructing a 2D `BuiltScene`. It builds all `body3d`, `collider3d`, `trigger3d`, and `joint3d` components together with every `Built.CSGColliders` mesh (preserving its collision layer and mask) and terrain `heightfield` collider, writes simulated dynamic and kinematic poses back into `Built.Objects[id].Local` and `ObjectDoc` on every `Step(dt)` so `scenemodel.Renderer` draws them with no rebuild, runs `BeforeStep(t)` before each fixed step so animated kinematic nodes push dynamic bodies deterministically, and exposes `SeekTo(t)` backed by `World.Save` / `World.Restore` checkpoints for bit-identical random-access timeline seeking.

### Ragdoll components (`ragdoll3d` and `ragdollBone3d`)

Place `ragdoll3d` on the root bone of a 3D scene-object hierarchy to map the root and every non-excluded descendant (in depth-first document order) to `[]physics3d.SkeletonJoint` via `sceneformat.BuildRagdollSkeleton` and simulate it from a [`ragdoll` cutscene track](cutscene.md#ragdoll-tracks-3d):

| Component / field | Default | Maps to `physics3d.SkeletonJoint` / `Ragdoll` |
|---|---|---|
| `ragdoll3d.mode` | `"dynamic"` | Initial `RagdollMode`: `"kinematic"`, `"dynamic"`, `"blended"`, or `"active"` (applied by `RagdollSkeleton.Spawn`). |
| `ragdoll3d.mass` | `60` | Total mass in kg, split across bones proportionally to bone `Length` (minus any explicit `ragdollBone3d.mass` overrides). |
| `ragdoll3d.radius` | `0.08` | Default `SkeletonJoint.Radius` in meters. |
| `ragdoll3d.swingLimit` | `0` | Default `SkeletonJoint.SwingLimit` in radians (`0` or unset means unlimited). |
| `ragdoll3d.twistLimit` | `0` | Default `SkeletonJoint.TwistLimit` in radians (`0` or unset means unlimited). |
| `ragdoll3d.driveStiffness`, `driveDamping`, `driveMaxTorque` | `0` | Default active-ragdoll angular PD spring stiffness (N·m/rad), damping (N·m·s/rad), and torque cap (N·m; `0` uses `physics3d` defaults / unlimited torque). |
| `ragdoll3d.layer`, `ragdoll3d.mask` | `""` / `[]` | Resolved against `physics.layers` in `game.yaml` and applied to every bone body's `Layer` and `Mask`. |
| `ragdollBone3d.mode` | `"inherit"` | Per-bone mode override (`"inherit"`, `"kinematic"`, `"dynamic"`, `"blended"`, or `"active"`), applied by `RagdollSkeleton.Spawn`. |
| `ragdollBone3d.group` | `""` | Partial-body simulation group name (must match `sceneformat.ValidGroupName`) stored on `SkeletonJoint.Group` for `Ragdoll.SetGroupMode`. |
| `ragdollBone3d.radius`, `length`, `mass` | `0` | Per-bone overrides for `Radius`, `Length`, and `Mass`. When `length` is `0` or unset, a bone's `Length` defaults to the distance to its first included child bone, or `0.25` for a leaf bone. |
| `ragdollBone3d.swingLimit`, `twistLimit` | inherited | Per-bone overrides for `SwingLimit` and `TwistLimit` (explicitly setting `0` overrides the root's limit to unlimited). |
| `ragdollBone3d.hingeAxis` | `[0, 0, 0]` | Non-zero `[x, y, z]` sets `SkeletonJoint.HingeAxis`, selecting a `HingeJoint` instead of `SwingTwistJoint`. |
| `ragdollBone3d.driveStiffness`, `driveDamping`, `driveMaxTorque` | `0` | Per-bone active-ragdoll drive overrides (`0` inherits `ragdoll3d`). |
| `ragdollBone3d.exclude` | `false` | When `true` on a descendant, omits that object and its entire subtree from the skeleton (for example a prop held in the hand). |

Parent indices come from the scene object tree (`Parent: -1` for the root), and `LocalPos`/`LocalRot` come from each bone's relative transform (respecting uniform scale). Every included bone must scale all three axes alike; `game check` and `sceneformat.ParseWith` report unknown layer names, non-uniform bone scale, and a `ragdollBone3d` outside a `ragdoll3d` hierarchy with file, line, and column.
