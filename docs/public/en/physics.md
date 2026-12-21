---
title: physics
description: Overlaps, tile collisions, character movement and world queries in 2D.
group: 2D Games
order: 49
---

`game/physics` provides 2D collision shapes (`Box`, `Circle`, convex `Polygon`, `Capsule`, `Segment`, `Chain`, and multi-fixture `Compound`), exact overlap contacts, concave polygon convex decomposition (`DecomposePolygon`, `ConcavePolygonShape`), anti-tunneling tile resolution with `MoveAndSlide`, and deterministic spatial queries and raycasts on `World`.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/physics"
```

Coordinates follow NSGo's screen space: X increases to the right and Y increases downward.

## Shapes and overlap tests

`Box{X, Y, W, H}` (top-left origin) and `Circle{X, Y, R}` (centered) unify under `Shape` (`BoxShape(b)`, `CircleShape(c)`). Test pairs directly with `TestBoxBox`, `TestCircleCircle`, `TestBoxCircle`, `TestCircleBox`, or `TestShapes`:

```go
playerBox := physics.Box{X: 32, Y: 48, W: 14, H: 20}
coin := physics.Circle{X: 44, Y: 54, R: 6}

if c := physics.TestBoxCircle(playerBox, coin); c.Hit {
	// Normal points from B (coin) toward A (playerBox);
	// translating A by (NormalX*Depth, NormalY*Depth) separates them.
	_ = c
}
```

Shapes that only touch along an edge or corner with zero penetration report `Hit == false`. Empty shapes (`W <= 0`, `H <= 0`, or `R <= 0`) never overlap anything.

## Polygons, capsules, segments and chains

Ramps, wedges, rotated props, characters and terrain drawn as lines need more than boxes and circles. Four more shapes, modelled on Box2D's, share `Shape` and work everywhere a box does: `TestShapes`, `Body`, `Trigger`, `World` queries and raycasts, `RigidBody` and debug drawing.

| Shape | Constructor | Use |
| --- | --- | --- |
| `Polygon` | `NewPolygon(points, radius)`, `NewBoxPolygon(cx, cy, w, h, angle)`, then `PolygonShape(p)` | Convex polygon of 3 to `MaxPolygonVertices` (8) vertices, optionally rounded by `Radius` so it slides over corners |
| `Capsule` | `CapsuleShape(Capsule{X1, Y1, X2, Y2, R})` | A segment swept by a radius, for characters that should not snag on tile seams or step edges |
| `Segment` | `SegmentShape(Segment{X1, Y1, X2, Y2})` | A line with no thickness, for ledges and walls |
| `Chain` | `ChainShape(points, loop)` | A polyline, or a closed loop, for static terrain |
| `Compound` | `CompoundShape(children...)`, `ConcavePolygonShape(points, radius)` | Multi-fixture rigid or concave shapes built from local child shapes with optional per-child offset, angle, mass/density, material overrides, layers, and `Sensor` flag |

`NewPolygon` computes the convex hull of any points, merges near duplicates, drops collinear vertices and winds the result clockwise on screen; it reports `false` for fewer than 3 or more than 8 hull vertices. Write a `Polygon` by hand only when it is already convex and wound that way. For concave simple polygons or polygons with more than 8 vertices, call `DecomposePolygon(points, radius)` (deterministic ear-clipping plus Hertel-Mehlhorn convex merging, each piece with at most 8 vertices; rejects self-intersecting, collinear, or non-finite inputs) or `ConcavePolygonShape(points, radius)` to build a `ShapePolygon` or `ShapeCompound` directly.

`CompoundShape(children...)` combines multiple `CompoundChild` fixtures (nested compounds are flattened up to `MaxCompoundDepth` and `MaxCompoundChildren`) into one `Shape`. Each child can override `OffsetX`/`OffsetY`, `Angle`, `Mass` or `Density`, `Friction`/`HasFriction`, `Restitution`/`HasRestitution`, `Layer`/`Mask` (zero inherits the body's layer/mask), and `Sensor` (sensor children emit `SensorEvent`s in `RigidWorld` without generating solid contacts or adding mass). `ComputeCompoundMassProperties(children, defaultDensity)` computes the combined mass, centroid, and parallel-axis rotational inertia across solid children while excluding sensors.

```go
ramp, _ := physics.NewPolygon([]core.Point{{X: 0, Y: 200}, {X: 300, Y: 200}, {X: 300, Y: 50}}, 0)
hero := physics.CapsuleShape(physics.Capsule{X1: 120, Y1: 100, X2: 120, Y2: 130, R: 8})
if c := physics.TestShapes(hero, physics.PolygonShape(ramp)); c.Hit {
	// Push the hero out along the slope's normal.
	_ = c
}
```

Every pair reports a hit with its normal and depth. Pairs of boxes and circles keep their own tests; every other pair runs the separating axis test on the shapes' cores (a polygon, a segment or a point) plus their rounding radii, and reports the contact point midway between the two surfaces. Segments and chains have no area: they collide with every shape that has one, from either side, but never with each other, and they contain no point, so `QueryPoint` never returns them.

A chain reports its deepest segment contact. At an interior vertex it only uses the normals its neighbouring segments allow, so a box sliding or a ball rolling along a flat run of segments never catches on the seams between them, the ghost collisions Box2D's chains also remove. Its open ends behave like a lone segment's ends.

`Shape.Area`, `Shape.Centroid` and `Shape.MomentOfInertia(mass)` give the mass properties a rigid body uses, approximating a rounded polygon by pushing its vertices out as Box2D does.

`MoveAndSlide` resolves tiles against a body's bounding box, so a polygon, capsule, or compound `Body` moves as its bounds do and keeps its shape. `World.MoveAndSlide` and `World.MoveAndSlideWith` sweep the body's full shape (`Box`, `Circle`, `Polygon`, `Capsule`, or `Compound`) against bodies, tiles and static rigid bodies. `DrawShape` outlines polygons (with rounded corners), capsules with their axis, segments, chains, and every child of a compound, in `PolygonColor`, `CapsuleColor` and `SegmentColor`.

`RigidWorld` sweeps fast dynamic bodies against static bodies of every shape, segments and chains included, and sweeps `RigidBody.Bullet` bodies against dynamic and kinematic bodies too, so a body that would cross a thin surface within a step stops at it ([2D rigid bodies](physics2d-rigid.md)). Non-bullet dynamic bodies are not swept against each other.

## MoveAndSlide and TileGrid

`MoveAndSlide` and `MoveAndSlideInto` advance a `*Body` by `(VX*dt, VY*dt)` against any `TileGrid` on each fixed `gameloop.Loop` step, resolving X before Y, zeroing velocity along blocked axes, and subdividing large displacements so fast bodies cannot tunnel through single-tile walls or platforms. In per-frame update loops, prefer `MoveAndSlideInto` with a reused `MoveResult` so `Contacts` and `Collisions` keep their backing arrays and steady-state steps allocate nothing (`MoveAndSlide` is a convenience wrapper that allocates a new `Contacts` slice whenever a tile is hit; passing `nil` as `res` moves the body and updates its flags without recording contacts):

```go
grid := physics.NewGrid(40, 20, 16, 16)
grid.FillRect(0, 18, 40, 2, physics.TileSolid)
grid.FillRect(10, 14, 6, 1, physics.TileOneWay)

player := physics.NewBoxBody(32, 200, 12, 16)
player.Tag = "player"
var moveRes physics.MoveResult // keep on your game or entity struct and reuse every step

// Inside gameloop.Loop.Update:
player.VY += 900 * float32(dt.Seconds()) // gravity
player.OneWayDrop = actions.Pressed("down") && actions.JustPressed("jump")

physics.MoveAndSlideInto(player, grid, dt, &moveRes)
if moveRes.Grounded && actions.JustPressed("jump") {
	player.VY = -320
}
```

- **Contact flags**: `MoveAndSlide` and `MoveAndSlideInto` update both the `MoveResult` and the body's `Grounded`, `OnCeiling`, `OnLeftWall`, and `OnRightWall` flags, plus per-tile `Contacts` (`Col`, `Row`, `Flags`, `NormalX`, `NormalY`, `Surface`).
- **One-way platforms**: tiles marked `TileOneWay` and bodies with `Body.OneWay = true` block movement only from their upward-facing side when the mover starts on that side, unless `Body.OneWayDrop` is `true`.
- **Tile collision layers, materials, and conveyors**: a `TileGrid` may additionally implement `TileGridLayers` (`TileLayers() (layer, mask LayerMask)`), `TileGridCellLayers` (`TileLayersAt(col, row) (layer, mask LayerMask)`), and `TileGridSurface` (`TileSurfaceAt(col, row) TileSurface`) to attach per-layer or per-cell collision filtering, friction/restitution material overrides, and constant surface velocity (`VelocityX`, `VelocityY`, `AngularVelocity`). `MoveAndSlide`, `World.MoveAndSlide`, and `RigidWorld` honor these interfaces automatically: standing characters are carried by floor conveyor tiles (reported in `SlideResult.PlatformVelocity` and `SlideCollision.SurfaceVelocity`), and rigid bodies use per-tile friction, restitution, and surface velocity (or `RigidBody.SurfaceVX`/`SurfaceVY`/`SurfaceAngularVel` on static colliders). Add multiple tile physics layers via `World.TileLayers` and `RigidWorld.TileLayers` (such as from `tileshape.NewPhysicsLayers`).
- **Tilemaps**: a [`*tilemap.Tilemap`](tilemap.md) (and `*tilemap.WorldStream`) satisfies `TileGrid` and `TileGridOrigin` directly, so pass a loaded tilemap straight to `MoveAndSlide`, `CharacterBody.Move`, `World`, and `RigidWorld` with no adapter. For maps with per-tile collision shapes (slopes, half tiles, bevels, rounded corners, and light occluders), multiple tileset physics layers, or isometric/staggered/hexagonal outlines, wrap it in a [`tileshape.View`](tileshape.md), which implements `TileGrid`, `TileGridOrigin`, `TileGridLayers`, and `TileGridSurface` and derives merged `Slope` segments, `StaticShapes`, and `StaticRigidBodies`.
- **Custom `TileGrid`**: implement `TileSize() (float32, float32)`, `GridSize() (int, int)`, and `TileFlagsAt(col, row int) TileFlags` to plug any other map into `MoveAndSlide` and `World`.
- **Slopes and tiles together**: `CharacterBody.Move` lifts a character onto a walkable slope before testing tile walls, so the top of a slope that meets a solid tile's top walks onto the tile, and when the character walks off the lower end of a slope it snaps down onto a tile top within `SnapDist`.

## World.MoveAndSlide (bodies, shapes and tiles)

`World.MoveAndSlide(body, dt)` and `World.MoveAndSlideWith(body, dt, opts)` sweep a body's actual shape (`Box`, `Circle`, `Polygon`, `Capsule`, or `Compound`) against every static or kinematic `Body` in `World.Bodies` (including `OneWay` bodies), solid and one-way tiles in `World.Tiles` and `World.TileLayers`, and static `RigidBody` colliders in `World.RigidWorld` (or `MoveOptions.RigidBodies`), filtered by `Layer` and `Mask` (plus `TileGridLayers`/`TileGridCellLayers` or optional `World.TileLayer` / `World.TileMask`).

On each impact it slides the remaining displacement and velocity along the contact normal for up to `MaxSlides` iterations (default `DefaultMaxSlides` = 4), including non-axis-aligned normals such as angled walls, polygons, segments and chains:

```go
world := &physics.World{Tiles: grid, RigidWorld: rigid}
door := physics.NewBoxBody(80, 96, 8, 32)
ledge := physics.NewBoxBody(20, 100, 48, 8)
ledge.OneWay = true
world.Add(player, door, ledge)

// Side-view platformer (default MotionGrounded, Up = (0, -1), FloorMaxAngle = 45°):
res := world.MoveAndSlide(player, dt)
for _, c := range res.Collisions {
	// c.Body / c.RigidBody / c.Tile, c.NormalX, c.NormalY, c.Position, c.Remainder
	_ = c
}

// Top-down character sliding smoothly along a 30-degree wall:
topDown := world.MoveAndSlideWith(hero, dt, physics.MoveOptions{
	Mode: physics.MotionFloating,
})
_ = topDown.OnWall
```

- **Surface classification**: `SlideResult` reports `OnFloor`, `OnWall`, `OnCeiling`, `OnLeftWall`, `OnRightWall`, `FloorNormal`, `WallNormal`, `CeilingNormal`, `Travel`, and the ordered `Collisions` list. Configure `MoveOptions.UpX`/`UpY` and `FloorMaxAngle` for custom gravity directions or steeper walkable floors, or set `Mode: MotionFloating` for top-down movement where every contact is a wall.
- **Zero-allocation buffer reuse**: `World.MoveAndSlide` and `World.MoveAndSlideWith` reuse scratch collision storage owned by `World` (overwritten by the next call on that `World`), and `CharacterBody.Move` and `CharacterBody.MoveWorld` reuse scratch storage owned by the `CharacterBody`. Use `World.MoveAndSlideInto`, `World.MoveAndSlideWithInto`, `CharacterBody.MoveInto`, or `CharacterBody.MoveWorldInto` with a caller-owned result struct when you need to retain contacts across multiple calls.
- **One-way bodies & pair exceptions**: set `Body.OneWay = true` (or `RigidBody.OneWay = true` on static rigid bodies in `World.RigidWorld`) with optional `OneWayNormalX`/`OneWayNormalY` (defaulting to `MoveOptions.Up` for `Body` or rotated local up `(0, -1)` for `RigidBody`) and `OneWayMargin` so movers pass through from behind, land on the blocking face, and drop through when `Body.OneWayDrop = true`. Use `World.IgnoreCollision(a, b)`, `World.AllowCollision(a, b)`, and `World.IsCollisionIgnored(a, b)` to suppress collisions between specific `Body` pairs. Both one-way fields and pair exceptions are preserved in `WorldSnapshot` and `World.Checksum`.
- **Non-mutating `TestMotion` & single-hit `MoveAndCollide`**: call `World.TestMotion(body, dx, dy, opts...)` to run depenetration recovery, optional `MoveOptions.SafeMargin`, and a single-hit sweep against `Bodies`, matching `RigidWorld` colliders, `Tiles`, and `TileLayers` (honoring `IgnoreCollision`, `OneWay`, `ExcludeRigidBodies`, and compound child layers/sensors) and return `(TestMotionResult, bool)` (`Travel`, `Remainder`, `Recovery`, `SafeFraction`, `UnsafeFraction`, contact `Point`/`NormalX`/`NormalY`, and hit target) without mutating `body`. Call `World.MoveAndCollide(body, dx, dy, opts...)` to move `body` by `Recovery + Travel` and stop at the first contact without sliding, returning the identical `TestMotionResult`.
- **Slope stability, `SafeMargin`, and `PlatformOnLeave`**: configure `MoveOptions` with `FloorStopOnSlope` (cancel gravity downhill drift when horizontal motion is zero on walkable slopes), `FloorConstantSpeed` (preserve uniform speed along walkable slope tangents uphill and downhill), `FloorBlockOnWall` (block grounded characters from sliding upward along steep walls), `SafeMargin` (keep a clearance margin in `World.MoveAndSlideWith` consistent with `TestMotion`), and `PlatformOnLeave` (`PlatformLeaveDoNothing`, `PlatformLeaveAddVelocity`, or `PlatformLeaveAddUpwardVelocity` to transfer `PlatformVelocity` once when jumping or walking off a moving platform, conveyor, or kinematic rigid body).
- **Opt-in `RigidBody` riding and pushing**: set `MoveOptions.CollideKinematicRigid = true` to collide with and ride linear and rotating kinematic `RigidBody` platforms (inheriting `v + omega × r` into `PlatformVelocity` and `PlatformOnLeave`), and `MoveOptions.PushDynamicRigid = true` with optional `MaxPushImpulse`, `PushMassRatio`, and `ExcludeRigidBodies` to push awake or sleeping dynamic `RigidBody` crates smoothly without interpenetration while respecting `LockRotation`, `Layer`/`Mask`, `Sensor`, and `OneWay`.
- **`CharacterBody` integration**: assign `CharacterBody.World = world` or call `CharacterBody.MoveWorld(world, slopes, platforms, dt)` with optional `CharacterBody.MoveOptions` so platformer characters combine `World` colliders, kinematic/dynamic rigid-body interaction, slope stability, `PlatformOnLeave`, `PlatformVelocity`, and linear or rotating `MovingPlatform` carry (`DeltaAngle`, `PivotX`, `PivotY`).

## World queries and raycasts

`World` groups movable `Bodies` and an optional `Tiles` (`TileGrid`) for deterministic point, overlap, and raycast queries:

```go
world := &physics.World{Tiles: grid}
world.Add(player, enemy, trigger)

// Point query (bodies in World.Bodies order)
clicked := world.QueryPoint(mouseWorld.X, mouseWorld.Y)

// Shape overlap against bodies and solid tiles
hitbox := physics.BoxShape(physics.Box{X: attackX, Y: attackY, W: 24, H: 16})
hits := world.QueryOverlapMask(hitbox, physics.QueryBodies|physics.QueryTiles)
for _, h := range hits {
	if h.Body != nil && h.Body.Tag == "enemy" {
		damageEnemy(h.Body)
	}
}

// Raycast for line of sight or hitscan weapons
if hit, ok := world.RaycastFirst(gunPos, targetPos, physics.QueryAll); ok {
	spawnImpactSpark(hit.Point, hit.NormalX, hit.NormalY)
}
```

`QueryMask` flags (zero value means `QueryAll`):

| Mask | Targets included |
| --- | --- |
| `QueryBodies` | All bodies in `World.Bodies` (returned in slice order). |
| `QueryTiles` | Solid tiles (`TileSolid`) in `World.Tiles`. |
| `QueryOneWay` | One-way tiles (`TileOneWay`); raycasts hit them only when entering the top edge moving downward. |
| `QueryAll` | `QueryBodies \| QueryTiles \| QueryOneWay`. |
| `QuerySensors` | `RigidBody` sensors, in `RigidWorld` queries only; `QueryAll` leaves them out. |

`World.Raycast` returns all hits along the segment sorted by ascending normalized distance `T` in `[0, 1]` (bodies before tiles on ties), while `RaycastFirst` returns the closest hit. A ray hits a segment or chain from either side with the normal facing its start, and misses one it runs along. Remove bodies cleanly with `world.Remove(b)`.

Use `RaycastWith` / `RaycastFirstWith` (with `RaycastOptions`, plus standalone `RaycastShapeWith`) and `QueryOverlapWith` / `QueryPointWith` (with `QueryOptions`) on both `World` and `RigidWorld` to combine `QueryMask`, `LayerMask`, `IgnoreBody`/`IgnoreRigidBody`, multi-body `ExcludeBodies`/`ExcludeRigidBodies`, and `RaycastOptions.HitFromInside`. When `HitFromInside` is `false` (the zero-value default for `*With` raycasts; existing `Raycast`/`RaycastFirst` preserve `HitFromInside: true`), shapes and contiguous starting solid tiles containing the ray origin are skipped while targets entered further along the ray still hit. All `World` and `RigidWorld` overlap, raycast, and shape-cast queries inspect both `Tiles` and `TileLayers` (honoring `TileGridLayers`, `TileGridCellLayers`, and `TileOneWay`).

`RigidWorld` has the same queries over its rigid bodies, at their true poses, and its `Tiles` and `TileLayers`: `Raycast`, `RaycastFirst`, `RaycastWith`, `RaycastFirstWith`, `QueryPoint`, `QueryPointWith`, `QueryOverlap`, and `QueryOverlapWith`, with hits that set `RigidBody` ([2D rigid bodies](physics2d-rigid.md)).

### Trigger-to-trigger and sensor-to-sensor overlaps

`World.StepTriggers` evaluates both trigger-vs-body overlaps (`Trigger.OnEnter`/`OnStay`/`OnExit`) and trigger-vs-trigger overlaps in canonical `World.Triggers` index order (respecting `Layer`/`Mask` and compound trigger children), invoking `Trigger.OnTriggerEnter`/`OnTriggerStay`/`OnTriggerExit` and recording `TriggerEnter`/`TriggerStay`/`TriggerExit` events readable via `World.TriggerAreaEvents()`. In `RigidWorld`, setting `RigidBody.DetectSensors = true` on a sensor body (or a body carrying a sensor compound child) opts into deterministic `SensorEvents()` against overlapping sensors as well as solid bodies (still respecting `Layer`/`Mask`, `IgnoreCollision`, and `ShouldCollide`).

## Level geometry from Tiled

`tilemap.Object.PhysicsShape` turns a Tiled rectangle, ellipse, polygon or polyline object into a shape, and `ObjectLayer.PhysicsBodies` returns a static `Body` for each object of a layer, so terrain drawn in Tiled collides without a hand-written converter:

```go
for _, ground := range m.ObjectLayer("collision").PhysicsBodies() {
	world.Add(ground)                                      // kinematic queries and triggers
	rigid.AddBody(physics.NewStaticRigidBody(ground.Shape)) // rigid bodies
}
```

See [tilemap](tilemap.md) for how each object maps to a shape.

### Shape casts

Sweep any 2D `Shape` (`Box`, `Circle`, `Polygon`, `Capsule`, `Segment`, `Chain`, or `Compound`) along a displacement `(dx, dy)` to get exact times of impact, contact points, and outward unit normals (analytic box/circle/OBB sweeps plus Minkowski-difference convex sweeps with chain ghost-vertex filtering and `TileGridOrigin`/`TileLayers` support):

- **`World`**: `ShapeCast(shape, dx, dy, mask)` returns the earliest `ShapeCastHit` (`Fraction`, `Point`, `NormalX`, `NormalY`, `Body`, or `Tile`/`Col`/`Row`/`TileFlags`) and `ShapeCastAll` returns all hits sorted by ascending `Fraction` (bodies in `World.Bodies` order before tiles in row-major `(Row, Col)` order on ties). Use `ShapeCastLayer`/`ShapeCastAllLayer` for `LayerMask` filtering or `ShapeCastWith`/`ShapeCastAllWith` (`ShapeCastOptions`) to combine `QueryMask`, `LayerMask`, `IgnoreBody`, `ExcludeBodies`, and `IgnoreInitialOverlap`.
- **`RigidWorld`**: `ShapeCast(shape, dx, dy, layerMask)`, `ShapeCastAll`, `ShapeCastWith`, and `ShapeCastAllWith` sweep against static, kinematic and dynamic `*RigidBody` shapes (including rotated OBBs, polygons, capsules, segments, chains, and compounds) and `RigidWorld.Tiles` / `RigidWorld.TileLayers`, supporting `ShapeCastOptions.IgnoreRigidBody`, `ExcludeRigidBodies`, and `IgnoreInitialOverlap`, and populate `ShapeCastHit.RigidBody` or the tile fields. Sensors are hit only when `ShapeCastOptions.QueryMask` has `QuerySensors`.
- **Standalone**: `ShapeCastShape(moving, dx, dy, target)` tests any pair of 2D shapes directly. Initial overlaps return `Fraction == 0` with the overlap contact from `TestShapes`, while grazing parallel motion along walls, floors, or interior chain vertices does not snag.

```go
// Sweep a 16x16 box down a tile corridor without snagging on the floor or ceiling.
probe := physics.BoxShape(physics.Box{X: 16, Y: 16, W: 16, H: 16})
if hit, ok := world.ShapeCast(probe, 160, 0, physics.QueryTiles); ok {
	// hit.Fraction in [0, 1], hit.Point, hit.NormalX/Y, hit.Col/Row
	_ = hit
}
```

## Ropes and Soft Bodies (XPBD)

`SoftWorld` provides a deterministic, pure-Go Extended Position-Based Dynamics (XPBD) particle and constraint solver for 2D ropes, hanging chains, and deformable soft bodies:

- **Particles & constraints**: `Particle` (position, velocity, `InvMass`, `Radius`, `Friction`, `Restitution`, `Pinned`, `Layer`/`Mask`), bilateral & unilateral `DistanceConstraint` (`AddDistance`, `AddTether`), 3-particle angular `BendingConstraint` (`AddBending`), pressurized polygon `AreaConstraint` (`AddArea`), and 2D rigid `ShapeMatchConstraint` (`AddShapeMatch`).
- **Two-way rigid-body coupling**: `AttachRigidBody` couples any particle to a `*RigidBody` at a local anchor (`Compliance == 0` for rigid pins, `> 0` for elastic attachments), smoothly substepping attached poses and feeding linear and angular reaction impulses back into the `RigidBody`.
- **World & tile collisions**: set `SoftWorld.World`, `SoftWorld.RigidWorld`, and/or `SoftWorld.Tiles` to collide particles against `Box`, `Circle`, oriented `RigidBody` shapes, `TileSolid`, and `TileOneWay` tiles with `LayerMask` filtering (`TileLayer`/`TileMask`).
- **Builders & debug drawing**: `AddRope(RopeConfig)` builds inextensible ropes with automatic long-range tethers so heavy attached crates swing without over-stretching; `AddSoftBody(SoftBodyConfig)` builds pressurized or shape-matched soft rings; `DrawSoftWorld(d, sw, style)` renders debug overlays (compiled to a no-op under `-tags release`).

```go
rw := &physics.RigidWorld{GravityY: 600}
crate := physics.NewRigidBox(120, 12, 24, 24, 10)
rw.AddBody(crate)

sw := physics.NewSoftWorld()
sw.RigidWorld = rw
sw.GravityY = 600

rope := sw.AddRope(physics.RopeConfig{
	StartX: 0, StartY: 0, EndX: 120, EndY: 0,
	Segments: 12, TotalMass: 0.5, PinStart: true,
})
sw.AttachRigidBody(rope[len(rope)-1], crate, core.Point{Y: -12}, 0)

// Inside gameloop.Loop.Update:
rw.Step(dt)
sw.Step(dt)
```

## Gravity Scale and Area Overrides

`RigidBody` and `CharacterBody` support a per-body `GravityScale` (default `1`, set `0` with `SetGravityScale(0)` for weightless bodies, or negative values to invert gravity).

Any `Trigger` (registered via `RigidWorld.AddTrigger` for rigid bodies or `World.AddTrigger` for queries and character controllers) can configure `Trigger.Area` (`AreaSettings`) to override gravity, damping, and fluid buoyancy/drag for overlapping bodies during `RigidWorld.Step` and `CharacterBody.Move`:

- **Gravity overrides**: set `GravityMode` to `AreaOverrideCombine`, `AreaOverrideReplace`, or `AreaOverrideAdd` with `Priority` (higher priority wins; equal priority breaks ties by trigger slice order). Use directional `(GravityX, GravityY)` or set `PointGravity: true` with `(GravityPointX, GravityPointY)`, `GravityStrength`, `GravityFalloff` (`GravityFalloffNone`, `GravityFalloffLinear`, `GravityFalloffInverse`, `GravityFalloffInverseSquare`), and `GravityUnitDistance`.
- **Damping overrides**: `LinearDampingMode` / `LinearDamping` and `AngularDampingMode` / `AngularDamping` override a `RigidBody`'s base damping using the same priority and combine/replace/add rules.
- **Buoyancy and fluid drag**: set `FluidDensity` (mass per unit area) to apply Archimedes buoyancy from the submerged fraction of the body's bounds so a body of density `Mass / Area` floats at submerged fraction `(Mass / Area) / FluidDensity`, paired with `FluidLinearDrag`, `FluidAngularDrag`, and optional current velocity `(FluidVelX, FluidVelY)`.
- **Character controllers**: set `CharacterBody.World` (with `World.GravityX` / `World.GravityY` and `World.Triggers`) so `CharacterBody.Move` automatically integrates area-resolved gravity (scaled by `CharacterBody.GravityScale`), fluid drag, and linear damping. Query resolved fields directly with `GravityAt(x, y)` and `AreaEffectAtShape(shape, layer, mask)`.

```go
water := &physics.Trigger{
	Shape: physics.BoxShape(physics.Box{X: 0, Y: 100, W: 400, H: 200}),
	Area: physics.AreaSettings{
		FluidDensity:     1.0,
		FluidLinearDrag:  4.0,
		FluidAngularDrag: 2.0,
		FluidVelX:        30,
	},
}
rigidWorld.AddTrigger(water)
```
## RigidBody controls, pair exceptions, and hooks

`RigidBody` and `RigidWorld` expose per-body solver controls, pair filtering, and deterministic pre-solve callbacks:

- **Rotation locking**: set `RigidBody.LockRotation = true` on a dynamic body to keep `InvInertia == 0` through `Step`, preventing off-center contacts, impulses, torques, joints, and CCD from rotating it while preserving explicit `Angle` assignments; clearing `LockRotation` recomputes inertia cleanly.
- **Per-body sleep control**: dynamic bodies allow sleeping by default (including zero-initialized struct literals). Call `b.SetAllowSleep(false)` to wake a body immediately and keep its contact/joint island awake while other islands sleep; read the resolved flag with `b.EffectiveAllowSleep()`.
- **Custom center of mass**: call `b.SetCenterOfMass(local)` (or set `CenterOfMass`) to offset a dynamic body's mass center from `(X, Y)` without `ensureLocal` overwriting its pose with `Shape.Centroid()`, shifting derived inertia by the parallel-axis theorem and rotating the body around `b.WorldCenterOfMass()`. Call `b.ClearCenterOfMass()` to restore the default.
- **One-way rigid platforms**: set `OneWay = true` on a static or kinematic `RigidBody` (with optional world-space `OneWayNormalX`/`OneWayNormalY` defaulting to local `(0, -1)` rotated by `Angle`, and `OneWayMargin`) so dynamic bodies and CCD sweeps land on the blocking face (accounting for relative velocity on moving platforms) while passing cleanly from behind without snapping mid-overlap.
- **Pair exceptions**: call `RigidWorld.IgnoreCollision(a, b)` / `AllowCollision(a, b)` / `IsCollisionIgnored(a, b)` to suppress or re-enable contacts, CCD, and sensor overlaps for specific body pairs. Exceptions wake affected sleeping islands, clean up automatically on `RemoveBody`, and persist across snapshots.
- **Deterministic hooks**: assign `RigidWorld.ShouldCollide func(a, b *RigidBody) bool` (called in canonical `RigidWorld.Bodies` index order across contacts, CCD, and sensors) to filter pairs dynamically, and `RigidWorld.PreSolve func(*PreSolveContact)` to inspect manifolds before solving, suppress a contact with `c.Disable()`, or apply sanitized per-step `Friction`, `Restitution`, and `TangentSpeed` (conveyor-belt) overrides.

## Snapshots, Rollback, and Cross-Architecture Determinism

`World` and `RigidWorld` support full state snapshots and bit-exact determinism across CPU architectures (amd64 and arm64):

- **`Save() / Restore(snap) / Checksum()`**: `World.Save()` returns a versioned `WorldSnapshot` (`SnapshotVersion`) capturing gravity, tile grid, bodies (including directional `OneWay` fields), ignored body pairs, triggers, and per-trigger body and trigger-to-trigger overlap tracking state. `RigidWorld.Save()` returns a `RigidWorldSnapshot` capturing gravity, solver settings, bodies (including pending force/torque accumulators, gravity-scale flags, `LockRotation`, per-body `AllowSleep`, custom `CenterOfMass`, `OneWay` fields, `DetectSensors`, sleep state and timers, and the local-space geometry the solver rotates for `Polygon`, `Capsule`, `Segment`, `Chain`, and `Compound` shapes), kinematic and sensor flags and kinematic targets, ignored body pairs and active one-way pass-through pairs, the warm-start contact cache (including compound child indices), a `*Grid` `Tiles` with its tile settings, the contact and sensor overlap state behind `ContactEvents` and `SensorEvents`, sleep settings, triggers/areas, joint-break events, and all built-in joints (`DistanceJoint` including rope/range mode, `SpringJoint`, `RevoluteJoint`, `PrismaticJoint`, `WeldJoint`, `WheelJoint`, `MouseJoint`, `MotorJoint`, `FrictionJoint`, `GearJoint`, and `PulleyJoint`, with their limits, motors, position drives, springs, reaction impulses, and break thresholds; see [2D Rigid Bodies & Joints](physics2d-rigid.md)).
- **JSON-serializable plain text**: `WorldSnapshot` and `RigidWorldSnapshot` marshal cleanly with `encoding/json` without `encoding/gob` or custom binary layouts.
- **In-place pointer & callback preservation**: `Restore` matches live `*Body`, `*RigidBody`, `*Trigger`, and `Joint` pointers strictly by identity—using each body or trigger's non-zero `ID`, or a monotonic internal ID assigned by the world on add/save when `ID` is `0` (and for joints)—never by slice index. Adding or removing bodies, triggers, or joints between `Save` and `Restore` is safe: surviving pointers keep their own state, `UserData`, and trigger callbacks (`OnEnter`/`OnStay`/`OnExit`, `OnTriggerEnter`/`OnTriggerStay`/`OnTriggerExit`) without aliasing another entity, pointers not present in the snapshot are detached from the world, and snapshot entries with no live pointer allocate fresh handles (`UserData == nil`). To re-bind gameplay entities to re-created bodies or triggers after a rollback removes and restores them, assign a stable non-zero `ID` (or `Tag`) and scan `World.Bodies` / `RigidWorld.Bodies` (or `Triggers`) for entries whose `UserData == nil`.
- **Cross-architecture determinism**: all stepped solver, integration, joint, narrowphase, and area paths, as well as `SoftWorld`'s XPBD step, `CharacterBody` movement, `MoveAndSlide` and tile queries, avoid arm64 fused multiply-add (`FMADD`/`FMSUB`) contraction and FMA-using standard library transcendentals, so saving at step 100, stepping to 200, restoring, and re-stepping produces bit-identical positions, velocities, contacts, events, and `Checksum()` values on both amd64 and arm64.

```go
snap := rigidWorld.Save()
hashAtSave := rigidWorld.Checksum()

// Persist or transmit as plain-text JSON (or keep in a rollback ring buffer):
raw, _ := json.Marshal(snap)

// Later, restore and re-simulate bit-identically:
var restored physics.RigidWorldSnapshot
_ = json.Unmarshal(raw, &restored)
if err := rigidWorld.Restore(restored); err != nil {
	return err
}
_ = hashAtSave
```

## Authoring in scene files

2D physics bodies, colliders, triggers, and joints can be authored directly in `*.scene.yaml` files using the built-in `body2d`, `collider2d`, `trigger2d`, and `joint2d` components from [`sceneformat`](editor.md#built-in-physics-components-817), with project-wide gravity, solver iterations, and named collision layers configured under `physics:` in [`game.yaml`](project.md). `body2d` supports `bullet` continuous collision detection and static conveyor surface velocities (`surfaceVX`, `surfaceVY`, `surfaceAngularVel`), `collider2d` supports `oneWay` platforms, `trigger2d` supports area overrides (`areaPriority`, directional and radial `pointGravity`, linear/angular damping, and Archimedes fluid buoyancy/drag/flow), and `joint2d` supports all seven 2D joint kinds (`revolute`, `distance`, `rope`, `spring`, `prismatic`, `weld`, `wheel`) with limits, motors, softness, and `break` signals. Calling `sceneformat.BuildPhysics(built, gameProject.PhysicsSettings(), lib)` constructs the matching `physics.World` and `physics.RigidWorld`, resolves named `layer` and `mask` lists against `physics.layers`, applies optional `*.physics.yaml` resources, and steps bodies, joints, and triggers in sync with `BuiltScene` (including automatically during editor Play mode).

### Scene collider shapes

Scene `collider2d` and `trigger2d` components accept `capsule` and `segment` shapes with endpoint fields `x1`, `y1`, `x2`, `y2`, plus the existing box and circle shapes. The endpoints are relative to the object's origin plus `offsetX` and `offsetY` and scale with the object; a capsule's radius is `radius`. `BuildPhysics` refuses a capsule without a positive radius, a segment whose endpoints coincide, and a segment on a `dynamic` `body2d`, since a segment has no area to give it mass. A capsule or segment body follows its object as a box or circle does.

A `polygon` takes its outline from `points`, a list of `[x, y]` pairs placed and scaled like the endpoints: at least 3 points in either winding, consecutive points distinct, and no edge touching or crossing another. A convex outline of at most `MaxPolygonVertices` points is one shape; any other is split into convex pieces of at most that many vertices, which collide as one outline: a trigger fires once per body however many pieces it overlaps, and the pieces move with their object, turning together about the outline's centroid in the rigid world. A rigid body holds one convex shape, so `BuildPhysics` refuses a polygon that splits on a `dynamic` body or a `platform` controller, and an `InstancePool` refuses one too. On `collider2d`, a `chain` runs through `points`, at least 2 and consecutive points distinct, and closes back to its first point when `loop` is true, which then needs at least 3; it maps to `physics.ChainShape`, so a body slides or rolls along it without catching on its vertices. Like a segment, a chain cannot sit on a `dynamic` body, and it cannot be a trigger.

### Floor-aware sliding

`physics.MoveOptions.FloorSnapLength` keeps a walking body on the floor as it goes down a slope or over a small step: when the body was `Grounded` before the call, is not moving up, and the step ends without a floor contact, `World.MoveAndSlideWith` sweeps it up to that far down (against `UpX`/`UpY`) from where the step ended and leaves it on the floor it lands on. Pair it with `FloorStopOnSlope`, `FloorConstantSpeed`, `FloorBlockOnWall`, `SafeMargin`, `PlatformOnLeave`, `CollideKinematicRigid`, and `PushDynamicRigid` for full 2D platformer and action-game character movement; a jump is never snapped back, a floor farther than the length is left alone, and `MotionFloating` ignores floor-only options. `SlideResult.RealVelocity`, `LastMotion`, and `PlatformVelocity` expose the resolved velocity, total step displacement, and floor surface velocity without inspecting the body.
