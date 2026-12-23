### Added

- `game/pkg/fluid3d/gpufluid`: `GPUDomain` runs vorticity confinement and the seeded source jitter it adds, emits `SourceMask` sources, and reads and writes its density, temperature, fuel, flame and velocity grids between steps with `ReadGrids` and `WriteGrid` (#4986).
