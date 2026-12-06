# 3D GPU particle simulation screenshots

| File | Kind | Author | License |
| --- | --- | --- | --- |
| `before.png` | Deterministic software-GPU render of a depth-sorted 3D ember fountain simulated on the CPU path (`Emitter3D` + `GPUParticles3D`, matching the fallback without compute shaders) | NSGo Game contributors | [Apache-2.0](../../../LICENSE) |
| `after.png` | Deterministic software-GPU render of the same seeded 3D emitter definition simulated, depth-sorted and packed in compute shaders (`GPUEmitter3D` via `simulation: gpu`) | NSGo Game contributors | [Apache-2.0](../../../LICENSE) |

`TestGPUSimulation3DScreenshots` in `pkg/particles` regenerates both PNGs with the software GPU renderer: `UPDATE_PARTICLES3D_GPU_SCREENSHOTS=1 go tool nsgo test ./pkg/particles -- -run TestGPUSimulation3DScreenshots`.
