# Agent Note: gpuxpbd Step is benchmarked on the hardware GPU, and its AMD slowdown is NSGo's buffer storage mode

Status: implemented

## Problem

`GPUSoftSim.Step` took about 3 ms on a 128x128 cloth and about 105 ms on a 256x256 cloth on an AMD Radeon RX 6900 XT under Metal, 35 times longer for 4 times the particles, while an M1 Max took 14.6 ms (#4988). Nothing in the repository timed `Step` on a real GPU, so neither the cause nor a fix could be measured.

## Decision

- `BenchmarkGPUSoftSimStepHardware` (`pkg/physics3d/gpuxpbd/step_bench_test.go`) times `Step` and `Submit` on `gpu.NewHardwareRenderer`, waiting for the GPU before stopping the timer, on a 128x128 and a 256x256 sheet with two pinned corners and smooth normals, and on a 256x256 sheet with a tether from every free particle to a pin. It reports ns per particle, dispatches per step and colour batches. It is a benchmark, so `go tool nsgo test` skips it; the nightly macOS job runs it with `-benchtime=60x` and only records the numbers, because runner GPUs differ too much for a time limit.
- The measurements put the cause outside `gpuxpbd`. Dispatches (366) and colour batches (8 distance, 14 bending) per step are the same at every size, the workgroup size is 64 everywhere, and a pass that touches only the particle buffer in order (`predict`, 16 dispatches) slows from 0.17 ms to 8.3 ms between 16.6k and 66k particles on the AMD GPU. NSGo's Metal backend creates every buffer with `newBufferWithLength:options:0`, which is `MTLResourceStorageModeShared`; on a discrete GPU that places the buffer in system memory, so once a pass's data outgrows the GPU's 4 MB L2 every access crosses PCIe. With the backend patched to `MTLStorageModePrivate` the same 256x256 step takes 4.0 ms instead of 138 ms. That fix belongs in NSGo and is reported there.
- The tether fixture measures #4994 separately: tethers to one pin each take their own colour batch, 33027 batches on a 256x256 sheet and 1.8 s per step on Apple silicon; #4994's colouring fix brings it to 9 batches and about 10 ms.

## Alternatives considered

- **Write only the position field in the constraint kernels**: 25% faster on Apple silicon, but 40 to 60% slower on the AMD GPU while its buffers are in system memory, where partial writes cost more than whole 64-byte ones. Not landed.
- **Split positions into their own 16-byte buffer**: would keep the constraint passes' particle data inside L2 up to about 260k particles while buffers stay in system memory, but it changes every kernel and buffer for a gain the NSGo fix delivers on its own, and the cliff returns at larger sheets.
- **A timing test with a limit in the normal test lane**: hosted GPUs and shared build machines vary too much; it would fail without a code change.

## Consequences

- A regression in step time shows in the nightly macOS log and can be measured on any Mac with `go tool nsgo test -run '^$' -bench '^BenchmarkGPUSoftSimStepHardware$' ./pkg/physics3d/gpuxpbd -- -benchtime=60x`.
- #4988 stays open until NSGo allocates buffers in GPU memory on devices without unified memory.
