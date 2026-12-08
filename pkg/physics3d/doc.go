// Package physics3d is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package physics3d provides compact, deterministic 3D collision detection, raycasting, rigid-body dynamics, and a kinematic character controller in pure Go.
//
// # Architecture
//
// physics3d is implemented purely with the Go standard library and no cgo or third-party physics engine bindings (Epic #180, option a). Avoiding cgo keeps builds reproducible and portable across every NSGo target — macOS, Windows, Linux, iOS, Android, and WebAssembly — without C/C++ toolchains, per-platform native libraries, or FFI marshaling overhead.
//
// The simulation trades full articulated meshes for a focused set of primitives (boxes, spheres, capsules, convex hulls built from point clouds or meshes, cylinders, and compound shapes assembled from child colliders with local offsets, rotations, combined parallel-axis inertia tensors, and optional per-child triggers and collision layers), exact overlap and raycast queries, rigid bodies with iterative impulse and positional resolution, and a capsule character controller that handles slopes, stairs, and wall sliding. Pairs that involve a convex hull or a cylinder are tested with GJK and EPA and give the solver up to four contact points over the touching area.
//
// # Coordinate Convention
//
// physics3d uses a right-handed, Y-up coordinate system: +X is right, +Y is up, and +Z points toward the viewer. Default gravity in NewWorld is (0, -9.81, 0).
//
// # Determinism
//
// Stepping a World with fixed durations (such as from gameloop.Loop.Update) runs collision detection, impulse solving, and positional correction in a fixed body and contact order with no map-order iteration or wall-clock input, so identical initial states produce bit-identical trajectories across runs.
package physics3d
