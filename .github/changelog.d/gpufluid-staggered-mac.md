### Changed

- `game/pkg/fluid3d/gpufluid`: `GPUDomain` solves on `fluid3d.Domain`'s staggered MAC velocity grid with its red-black Gauss-Seidel pressure solve, stencils and boundary rules instead of cell-centered velocity and Jacobi iterations, so flowing smoke and fire match the CPU per voxel after 30 steps; this changes the GPU output of every existing configuration, and `WriteGrid` now puts velocity on faces the way the CPU fallback does, so a velocity grid read back is averaged (#5004).
