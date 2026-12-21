---
title: 2D Rigid Bodies & Joints
description: Rigid bodies, joints, ropes and how the 2D solver behaves.
group: 2D Games
order: 50
---

This document records the design decision for 2D rigid-body dynamics in `github.com/nsgo-dev/nsgo-game/pkg/physics` ([#320](https://github.com/nsgo-dev/nsgo-game/issues/320), [#321](https://github.com/nsgo-dev/nsgo-game/issues/321), [#322](https://github.com/nsgo-dev/nsgo-game/issues/322), [#804](https://github.com/nsgo-dev/nsgo-game/issues/804), [#805](https://github.com/nsgo-dev/nsgo-game/issues/805), [#1710](https://github.com/nsgo-dev/nsgo-game/issues/1710), [#1714](https://github.com/nsgo-dev/nsgo-game/issues/1714)). The [physics2d template](template-physics2d.md) is a complete physics puzzle built on it.

## Decision

Implement a lightweight, pure-Go, deterministic 2D rigid-body and constraint solver (`RigidWorld`, `RigidBody`, and `Joint` types) directly inside `pkg/physics`, rather than binding a C/C++ physics engine (such as Box2D or Chipmunk2D) via cgo or taking on an external Go dependency.

## Rationale

1. **Zero cgo and zero third-party dependencies**: NSGo games target macOS, iOS, Windows, Linux, Android, and Web (WASM). Wrapping Box2D or Chipmunk via cgo adds C/C++ cross-compilation toolchains, platform-specific static libraries, and WASM bridging complexity. A pure-Go solver builds identically on every target with standard `go tool nsgo`.
2. **Determinism on fixed steps**: `gameloop.Loop` steps gameplay at a fixed `dt`. Keeping the solver free of map iteration, background threads, and platform-specific C math libraries ensures identical inputs produce repeatable simulation trajectories across runs and targets.
3. **Unified coordinate system and types**: `RigidBody` reuses `Shape` (`Box`, `Circle`, `Polygon`, `Capsule`, `Segment`, `Chain`, and `Compound`), `LayerMask`, and NSGo's screen-space coordinates (+X right, +Y down, clockwise radians) directly, avoiding translation layers between kinematic physics, queries, sprites, and rigid bodies.
4. **Right-sized for 2D games**: Most 2D NSGo games need arcade dynamics—falling crates, stacks, projectiles, ragdolls, pendulums, ropes, and spring suspensions—rather than a full industrial CAD solver.

## Solver Design

- **Integration & substepping**: Symplectic (semi-implicit) Euler split across `RigidWorld.Substeps` substeps (defaulting to `DefaultSubsteps` = 4). Collision detection runs once per step; within each substep (`subH = dt / substeps`), velocities integrate under gravity, forces and damping, contacts and joints are solved using contact separations updated from each body's substep delta, positions and angles advance, and a relaxation pass settles velocities against the updated poses. `RevoluteJoint` anchors that form a tree are solved together in linear time over its spanning forest, a `RevoluteJoint` closing a loop and the other joints are solved one by one in alternating order, and the drift of `RevoluteJoint`, `DistanceJoint`, `PulleyJoint`, and `GearJoint` is closed by push-out pseudo-velocities like contact overlap instead of moving bodies directly. `RigidWorld.EnablePositionCleanup` (off by default) adds four non-linear position passes over the awake joints after the last substep. The deterministic long-chain checks cover 20- and 40-link hanging and swinging chains plus a 100:1 end-mass chain, and measure peak stretch throughout the run so transient drift cannot hide behind a stable final pose.
- **Broadphase**: persistent dual-tree dynamic AABB broadphase with a persistent sorted fat-AABB pair cache. Static and sleeping non-sensor bodies live in a separate static tree built top-down as a balanced BVH and are never tested against each other or rebuilt while stationary. Active bodies (awake dynamic, kinematic, and sensor bodies) live in an SAH/AVL-balanced dynamic AABB tree with enlarged (`2 px`) boxes and predictive (`2×` displacement) motion expansion, so bodies staying inside their fat box incur zero tree updates and zero sorting. Only bodies that move outside their fat box or change trees are queried to incrementally update the sorted deduplicated fat-pair list, which is then filtered by exact strict tight-AABB overlap and `LayerMask` rules. That produces the exact same candidate pairs and ascending `(i, j)` order as the brute-force double loop for all active bodies, without rebuilding static/sleeping proxies or degenerating on tall stacked columns.
- **Parallel island solving**: setting `RigidWorld.Workers` to a value greater than 1 solves independent constraint islands (connected components of awake dynamic bodies linked by contacts or joints; static and kinematic bodies do not merge islands) concurrently across worker goroutines using contiguous island partitioning and worker-local manifold buffers. Because islands own disjoint bodies, manifolds, joints, and joint-tree edges, results are bit-identical to `Workers <= 1` (the default) and `Workers` is excluded from `Checksum` and snapshots.
- **Contact generation**: Narrow-phase handles Circle–Circle, Circle–OBB, and OBB–OBB (2D SAT with Sutherland–Hodgman clipping to produce up to 2 contact points so flat box stacks remain stable). Every pair involving a polygon, capsule, segment or chain treats both shapes as rounded hulls, a convex core plus a radius, and runs the same SAT and clipping on the cores, as Box2D's `b2CollidePolygons` does: up to 2 points for faces lying on faces, one point otherwise. A chain yields one manifold per touching segment and drops the normals its interior vertices would wrongly add, so bodies slide and roll across its seams. A `Compound` shape tests every eligible child pair (`childA × childB`), honoring per-child `Layer`/`Mask`, `Friction`/`HasFriction`, `Restitution`/`HasRestitution`, and `Sensor` (skipping sensor children in solid contact generation and CCD while emitting `SensorEvent`s), and keys warm-start contact cache entries by `(bodyA, bodyB, sub, childA, childB, feature)` so multi-fixture contacts never clobber one another. A manifold of two overlapping shapes also keeps a clipped point that is still up to 1 px apart, which the solver lets close before pushing, so a box resting a hair off level keeps both corners in contact instead of rocking from one to the other. Every point carries a feature id naming the reference face and the incident vertex or clipping plane it came from, and the reference face only changes when another face separates clearly more, so the same physical contact keeps its id from step to step.
- **Velocity resolution & relaxation**: Sequential impulse solver distributing `RigidWorld.SolverIterations` (defaulting to 10) across `RigidWorld.Substeps` substeps (`ceil(iters / substeps)` velocity sweeps in alternating order per substep), with a 2×2 block LCP for 2-point contacts so flat stacks stay symmetric, accumulated normal and Coulomb friction clamping, and a coupled 2-manifold block pass for dynamic bodies pinched between high-mass-ratio contacts so heavy-on-light stacks (100:1, 1000:1) converge without mass scaling or shock propagation. Solving is warm-started per substep: the normal and friction impulses each contact point ends the final substep with are cached per pair of bodies, manifold and feature id, scaled by the ratio of step lengths, and applied before the first substep, then refreshed across later substeps. After position integration, each substep runs a bias-free velocity relaxation pass in alternating order. Restitution (with a velocity threshold to prevent micro-bouncing in resting stacks) is applied once after the final substep.
- **Soft contact push-out**: Within each substep, residual overlap beyond slop (`0.01` px) is resolved softly at the contact points into per-body linear and angular pseudo-velocities (using implicit-Euler spring softness derived from `subH` and capped push speed) before position integration, then discarded so overlap resolves with proper torque response and without injecting artificial bounce into body velocities.
- **Continuous collision**: after positions are integrated, a dynamic body is swept from its start pose to its end pose against the static bodies and tiles its path crosses when any point of it moved farther than half its thickness that step, or always when it is a `Bullet`; a `Bullet` is swept against dynamic and kinematic bodies too, interpolating both bodies' poses across the step. Conservative advancement finds the time of impact, the earliest impact moves the body (and a moved dynamic target it struck) back to it, and the relative velocity into the surface is removed at every point where its face meets the surface there, the tiles of a flat floor included, with the same restitution the contact solver applies, so a box landing flat stays flat and comes to rest and a bullet transfers momentum to a dynamic target. The impact begins a contact that reports the speed it struck at. A static surface the body rests on at the start of the step does not stop it, and neither does a static piece lying wholly behind that surface, such as the next tile of a tiled floor or the next segment of a flat chain, so a body sliding fast along the ground keeps its speed over the seams. A body fired at a surface it already touches, with no contact with it yet, stops where it is; one pivoting on a surface it touches, its center driven in but not the point it touches, such as a thin body landing on a corner, keeps turning until another of its points strikes the surface instead of freezing in place. An impact that would leave a body that is not a `Bullet` only shallowly inside a static shape is left to the regular contacts. Non-bullet dynamic bodies are not swept against each other.
- **Sleeping**: a dynamic body moving slower than `SleepLinearThreshold` (2 px/s) and turning slower than `SleepAngularThreshold` (2°/s), both in velocity and in substep displacement (with negligible push-out speed), accumulates rest time. The bodies linked by this step's contacts, active touching pairs and joints form an island, and once every body of an island has rested for `TimeToSleep` (0.5 s) the whole island sleeps: its velocities are zeroed and the world neither integrates nor solves it, nor tests contacts between sleeping and static bodies. A sleeping body wakes, with the rest of its island, on `Wake`, a force, torque or impulse, a change to its pose or velocity, a contact with an awake body, a joint to an awake body, the removal or movement of a body it rests on, or a change to the gravity, damping or fluid it rests in. A body that a `MouseJoint` or `MotorJoint` holds, or that a joint with its motor or position drive on drives, stays awake while the drive is on, so writing a new `Target`, `LinearOffset`/`AngularOffset`, `MotorSpeed` or `DriveTarget` takes effect on the next step. `RigidBody.Sleeping` reports the state and `RigidWorld.DisableSleep` turns it off.
- **Joints**:
  - `DistanceJoint` (`NewDistanceJoint`, `NewRopeJoint`): fixed-length rod constraint with optional `Stiffness`, XPBD `Compliance`, or `Softness` (a `JointSoftness` spring with `Hertz` and `DampingRatio`; `Hertz` <= 0 keeps the rod rigid), plus unilateral rope / max-distance mode (`MaxOnly: true`) and slack range mode (`[MinLength, MaxLength]`).
  - `SpringJoint` (`NewSpringJoint`): damped Hooke's law spring using unconditionally stable implicit impulse integration.
  - `RevoluteJoint` (`NewRevoluteJoint`): 2-DOF pin/hinge constraint using a 2×2 effective-mass block matrix and optional `Softness` (`JointSoftness`) for a springy pin, with optional angular limits (`EnableLimit`, `LowerAngle`, `UpperAngle`), angular velocity motor (`EnableMotor`, `MotorSpeed`, `MaxMotorTorque`), angular position spring-damper servo drive (`EnableDrive`, `DriveTarget`, `DriveStiffness`, `DriveDamping`, `DriveMax`; wraps shortest path when unlimited, unwrapped inside limits), and `JointAngle()` / `JointSpeed()` readouts.
  - `PrismaticJoint` (`NewPrismaticJoint`): 1-DOF linear slider along `LocalAxisA` with locked relative rotation (`ReferenceAngle`), optional translation limits (`EnableLimit`, `LowerTranslation`, `UpperTranslation`), linear velocity motor (`EnableMotor`, `MotorSpeed`, `MaxMotorForce`), linear position spring-damper servo drive (`EnableDrive`, `DriveTarget`, `DriveStiffness`, `DriveDamping`, `DriveMax`), and `JointTranslation()` / `JointSpeed()` readouts.
  - `WeldJoint` (`NewWeldJoint`): 3-DOF rigid weld solved with a coupled 3×3 block matrix, or a soft damped spring pose lock via `FrequencyHz`/`DampingRatio` (or direct `Stiffness`/`Damping`).
  - `WheelJoint` (`NewWheelJoint`): 2D vehicle suspension constraining a wheel hub along `LocalAxisA` with a soft suspension spring (`FrequencyHz`/`DampingRatio` or `Stiffness`/`Damping`), optional suspension travel limits (`EnableLimit`, `LowerTranslation`, `UpperTranslation`), and a rotational drive motor (`EnableMotor`, `MotorSpeed`, `MaxMotorTorque`).
  - `MouseJoint` (`NewMouseJoint`): single-body target joint pulling `Anchor` toward a settable world `Target` (`SetTarget`) with a damped spring capped at `MaxForce`.
  - `MotorJoint` (`NewMotorJoint`): drives body B toward a target `LinearOffset` (in A's local frame) and `AngularOffset` with `CorrectionFactor` bounded by `MaxForce` and `MaxTorque`.
  - `FrictionJoint` (`NewFrictionJoint`): bounded 2D linear and angular dry friction (`MaxForce`, `MaxTorque`) at local anchors `AnchorA` / `AnchorB` for top-down ground friction and rotational drag; lets resting bodies sleep.
  - `GearJoint` (`NewGearJoint`): couples two `RevoluteJoint` or `PrismaticJoint` constraints so `coord1 + Ratio * coord2 == Constant` across all four combinations, merging all up to four connected bodies into one sleep and parallel-solver island and deactivating cleanly when a sub-joint is invalid, broken, or removed.
  - `PulleyJoint` (`NewPulleyJoint`): connects two local anchors to fixed world `GroundAnchorA` / `GroundAnchorB` enforcing `lengthA + Ratio * lengthB == Constant` (balancing counterweights when `mB == Ratio * mA`), with `CurrentLengthA()` / `CurrentLengthB()` readouts and safe zero-length handling.
  - **Connected collisions, reactions, and breaking**: two-body joints (and `GearJoint` between its geared bodies) disable contact between their connected bodies by default (`CollideConnected: false`). Every built-in joint tracks per-step `ReactionForce() (fx, fy float32)`, `ReactionTorque() float32`, and `Broken() bool`, and supports optional `BreakForce` / `BreakTorque` thresholds. Joints that exceed a threshold are removed deterministically in insertion order before positional correction and reported via `RigidWorld.JointBreakEvents()` and `RigidWorld.OnJointBreak`.

## Trade-offs & Scope

- **Supported shapes**: oriented `Box` and `Circle`, convex `Polygon` (up to 8 vertices, optionally rounded), `Capsule`, and multi-fixture `Compound` (including concave dynamic bodies built with `CompoundShape` or `ConcavePolygonShape` via `DecomposePolygon`) for dynamic bodies, and `Segment` and `Chain` for static ones. Concave terrain can use a `Chain` or a static `Compound`.
- **Continuous collision**: non-bullet fast bodies are swept against static bodies and tiles only, so a non-bullet can still pass through a thin dynamic or kinematic body; set `Bullet` on projectiles and other fast bodies that must stop at thin dynamic or kinematic targets as well as static geometry. An impact ends the body's motion for that step rather than spending the rest of it sliding along the surface.
- **Sleeping**: an island sleeps as a whole, so one body kept moving (a character pushing against a pile, a body under a constant `ApplyForce`) keeps every body it touches awake. A body moved in place by setting its fields wakes on the next step; changing the shape of a sleeping body does not wake it, so call `Wake` after editing one.
- **Scale**: the broadphase and sleeping keep a step proportional to the awake bodies and their contacts. In the performance scenario (`BenchmarkRigidWorld500Bodies` and `BenchmarkRigidWorld500BodiesPacked`), 500 boxes, circles, polygons and capsules falling into a bin take about 2 ms a step while they fall and 5 to 6 ms once the pile is packed and still awake, on one core of a Ryzen 9 3900X running Linux, inside the 16.7 ms of a 60 fps frame. Games requiring large-scale multi-thousand-body simulations can integrate a dedicated physics engine alongside `github.com/nsgo-dev/nsgo-game`.

## Kinematic bodies, sensors, tiles and contact events

- **Kinematic bodies**: `RigidBody.Kinematic` makes a body move only as it is told, by `VX`, `VY` and `AngularVel` (with no gravity, force, damping or area effect) or by `SetTargetPose(x, y, angle)`, which gives the body the velocity that reaches the pose in the next step and lands it exactly there, the way an animation drives a moving platform; a body given no new target stops. The solver treats it as having infinite mass, so it pushes the dynamic bodies in its way and carries the ones resting on it by friction, and nothing moves it. It never collides with static or other kinematic bodies or with tiles, never sleeps, and keeps the bodies it moves against awake. Assigning `X` and `Y` directly teleports it: bodies it lands in, asleep or awake, are pushed out but not given its motion. A kinematic body never uses its mass, but `NewRigidBox`, `NewRigidCircle` and `NewRigidBody` make a body with a mass that is not positive static, and `Static` wins over `Kinematic`, so build it with a positive mass, as below, or clear `Static` after building it with zero.
- **Sensors**: `RigidBody.Sensor` makes a body of any kind detect overlaps instead of colliding. After each step, `RigidWorld.SensorEvents()` (and `OnSensor`) lists the bodies that began or ended overlapping a sensor at their final poses. A sensor never detects another sensor, and `World.MoveAndSlide` ignores static sensors.
- **Tiles**: `RigidWorld.Tiles` takes any `TileGrid`, the same interface `World` and `MoveAndSlide` use. Each `TileSolid` cell collides with dynamic bodies as a box, and each `TileOneWay` cell as its top face only, catching a body that comes down onto it and letting one from below or the side pass. A face that a neighbouring solid tile covers never pushes: a contact leaning into it is clipped against the tile's open face instead, as a chain does at a flat vertex, so boxes slide and circles and capsules roll across tiled floors without catching on seams. Coplanar faces of adjacent tiles on one flat surface merge into a single 2-point manifold for the solver while keeping each touched tile recorded for wake-on-removal. `TileLayer` and `TileMask` filter tiles like a body's layers, `TileFriction` (zero means `DefaultTileFriction`, 0.4; negative is frictionless) and `TileRestitution` set their material, fast bodies are swept against them like any static body, and a sleeping body wakes when the tile under it is removed or the grid is moved or resized.
- **Queries**: `RigidWorld.Raycast`, `RaycastFirst`, `QueryPoint` and `QueryOverlap` see each body at its true pose (`RigidBody.WorldShape`, a turned box as a polygon), and all but `QueryPoint`, which returns bodies only (read a tile with `TileFlagsAt`), see the tiles too. They return the `RaycastHit` and `OverlapHit` types of `World`'s queries with `RigidBody` set. `ShapeCast`, `ShapeCastAll` and their `With` forms sweep a shape against the same bodies and tiles. `QueryMask` selects bodies, sensors (`QuerySensors`, which `QueryAll` and a zero mask leave out; `QuerySensors` alone selects only sensors, in `ShapeCastOptions.QueryMask` too), solid and one-way tiles, and a `LayerMask` filters bodies by layer but never the tiles, whose `TileLayer` and `TileMask` only decide what they collide with. A ray with an end that is not finite hits nothing. Hits come in a fixed order: by distance for rays and shape casts, bodies in `Bodies` order before tiles in row-major order for overlaps and for ties. Unlike `World`, whose `Raycast`, `RaycastFirst`, `QueryPoint` and `QueryOverlap` leave the layer mask to `Layer` variants, the `RigidWorld` queries take the `QueryMask` and `LayerMask` as arguments, zero meaning all, because a rigid world also needs the mask to reach sensors; code moved between the two adds or drops those arguments.
- **Contact events**: after each step, `RigidWorld.ContactEvents()` (and `OnContact`) lists the contacts that began, with their point, normal and `ApproachSpeed`, the speed at which the two closed before the step resolved the contact, and the contacts that ended because the bodies moved more than 0.25 px apart, one left the world or became a sensor, or both became static or kinematic. The normal points from `BodyA` toward `BodyB`, the opposite of `physics3d.ContactEvent`, whose normal points from `BodyB` toward `BodyA`. A body touching any number of tiles counts as one contact with the tiles, so a crate sliding over a tiled floor begins touching it once. A contact begins when the step first finds the bodies overlapping, or when continuous collision stops a fast body at a surface, and ends on the first step that finds them more than 0.25 px apart; contacts between bodies that are asleep carry over, so a resting pile reports nothing. Begin events come in the order the step finds contacts (pairs in `Bodies` order, then each body with the tiles), followed by end events, then the begin events of fast bodies stopped by continuous collision in `Bodies` order, so the same inputs give the same events in the same order on every run and after `Save` and `Restore`.
- **Snapshots**: `RigidBodySnapshot` holds `Kinematic`, `Sensor` and a pending or last target, and `RigidWorldSnapshot` holds `Substeps`, `EnablePositionCleanup`, the `Softness` of distance and revolute joints, position drives on revolute and prismatic joints, all built-in joints including `MotorJoint`, `FrictionJoint`, `GearJoint` (preserving sub-joint references regardless of slice order) and `PulleyJoint`, a `*Grid` `Tiles` (`GridSnapshot` keeps the grid's origin too), the tile settings, tile and compound child-indexed entries of the contact cache, and the contacts and sensor overlaps the next step compares its own with. `Restore` validates the full snapshot before mutating the world and clears `ContactEvents` and `SensorEvents`. Tiles of another `TileGrid` type cannot be saved: the snapshot records only that they were there (`CustomTiles`), and `Restore` keeps the caller's `Tiles`, while it clears `Tiles` for a snapshot of a world that had none. `SnapshotVersion` is 7; `Restore` still reads versions 1 through 6 (version 1 snapshots hold no contacts to compare with, so the first step after restoring one reports a `ContactBegin` for every contact already touching, and snapshots before version 4 restore with `Substeps` = 0, meaning `DefaultSubsteps`). `Checksum` covers them all.

```go
level := physics.NewGrid(40, 12, 16, 16)
level.FillRect(0, 10, 40, 1, physics.TileSolid)
w := &physics.RigidWorld{GravityY: 600, Tiles: level}

lift := physics.NewRigidBox(100, 120, 96, 12, 1)
lift.Kinematic = true
crate := physics.NewRigidBox(100, 90, 20, 20, 1)
w.AddBody(lift, crate)
w.OnContact = func(ev physics.ContactEvent) {
	if ev.Kind == physics.ContactBegin && ev.ApproachSpeed > 200 {
		playThud(ev.Point, ev.ApproachSpeed)
	}
}

// Each fixed step, the lift follows its animation and carries the crate.
lift.SetTargetPose(liftX(t), 120, 0)
w.Step(dt)

if hit, ok := w.RaycastFirst(eye, target, physics.QueryAll, 0); ok && hit.RigidBody == crate {
	// The crate is in sight, at hit.Point, facing (hit.NormalX, hit.NormalY).
}
```

## Sleeping and fast bodies

```go
w := &physics.RigidWorld{GravityY: 600}
floor := physics.NewStaticRigidBox(100, 110, 400, 20)
crate := physics.NewRigidBox(100, 90, 20, 20, 1)
shot := physics.NewRigidCircle(0, 0, 4, 0.1)
shot.Bullet = true // swept against static, dynamic and kinematic bodies on every step
w.AddBody(floor, crate, shot)

// ... after half a second at rest:
if crate.Sleeping() {
	crate.ApplyImpulse(0, -100) // wakes it and every body it touches
}
```

## Bodies from any shape

`NewRigidBody(shape, mass)` places the body's center of mass at `shape.Centroid()` and takes its inertia from `shape.MomentOfInertia(mass)`; `NewStaticRigidBody(shape)` makes level geometry. A `Box` or `Circle` gives the same body as `NewRigidBox` or `NewRigidCircle`. Segments and chains have no area, so their bodies are always static.

A polygon, capsule, segment, chain, or compound body keeps its shape in local coordinates and writes `Shape` back rotated by `Angle` after each step, so `World` queries, triggers and `DrawShape` see it at its true pose. A polygon, capsule, or compound assigned to `Shape`, in a struct literal or between steps, stays where it is drawn: the next step moves `X` and `Y` to its centroid (for a `Compound`, the solid-child center of mass from `ComputeCompoundMassProperties`, excluding `Sensor` children), so the body turns about its center of mass, and recomputes an `Inertia` the body derived itself using the parallel-axis theorem (an `Inertia` you set to another value is kept). A segment or chain is anchored at the current `X` and `Y`.

```go
ramp, _ := physics.NewPolygon([]core.Point{{X: 0, Y: 50}, {X: 0, Y: 200}, {X: 300, Y: 200}}, 0)
rw.AddBody(physics.NewStaticRigidBody(physics.PolygonShape(ramp)))
crate := physics.NewRigidBody(physics.PolygonShape(physics.NewBoxPolygon(64.5, 70.6, 20, 20, 0.4636)), 1)
rw.AddBody(crate) // slides down the ramp
```

## Example

```go
var rw physics.RigidWorld
rw.GravityY = 600

floor := physics.NewStaticRigidBox(160, 220, 320, 20)
crate := physics.NewRigidBox(160, 100, 32, 32, 1)
pendulum := physics.NewRigidCircle(240, 140, 12, 1)
pivot := physics.NewStaticRigidBox(240, 60, 8, 8)

rw.AddBody(floor, crate, pendulum, pivot)
rope := physics.NewRopeJoint(pivot, pendulum, core.Point{}, core.Point{}, 80)
rope.BreakForce = 4000
rw.AddJoint(rope)
rw.OnJointBreak = func(ev physics.JointBreakEvent) {
	// Handle detached rope or destructible link deterministically.
	_ = ev
}

loop := &gameloop.Loop{
	Rate: 60,
	Update: func(dt time.Duration) {
		rw.Step(dt)
	},
}
```

### Performance regression benchmarks

The solver performs persistent broadphase candidate generation and narrow-phase contact detection once per `RigidWorld.Step`, then reuses the prepared manifolds across substeps. `rigid_perf_test.go` includes the 2,000-box pile (single-core and 8-worker), a 10,000-box active pile, a 10,000-body awake sparse field, a 10,000-static-body scene, and a settled 2,000-box sleeping world, gated in `tools/benchmarks/baseline.yaml` so broadphase and solver regressions remain visible in CI. Static and sleeping islands stay in the static tree and skip integration, solving, and pair queries with zero steady-state allocations while preserving the deterministic pair order and contact cache.
