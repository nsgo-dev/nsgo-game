### Added

- `pkg/physics3d`, `pkg/sceneformat`: add per-axis `AllowedDOFs` locks, static/kinematic `SurfaceVel`/`SurfaceAngularVel` conveyors on `Body` and `TriMeshCollider`, substep-safe `ApplyForce`/`ApplyForceAtPoint`/`ApplyTorque`/`ClearForces` accumulators, deterministic `World.ShouldCollide` and `World.PreSolve` contact hooks, `WorldSnapshot` v8 persistence, and corresponding `body3d` scene YAML fields (#4373).
