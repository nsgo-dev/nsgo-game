// Package lagcomp is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package lagcomp provides bounded, deterministic, allocation-free server-side lag compensation queries for replicated 2D and 3D hit volumes. It stores recent authoritative snapshots in a fixed-size tick ring, clamps each client's rendered tick and interpolation fraction to the configured window and per-peer RTT plus interpolation delay bounds, and answers raycast, shape/sphere cast, and overlap queries while excluding the acting entity.
package lagcomp
