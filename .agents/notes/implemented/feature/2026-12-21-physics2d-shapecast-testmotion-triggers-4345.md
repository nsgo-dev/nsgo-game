# Agent Note: 2D All-Shape ShapeCast, Query Options, TileLayers, TestMotion/MoveAndCollide, and Trigger/Sensor Overlaps

Status: implemented

## Problem

`pkg/physics` had five spatial-query and overlap gaps compared to 3D `pkg/physics3d` and Godot 4's 2D physics queries (#4345):

- `ShapeCast` could not sweep `ShapeSegment` or `ShapeChain` against area shapes and had no `IgnoreInitialOverlap` or multi-body exclusion slices on `ShapeCastOptions`.
- `RigidWorld.QueryOverlap`, `RigidWorld.Raycast*`, `RigidWorld.ShapeCast*`, and `World.ShapeCast*` inspected only `Tiles` and silently ignored `TileLayers` (and per-cell `TileGridCellLayers`).
- Raycasts always reported `T == 0` hits when starting inside a shape or solid tile with no `HitFromInside` toggle, and point/overlap/raycast queries lacked option structs with multi-body exclusions (`ExcludeBodies` / `ExcludeRigidBodies`).
- `World` offered only full-step mutating `MoveAndSlide*`, with no non-mutating `TestMotion` clearance check or single-hit `MoveAndCollide` helper.
- `World.StepTriggers` tested triggers only against `Bodies` (no trigger-to-trigger overlaps), and `RigidWorld.updateSensorEvents` unconditionally skipped sensor-vs-sensor pairs.

## Decision

Extending [2D shape casts](./2026-11-25-physics-shape-casts.md) and [World.MoveAndSlide](./2026-11-25-physics-world-move-and-slide.md):

### All-shape 2D ShapeCast (`shapecast.go`)

- `sweepShapeVsShapeOpt` keeps analytic fast paths for `Box`/`Circle`/OBB pairs and routes all remaining shape combinations (`Polygon`, `Capsule`, `Segment`, `Chain`, `Compound`) through `sweepHullVsShape` (from `slide.go`), inheriting Minkowski-difference TOI sweeps and `filterChainSweepNormal` ghost-vertex filtering.
- Sweeping a zero-area `ShapeSegment` or `ShapeChain` against an area shape (`Box`, `Circle`, `Polygon`, `Capsule`) runs the symmetric reverse sweep of `target` by `(-dx, -dy)` against stationary `moving`, negates the returned normal, and shifts the contact point back by `+(dx*t, dy*t)`. Segment-vs-segment and chain-vs-segment pairs miss cleanly, matching `TestShapes`.
- `ShapeCastOptions` gains `ExcludeBodies`, `ExcludeRigidBodies`, and `IgnoreInitialOverlap` (zero value `false` preserves existing `Fraction == 0` initial-overlap hits for all existing `ShapeCastWith` callers).

### Consistent `TileLayers` and query options (`world.go`, `rigid_query.go`, `raycast_convex.go`, `raycast_shape.go`, `shapecast.go`)

- `RaycastOptions` (`QueryMask`, `LayerMask`, `HitFromInside`, `IgnoreBody`, `IgnoreRigidBody`, `ExcludeBodies`, `ExcludeRigidBodies`) and `QueryOptions` (`QueryMask`, `LayerMask`, `IgnoreBody`, `IgnoreRigidBody`, `ExcludeBodies`, `ExcludeRigidBodies`) back new `*With` methods on `World` (`RaycastWith`, `RaycastFirstWith`, `QueryOverlapWith`, `QueryPointWith`), `RigidWorld` (`RaycastWith`, `RaycastFirstWith`, `QueryOverlapWith`, `QueryPointWith`), and standalone `RaycastShapeWith`.
- Existing `Raycast`, `RaycastLayer`, `RaycastFirst`, `RaycastFirstLayer`, and `RaycastShape` pass `HitFromInside: true` to stay 100% backward compatible, while `*With` raycasts use `opts.HitFromInside` (zero value `false`, matching `pkg/physics3d.RaycastOptions`).
- When `HitFromInside` is `false`, rays starting strictly inside a shape skip that shape, and tile DDA rays starting strictly inside a solid tile pass through contiguous starting solid tiles until exiting into air before hitting subsequent solid tiles.
- All `World` and `RigidWorld` overlap, raycast, and shape-cast queries inspect both `Tiles` and `TileLayers`, filtering each layer by `TileGridLayers` and each cell by `TileGridCellLayers` while preserving `TileOneWay` and occluded-seam filtering.

### Non-mutating `World.TestMotion` and single-hit `World.MoveAndCollide` (`test_motion.go`, `slide.go`)

- `World.TestMotion(body, dx, dy, opts...) (TestMotionResult, bool)` and `World.MoveAndCollide(body, dx, dy, opts...) (TestMotionResult, bool)` share `testMotionCore`: depenetration recovery against solid colliders (via `deepestSolidOverlapHit` with full contact metadata), residual-overlap detection when wedged, single-hit sweep via `sweepAll` against `Bodies`, static `RigidWorld`/`MoveOptions.RigidBodies`, `Tiles`, and `TileLayers` (honoring `IgnoreCollision`, `OneWay`, `Exclude`, and compound child layers/sensors), and optional `MoveOptions.SafeMargin` and `MoveOptions.RecoveryAsCollision`.
- `TestMotion` never mutates `body` or `w`; `MoveAndCollide` translates `body` by `Recovery + Travel` without sliding or altering velocity/surface flags, returning the exact same `(TestMotionResult, bool)`.

### Trigger-to-trigger and opt-in sensor-to-sensor overlaps (`trigger.go`, `compound.go`, `rigid.go`, `rigid_broadphase.go`, `rigid_events.go`, `snapshot.go`)

- `Trigger` gains `OnTriggerEnter`, `OnTriggerStay`, and `OnTriggerExit` callbacks, and `World` tracks canonical `(i < j)` active trigger pairs inside `StepTriggers`, exposing `TriggerAreaEvents() []TriggerAreaEvent` (`TriggerEnter`, `TriggerStay`, `TriggerExit`). Removing a trigger emits `TriggerExit` in `TriggerAreaEvents()` and invokes `OnTriggerExit` on surviving partners on the next `StepTriggers`.
- `RigidBody.DetectSensors bool` (default `false`) opts a sensor body (or body with sensor compound children) into detecting other sensors in `RigidWorld.SensorEvents()` via `collectSensorPairs`, `updateSensorEvents`, and `rigidSensorOverlaps`, emitting directional `SensorEvent{Sensor, Visitor}` entries per detecting sensor while honoring `Layer`/`Mask`, `IgnoreCollision`, and `ShouldCollide`.
- `SnapshotVersion` bumps from `8` to `9` (while `Restore` keeps full backward compatibility for versions `1..8`), persisting `RigidBodySnapshot.DetectSensors` and `WorldSnapshot.TriggerAreaActive`. `RigidBody.DetectSensors` is hashed in `RigidWorld.Checksum` only when `true`, and `World.Checksum` leaves existing golden hashes untouched.

## Alternatives considered

### Putting `HitFromInside bool` instead of `IgnoreInitialOverlap bool` on `ShapeCastOptions`

Using `HitFromInside bool` on `ShapeCastOptions` would mirror `RaycastOptions`, but `ShapeCastOptions` and `ShapeCastWith` are already shipped APIs whose zero value reports `Fraction == 0` initial overlaps (`World.ShapeCast`, `RigidWorld.ShapeCast`, and `pkg/sceneformat` rely on that default). `IgnoreInitialOverlap bool` keeps zero-value backward compatibility with unambiguous semantics.

### Emitting a single canonical `SensorEvent` when both sensors set `DetectSensors: true`

Emitting only `{Sensor: a, Visitor: b}` when both `a` and `b` have `DetectSensors: true` would halve event count for mutual pairs, but `SensorEvent` is already directional (`Sensor` vs `Visitor`, matching compound bodies with sensor children in `updateSensorEvents`), so a listener filtering on `ev.Sensor == mySensor` would miss events depending on slice order. Emitting one `SensorEvent` per sensor whose `DetectSensors` is `true` keeps detection order-independent while emitting a single event when only one side opts in.

### Hashing `World.triggerAreaActive` unconditionally in `World.Checksum`

Including `triggerAreaActive` in `World.Checksum` would incorporate trigger-pair state into the digest, but existing golden fixture `TestGoldenTrajectory2D` contains two overlapping `Trigger` volumes (`trZone` and `trGoal`) stepped by `StepTriggers`. Omitting `triggerAreaActive` from `World.Checksum` while persisting it in `WorldSnapshot.TriggerAreaActive` preserves bit-identical golden hashes and rollback fidelity.

## Consequences

- **Benefits**: Full 2D shape-cast coverage across all seven shape kinds with chain ghost-vertex filtering, uniform `TileLayers` and `HitFromInside`/exclusion support across `World` and `RigidWorld`, non-mutating `TestMotion` and single-hit `MoveAndCollide`, and deterministic trigger-to-trigger and opt-in sensor-to-sensor overlap events with v9 snapshot rollback and zero arm64 FMA contractions.
- **Costs**: `SnapshotVersion` increments to `9`, `World` stores trigger-pair tracking slices updated during `StepTriggers`, and `test_motion.go` maintains a detailed solid-overlap helper (`deepestSolidOverlapHit`) alongside `slide.go`'s minimal `deepestSolidOverlap` to avoid disturbing `MoveAndSlide` allocations or golden trajectories.
