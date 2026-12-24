# Agent Note: Export KHR_physics_rigid_bodies in scenemodel.ExportGLB (#4911)

Status: implemented

## Problem

`gltf.Load` and `Document.PhysicsRigidBodies` parse `KHR_physics_rigid_bodies` and `KHR_implicit_shapes` ([KHR_physics_rigid_bodies reader](2026-12-21-gltf-khr-physics-rigid-bodies-4103.md)), but `scenemodel.ExportGLB` dropped all `body3d`, `collider3d`, `trigger3d`, and `joint3d` components. Downstream tools such as headless-kiln that build scenes with rigid bodies and constraints could not ship physics inside exported `.glb` files.

## Decision

`ExportOptions.Physics` opts into writing `KHR_physics_rigid_bodies` and `KHR_implicit_shapes` in `pkg/scenemodel/export_glb_physics.go`, matching the `Cameras` / `Lights` / `LODs` opt-in convention so default `ExportGLB` output remains byte-identical when `Physics` is false. The JSON property structs live in `internal/khrphysics`, shared with `gltf.SetPhysicsRigidBodies` ([GLB writer](2026-12-24-gltf-set-physics-rigid-bodies-5064.md)).

- **Node retention**: when `Physics` is enabled, `preparePhysicsNodes` marks every visible, enabled object carrying `body3d`, `collider3d`, or `trigger3d`—and the body nodes referenced by `joint3d`—as required nodes so collision-only and trigger-only objects survive node pruning.
- **Bodies and materials**: dynamic and kinematic `body3d` components emit `motion` (`isKinematic`, `mass`, `centerOfMass`, `inertiaDiagonal`, `inertiaOrientation`, `linearVelocity`, `angularVelocity`, `gravityFactor`); static bodies omit `motion`. Surface properties from `body3d` and optional `.physics.yaml` resources emit deduplicated `physicsMaterials`, and `layer`/`mask` emit deduplicated `collisionFilters`.
- **Shapes and compound colliders**: `box`, `sphere`, `capsule` (converting total height to center-to-center segment height, or sphere when degenerate), `taperedCapsule`, `cylinder`, `taperedCylinder`, and `cone` (`radiusTop: 0`) emit deduplicated `KHR_implicit_shapes` entries; `convex` and `trimesh` reference the exported glTF `mesh` (or `node` for multi-node models) with `convexHull` set accordingly. Offset, rotated, or compound `collider3d.shapes` entries emit child nodes under the body node so the rigid body hierarchy matches `KHR_physics_rigid_bodies`.
- **Joints**: `fixed`, `ball`, `hinge`, `slider`, `distance`, `swingTwist`, and `sixDof` map to `physicsJoints` limits and drives with attachment frames placed on the body node (or child attachment nodes when offset/rotated relative to the body) and a static root anchor node when `bodyB` is empty.
- **Skipped features**: anything `KHR_physics_rigid_bodies` cannot express (`heightfield`, meshless `convex`/`trimesh`, `gear`/`rackAndPinion`/`pulley`/`path` joints, `collisionIgnore3d`, damping, axis locks, CCD, conveyor velocities, convex decomposition, trigger area overrides, break thresholds, and limit restitution) is recorded in `Report.Skipped`.

## Alternatives considered

- **Enabling physics export by default**: rejected because existing callers expect deterministic, byte-identical GLB output without extra extensions or collision-only nodes unless opted in, matching `Cameras` and `Lights`.
- **Running `sceneformat.BuildPhysics3D` during `ExportGLB`**: rejected because `ExportGLB` writes authored local-space shapes, mass properties, and joint limits directly from `ObjectDoc.Components` without needing a live `physics3d.World` or duplicating baked world-scale geometry into implicit shapes.
- **Adding `KHR_physics_rigid_bodies` to `extensionsRequired`**: rejected because standard glTF viewers should still load the visual scene even without physics support, matching `KHR_lights_punctual` and `KHR_node_visibility`.

## Consequences

- **Benefits**: scenes with rigid bodies, colliders, triggers, and joints round-trip through `scenemodel.ExportGLB` and `gltf.Load` / `Document.PhysicsRigidBodies` deterministically in both hierarchical and flattened exports, with unsupported features transparently reported in `Report.Skipped`.
- **Costs**: callers that author physics materials in external `.physics.yaml` files need a `PhysicsMaterialResolver` on `Built` (which `scenemodel.Assets` provides) for those material properties to be resolved during export; otherwise the body's inline friction/restitution is used and the missing resolver is recorded in `Report.Skipped`.
