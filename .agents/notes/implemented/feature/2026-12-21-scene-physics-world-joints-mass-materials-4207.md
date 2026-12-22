# Agent Note: Scene physics world-anchored joints, mass overrides, and material combine modes

Status: implemented

## Problem

Exporters that write interactive props into NSGo Game scenes (hinged doors, drawers, weighted crates) hit three gaps in the scene physics format (#4207). `joint3d.bodyB` was required, and a static `trimesh` collider registers no body, so a door hinged to its frame needed a fake static anchor body, and the door still collided with the frame mesh. `body3d` had no centre of mass or inertia, although `physics3d.Body` can override both, so every prop behaved as uniform density. Physics materials had one friction value combined by geometric mean and restitution by maximum, so pairs such as ice on rubber could not be tuned.

## Decision

- `joint3d.bodyB` may be empty: the joint's `physics3d` body B is nil, which `physics3d` already treats as the world frame (origin, identity rotation), so `bodyA` is anchored at the joint's frame. `bodyB` may also name an object that has only static `trimesh` or `heightfield` colliders; that is a world anchor too, because those colliders never move. `bodyA` must then be dynamic. `gear`, `rackAndPinion`, `pulley`, and `path` keep requiring a body, because their `physics3d` constructors reject a nil body B; `resolveJoint3DComponent` refuses an empty `bodyB` for them and `buildJoint3DConstraint` refuses a static-collider `bodyB`.
- Unless `collideConnected` is true, a joint whose `bodyB` object owns static colliders (a static-only frame, or the concave mesh part of a static model body) disables collision between `bodyA` and each of them through the new `World.IgnoreStaticCollision(body, colliderID)`. `physics3d` keys this set by body ID and static collider ID, filters it in the static narrowphase and in CCD candidate collection, drops entries when either side is removed, and stores it in `WorldSnapshot.IgnoredStaticPairs`. `PhysicsScene` applies the set when a joint attaches and re-enables it (`AllowStaticCollision`) when the joint is removed or breaks, unless another attached joint disables the same pair. `BuildPhysics3D` (and so `scenemodel.BuildPhysics`) applies it once at build.
- `body3d.centerOfMass`, `inertia`, and `inertiaRotation` apply to dynamic bodies through `Body.SetCenterOfMass`, `SetInertia`, and `SetInertiaTensor(DiagSymMat3(inertia).Rotated(q))`. The centre of mass is local and scaled with the object like collider offsets; inertia is absolute (kg*m^2), each moment must be > 0, and `inertiaRotation` is Euler radians (Rz * Ry * Rx) like `driveTargetRot` and the collider `rotX/Y/Z`, since the component schema has no quaternion field kind. A field is applied only when the author wrote it, so existing scenes keep the derived values.
- `physics3d.Body`, `PhysicsMaterial`, `TriMeshCollider`, `HeightfieldCollider`, and `VoxelCollider` carry `StaticFriction`, `FrictionCombine`, and `RestitutionCombine`. `CombineDefault` (zero) keeps the old rules bit for bit (geometric-mean friction, maximum restitution); `CombineAverage < CombineMin < CombineMultiply < CombineMax` is the priority when two surfaces disagree, as in PhysX and Unity. A `StaticFriction` below `Friction` acts as `Friction`, so zero keeps one coefficient. `resource.PhysicsMaterial` gains `staticFriction`, `frictionCombine`, and `restitutionCombine` (`average|min|max|multiply`), applied by `ApplyTo3D` and copied onto static trimesh and heightfield colliders built from `body3d`; 2D bodies ignore them.
- Static friction in the sequential-impulse solver: on its first friction solve in a step, a contact whose relative tangential speed is below `staticFrictionSlipSpeed` (0.02 units/s) sticks and clamps its friction impulse to `staticFriction * normalImpulse` for the rest of the step; otherwise it clamps to `friction * normalImpulse`. Warm starting has already applied the previous step's friction impulse by then, so a held body reads almost zero speed.
- `SnapshotVersion` is 7. The checksum hashes the new surface fields and ignored static pairs only when set, so worlds that do not use them keep their earlier checksums.

## Alternatives considered

- **A `world` keyword for `bodyB`**, as the issue suggests next to "empty": `bodyB` is a `FieldObject`, so `world` would collide with an object whose ID is `world` and with instancing's ID prefixing; empty already means "no object".
- **Registering a hidden static body for trimesh objects** so a joint could name it: it would put a body nobody authored into `Bodies3D`, snapshots, and checksums, and still collide with the mesh. The world anchor plus an explicit body-static ignore set says what the author meant.
- **Deciding stick or slip per contact point from the accumulated impulse** (stick while within `staticFriction * normalImpulse`, slip for the rest of the step once exceeded): tried first and rejected because each manifold point solves alone against only its share of the normal impulse, so the first point always exceeds its static limit and the box slides on a slope that should hold it.
- **A quaternion field kind for `inertiaRotation`**: correct but touches the field-kind enum, schema generation, the editor inspector, and canonical YAML for one field; Euler radians match the other rotation fields of the physics components.

## Consequences

- Props anchored to walls and cabinets need no fake anchor body, and a door does not fight its frame mesh.
- A contact that starts the step sliding faster than 0.02 units/s uses dynamic friction even when its static coefficient could stop it within the step, so a body that breaks loose keeps sliding until it slows below that speed; the slope tests in `surface_combine_test.go` bound the effect to under 5% of the slide distance.
- 2D physics still has one friction coefficient; extending `physics.RigidBody` is separate work.

## Verification

- `go tool nsgo test ./pkg/physics3d/ ./pkg/resource/ ./pkg/sceneformat/` with the new tests: `TestFrictionCombineModes` and `TestPhysicsMaterialFrictionCombineMinInScene` slide a box at 4 m/s and match `v^2 / (2 mu g)` for `mu = 0.1` under `min`; `TestStaticFrictionHoldsBelowItsLimit` holds a box on a 25 degree slope at 1/120, 1/60, and 1/30 s steps; `TestJoint3DHingeWithoutBodyBAnchorsToWorld` keeps a door on its world axis; `TestJoint3DStaticFrameCollideConnected` swings a door past a quarter turn through its frame mesh only when `collideConnected` is false; `TestBody3DCenterOfMassRightsTippedBox` rights a 45 degree tipped box with a low centre of mass while the default one falls.
