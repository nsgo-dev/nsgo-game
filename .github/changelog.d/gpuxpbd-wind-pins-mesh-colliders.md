### Added

- `physics3d/gpuxpbd`: `GPUSoftSim` honours each particle's `Wind` and `Damping` and adds `SetParticleWind`, `SetPinnedPositions` for kinematic pins, and static triangle-mesh colliders (`Options.MeshColliders`, `SetMeshColliders`) on both the GPU and CPU fallback paths, matching `SoftWorld` within 1 mm (1 cm over a mesh); the type doc lists what stays CPU-only (#4987).
