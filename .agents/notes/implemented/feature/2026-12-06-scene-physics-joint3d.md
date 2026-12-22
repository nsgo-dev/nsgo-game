# Agent Note: Scene-authored 3D physics joints (`joint3d`)

Status: implemented

## Problem

`physics3d` supports seven deterministic rigid-body joint types (`HingeJoint`, `BallJoint`, `SliderJoint`, `FixedJoint`, `DistanceJoint`, `SwingTwistJoint`, `SixDOFJoint`) with limits, motors, spring drives, break thresholds, and `JointBreakEvents` (see [physics3d-6dof-breakable-joints](2026-11-25-physics3d-6dof-breakable-joints.md)). Scene YAML files could only author bodies, colliders, and triggers (`body3d`, `collider3d`, `trigger3d`; see [scene-physics-components](2026-11-25-scene-physics-components.md)), so every constrained 3D setup required imperative Go code outside the scene file.

## Decision

`sceneformat` registers `Joint3DComponentName = "joint3d"` (at `PhysicsComponentVersion = 1`) in `PhysicsComponentNames`, `IsPhysicsComponent`, `RegisterPhysicsComponents`, `PhysicsComponentRegistry`, `SceneSchema`, and `tools/gameschema` (`scene.v1.json` through `scene.v4.json`).

### Schema and field contract

- `bodyA` and `bodyB` use `FieldObject` so static `ValidateComponents`, `assetcheck`, editor renaming, and instancing all understand them. An empty `bodyA` resolves to the joint object itself; an empty `bodyB`, or one naming a static trimesh or heightfield object, anchors the joint to the world ([scene-physics-world-joints-mass-materials](2026-12-21-scene-physics-world-joints-mass-materials-4207.md)).
- `prefixObjectFieldRefs` always falls back to the built-in physics registry when `reg` is nil or does not register `joint3d`, and `sceneformat.Resolve` invokes it unconditionally on instanced subtrees. Instanced scenes such as `door_1/hinge` therefore rewrite `bodyA` and `bodyB` to `door_1/frame` and `door_1/door` the same way connections do, even when callers use `Resolve` or `Instantiate` without passing a custom `ComponentRegistry`.
- `anchorX/Y/Z` and `axisX/Y/Z` are authored in the joint object's local space. At build time, `anchor` transforms through the joint object's world transform and into each body's local space (`rot.Conjugate().RotateVec(worldAnchor - body.Pos)`), and `axis` is normalized, rotated by the joint object's world rotation, and projected into the connected bodies' local spaces. Omitting all three `axisX/Y/Z` keys selects the kind's default (`+Y` for `hinge` and `swingTwist`, `+X` for `slider`); explicitly authoring a zero-length axis is rejected. `swingTwist` also takes an optional swing plane axis `planeX/Y/Z` in the same space (see [joint3d-swing-plane-axis](2026-12-21-joint3d-swing-plane-axis-4089.md)).
- `FieldJointAxes` (appended to `FieldKind` after `FieldResource`) validates and canonically marshals the three-element `linear` and `angular` lists of `JointAxisDoc` entries for `sixDof` joints, refusing unknown keys, wrong lengths, non-finite floats, negative stiffness/damping/maxForce, and `min > max`.
- `BuildPhysics` collects `joint3d` components during the object walk and constructs all joints in document order after every 3D body exists, storing active joints in `PhysicsScene.Joints3D[objectID]`. `BuildPhysics3D` and `scenemodel.BuildPhysics` share the same `buildJoint3DFromTargets` builder, exposing `Joints` and `JointOrder`, pruning broken joints on `Step`, and snapshotting/restoring active joint order alongside `World.Save`/`World.Restore` during `SeekTo`. Validation errors return `*ComponentError` carrying the object ID, `"joint3d"`, and field path for unknown bodies, a missing `bodyB` on kinds that couple two bodies, `bodyA == bodyB`, trigger bodies, neither body dynamic, `min > max` across all limit pairs, zero-length axis, and NaN/Inf values.

### Runtime lifecycle and break signals

- `removeObject3D` removes any joint owned by or referencing the removed object via `World3D.RemoveJoint` and deletes its `Joints3D` entry. If only a referenced body was removed while the joint object remains in the scene, the binding stays detached so re-adding that body via `addSingleObject` or `addSubtree` automatically rebuilds the joint in document order.
- During `PhysicsScene.Step`, each `World3D.JointBreakEvents()` entry deletes the broken joint from `PhysicsScene.Joints3D`, marks the binding broken so it does not auto-resurrect on unrelated body additions, and emits `joint3d.break` on `PhysicsScene.Signals` only when `PhysicsScene.Scene` is nil or `PhysicsScene.Scene.Objects[objID]` is present and live (safely dropping the signal if the scene object was already removed).

## Alternatives considered

- **Separate component per joint kind (`hinge3d`, `slider3d`, ...)**: Rejected because the editor (`inspector_sections.go`) and issue #1379/#3267 specify a single `joint3d` component discriminated by `kind`, matching how `collider3d` uses `shape` and `body3d` uses `kind`.
- **Encoding `sixDof` axes as 54 flat scalar fields (`linXMode`, `linXMin`, ...)**: Rejected because flat names explode the schema and diverge from `physics3d.SixDOFJoint`'s `Linear [3]AxisConfig` / `Angular [3]AxisConfig` structure. Adding `FieldJointAxes` mirrors `FieldSmartSlots` and `FieldBezierPoints` with strict schema validation and deterministic YAML marshaling.
- **Requiring callers to pass `PhysicsComponentRegistry()` to `ResolveWith` for instanced `joint3d` IDs**: Rejected because `Resolve(doc, scenes)` and `Build(doc, resolver)` do not take a `ComponentRegistry`, yet instanced scenes with `joint3d` must resolve `door_1/frame` identically to connections out of the box.

## Consequences

- Scene YAML files can author all seven `physics3d` joint types with bit-identical simulation checksums to Go-constructed worlds.
- Adding `FieldJointAxes` extends `FieldKind` bounds checks in `pkg/sceneformat/components.go` and `pkg/editor/plugin.go`, and adds read-only summary rendering in the editor inspector; full interactive per-axis editing in the inspector remains future work.
- `joint2d` was added in a follow-up (see [scene-physics-joint2d-trigger2d-area-4347](2026-12-22-scene-physics-joint2d-trigger2d-area-4347.md)).
- Bodies that must not collide without a joint between them use `collisionIgnore3d` ([scene-collision-ignore3d](2026-12-21-scene-collision-ignore3d-4090.md)), which shares the `bodyA`/`bodyB` contract.
