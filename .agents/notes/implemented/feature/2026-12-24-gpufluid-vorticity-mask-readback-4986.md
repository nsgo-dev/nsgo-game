# Agent Note: GPUDomain vorticity confinement, SourceMask emitters and grid readback

Status: implemented

## Problem

Kiln's `smokesim` could not move from `fluid3d.Domain` to `gpufluid.GPUDomain` (#4986). `GPUDomain` uploaded `Config.Vorticity` but no kernel read it, skipped every `SourceMask` source, and exposed only the packed RGBA16F `Texture()`, while `smokesim` reads every grid each step for caches and statistics. The GPU solver itself is described in [deterministic parallel CPU and GPU compute](2026-12-21-physics3d-fluid3d-parallel-gpu-4383.md), and mask sources in [mask-shaped sources](2026-12-17-fluid3d-mask-sources-replace-emission-4036.md).

## Decision

The cell-centered velocity layout these passes were written for is replaced by the staggered MAC grid in [GPUDomain on the staggered MAC grid](2026-12-24-gpufluid-staggered-mac-5004.md), which moves confinement, jitter and grid access onto faces; the decisions below about what runs on the GPU still hold.

- **Vorticity confinement** runs as three passes between `advect_vel_sources` and the divergence pass, the CPU's position in the substep. `vort_curl` writes the curl and its magnitude of `vel_out` into `vel_in`, `vort_force` writes `N x curl * Vorticity * 10 * cellH * dt` into `scalar_out`, and `vort_apply` adds it to `vel_out` with weights `[1/4, 1/2, 1/4]` per axis. Those weights are what the CPU's averaging of cell forces onto faces gives a cell center, and they zero the Nyquist mode that the collocated projection cannot remove. `vel_in` and `scalar_out` are free at that point because projection and scalar advection rewrite them, so the sim layout gains no scratch buffer. The passes are compiled only when `Vorticity > 0`.
- **Source jitter**: `fluid3d.Domain` also adds a seeded per-cell velocity jitter inside sources when vorticity is on. The GPU reproduces the same splitmix64 hash with `vec2<u32>` 64-bit arithmetic, bit for bit. The substep-dependent part of the seed sits in a 256-byte-stride uniform bound with a dynamic offset per substep, because `WriteBuffer` lands before the whole encoder runs and cannot change a uniform between dispatches. The source index multiplier is part of each source record. The jitter is gathered from neighbors with the same face-averaging weights.
- **SourceMask**: distinct mask slices, deduplicated by backing array, are clamped to `[0, 1]` on the CPU, as `maskWeight` does, and uploaded back to back into a read-only storage buffer, the sim layout's eighth storage binding. The upload is skipped when the bytes match the previous Step's. Growing the buffer rebuilds the sim bind groups and keeps the old ones until `Close`, because an unsubmitted encoder may still reference them. `encodeGPUSources` now applies the CPU's skip rules, so no-op sources no longer take one of the 16 slots.
- **Grid access**: `ReadGrids(fn)` reads `scalarA` and `velA`, the buffers holding the state after every Step, through two `ReadBuffer` calls and returns `Grids` with cell-centered velocity. It is asynchronous like `Device.ReadBuffer`; the CPU fallback answers inline. `WriteGrid(enc, field, data)` stages data in a per-field slot of a lazily allocated buffer and dispatches `write_grid`, which takes the field index from a dynamic-offset uniform. The fallback writes the CPU domain's slices and interpolates velocity onto faces. `NewGPUDomain` writes the params once, so `WriteGrid` works before the first Step.

## Alternatives considered

### Port the CPU's staggered (MAC) velocity grid to the GPU

Strongest argument: it is the only way to match `fluid3d.Domain` per voxel once gas moves. In a 10x12x10 plume the GPU and CPU densities differ by 9% of the peak after 3 steps whether vorticity is on or off, and the gap is the same with 24 or 128 pressure iterations, so it comes from the discretization. Rejected for this issue: it rewrites every existing pass and changes the output of every config without vorticity or masks.

### Skip the jitter

Strongest argument: it is the costliest part, with seven hashes per source cell. Rejected because without it a centered plume stays symmetric on the GPU and the CPU's vorticity runs look different, which is the complaint in #4986.

### A synchronous `ReadGrids(enc) (Grids, error)` as the issue sketched

Strongest argument: simpler to call. Rejected because NSGo delivers readbacks through callbacks on the engine goroutine, or on `WaitIdle` for standalone renderers, so a blocking call would deadlock inside a view.

## Consequences

- Benefit: smoke and fire with vorticity and mesh emitters run on `GPUDomain`, and callers can read or edit every grid between steps.
- Cost: `ReadGrids` moves about 28 bytes per cell and waits for the GPU; `WriteGrid` allocates 28 bytes per cell on first use; each changed mask uploads 4 bytes per cell.
- Cost: `Step` must be submitted before the next `Step`, since its uploads go through the queue; this was already true for params and sources and is now documented.
- Limitation: `Config.Obstacles` and the `EmitReplace` hold pass remain CPU-only.

## Verification

- `pkg/fluid3d/gpufluid/gpu_domain_parity_test.go`: `TestGPUDomainSourceMaskMatchesCPU` (still air, two substeps, fire on, NaN and out-of-range weights, a wrong-length mask: density, temperature, fuel and flame within 1e-5 per voxel, measured 3e-8 to 2.4e-7) and `TestGPUDomainVorticityMaskMatchesCPU` (buoyant jittered plume, 3 steps: density within 0.03 per voxel, measured 0.0225 at a 0.248 peak; vorticity's velX contribution within 0.035, measured 0.026 at a 0.126 peak, cosine 0.980). On main both fail: mask cells stay empty and vorticity changes nothing.
- `gpu_domain_vorticity_internal_test.go`: `TestJitterHashMatchesCPU` (bit-exact against a copy of `seededCellJitter`) and `TestVorticityConfinementKernelMatchesReference` (the three passes against a Go transcription, 1.2e-7 at a 0.26 change).
- `gpu_domain_grids_test.go`: write-then-read round trip, error cases, restoring the grids read after one Step into a fresh domain reproduces the second Step bit for bit, and the CPU fallback.
- Every GPU test runs on the software renderer and, where the host has one, the hardware GPU.
