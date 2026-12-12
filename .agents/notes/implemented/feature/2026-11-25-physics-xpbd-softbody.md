# Agent Note: XPBD Ropes, Cloth and Soft Bodies in physics and physics3d

Status: implemented

## Problem

Neither `packages/game/physics` (2D) nor `packages/game/physics3d` (3D) had a particle-constraint solver for ropes, cloth, or deformable soft bodies. Building ropes or cloth out of rigid bodies and joints stretches under load, costs significantly more per link, and does not collide smoothly with 2D tile grids or 3D triangle meshes and heightfields.

## Decision

Both `packages/game/physics` and `packages/game/physics3d` add a self-contained, pure-Go, deterministic Extended Position-Based Dynamics (XPBD) solver (`SoftWorld`) in standalone files (`xpbd.go`, `xpbd_debugdraw.go`, `xpbd_debugdraw_release.go`) without modifying existing rigid-body shape or joint files or introducing any new package dependencies:

- **XPBD substepping and constraints**: `SoftWorld.Step(dt)` subdivides each fixed frame into `Substeps` (default 8) with `Iterations` Gauss-Seidel passes per substep (default 6), alternating distance-constraint sweep order for chain convergence and solving in `float64` internally for precision and bit-for-bit determinism (no map iteration anywhere). Both packages support bilateral and unilateral (`MaxOnly`) `DistanceConstraint`, singularity-free angular `BendingConstraint` (signed 2D hinge angle; Bridson/XPBD 3D dihedral angle without `arccos` division-by-zero on flat cloth), and volume/area preservation (`AreaConstraint` + 2D Procrustes `ShapeMatchConstraint` in 2D; tetrahedral `VolumeConstraint` in 3D).
- **Two-way rigid-body coupling across substeps**: When a `RigidAttachment` links a particle to a `*RigidBody` (2D) or `*Body` (3D), `SoftWorld.Step(dt)` interpolates each attached rigid body from its previous end-of-step pose (`bodyHistory`, or `pos - vel*dt` on the first frame) to its current post-`World.Step(dt)` pose across all `Substeps`. For rigid attachments (`Compliance == 0`), distance and tether constraints use the attached body's generalized inverse mass (`InvMass + InvInertia * |r x n|^2`) directly and accumulate linear and angular positional corrections (`corrPos`, `corrAng`), which are written back to `Pos`/`Rot` and added to `Vel`/`AngVel` as `corr / dt` at the end of the frame.
- **Unilateral long-range tethers in `AddRope`**: When `Compliance <= 0`, `AddRope` adds `MaxOnly` tether constraints from the pinned root to downstream vertices at their exact rest arc length. By the triangle inequality, straight-line distance never exceeds arc length even when a rope wraps around obstacles, guaranteeing `< 1%` stretch even under 20:1+ crate-to-rope mass ratios.
- **World collisions and layer filtering**: Particles resolve collisions inside every solver iteration against 2D `World.Bodies`, `RigidWorld.Bodies` (including rotated boxes), and `TileGrid` (`TileSolid` and `TileOneWay`), and 3D `World.Bodies()`, `TriMeshCollider`, and `HeightfieldCollider`, skipping the rigid body a particle is attached to and honoring `LayerMask` filtering throughout.
- **Release-safe debug drawing**: `DrawSoftWorld` is split by `//go:build !release` and `//go:build release` build tags matching the existing `debugdraw*.go` pattern, so release builds compile it to a zero-cost no-op.

The 3D solver optionally separates positive-radius particle pairs before world contacts. Cloth stretch and shear constraints already describe adjacent vertices, so the filter reads bilateral edges on each step. This preserves the rest spacing without a second topology to keep in sync. The solver offsets both positions for pre-existing penetration to avoid turning a startup overlap into a launch velocity.

Mesh self-contact registers the render triangles explicitly. A deterministic sweep filters vertex-face and unique edge-edge pairs before solving the cubic signed volume along each substep. Project the relative normal displacement with inverse mass and barycentric weights. Bounded extra passes revisit newly displaced neighbors without an unbounded convergence loop. This assumes initially separated surfaces and does not handle persistent coplanarity.

A nonempty cloth contact group shares a SoftWorld and a single rest snapshot. Solving each sheet independently and pushing them apart afterwards would miss impacts between ticks and bypass inverse masses. The highest rate, iteration count and substep count preserve the finest requested resolution at the cost of extra work for slower members. Each particle carries its own additional wind acceleration. Direct seeks through any member synchronize all drawable revisions so rendering and diagnostics observe the same pose.

## Alternatives considered

An all-pairs pass makes stable ordering simple but scans even distant particles on every iteration. A grid with a cell width of the largest particle diameter visits nearby candidates in insertion order. It uses no map iteration to order corrections.

Swept self-contact instead sorts one swept box per particle by its minimum X and particle index. This bounds storage even when a fast fold crosses many grid cells. Overlapping boxes can still require quadratic work in dense folds. A relative sphere sweep sets the entry plane for each candidate, so the mass-weighted projection preserves tangential motion. The mode is opt-in because the extra work and the earlier contact response change existing simulations. Neither mode tests the interiors of triangles.

### Embed soft bodies directly inside `RigidWorld.Step` and `physics3d.World.Step`

Running XPBD substeps inside the rigid-body world's own `Step` loop would let rigid bodies and particles share a single unified substep timeline without pose history interpolation. It was rejected because it would couple soft-body state into the existing `RigidWorld` and `World` structs, conflict with concurrent rigid-body shape and joint work, and force callers who only use kinematic `World` + `TileGrid` in 2D to allocate a `RigidWorld`.

### Solve rigid attachments purely via post-step velocity impulses without positional coupling

Applying only spring or velocity impulses back onto attached rigid bodies avoids mutating rigid-body poses inside `SoftWorld.Step`. It was rejected because at 60 Hz a heavy swinging crate advances one full frame under gravity before `SoftWorld.Step` runs, creating 2-5% apparent rope stretch and substep velocity spikes on the attached particle; positional XPBD with interpolated substep poses keeps stretch well under 1% and preserves pendulum energy cleanly.

### Use classic Müller 2007 `arccos(n1 . n2)` dihedral bending in 3D cloth

The `arccos` formulation is shorter to write, but its gradient divides by `sqrt(1 - (n1 . n2)^2)`, which is singular at `0` and `pi`—precisely the rest state of flat cloth. The signed `atan2` dihedral formulation with Bridson edge-altitude gradients has no singularity on flat cloth.

## Consequences

- **Benefits**: Games get pure-Go, zero-cgo, bit-deterministic 2D and 3D ropes, cloth, and soft bodies with two-way rigid coupling, world/tile/mesh/heightfield collisions, and layer filtering across all NSGo targets (macOS, Windows, Linux, Android, Web/WASM) while keeping `game/physics` strictly free of Experimental imports.
- **Costs**: Callers using two-way rigid coupling must call `SoftWorld.Step(dt)` after `RigidWorld.Step(dt)` / `World.Step(dt)` on the fixed loop so attached rigid poses stay synchronized, and `SoftWorld` keeps a small per-attached-body pose slice (`bodyHistory`) to interpolate across substeps. The optional 3D self-contact grid adds work on each solver iteration and can degenerate to a quadratic search for a tightly packed cell. Particle gaps still allow triangle crossings.
