# Agent Note: Scene-authored 3D body pairs that never collide (`collisionIgnore3d`)

Status: implemented

## Problem

`physics3d.World.IgnoreCollision(a, b)` turns off collision between two bodies at runtime, but a scene could not say it. Layers and masks in `game.yaml` work on whole classes of bodies, and `joint3d.collideConnected` only covers the two bodies a joint connects. Ragdolls, vehicles and articulated props have bodies that touch at rest without a joint between them, so tools such as Kiln added a joint with every axis free between each such pair only to switch its collision off, which costs solver work (#4090).

## Decision

- **Component**: `sceneformat` registers `CollisionIgnore3DComponentName = "collisionIgnore3d"` at `PhysicsComponentVersion = 1`, with the `FieldObject` fields `bodyA` (empty means the object itself) and `bodyB` (required), the same pair contract as `joint3d`. It is listed in `PhysicsComponentNames`, `IsPhysicsComponent`, `RegisterPhysicsComponents`, `tools/gameschema` (`scene.v1.json` through `scene.v4.json`), the editor's physics component category and `cutscene`'s 3D object test. One object holds one pair; a body that must ignore several others gets one helper object per pair, as joints already do.
- **Build**: `BuildPhysics` and `BuildPhysics3D` (and so `scenemodel.BuildPhysics`) collect the components during the object walk and, after every body and joint exists, call `World.IgnoreCollision` in document order. Both bodies must be 3D bodies (`Bodies3D`); a missing `bodyB`, `bodyA == bodyB` or a name with no 3D body is a `*ComponentError` naming the object, `collisionIgnore3d` and the field. A name that is no object at all is already refused at parse time by the `FieldObject` check. Trigger bodies are allowed, since `IgnoreCollision` also stops trigger detection between the two.
- **Runtime lifecycle**: `PhysicsScene` keeps a `collisionIgnoreBinding3D` per registered component. `World.RemoveBody` forgets every ignored pair of the removed body, so `addSubtree`, `addSingleObject` and `commitStagedObjects` ignore again each registered pair that names a body they add. `removeObject3D` drops the pairs owned by the removed object and calls `World.AllowCollision` unless another registered component still names the same pair. Incremental activation (data layers, Streamer cells, `insertUnprefixedObject`) registers components only after every body of the staged batch exists, and records a pair whose body is still missing (an inactive object, or one that arrives in a later batch, layer or cell) to apply when that body arrives; only a name that resolves to a live, active object without a 3D body fails. Unlike `joint3d`, a pair needs no transform, so it never has to wait for its partner to have been added first.
- **Seeking**: `scenemodel.Physics.SeekTo` needs nothing new, because `World.Save` and `World.Restore` already carry `IgnoredPairs`.

## Alternatives considered

- **A list of bodies on one component (`bodies: [a, b, c]`)**: one component per body is shorter to write for a ragdoll, and the issue suggested it. No `FieldKind` holds a list of object IDs, so it needs either a new `FieldObjectList` kind, touching component validation, instancing prefixes, entity binding, `assetcheck`, the editor inspector and rename, and the JSON schema generator, or a `FieldStringList` that instancing, renaming and validation do not see as object references, which breaks the main case of a ragdoll scene instanced into a level under a prefix. Two `FieldObject` fields get all of that from the existing infrastructure, and Kiln's export replaces each free joint with one ignore object.
- **A scene-level `physics.ignorePairs` list**: keeps the pairs in one place, but `SceneDoc` has no physics section, and instancing, overrides and runtime activation work per object, so the list would need its own prefixing and lifecycle rules.

## Consequences

- **Benefits**: A scene says which bodies never touch each other without fake joints, and instanced, renamed, activated or freed objects keep the pairs right.
- **Costs and known limits**: A body that ignores many others needs many helper objects. Removing an ignore component re-allows the pair even if game code also ignored it with `World.IgnoreCollision`; game code that mixes both should own the pair in one place. Like `joint3d`, `scenemodel.Physics` builds the pairs once and does not follow runtime object changes.
- **Related**: [scene-physics-joint3d](2026-12-06-scene-physics-joint3d.md) owns the shared `bodyA`/`bodyB` contract and the detached-binding lifecycle this mirrors.

## Verification

- `go tool nsgo test ./pkg/sceneformat -- -run 'CollisionIgnore|BuildPhysics3DIgnores'`: two overlapping dynamic boxes listed as a pair land on a static ground and keep overlapping while the same scene without the component pushes them apart; the component round-trips through `Encode` and refuses unknown fields; missing, self and bodiless names fail both build paths and an unknown object fails `ParseWith`; instanced and runtime-instantiated pairs use prefixed IDs and `Free` forgets them; data-layer removal and re-adding of either a body or the component restores the pair; siblings in a data layer that starts unloaded get their pair whether the layer goes straight to active or through loaded, and a pair whose bodies sit in another unloaded layer applies when that layer activates; a runtime pair naming an active object without a body fails; a pair named twice survives removing one component.
- `go tool nsgo test ./pkg/scenemodel -- -run CollisionIgnore`: the same pair on the 3D render path rests overlapping on the ground and `SeekTo` replays it bit-identically.
