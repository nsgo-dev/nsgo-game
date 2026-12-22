# Agent Note: Scene-authored 2D physics joints (`joint2d`), 2D `trigger2d` area overrides, and missing `body2d`/`collider2d` fields

Status: implemented

## Problem

`pkg/physics` already implements deterministic 2D rigid-body joints (`RevoluteJoint`, `DistanceJoint` including rope mode, `SpringJoint`, `PrismaticJoint`, `WeldJoint`, `WheelJoint`) with limits, motors, harmonic/direct softness, and break events, 2D `AreaSettings` on `Trigger` (directional and radial point gravity, damping overrides, and Archimedes fluid buoyancy/drag/flow for both `RigidWorld` and `CharacterBody`), continuous collision (`RigidBody.Bullet`), conveyor surface velocities (`SurfaceVX`, `SurfaceVY`, `SurfaceAngularVel`), and one-way platforms (`OneWay`). However, `sceneformat` only exposed these capabilities in 3D (`joint3d`, `trigger3d` area fields, `body3d.bullet`, and `body3d.surfaceVel*`), leaving 2D YAML scenes unable to author joints, gravity/fluid zones, bullet bodies, conveyors, or one-way colliders without imperative Go code (see [scene-physics-joint3d](2026-12-06-scene-physics-joint3d.md) and [scene-physics-components](2026-11-25-scene-physics-components.md)).

## Decision

Extend `sceneformat`'s built-in 2D physics components (`PhysicsComponentVersion = 1`) while preserving strict schema validation, deterministic YAML round-tripping, and parity with `joint3d` and `trigger3d`:

### Built-in `joint2d` component

- Register `Joint2DComponentName = "joint2d"` in `PhysicsComponentNames`, `IsPhysicsComponent`, `RegisterPhysicsComponents`, `SceneSchema`, and `tools/gameschema` (alongside `body2d`, `collider2d`, and `trigger2d` in `scene.v1.json` through `scene.v4.json`).
- Discriminate all seven 2D joint kinds (`revolute`, `distance`, `rope`, `spring`, `prismatic`, `weld`, `wheel`) via `kind`, with `bodyA` (optional `FieldObject`, empty defaults to the owning object) and `bodyB` (required `FieldObject`). Because `joint2d` is registered in the built-in physics registry, `prefixObjectFieldRefs` automatically rewrites instanced/prefab `bodyA`/`bodyB` IDs even when callers omit a custom `ComponentRegistry`.
- Anchor semantics: `distance`, `rope`, and `spring` read `anchorAX`/`anchorAY` and `anchorBX`/`anchorBY` directly in `bodyA` and `bodyB`'s local spaces so `(0, 0)` connects body centers cleanly. `revolute`, `prismatic`, `weld`, and `wheel` use the joint object's world position as the shared pivot when all four anchor fields are `0` (matching editor-filled defaults and preventing snap-to-center jumps), or use explicit local anchors when any anchor coordinate is non-zero (projecting the omitted side to match the specified side in world space).
- Axis semantics: `prismatic` (default `+X`) and `wheel` (default `+Y`) normalize `(axisX, axisY)`, rotate by the joint object's world rotation, and project into `bodyA`'s local space. Explicitly authoring a zero-length axis is refused.
- Cross-field validation (`checkJoint2DCrossFields`) runs in `ValidateComponents`, `ParseWith` (attaching exact YAML line/column on the offending field), and `BuildPhysics` (which also enforces `bodyB != ""`, body existence, and at least one dynamic body). Kind-specific fields are refused on unsupported kinds only when holding a non-default value so editor `AddComponent` defaults never block builds.
- Runtime lifecycle mirrors `joint3d`: `BuildPhysics` constructs 2D joints in document order after all bodies exist into `PhysicsScene.Joints2D`; `PhysicsScene.Step` processes `Rigid2D.JointBreakEvents()`, removes broken joints from `Joints2D`, marks them broken so they do not auto-resurrect, and emits `joint2d.break` on `PhysicsScene.Signals` for live objects; `removeObject2D`, `addSingleObject`, and `addSubtree` detach and rebuild joints across object removal and data-layer reactivation.

### 2D `trigger2d` area overrides and character wiring

- Mirror `Trigger3DComponent`'s area schema on `Trigger2DComponent` in 2D (`areaPriority`, `gravityMode`, `gravityX`, `gravityY`, `pointGravity`, `gravityPointX`, `gravityPointY`, `gravityStrength`, `gravityFalloff`, `gravityUnitDistance`, `linearDampingMode`, `linearDamping`, `angularDampingMode`, `angularDamping`, `fluidDensity`, `fluidLinearDrag`, `fluidAngularDrag`, `fluidVelocityX`, `fluidVelocityY`).
- Transform `gravityPointX`/`gravityPointY` by `(asx, asy)`, world rotation `wrot`, and `(wx, wy)` and scale `gravityUnitDistance` by `max(asx, asy)` when `pointGravity` is true, leaving `GravityPointX`/`Y` at zero when false so triggers without area overrides retain a zero `AreaSettings`. Translate `GravityPointX`/`Y` alongside `tr.Shape` in `syncTriggerShape2DToCenter`.
- Register every 2D trigger with both `World2D.AddTrigger` and `Rigid2D.AddTrigger` (fixing direct slice append so `ensureTriggerID` runs consistently) and wire `cb.World = ps.World2D` (plus `cb.SetGravityScale` when `body2d` is present) on `PhysicsScene.CharacterBodies2D` so both `Rigid2D.Step` and `CharacterBody.Move` / `MoveWorld` apply 2D area gravity, damping, and fluid overrides.

### `body2d` and `collider2d` parity fields

- Add `bullet`, `surfaceVX`, `surfaceVY`, and `surfaceAngularVel` to `Body2DComponent` and wire them directly onto `physics.RigidBody`.
- Add `oneWay` to `Collider2DComponent`, wire it onto both `physics.RigidBody.OneWay` and `physics.Body.OneWay`, and honor `other.OneWay` in `stepKinematic2D` so dynamic, character, and kinematic bodies all pass from below and land from above.

## Alternatives considered

- **Single shared `anchorX`/`anchorY` on `joint2d` matching `joint3d`**: Rejected because 2D `distance`, `rope`, and `spring` joints routinely connect distinct attachment points on `bodyA` and `bodyB`; collapsing them to one shared world point would initialize zero rest length whenever bodies are separated. Separate `anchorAX`/`AY`/`BX`/`BY` with world-pivot fallback for pin joints covers both patterns cleanly.
- **Stepping `CharacterBodies2D` directly inside `PhysicsScene.Step`**: Rejected because scenes with `platform` components call `ps.Step(dt)` followed by `built.Step(dt)` (`stepPlatform` -> `platformer.Controller.StepWorld`), so stepping `CharacterBody` in `PhysicsScene.Step` would double-integrate character motion. Wiring `cb.World = ps.World2D` lets both `BuiltScene.Step` and direct `CharacterBody.Move` / `EffectiveGravity` calls evaluate 2D trigger areas without double-stepping.
- **Separate components per 2D joint kind (`revolute2d`, `spring2d`, ...)**: Rejected to stay consistent with `joint3d`, `collider2d`, and `body2d`, which use one built-in component discriminated by `kind` or `shape`.

## Consequences

- **Benefits**: 2D YAML scenes can declare all seven core 2D joints with break signals, 2D gravity/damping/fluid volumes for rigid and character bodies, bullet CCD, static conveyors, and one-way platforms with strict schema validation and deterministic round-trips.
- **Trade-offs**: `joint2d` validation keeps `bodyB` optional during `ParseWith`/`ValidateComponents` and requires it at `BuildPhysics` time so editor `AddComponent` drafts remain valid before `bodyB` is selected, matching `joint3d`.
- **Verification**: Covered by `pkg/sceneformat/physics_joint2d_test.go`, `pkg/sceneformat/physics_test.go`, `go run ./tools/gameschema -check`, `go tool nsgo check ./pkg/sceneformat`, `go tool nsgo test ./pkg/sceneformat -- -race`, and `GOOS=js GOARCH=wasm go build ./pkg/sceneformat/...`.
