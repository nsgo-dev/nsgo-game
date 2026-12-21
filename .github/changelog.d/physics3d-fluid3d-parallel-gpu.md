### Added

- `game/physics3d`: deterministic graph-colored parallel XPBD constraint sweeps (`SoftWorld.Workers`, `ColorDistanceConstraints`, `ColorBendingConstraints`, `ColorVolumeConstraints`, `SoftWorld.Checksum`, `SoftWorld.ComputeVertexNormals`, `ClothGrid.Triangles`) producing bit-identical state across worker counts (#4383).
- `game/physics3d/gpuxpbd`: opt-in WGSL GPU compute backend (`GPUSoftSim`) stepping high-vertex XPBD cloth/soft bodies directly into a renderable GPU vertex buffer with zero per-frame CPU readbacks and automatic CPU fallback when compute is unavailable (#4383).
- `game/fluid3d`: deterministic `Workers` parallelism for `Domain` and `LiquidDomain` (3-color Z-slice bucketed P2G scatter, fixed-tile PCG inner products, parallel `SurfaceSDF`) producing bit-identical state across worker counts (#4383).
- `game/fluid3d/gpufluid`: opt-in WGSL GPU compute backends (`GPUDomain`, `GPULiquidDomain`) updating `gpu.Dim3D` textures directly via `CopyBufferToTexture` with zero per-frame CPU readbacks and automatic CPU fallback (#4383).
