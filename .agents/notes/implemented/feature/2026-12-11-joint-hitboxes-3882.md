# Agent Note: Collider nodes under skin joints become joint-following hitboxes

Status: implemented

## Problem

#3867 made a model's glTF collider nodes the shape of a `body3d` object, gathered by `modelColliderNodes` (`pkg/sceneformat/physics_3d_shapes.go`) into one compound at the rest pose. Per-bone hitboxes (a `<bone>-capsulecolonly` capsule under each limb's joint, as Kiln's `-collision bones` writes) were therefore frozen in the bind pose, so hits registered where the character stood in T-pose (#3882).

## Decision

- `modelColliderNodesByJoint` groups collider nodes by their nearest skin-joint ancestor among the nodes the object draws, each node expressed in its joint's frame. `BuildPhysics3D` (through the collector's `onHitbox`) leaves those groups out of the object's body and makes one kinematic trigger body per joint, listed in `Physics3DWorld.Hitboxes` with `ObjectID`, glTF `Joint` index, `Bone` name and `Body`.
- The body's `Tag` is `<objectID>/<bone>`, the node path `scenemodel.Built.Node` resolves, under the rules of `Model.NodeID`: the trimmed joint name, or `#<node index>` when it is empty, starts with `#`, contains `/` or names any other node the object draws (a mesh named like its bone is common in Blender exports). `scenemodel.BuildPhysics` retags each body with `Model.NodeID` itself, so the built nodes stay the authority.
- A `modelNode` selection's root is never a hitbox joint, even when it is a skin joint: it is drawn on the object's own node, which has no model node an animation moves, so the nodes under it stay on the object's body and follow the object.
- Hitboxes are made whether or not the object has a `collider3d`; a hand-written character capsule beside per-limb hitboxes is the common case, and `collider3d` only lends them its layer and mask.
- `scenemodel.Physics` binds each hitbox to the scene3d node of its joint and copies the joint's world transform onto the body before every world step (after `BeforeStep`, so cutscene-posed skeletons are current), again after the step writes the bodies' poses into their nodes (so a dynamic or self-moving kinematic body's limbs are where the body is when `Step` returns), and in `SyncHitboxes`, which also refreshes the broadphase for queries made between steps. `Physics.Hitboxes` maps tag to body.
- The shape bakes the joint's rest scale (times the object's); a joint whose scaled rest transform shears cannot carry a rigid body, so its nodes stay on the object's body as before.
- Only paths that can follow joints split nodes out: `sceneformat.BuildPhysics` (the 2D `BuiltScene` path) and debug extraction keep the old compound.

## Alternatives considered

- **Hit-test shapes without bodies (a separate query API)** — rejected: ray casts, overlaps, layers and masks already work on bodies, and gameplay code would need a second query path.
- **Dynamic or solid kinematic bodies** — rejected: a solid hitbox pushes the character's own capsule and anything it touches; a trigger is reported by queries without taking part in contact.
- **Moving hitboxes with velocities instead of teleporting** — rejected: triggers have no contact response, and teleporting matches the drawn pose exactly at query time.
- **Skinning the collider by vertex weights** — rejected: collider nodes are rigid children of a joint in the file; following the joint is what authoring tools mean by them.

## Consequences

- **Benefits**: a skinned model's per-bone colliders report hits at the animated limbs with no game code beyond `scenemodel.BuildPhysics`.
- **Costs and known limits**: hitboxes follow the joint's scene3d node, so a skeleton posed only through skin matrices (without writing nodes) leaves them at rest; non-uniform joint scale changes during animation are not reflected in the shape. An object whose collider nodes are all under joints gets the default box as its body.

## Verification

- `pkg/scenemodel/hitbox_test.go`: an arm with an `Arm-capsulecolonly` capsule under joint Arm, playing a clip that raises it 90 degrees, reports ray hits at the animated tip every frame; a `-boxcolonly` node under no joint stays the object's body; `SyncHitboxes` updates between steps; a falling dynamic body's hitbox matches its joint after every `Step`; a skeleton posed only in `BeforeStep` through `SeekTo` moves the hitbox; duplicate, unnamed, `#`-prefixed and padded joint names give tags `Built.Node` resolves, from both `BuildPhysics` and `BuildPhysics3D`; `modelColliders: false`, a `collider3d`, a `modelNode` rooted at a joint and a shearing joint each get the documented result.
