# Agent Note: FLIP liquid domain with a free surface and obstacles in fluid3d

Status: implemented

## Problem

`pkg/fluid3d` only simulated gas: no particles, no free surface, no solids inside the domain, and no liquid surface. Games want baked or runtime liquid (pours, splashes, filling containers), and Kiln had to grow its own deterministic FLIP solver for `kiln liquidsim` with a volume correction and particle-SDF meshing (#4032).

## Decision

- **`LiquidDomain` is a separate type beside the gas `Domain`**, sharing the grid sizing (`GridDims`, `Config.Validate` through `LiquidConfig.Validate`), `SourceShape`, `ErrInvalidConfig` and the FMA-free float discipline, but not the gas solver's state or worker pool. Liquid state is particles; the MAC grid is rebuilt from them every step.
- **Step**: particles to grid (trilinear), velocity extrapolation into air, gravity, implicit viscosity (fixed Jacobi iterations), pressure projection, extrapolation again, grid to particles blending FLIP and PIC by `PICBlend`, then midpoint RK2 advection. Each substep splits until no particle crosses more than one cell, at most 8 times, so a default config survives a dam break.
- **Pressure**: MIC(0)-preconditioned conjugate gradients in float64 over liquid cells, zero pressure in air cells and Neumann on solid faces, with a relative tolerance and an iteration cap. The divergence target expands cells whose particle density (trilinear, folded at the walls) exceeds the seeded density, and contracts underfilled cells only when no air borders them, because surface cells are partly empty by nature. Without the contraction the surface volume of the dam-break test grew by 20%; with it the deviation is 2 to 4%.
- **Obstacles are signed distances sampled once on the grid nodes** (`Obstacle` interface with `ObstacleBox`, `ObstacleSphere`, `ObstacleFunc`, and `ObstacleMesh` signed by generalized winding number). Faces next to a cell whose center is inside are solid. After advection a particle is pushed along the sampled field's gradient a twentieth of a cell past the surface, and one that is still inside after four pushes keeps its previous position, which held the invariant, so particles never end inside the sampled field. That field matches the obstacle only where the obstacle is resolved: a feature thinner than a cell that falls between node planes leaves every node positive, so `NewLiquidDomain` rejects any obstacle containing a cell center while all eight corner nodes are outside (a ball of radius at least 0.87 cells or a half-space always covers a corner, so resolved shapes never trip it).
- **Surface**: `SurfaceSDF` is Zhu and Bridson's averaged-particle distance at cell centers (radius defaults to the seeding spacing, at least half a cell), and `SurfaceVolume` counts each cell's fraction `clamp(1/2 - 2*phi/h, 0, 1)`. The half-cell width keeps interior cells, whose distance sits near `-radius` with jitter, fully counted. A mesh is left to callers.
- **Determinism**: one goroutine, ordered loops, explicit `float32(...)`/`float64(...)` around every product feeding an add, and SplitMix64 jitter keyed by seed, substep, source, slot and cell. Particles are never deleted, so the particle count is exactly conserved without sources.

## Alternatives considered

- **Adding liquid mode to the gas `Domain`**: one type, shared slab workers. The gas solver's state (density, temperature, red-black Gauss-Seidel at a fixed iteration count) and its worker pool do not fit particle transfers, whose scatter would need per-worker grids and an ordered reduction to stay deterministic; a separate type keeps both simple.
- **Red-black Gauss-Seidel pressure like the gas solver**: reuses existing code and parallelizes. A free surface needs a well converged solve for volume to hold, and Gauss-Seidel at 24 to 128 iterations leaves large residuals on liquid-sized grids; PCG with MIC(0) reaches a relative tolerance in far fewer iterations.
- **Variational (cut-cell) solid boundaries**: smoother flow along curved obstacles. Voxel solid faces plus particle push-out meet the "never inside" requirement with much less code.
- **Union-of-spheres surface or counting negative cells for volume**: simpler. Union of spheres leaves interior holes or inflates splashes depending on the radius, and whole-cell counting swings by several percent as surface cells flip; the averaged surface with fractional counting was the most stable in the dam-break sweep.

## Consequences

- **Benefits**: games and Kiln get a deterministic liquid with inflows, viscosity, mesh or SDF colliders and a surface SDF from the engine, and a checkpoint API (`Snapshot`, `Restore`) for seeking.
- **Costs and known limits**: single-threaded; obstacles are static and resolved at grid resolution, and walls thinner than about two cells that do cover nodes can still leak, which the construction check does not catch; mesh obstacles cost triangles times nodes at construction; no scene-format component yet; the surface is an SDF, not a mesh.
- **Verification**: `pkg/fluid3d/liquid_test.go` (`TestLiquidDamBreakConservesParticlesAndVolume`, `TestLiquidParticlesStayOutOfObstacles`, `TestLiquidDeterminism`, `TestObstacleMeshMatchesBox`, `TestLiquidFillSeedsInsideSubCells`, `TestLiquidValidation`) and `ExampleNewLiquidDomain`. Related: [smoke and fire domains](2026-12-06-smoke-fire-domains.md).
