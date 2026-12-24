# Agent Note: GPUDomain face velocities, stamping writes and selective reads

Status: implemented

## Problem

A caller with its own emitters had to read every `GPUDomain` grid back and write whole grids each step. Velocity crossed the interface averaged onto cells, so a round trip blurred it, and mask sources always jittered when vorticity was on (#5038).

## Decision

1. **`ReadFaceVelocities` and `WriteFaceVelocity` copy buffers** rather than run a kernel: the read is one range of `velA`, the write a staging buffer copied into it in encoder order, so the bits survive.
2. **`ReadGridFields` is a new method** and `ReadGrids` calls it with every field, so the existing signature stays. The scalars are interleaved in one buffer, so a read of fewer than four first runs `read_scalar`, which copies each wanted grid into its own range; a read of all four takes the interleaved buffer directly. The unpack pass is submitted by the call itself, after the work already submitted.
3. **`AddGrid` and `WriteGridMax` share `write_grid`** through an operation in its dynamic uniform slot, and take scalar fields only: a maximum of velocities has no useful meaning, and adding velocity needs the faces.
4. **`Source.NoJitter` is per source** and lives in `fluid3d`, so both solvers read one flag; jittered and exact sources can share a domain.
5. Decoding and averaging are split between CPUs above 32768 values.

## Alternatives considered

- **Storing the scalars in separate buffers**: a partial read would need no extra pass, but every simulation stage would bind more storage buffers, past the portable limit of 8.
- **A `Config` switch for jitter**: it could not mix jittered and exact sources in one domain.

## Consequences

- **Benefits**: density alone costs 4 bytes per cell instead of 28, and an emitter can stamp density and heat with no readback.
- **Costs**: the first partial read allocates 16 bytes per cell, and the first face write 4 per face. One submission holds one upload per field, as `WriteGrid` always did.
- **Verification**: `gpu_domain_faces_test.go` runs on the CPU fallback, the software renderer and the host GPU; `TestGridReadsTransferOnlyRequestedFields` checks the byte counts. Related: `2026-12-24-gpufluid-staggered-mac-5004.md`.
