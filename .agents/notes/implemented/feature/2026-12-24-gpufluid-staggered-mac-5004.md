# Agent Note: GPUDomain on fluid3d.Domain's staggered MAC grid with red-black Gauss-Seidel

Status: implemented

## Problem

`gpufluid.GPUDomain` kept velocity at cell centers and solved pressure with Jacobi iterations, while the CPU reference `fluid3d.Domain` keeps velocity on staggered faces and solves with over-relaxed red-black Gauss-Seidel (#5004). Once gas moved, the two drifted apart because they solved different discrete equations: on a 10x12x10 buoyant mask plume the density differed by 9% of its peak after 3 steps and by the whole peak after 6, with or without vorticity and with 24 or 128 pressure iterations. Kiln's `smokesim` and `liquidsim` switch between `-device cpu` and `-device gpu`, so GPU output could not be validated against the CPU and caches baked on one path did not reproduce on the other. The vorticity, `SourceMask` and grid-access work this builds on is in [GPUDomain vorticity confinement, SourceMask emitters and grid readback](2026-12-24-gpufluid-vorticity-mask-readback-4986.md).

## Decision

`GPUDomain` runs `fluid3d.Domain.Step`'s algorithm on the CPU's grid, pass for pass.

- **Layout**: `velA` holds every MAC face between substeps, the `(NX+1)*NY*NZ` X faces, then the `NX*(NY+1)*NZ` Y faces, then the `NX*NY*(NZ+1)` Z faces, each block indexed as the CPU indexes its own face slice; `velB` is the substep's working copy. One buffer per role keeps the sim layout at 7 storage buffers. Pressure is one buffer solved in place.
- **Substep**: `advect_vel` (faces, `velA` to `velB`), `inject_scalars` (cells), `inject_vel_buoyancy` (faces), `vort_curl`, `vort_force` and `vort_apply` when vorticity is on, `divergence_pass`, `PressureIterations` pairs of `rbgs_red` and `rbgs_black`, `project_velocity` (faces), `advect_scalars` (cells, with decay and burning), and `commit_state`, which copies `velB` and `scalarB` back. Face kernels dispatch over `(NX+1, NY+1, NZ+1)` and each invocation handles the X, Y and Z faces at its index that exist.
- **Sources on faces**: the CPU walks sources, then cells, and adds half of each cell's blended velocity and jitter to both of its faces. `inject_vel_buoyancy` gathers the same terms per face in the same order, the lower cell before the upper for each source, then adds the buoyancy of the two cells an interior Y face separates.
- **Vorticity scratch**: the curl and its magnitude go to `scalarB` and the per-cell force to `velA` at `3 * cell + axis`; scalar advection rewrites the first and `commit_state` the second, so the layout gains no buffer.
- **Pressure**: each colour updates its cells from the other colour only, so a dispatch's result does not depend on the order the GPU visits cells in and matches the CPU's sweep. The pressure starts from zero each substep and is over-relaxed by `pressureSOROmega` (1.4, the CPU's value). An `rbgs_*` dispatch covers `ceil(NX/2)` invocations in X and picks the cell of its colour.
- **Closed walls**: the CPU zeroes the wall faces after vorticity and again after projection. `divergence_pass` reads closed wall faces as zero and `project_velocity` stores zero there, which yields the same values because nothing in between reads them.
- **Float rounding**: every constant the CPU rounds to float32 on the host is computed the same way in `encodeParams` and passed in (`1 / (Size / N)` rather than `N / Size`, `dt * invDx`, source blend factors, buoyancy, decay factors, `ReactionSpeed * dt` and its reciprocal, `invDx²`, `1 / N`), and the kernels keep the CPU's operation order, `a + t * (b - a)` interpolation and `clamp32`'s NaN handling.
- **Grid access**: `ReadGrids` reads the faces and averages them onto cells with the same `cellVelocities` the CPU fallback uses; `write_grid` writes a velocity grid onto faces as `writeCPUGrid` does.

## Alternatives considered

- **Keep the collocated solver as an option for one release**, as the issue suggested. Strongest argument: callers with baked GPU output could keep it. Rejected because the collocated output never matched the CPU, which is the defect, `gpufluid` is experimental, and a second solver would double the shaders and their tests.
- **Separate buffers for the X, Y and Z faces**. Strongest argument: simpler indexing. Rejected because the current and next copies of three face grids take six storage buffers, and the sim layout would pass the portable limit of 8.
- **Jacobi or multigrid on the staggered grid**. Strongest argument: Jacobi needs one dispatch per iteration instead of two, and multigrid converges faster. Rejected because neither solves the CPU's iteration, so parity would hold only at convergence, which a fixed iteration count does not reach.
- **Bit-identical results on hardware**. Rejected as unreachable: WGSL cannot forbid multiply-add fusion and allows division and square roots a few ULP off, so the measured bound is documented instead. The software renderer evaluates each operation separately and matches the CPU bit for bit.

## Consequences

- Benefit: GPU and CPU smoke and fire agree per voxel within 3e-6 of each grid's peak after 30 steps on Apple and AMD GPUs, and exactly on the software renderer, so GPU output can be validated against `fluid3d.Domain`.
- Cost: the GPU output of every existing configuration changes. A substep runs `2 * PressureIterations + 7` dispatches, 3 more with vorticity, where it ran the iteration count rounded up to even plus 5.
- Cost: velocity written through `WriteGrid` and read back through `ReadGrids` is averaged, so restoring a domain from `Grids` no longer reproduces its next Step exactly; the GPU and the CPU fallback restore the same way. `ReadGrids` moves about 28 bytes per cell instead of 32.
- Limitation: `Config.Obstacles` and the `EmitReplace` hold pass remain CPU-only, and the bound is measured at 30 steps; rounding differences keep growing on longer, more turbulent runs.

## Verification

- `pkg/fluid3d/gpufluid/gpu_domain_parity_test.go`: `TestGPUDomainPlumeMatchesCPU` runs a 6x8x6 open buoyant `SourceMask` plume with vorticity and jitter and a 5x7x5 closed-box fire with a sphere and a box source over two substeps for 30 steps, and bounds every grid per voxel at 1e-4 of the CPU peak. Measured: 0 on the software renderer, at most 2.2e-6 of the peak on an Apple M-series GPU and 2.4e-6 on an AMD GPU under Metal, and 2.7e-6 on both GPUs for 10x12x10 and 8x10x8 versions of the fixtures. On the collocated solver the same test fails with the density off by 83% of its peak.
- `gpu_domain_vorticity_internal_test.go`: `TestVorticityConfinementKernelMatchesReference` checks the three vorticity passes on faces against a float64 transcription of the CPU's, within 1.2e-7 at a 0.26 change.
- `gpu_domain_grids_test.go`: the write-then-read round trip equals the CPU fallback's bit for bit, and a GPU domain and a CPU fallback restored from the same `Grids` take the same next Step within 1e-5.
