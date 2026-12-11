### Added

- `game/scenemodel`: glTF collider nodes under a skin joint of a `body3d` object's model become per-bone hitboxes, kinematic trigger bodies in `Physics.Hitboxes` tagged with the joint's node path `<objectID>/<bone>` (`Model.NodeID`) that follow the animated joint every step, also when the object has a `collider3d` (`SyncHitboxes` between steps), listed by `sceneformat.Physics3DWorld.Hitboxes` (#3882).

### Changed

- `game/sceneformat`: `BuildPhysics3D` leaves collider nodes under a skin joint out of the object's body shape and builds them as `Hitboxes` instead (#3882).
