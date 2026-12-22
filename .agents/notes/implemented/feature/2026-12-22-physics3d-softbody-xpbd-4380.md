# Agent Note: Two-Way XPBD Soft-Body Collisions, Volumetric/Pressure/Shape-Matching Constraints, and Tearable Meshes

Status: implemented

## Problem

`pkg/physics3d.SoftWorld` previously resolved collisions against `SoftWorld.World` rigid bodies one-way (projecting particles out of `worldBodies` while applying zero linear or angular reaction impulse to dynamic bodies), offered only the hardcoded 8-vertex `AddSoftBox` for volumetric bodies (no arbitrary tetrahedral builder, no closed-surface global volume/pressure constraint, no polar shape-matching constraint, and no declarative `softBody3d` scene schema), and had no tearable distance constraints or topology-splitting helper for cloth and ropes (issue #4380).

## Decision

1. **Two-way soft-rigid collision impulses (`pkg/physics3d/xpbd_rigid_contact.go`, `pkg/physics3d/xpbd.go`)**:
   - Dynamic bodies in `SoftWorld.World` are interpolated per substep alongside `RigidAttachment` bodies using `bodyHistory` and full rotated 3x3 world inverse inertia tensors (`WorldInvInertiaTensor`, honoring `CenterOfMass`, `LockRotation`, and `AllowedDOFs`).
   - Particle-body contacts share positional separation and Coulomb friction by generalized inverse mass $w_p + w_b$, where $w_b = m^{-1} \|M_{\text{lin}} n\|^2 + (M_{\text{ang}}(r \times n))^T I_w^{-1} (M_{\text{ang}}(r \times n))$. Each impulse immediately refreshes the dynamic body's transformed shape, bounds, and world inverse inertia so subsequent particles and iterations never double-count penetration.
   - Velocity restitution against dynamic bodies runs once after the substep loop against updated rigid velocities, preventing multi-particle or multi-substep energy gain.
   - When `SoftWorld.World` contains dynamic bodies, world-collision sweeps run sequentially in deterministic particle order even when `SoftWorld.Workers > 1` so `Workers == 1` and `Workers > 1` remain race-free and bit-identical.
2. **Volumetric, inflatable pressure, and polar shape-matching soft bodies (`pkg/physics3d/xpbd_softbody.go`)**:
   - `AddTetMesh` validates finite positions, distinct in-range indices, and non-zero signed volume, automatically flips negatively oriented tetrahedra, distributes mass by adjacent tet volume, deduplicates edges deterministically, and extracts outward-facing boundary triangles.
   - `PressureConstraint` / `AddPressureMesh` computes closed-surface signed volume relative to a frame origin (preventing float cancellation far from world origin) and projects vertex gradients with XPBD compliance toward `Pressure * RestVolume`.
   - `ShapeMatchingConstraint` / `AddShapeMatching` extracts a proper $SO(3)$ rotation from the mass-weighted covariance matrix using a 5-candidate warm-started initialization $\{q_{\text{prev}}, I, R_x(\pi), R_y(\pi), R_z(\pi)\}$ followed by capped iterative quaternion extraction (Müller 2016), ensuring inverted ($\det(A) < 0$) and collapsed states recover cleanly without flipping inside out or drifting linear momentum.
   - All float64 arithmetic wraps products feeding additions/subtractions in explicit `float64(...)` conversions to stay arm64 FMA-free and cross-architecture deterministic.
3. **Tearable constraints and clean mesh splitting (`pkg/physics3d/xpbd_tear.go`)**:
   - `DistanceConstraint` gains zero-value-compatible `BreakStretch`, `MaxForce`, and `Broken` fields; broken constraints are skipped by the solver, omitted from `Edges()`, excluded from self-contact neighbor maps, and dropped on graph re-coloring.
   - `TearableMesh`, `AddTearableCloth`, `TearEdge`, and `TearBrokenConstraints` remove triangles spanning broken edges from both render topology and `SoftWorld.ContactTriangles`, prune invalidated `BendingConstraint`s, and split pinch vertices whose remaining incident triangles disconnect into separate fans while conserving mass and rewiring incident constraints.
4. **Declarative `softBody3d` authoring (`pkg/sceneformat/scene3d.go`, `pkg/scenemodel/softbody.go`)**:
   - Version 4 `ObjectDoc.SoftBody3D` (`SoftBody3DDoc`) supports `pressure`, `shapeMatching`, `tetMesh`, and `cloth` modes with strict mode-gated validation, `ObjectOverride`, `Merge`, `Clone`, and `scene.v4.json` schema generation.
   - `scenemodel.BuildSoftBodies` / `SoftBodyBridge` binds built scene drawables and nodes to a shared `physics3d.SoftWorld` (coupled to an optional `physics3d.World`) without mutating `scenemodel.Build` or `Renderer`, welding seam vertices for watertight pressure/shape-matching meshes, using trilinear cage interpolation for tetrahedral meshes, and rebuilding torn cloth vertex/index buffers on `Sync`.

## Alternatives considered

- **Applying direct `Body.ApplyImpulseAtPoint` inside each XPBD substep iteration**: rejected because mutating rigid velocities inside position-projection iterations while `World.Step` has already integrated the frame causes double-impulse energy explosions on stiff trampolines and multi-particle contacts. Tracking per-substep pose corrections and applying `corrPos/dt` with a single post-substep restitution pass matches existing `RigidAttachment` coupling and guarantees bounded energy.
- **Full 3x3 SVD for polar decomposition in `ShapeMatchingConstraint`**: rejected because iterative Jacobi/QR SVD adds branch sensitivity and more FMA-prone code paths across architectures; 5-candidate warm-started quaternion extraction directly maximizes $\text{tr}(R^T A)$ over $SO(3)$, converges in a few iterations, and naturally rejects reflections ($\det(R) = +1$).
- **Wiring `softBody3d` directly inside `scenemodel.Build` and `scenemodel.Renderer`**: rejected to keep soft-body stepping cleanly decoupled from `Built` construction (matching `scenemodel.BuildPhysics` and `scenemodel.BuildLiquidDomains`) and avoid zero-overhead regression on scenes without soft bodies.

## Consequences

- **Benefits**: Dynamic rigid bodies now bounce off cloth trampolines, wake from sleep, and spin under off-center/frictional soft-body impacts; arbitrary volumetric, inflatable, rubber/jelly, and tearable cloth/rope assets work both programmatically in `pkg/physics3d` and declaratively through `sceneformat`/`scenemodel`.
- **Costs**: `TestGoldenSoftWorld3D` updated its cross-architecture golden hash (`0x5f632b9a52e35827`) because the swinging rope's adjacent particle now exchanges two-way impulses with the dynamic crate. When `SoftWorld.World` contains dynamic bodies, the per-particle world collision loop runs sequentially to preserve race-free parallel determinism.
- **Related notes**: extends [2026-11-25-physics-xpbd-softbody.md](2026-11-25-physics-xpbd-softbody.md), [2026-12-06-scene-cloth3d-xpbd-3268.md](2026-12-06-scene-cloth3d-xpbd-3268.md), and [2026-12-21-physics3d-fluid3d-parallel-gpu-4383.md](2026-12-21-physics3d-fluid3d-parallel-gpu-4383.md).
