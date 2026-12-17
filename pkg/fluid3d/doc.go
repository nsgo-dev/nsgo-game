// Package fluid3d is experimental: its API may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package fluid3d simulates 3D gas (smoke and fire) domains with a pure-Go, deterministic fixed-step stable-fluids solver (MAC staggered velocity grid, semi-Lagrangian advection, buoyancy, vorticity confinement, fuel combustion, and red-black Gauss-Seidel pressure projection). Every floating-point product in a multiply-add uses an explicit float32 conversion so arm64, amd64, and wasm produce bit-identical grids regardless of GOMAXPROCS.
package fluid3d
