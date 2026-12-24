### Added

- `game/pkg/fluid3d/gpufluid`: `GPUDomain` reads and writes its staggered velocities unaveraged with `ReadFaceVelocities` and `WriteFaceVelocity`, reads back only the grids `ReadGridFields` names, and stamps scalar grids with `AddGrid` and `WriteGridMax` (#5038).
- `game/pkg/fluid3d`: `Source.NoJitter` leaves out the seeded perturbation vorticity adds to a source, on `Domain` and `GPUDomain` (#5038).
