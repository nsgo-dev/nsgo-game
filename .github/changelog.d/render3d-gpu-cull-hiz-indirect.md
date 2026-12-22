### Added

- `game/render3d`: add `HiZPyramid` conservative depth mip chain (compute and fragment fallback, forward-Z and reversed-Z, odd-dimension safe), `GPUCuller` compute frustum/Hi-Z occlusion culler with `atomicAdd` compaction and automatic CPU fallback, and `GPUMesh.DrawIndirect` / `DrawIndexedIndirect` / `DrawInstancedIndirect` and `MultiMesh.DrawCulled` (#4307).
