### Added

- `game/sceneformat`: built-in `ragdoll3d` and `ragdollBone3d` physics components (plus `FieldVec3`, `BuildRagdollSkeleton`, `CheckRagdoll3DNodes`, and `AddStaticColliders3D`) with JSON schemas and `game check` validation for layer names, uniform bone scale, and ragdoll hierarchy membership (#3270).
- `game/cutscene`: built-in `kind: ragdoll` timeline track with optional `velocity: [x, y, z]` clip field that simulates a 3D scene-object bone hierarchy with `physics3d.BuildRagdoll` against static `collider3d` and CSG collisions in deterministic, seekable 1/60s steps with `easeIn`, `easeOut`, `hold`, and `Reset` (#3270).
