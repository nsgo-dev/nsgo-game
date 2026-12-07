### Changed

- `particles.GPUEmitter3D` now compacts live particles into the front of the instance buffer on the GPU, writes a 20-byte `DrawIndexedIndirect` argument buffer without CPU readback (`GPUEmitter3D.IndirectBuffer`), and draws only live instances via `RenderPass.DrawIndexedIndirect` (#1639).
- `particles.SimulatedEmitter3D.DrawnInstances` and `render3d.ParticleStats` now report the live particle instance count for GPU emitters rather than `MaxParticles` (#1639).
