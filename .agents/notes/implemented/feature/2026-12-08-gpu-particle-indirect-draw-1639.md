# Agent Note: GPU particle alive-list compaction and DrawIndexedIndirect

Status: implemented

## Problem

After [GPU particle sorting and stats](2026-12-04-gpu-particle-sort-and-stats-1639.md), `GPUEmitter3D.Draw` still called `RenderPass.DrawIndexedInstanced(6, capacity, ...)` over every slot because NSGo lacked indirect draw. Dead slots emitted zero-sized degenerate quads that still went through vertex processing, and additive emitters left gaps between live slots. With `RenderPass.DrawIndexedIndirect` now available in NSGo (`nsgo-dev/nsgo#3296`), `GPUEmitter3D` needs GPU-side alive-list compaction and indirect draw with zero CPU readback.

## Decision

- `GPUEmitter3D` allocates a 20-byte `indirect` buffer (`UsageStorage | UsageIndirect | UsageCopySrc | UsageCopyDst`), initialized to `{6, 0, 0, 0, 0}` so calling `Draw` before the first `Simulate` draws zero instances. `GPUEmitter3D.IndirectBuffer()` exposes it alongside `InstanceBuffer()`.
- The shared compute bind group adds `@binding(6)` for `indirect`, and `@binding(5)` (`keys`) is typed as `array<u32>` so both sorted and additive paths share the same binding without struct-level type punning:
  - **Sorted emitters (`Blend != BlendAdditive`)**: `sort_keys` and `sort_step` already place all live particles in `[0, liveCount)` (key `< 0xffffffffu`) and dead/padding entries after them (`key == 0xffffffffu`). Inside `pack`, invocation `0` binary-searches `keys[0..capacity)` in at most `ceil(log2(capacity))` iterations to find `liveCount` and writes `{6, liveCount, 0, 0, 0}` into `indirect`.
  - **Additive emitters (`Blend == BlendAdditive`)**: `keys` holds two disjoint `capacity`-length `u32` halves (`8 * capacity` bytes). `compact_init` writes `1u` for live slots and `0u` for dead slots; `compact_step` runs `ceil(log2(capacity))` pre-baked Hillis-Steele inclusive prefix-sum passes ping-ponging between the two halves (18 dispatches at 200,000 particles). Inside `pack`, invocation `0` writes `{6, liveCount, 0, 0, 0}` from the final prefix-sum entry, every live particle writes to `dst = scan[i] - 1` (preserving exact slot order), and every invocation `i >= liveCount` zeroes `instances[i*10 .. i*10+9]` (disjoint from `[0, liveCount)`).
- `GPUEmitter3D.Draw` calls `pass.DrawIndexedIndirect(g.indirect, 0)`. `SimulatedEmitter3D.DrawnInstances` returns `s.gpuEmit.Count()` on the GPU path so `render3d.ParticleStats` reflects the live instances actually drawn.

## Constraints from NSGo

- NSGo's WGSL compiler currently rejects `atomic<u32>` and `atomic*` built-ins even in compute pipelines (`internal/shader/wgsl/check.go:599-600`, `call.go:81-83`; tracked in `nsgo-dev/nsgo#3389`). Using a Hillis-Steele ping-pong prefix sum for additive emitters and a binary search on sorted keys for alpha-blended emitters avoids atomics entirely while running identically on every hardware backend and `gpu.SoftwareRenderer`.

## Alternatives considered

- **Single-pass `atomicAdd` append into `indirect[1]`**: simpler and only one dispatch for additive emitters, but blocked by `nsgo-dev/nsgo#3389`. Once compute atomics land in NSGo, `compact_init` / `compact_step` can be replaced by an atomic counter pass without changing the public API or indirect buffer layout.
- **CPU-written `indirect[1] = g.Count()` via `WriteBuffer`**: avoids GPU counting, but violates GPU ownership of the live count and cannot support multiple `Simulate` calls recorded into one compute pass before submission.
- **Leaving trailing instance slots unzeroed**: safe for `DrawIndexedIndirect`, but breaks tests and callers inspecting `InstanceBuffer()` across frames. Zeroing `i >= liveCount` inside `pack` costs no extra pass and has zero write overlap with `[0, liveCount)`.

## Testing

`TestGPUEmitter3DIndirectBufferAndCompaction` verifies initial `{6, 0, 0, 0, 0}` arguments, dense `[0, liveCount)` compaction with zeroed trailing slots and exact `{6, liveCount, 0, 0, 0}` indirect arguments across frames with staggered deaths, and reset to `0` after `Clear` for both additive and alpha-blended emitters (including single-slot and non-power-of-two capacities). `TestGPUSortStagesCoverEveryPowerOfTwo` checks the additive compaction stage count and scan buffer size. `TestParticleStatsCountsBothSimulators` verifies `render3d.ParticleStats` reports live GPU triangles and vertices.

## Consequences

- Both alpha-blended and additive GPU emitters draw only live particles through `DrawIndexedIndirect` with zero CPU readback, completing the remaining GPU simulation work under #1639.
- Additive emitters run `ceil(log2(capacity))` prefix-sum dispatches per `Simulate` until `nsgo-dev/nsgo#3389` allows replacing them with a single atomic-append pass.
