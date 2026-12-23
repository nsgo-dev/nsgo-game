# Agent Note: `GPUSoftSim` per-particle wind, kinematic pins and triangle-mesh colliders

Status: implemented

## Problem

`physics3d/gpuxpbd.GPUSoftSim` ignored `Particle.Wind` and `Particle.Damping` on the GPU path (the CPU fallback already honoured them through its cloned `SoftWorld`), had no way to move a pinned particle after creation, and collided only with analytic spheres and planes, so cloth in gusts, cloth on an animated body and cloth draped over a character all fell back to the CPU (#4987).

## Decision

1. **A per-particle drive buffer (`drive.go`, `shaders.go`)**: one `vec4` per particle, bound read-write at sim group binding 3 and read only by `predict`. A free particle's `xyz` is its own wind acceleration and `w` its own damping coefficient, applied as SoftWorld does (`1 / (1 + (Damping + p.Damping) * h)` when `p.Damping != 0`, the shared factor otherwise). A pinned particle's `xyz` is its kinematic target and `w` the substeps left to reach it; `predict` moves it `(target - pos) / w` and decrements `w`, landing on the target exactly at the last substep. `SimParams.colliders.z` switches the read on once any particle has its own wind or damping or a pin has moved, so a sim without them runs the same arithmetic as before. `SimParams.damping_inv.w` now carries the shared damping coefficient.
2. **`SetParticleWind(wind)`** replaces every particle's wind (an empty slice clears it) and writes only runs of free particles, so pin targets already queued for the next Step survive. **`SetPinnedPositions(indices, positions)`** validates everything first (pinned at creation, in range, finite, equal lengths) and writes one entry per pin, merging consecutive indices into one `WriteBuffer`.
3. **Pins match an `AnchorConstraint` on a pinned particle.** On the GPU the remaining-substeps counter lives in the buffer, so several Steps recorded before one submit consume a target once. The CPU fallback adds one anchor per pinned particle on first use, parking the other anchors at their particles around `SnapAnchors` so only the new one snaps, and its one-substep collider loop sets each anchor to its per-substep position.
4. **Mesh colliders (`meshcollider.go`)**: `Options.MeshColliders` and `SetMeshColliders` take `*physics3d.TriMeshCollider` and snapshot its `Triangles`, `Friction` and the friction of its `Materials`, dropping non-finite and zero-area triangles as `NewTriMeshCollider` does. The GPU path bins them into a uniform grid in compressed rows, each triangle into every cell its bounds grown by 1.05 times the largest particle radius overlap, so `collide` tests only the cell holding the particle's centre, using a WGSL port of `closestPointOnTriangle` and SoftWorld's sphere-triangle push and Coulomb friction. The grid's cells are about one grown triangle wide, capped at 2^18 cells. The collide pipeline gains group 1 for the grid; a sim with no meshes binds a disabled grid. `SetMeshColliders` rewrites the buffers in place when they fit and otherwise grows them by half again, keeping the outgrown ones until `Close` because submitted work may still read them. The CPU fallback gives its `SoftWorld` a `World` holding friction-only copies of the meshes, and its particle `Restitution` and `Layer`/`Mask` are cleared because the GPU has neither.
5. Self contact, pressure and tearing stay CPU-only and the `GPUSoftSim` doc lists them with everything else the GPU path ignores.

## Alternatives considered

### Widen the particle struct for wind instead of a separate buffer

Rejected because every distance and bending solve copies whole `Particle` structs; growing them from 64 to 80 bytes would slow the hottest passes for a value only `predict` reads.

### A signed distance field instead of triangles

One texture read per particle, but it needs a closed mesh for the sign, quantises contacts to the voxel size and has no SoftWorld counterpart to match. Triangles reproduce `TestSphereTriangle` exactly.

### Per-substep uniforms for pin interpolation

Pre-baked per-substep bind groups would give `predict` the substep index, but would add a bind call per substep to the pass recording; the counter in the drive buffer needs no change to it.

### Port self contact, pressure and tearing

Self contact needs a spatial hash rebuilt on the GPU every substep and pressure a global volume reduction every iteration, each a project of its own. Tearing in SoftWorld is useful only with `TearableMesh` splitting the render topology on the CPU, which a GPU path without readbacks cannot drive.

## Consequences

- **Benefits**: gusts, per-particle damping, cloth pinned to an animated body and cloth over static or per-step-updated meshes all run on the GPU.
- **Costs**: 16 bytes per particle for the drive buffer; the mesh grid costs CPU time and upload in proportion to the triangle count on every `SetMeshColliders`, and a mesh moves in one jump per Step with no surface velocity for friction.
- **Verification**: `parity_test.go` steps the GPU path on the software renderer, the CPU fallback and a `SoftWorld` (`Workers = 1`, same graph-colored order) side by side. Wind and damping (initial and changed every step) and moving pins stay within 1 mm of SoftWorld, a cloth draped over a box mesh that then moves every step within 1 cm, and the fallback within 1e-5 m; each fixture's feature moves the cloth at least 20 times its tolerance, pinned vertices land exactly on their targets, and invalid calls change nothing. `meshcollider_internal_test.go` checks that every triangle within the pad of a point is listed in the point's cell, the cell cap, and triangle friction resolution.
