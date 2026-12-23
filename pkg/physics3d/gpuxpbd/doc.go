// Package gpuxpbd is experimental: its API may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package gpuxpbd provides an opt-in WGSL GPU compute backend for visual-only
// high-vertex XPBD cloth and soft-body simulations backed by
// github.com/nsgo-dev/nsgo-game/pkg/physics3d and github.com/nsgo-dev/nsgo/gpu.
// On compute-capable devices it runs graph-colored distance and dihedral bending
// constraint sweeps, analytic sphere/plane and triangle-mesh collisions, and vertex normal
// recomputation directly into a renderable GPU vertex buffer with zero per-frame
// CPU readbacks. On devices where Device.SupportsCompute() is false (or when
// dev is nil), it falls back transparently to a CPU physics3d.SoftWorld.
// Keeping this package separate from pkg/physics3d preserves pkg/physics3d's
// zero-NSGo headless guarantee.
package gpuxpbd
