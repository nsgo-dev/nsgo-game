### Added

- `pkg/render3d`: add `GPGPURunner` and `ComputePass` for general-purpose GPGPU compute and ping-pong simulations with named storage buffers, 2D float/RGBA8 storage textures, 256-byte-aligned 3D volume textures, typed uniforms, topological pass dependencies, 2D fragment-shader ping-pong fallback on compute-free devices, direct `Material`/`CustomMaterial` texture binding, and `Resources()` tracking (#4306).
