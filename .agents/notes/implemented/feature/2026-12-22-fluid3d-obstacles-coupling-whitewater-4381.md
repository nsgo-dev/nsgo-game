# Agent Note: Fluid3D solid obstacles, two-way rigid-body coupling, open liquid boundaries, and secondary whitewater

Status: implemented

## Problem

`pkg/fluid3d` previously had three structural gaps across its Eulerian smoke/fire solver (`Domain`, see [smoke and fire domains](./2026-12-06-smoke-fire-domains.md)) and FLIP/PIC liquid solver (`LiquidDomain`, see [FLIP liquid domain with a free surface and obstacles](./2026-12-18-fluid3d-flip-liquid-4032.md)):

1. Smoke/fire `Domain` had no interior solid obstacles, so plumes passed straight through walls, props, and moving actors.
2. `LiquidDomain` sampled static `Obstacle` SDFs once at construction and zeroed solid faces without moving-wall velocity transfer, and neither `Domain` nor `LiquidDomain` exerted buoyancy, hydrodynamic drag, or current push on `physics3d.Body` instances.
3. `LiquidDomain` hardcoded all six domain walls solid, lacked surface tension, vorticity confinement, spatially varying viscosity, and secondary foam/spray/bubble whitewater, and had no declarative `liquidDomain` component in `pkg/sceneformat` or `pkg/scenemodel` (#4381).

## Decision

### Solid and moving obstacles in `pkg/fluid3d`

- Extend `Obstacle` via an opt-in `MovingObstacle` interface (`VelocityAt(p [3]float32) [3]float32`), concrete `RigidObstacle` (`LinearVel + AngularVel x (p - Pivot)`), and `ObstacleCapsule`, while keeping existing `Obstacle` implementations source-compatible.
- Add static `Config.Obstacles` and per-step `Domain.SetDynamicObstacles` / `LiquidDomain.SetDynamicObstacles`. On `Domain`, keep a `hasSolid` fast path so obstacle-free domains execute bit-identically to the existing 48-step golden hash. When solids are present, enforce solid MAC face velocities in velocity advection, pressure projection (Neumann zero normal pressure gradient at solid neighbors), and boundary enforcement, and prevent scalar leakage across thin walls by ray-clipping semi-Lagrangian scalar backtraces against solid cells plus excluding solid corners in trilinear sampling.
- On `LiquidDomain`, maintain `staticSolidPhi` alongside dynamic obstacles, write moving solid normal velocities onto `face[a].solidVel`, push newly penetrated liquid particles out along the SDF gradient with obstacle normal velocity, and subtract only relative inward normal velocity `(v - v_obs) · n` in `constrain`.

### Package placement for `FluidBodyCoupler` (`pkg/physics3d`, not `pkg/fluid3d`)

- Place `FluidBodyCoupler` in `pkg/physics3d/fluid_coupling.go`, importing `pkg/fluid3d` rather than vice versa:
  - `pkg/fluid3d` remains a leaf package with zero `pkg/*` imports, so `pkg/mesh3d` (which imports `pkg/fluid3d` for Marching Cubes) never transitively links `pkg/physics3d`.
  - Both `pkg/physics3d` and `pkg/fluid3d` remain 100% headless with zero `nsgo` imports (`TestHeadlessPackagesDoNotDependOnNSGo`) and both are Experimental (`TestStabilityTable`).
  - `FluidBodyCoupler` directly reuses `pkg/physics3d`'s internal exact shape helpers (`orientedBox`, `shapeVolume3D`, `shapeContainsPoint`, `closestPointOnSegment`, `ConvexHull.geom`) and is automatically audited for zero arm64 FMA contractions by `pkg/physics3d/fma_test.go`.
- Compute displaced liquid volume and local fluid current from the 1-cell non-solid shell around each dynamic body's AABB combined with deterministic `S x S x S` body-interior quadrature. Sampling the surrounding shell rather than only cells strictly inside the body is essential because the body itself is voxelized as solid and displaces liquid particles out of its interior; implicitly damped drag `alpha = k*dt / (1 + k*dt)` guarantees unconditional stability for light bodies.

### Open liquid boundaries, surface tension, vorticity, variable viscosity, and whitewater

- Add `LiquidConfig.Boundaries [6]Boundary` (`FaceMinX..FaceMaxZ`, zero value = `BoundaryClosed` for backward compatibility). Open outer faces stay non-solid so the existing MIC(0)-PCG pressure solver applies zero-Dirichlet atmospheric pressure automatically with a strictly diagonally dominant SPD system; `advectParticles` compacts exited particles deterministically in ascending index order.
- Add optional `SurfaceTension` (continuum surface force curvature on normalized weight gradients), `Vorticity` (3-pass curl + confinement matching `Domain`), spatially varying `ViscosityField`, and `WhitewaterConfig` emitting bounded foam, spray, and bubbles (`WhitewaterParticle`) with ballistic/surface/buoyant advection, lifetime expiration, and full `Snapshot`/`Restore`/`Hash` integration (only hashed when `Whitewater.Enabled` so existing hashes stay untouched).

### Declarative `liquidDomain` in `pkg/sceneformat` and `pkg/scenemodel`

- Add `LiquidDomainDoc` (version 4) to `ObjectDoc` and `ObjectOverride` with full `Validate`, `Resolve` (source and obstacle ID prefixing), `Clone`, field-wise three-way `Merge`, and `scene.v4.json` schema generation (adding `LiquidDomain` to `sceneV4Fields` in `tools/gameschema/main.go`).
- Add `pkg/scenemodel/liquid_domains.go` (`BuildLiquidDomains`, `NewLiquidDomain`, `LiquidDomain.SeekTime`, `LiquidDomain.CouplePhysics`) mirroring `BuildPhysics` without editing `pkg/scenemodel/build.go`, and add `SetDynamicObstacles` and `CouplePhysics` hooks to `scenemodel.SmokeDomain`.

## Alternatives considered

- **Placing `FluidBodyCoupler` in `pkg/fluid3d` (importing `pkg/physics3d`)**: Rejected because `pkg/mesh3d` imports `pkg/fluid3d` for `MarchingCubes.ExtractLiquidSurface`, which would pull the entire rigid/XPBD physics engine into pure geometry tools, and would require duplicating or exporting internal `physics3d` shape-distance and volume helpers.
- **Creating a new bridge package `pkg/fluidcoupling`**: Rejected because adding a new top-level package increases catalog/stability/module-zip surface for a single tightly coupled type, whereas `pkg/physics3d` importing leaf `pkg/fluid3d` has zero cycles and keeps both packages headless.
- **Computing buoyancy strictly from cells inside a body's AABB**: Rejected because rasterizing the body as a moving solid obstacle evacuates liquid particles from the body's interior cells, which would zero out buoyancy whenever a body is submerged.

## Consequences

- Both Eulerian gas and FLIP liquid domains support static and moving solid obstacles with deterministic multi-core execution, zero interior scalar leakage, and backward-compatible golden hashes when unused.
- `pkg/physics3d` now depends on leaf `pkg/fluid3d` (pure Go, zero `nsgo` imports), adding minimal binary overhead while keeping `pkg/physics3d` headless and zero-FMA on arm64.
- Version 4 scenes can declaratively author `liquidDomain` tanks, rivers, and waterfalls with open drains, secondary whitewater, and two-way rigid-body coupling.
- `scenemodel.BuildLiquidDomains(built)` is called explicitly (matching `scenemodel.BuildPhysics`) rather than populating a field on `scenemodel.Built`, avoiding edits to `pkg/scenemodel/build.go` during concurrent scene-builder work.
