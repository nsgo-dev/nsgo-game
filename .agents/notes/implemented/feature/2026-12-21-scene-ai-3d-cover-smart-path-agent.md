# Agent Note: Scene cover points, smart objects and path agents in Y-up 3D scenes

Status: implemented

## Problem

The scene AI components only worked in 2D scenes (#4216). `ExtractCoverPoints` and `ExtractSmartObjects` compose each object's 2D transform (`x`, `y`, `rotation`) and read `posZ` as a height, while a 3D scene is Y-up (`x`, `y`, `posZ` are glTF X, Y, Z and `rotX`/`rotY`/`rotZ` turn the object). A cover point or a seat placed in a 3D level therefore landed in the wrong place, slot heights never reached `pkg/ai/smart3d`, and `path_agent` walked only `BuiltScene.NavMesh2D`, with no way to patrol a `path3d` or set its radius. Exporters such as Kiln had to write 3D levels' cover, seats and patrols in a 2D ground frame that drew wrongly as a 3D scene.

## Decision

- **Separate 3D extractors, 2D ones unchanged**: `ExtractCoverPoints3D` / `ExtractBuiltCoverPoints3D` and `ExtractSmartObjects3D` / `ExtractBuiltSmartObjects3D` / `PopulateSmartObjects3D` walk the document with each object's `ObjectLocalTransform3D` composed by `math3d.Transform.Mul` (`walkObjectsWorld3D`); a `topLevel` object keeps its local transform, as `builtObjectWorldTransform3D` does for built objects. The caller picks the extractor for its scene; nothing changes for 2D games.
- **Cover points keep `cover3d`'s convention**: `ExtractCoverPoints3D` returns `[]ai.CoverPoint` with world X and Z in `Pos`, Y in `Elevation` and the horizontal unit facing in `Facing`, exactly what `cover3d.FromWorld` generates, so authored and generated cover concatenate and `tactical3d.CoverPointsFrom2D` promotes both. The authored facing `(facingX, facingY)` is the local vector `(facingX, 0, facingY)`, turned by the object's world rotation and scale and projected onto XZ; a facing that ends up vertical is refused. `Facing` still points into the obstacle, so a wall whose face looks down -Z shields a point whose facing is +Z against a threat on +Z.
- **Slots read Y-up like objects do**: a slot's local offset is `(offset[0], offset[1], offsetZ)`, so `offset[1]` is its height, and its facing angle turns from +X toward +Z about the object's up axis, local `(cos, 0, sin)`. `smart3d.Object` has only a position and a rotation, so object scale is folded into each slot's `Offset` and `Facing`. The YAML fields are unchanged.
- **`path_agent` switches on the scene, not on a new component**: when `SceneDoc.Has3D()` holds at build time the controller uses `pathfind3d.NavAgent` on `BuiltScene.NavMesh3D`, a field the game sets (Build cannot: `navbake3d` imports `sceneformat`, so the scene's `navMesh` file is loaded with `navbake3d.LoadFS` by the game). New fields `follow` (a `FieldObject`, so instancing prefixes it) and `loop`. The 3D agent takes `maxSpeed`, `maxAcceleration`, `radius`, `stoppingDistance`, `arrivalRadius` and the navigation filter (`includeFlags`, `excludeFlags`, `areaCosts`, `areaEnterCosts`; `pathfind3d.NavFilter` is `pathfind.NavFilter`), but it is stepped on its own inside `stepPathAgents`, outside the 2D `ai.NavCrowd`, so the avoidance fields have no effect in 3D; new handler `follow`, `moveTo` gains `z`; new events `waypoint` and `finished`; new `BuiltScene.PathAgentMoveTo3D` and `PathAgentFollow`. A 2D scene with `follow` and a `follow` naming an object without `path3d` fail at Build.
- **Follow routes are waypoints, not the Bezier curve**: the agent walks to each `path3d` point in order and, on a closed path, back to the first; the navmesh plans each leg. `loop` restarts the route (at the second point of a closed path, since the route already ended on the first). Arrival is tracked with `awaitArrival` rather than a state transition, because `pathfind3d.NavAgent.SetTarget` reports `arrived` at once for a target the agent stands on (the start of every patrol).
- **3D moves keep 3D bodies attached**: the agent writes `x`, `y`, `posZ` (and, with `rotateObject`, a yaw that turns the -Z forward onto the horizontal velocity) and `PhysicsScene.syncMovedObject3D` moves the object's kinematic bodies and triggers, otherwise `PhysicsScene.Step` pulls the object back to its kinematic body. Controller snapshots carry `posZ`, `rotX`, `rotY`, `rotZ` and the agent's 3D target, velocity and follow route for 3D path agents only, so restoring an older snapshot leaves every other object's 3D transform alone.

## Alternatives considered

- **Make `ExtractCoverPoints` / `ExtractSmartObjects` switch to 3D when the scene is 3D**: one call per component for every game. Rejected: it changes the result of existing calls on version 4 scenes that use `posZ` as a height in a ground-frame layout, and `ExtractSmartObjects` returns `ai.SmartObject`, which has no slot height, so the 3D result needs a different type anyway.
- **Return `tactical3d.CoverPoint` from `ExtractCoverPoints3D`**: a full 3D facing and up vector. Rejected: authored cover could no longer be merged with `cover3d.FromWorld` output without converting one side, and `sceneformat` would link the 3D query package for every scene user.
- **A separate `path_agent3d` component**: keeps the 2D runtime untouched. Rejected: the controller set, its schema, editor palette, snapshot and docs would all gain a ninth near-copy, and the issue's acceptance names `path_agent`; the shared fields (`maxSpeed`, `rotateObject`, `enabled`) mean the same in both.
- **Sample the `path3d` Bezier curve into dense waypoints**: follows curves exactly. Rejected: the navmesh already decides how to walk between points, and dense targets would make the agent stop and replan every few centimetres.

## Consequences

- 3D levels can author cover, seats, ladders and patrols next to their geometry, and exporters can write them with real 3D transforms.
- The game must load and assign `BuiltScene.NavMesh3D`; until it does, `moveTo` targets wait and follow routes start once a mesh is set.
- `maxSpeed` keeps its default of 80, which suits 2D points per second, so 3D scenes set it in metres per second.
- Other controllers (`eight_direction`, `car` and the rest) remain 2D: they still move only `x`, `y` and `rotation` in a 3D scene.

## Verification

- `go tool nsgo test ./pkg/sceneformat`: `TestExtractAI3DKeepsTopLevelChildLocal`, `TestExtractCoverPoints3DUsesYUpTransforms` (a `tactical3d` query with a threat on +Z returns the cover at (4, 0, -2)), `TestExtractCoverPoints3DRejectsVerticalFacing`, `TestExtractSmartObjects3DKeepsSlotHeight` (the bench's sit slot at Y = 0.45, world pose through `smart3d`), `TestPathAgent3DFollowsClosedPath3DOnBakedNavMesh` (one lap of a closed `path3d` on a `navbake3d` floor, back to the start), `TestPathAgent3DLoopRepeatsRouteAndSnapshotResumes` (fails without `syncMovedObject3D`: the kinematic body holds the guard at its start) and `TestPathAgent3DFollowHandlerAndErrors`.
