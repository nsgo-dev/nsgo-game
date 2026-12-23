# Agent Note: Constraint colouring lets constraints share pinned particles

Status: implemented

## Problem

`physics3d.ColorDistanceConstraints`, `ColorBendingConstraints` and `ColorVolumeConstraints` greedily colour constraints so no two in a batch share a particle, and they cannot see particle masses. A pinned particle therefore counts as shared, so N tethers to one pin become N batches (#4994). The parallel CPU solver (`SoftWorld.Workers >= 1`) and `gpuxpbd.GPUSoftSim` run one batch after another, so a 256x256 curtain with tethers to its top-edge pins records up to 256 extra dispatches per iteration on the GPU. Kiln worked around it by giving every tether its own pinned copy of the pin.

## Decision

- No distance, bending or volume projection writes a particle whose `Particle.IsPinned` is true: the CPU solvers write only when the effective inverse mass is positive (and drop a pinned particle's rigid attachment), and the WGSL kernels write only when `pos_invm.w > 0`, which `encodeParticles` sets to 0 for exactly the `IsPinned` particles. Two constraints that share only pinned particles never race, so `buildConstraintColoring` takes a `skip` mask and leaves skipped nodes out of the conflict test; a constraint whose nodes are all skipped takes colour 0. Attached-rigid-body nodes are never skipped.
- `ColorDistanceConstraintsSkipPinned`, `ColorBendingConstraintsSkipPinned` and `ColorVolumeConstraintsSkipPinned` take the particle slice and skip its pinned particles. The existing functions keep their signatures and output.
- `SoftWorld.ensureColoring` and `gpuxpbd.NewGPUSoftSim` use the skipping colouring. `SoftWorld.topologySignature` hashes the indices of pinned particles, so pinning or releasing one rebuilds the cached colouring before constraints that shared it run in parallel. `GPUSoftSim` colours once at creation, which stays valid for pins kept at inverse mass 0 and moved between steps.

## Alternatives considered

- **`ColorDistanceConstraintsMasses(invMass []float32, ...)`**: the issue's first option. A mass slice cannot express `Particle.Pinned` with a positive `InvMass`, which both solvers treat as pinned, so callers would have to rebuild `IsPinned` themselves.
- **Change the existing functions' behaviour**: they take only a particle count, so they cannot know which particles are pinned without a signature change that breaks callers.
- **Keep Kiln's per-tether pin copies**: costs one particle per tether and position syncing every step, and every other caller would need the same workaround.

## Consequences

- N constraints that share only a pinned particle land in one batch; on the GPU this removes up to N-1 dispatches per iteration.
- A pinned particle that at most one constraint touches never decides a colour, so scenes without constraints sharing a pin keep the same colouring and bit-identical results. Scenes where several constraints share a pin, such as a cloth's pinned corners, get a different but still deterministic batch order with `Workers >= 1` and on the GPU, so their results differ from before at float precision. `Workers <= 0` does not colour and is unchanged.
- `pkg/physics3d/xpbd_parallel_pinned_test.go` covers one batch for tethers to one pin (distance, bending, volume), batch independence over free particles, unchanged colouring without shared pins, and Workers 1/2/4/8 bit-identity with tethers and a released pin; `xpbd_parallel_pinned_internal_test.go` checks the cache rebuilds on release; `pkg/physics3d/gpuxpbd/colouring_internal_test.go` checks `NewGPUSoftSim` gets one batch.
