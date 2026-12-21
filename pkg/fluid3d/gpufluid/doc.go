// Package gpufluid is experimental: its API may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package gpufluid provides opt-in WGSL GPU compute backends (GPUDomain for 3D
// Eulerian smoke/fire and GPULiquidDomain for 3D FLIP/PIC liquid) backed by
// github.com/nsgo-dev/nsgo-game/pkg/fluid3d and github.com/nsgo-dev/nsgo/gpu.
// On devices with compute shaders and 3D texture support, both solvers update
// a gpu.Dim3D FormatRGBA16Float texture directly via CopyBufferToTexture with
// zero per-frame CPU readbacks. When compute shaders or 3D textures are
// unavailable (or dev is nil), they fall back transparently to CPU fluid3d
// solvers. Keeping GPU compute in this subpackage ensures CPU geometry
// packages that import pkg/fluid3d (such as pkg/mesh3d, pkg/voxel, and
// pkg/world3d/csg) never link nsgo/gpu.
package gpufluid
