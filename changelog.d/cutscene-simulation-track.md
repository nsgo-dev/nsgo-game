### Added

- `game/cutscene`: built-in `simulation` timeline track (`cutscene.TrackSimulation`) for 3D scenes, replaying a `physics3d.World` bound through `Scene3DTarget.Physics` and `Scene3DTarget.PhysicsBodies` at a deterministic 60 Hz fixed step (capped at 60 s per clip) with a 30-step snapshot cache, pose write-back to `scene3d.Node` and scene objects, kinematic body sync from actor/animation/IK tracks, `hold` (default `true`), `Reset` and `Skip` support, and a `game check` warning when the referenced scene has no `body3d` objects (#3264).
