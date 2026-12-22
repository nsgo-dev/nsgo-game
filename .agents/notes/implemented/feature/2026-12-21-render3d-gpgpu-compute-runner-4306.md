# Agent Note: General-purpose GPGPU compute and ping-pong simulation runner in render3d

Status: implemented

## Problem

`pkg/render3d` previously had no reusable GPGPU or ping-pong simulation runner comparable to Three.js `GPUComputationRenderer` or WebGPU `ComputeNode` (#4306). Every GPU simulation had to hand-roll double-buffered ping-pong storage buffers or textures, bind-group parity caches, dependency ordering, uniform alignment, 2D fragment-shader fallbacks for compute-free profiles (WebGL 2 / OpenGL ES 3.0), and `render3d.Resources()` tracking.

## Decision

Add `GPGPURunner` and `ComputePass` in `pkg/render3d/gpgpu.go`:

- **Named ping-pong variables and typed uniforms**:
  - `GPGPUVarBuffer` allocates double-buffered (or `SingleBuffered`) storage buffers (`UsageStorage | UsageCopyDst | UsageCopySrc | ExtraUsage`) exposed via `CurrentBuffer` and `PreviousBuffer`.
  - `GPGPUVarTexture2D` allocates ping-pong `gpu.Dim2D` textures (`FormatRGBA16Float`, `FormatRGBA32Float`, `FormatR32Float`, `FormatRGBA8Unorm`) with `TextureStorageBinding` on compute devices or `TextureRenderAttachment` on fragment-fallback devices. Each ping-pong slot owns a distinct pre-allocated `*GPUTexture` wrapper so `CurrentTexture(name)` performs zero allocations per swap while still signalling pointer changes to `CustomMaterial.SetTexture` (hitting its 8-entry bind-group cache) and plugging cleanly into `Material`.
  - `GPGPUVarTexture3D` works around `nsgo/gpu@v0.7.0`'s rejection of `TextureStorageBinding` on `gpu.Dim3D` textures (https://github.com/nsgo-dev/nsgo/issues/5317, consistent with [Deterministic parallel CPU and GPU compute XPBD cloth and 3D fluid solvers](./2026-12-21-physics3d-fluid3d-parallel-gpu-4383.md)) by simulating in 256-byte-row-aligned ping-pong storage buffers (`VolumeLayout`) and copying written outputs into a sampleable `gpu.Dim3D` `*GPUTexture` via `Encoder.CopyBufferToTexture` with zero CPU readbacks.
  - `GPGPUUniformDesc` allocates 16-byte-aligned uniform buffers updated via `SetUniformBytes` (zero allocations) or `SetUniform` (`binary.Encode` directly into the pre-allocated scratch slice) and flushed before dispatch.
- **Deterministic dependency graph and portable compute limits**:
  - `topoSortComputePasses` runs Kahn's algorithm with declaration-index tie-breaking so independent passes execute in declared order while missing dependencies, self-dependencies, and cycles return `ErrInvalidGPGPU`.
  - Each compute pass enforces `<= MaxGPGPUStorageBuffers` (8, matching WebGPU, Direct3D 11 `cs_5_0`, and OpenGL 4.3), `<= MaxGPGPUStorageTextures` (4), and `<= dev.Limits().MaxComputeWorkgroupsPerDim`, checks every `ComputePass.Dispatch` error, and always closes the active `gpu.ComputePass` even on failure.
  - Written ping-pong variables flip immediately after each pass so downstream passes in the same `Step` read freshly written outputs. Each `ComputePass` caches `*gpu.BindGroup` instances in a small slice keyed by a `uint64` binding-parity bitmask (zero steady-state allocations).
- **Automatic 2D fragment-shader fallback**:
  - When `!dev.SupportsCompute()` or `GPGPURunnerDesc.ForceFragmentFallback` is true, 2D texture passes compile `FragmentWGSL` (auto-prepending `GPGPUFullscreenVertexWGSL` when no `@vertex` function is declared), route `GPGPUBindWrite` bindings to render-pass `ColorAttachments`, and flip ping-pong slots identically to compute passes.
- **Transactional `Resize`, idempotent `Close`, and `Resources()` tracking**:
  - Every allocated buffer and texture is tracked in `render3d.Resources()` under owner `"gpgpu"`.
  - `Resize(width, height)` allocates all resized 2D textures before swapping and releasing old ones (rolling back on error), invalidates old `*GPUTexture` handles, recomputes auto-derived dispatch counts, and clears cached bind groups. `Close()` is idempotent and leaves subsequent mutating calls returning `ErrInvalidGPGPU`.

## Alternatives considered

- **Mutating a single `*GPUTexture`'s internal `*gpu.Texture` pointer in place on ping-pong swap** — Gives callers one unchanging pointer, but breaks `CustomMaterial.SetTexture`, which caches `@group(1)` bind groups by `*GPUTexture` pointer identity and would keep sampling the stale ping-pong texture. Returning one of two pre-allocated `*GPUTexture` wrappers per ping-pong variable achieves zero allocations on swap and hits `CustomMaterial`'s existing bind-group cache automatically.
- **Requiring `texture_storage_3d` directly for 3D volume variables** — Cleaner WGSL when upstream supports it, but rejected at texture creation time by `nsgo/gpu@v0.7.0` (`gpu/device.go:2304`, tracked at https://github.com/nsgo-dev/nsgo/issues/5317). The 256-byte-aligned storage buffer + `CopyBufferToTexture` staging pattern works across all compute-capable backends today and can adopt direct 3D storage textures later behind the same `CurrentTexture` API.
- **Deferring all ping-pong swaps to the end of `Step` instead of flipping per pass** — Matches Jacobi-style fully synchronous steps, but prevents Pass B (depending on Pass A) from reading Pass A's newly written output inside the same `Step` without introducing extra intermediate variable names. Per-pass flipping matches `GPUComputationRenderer` and multi-stage physics/fluid pipelines; synchronous reads are still expressible by ordering passes accordingly.

## Consequences

- **Benefits**:
  - Callers can build multi-pass GPU simulations (wave heightfields, N-body particles, 3D volumes) in `pkg/render3d` with zero CPU readbacks, deterministic dependency ordering, automatic WebGL 2 / GLES 3.0 2D fragment fallback, and accurate `Resources()` accounting.
  - `Resize` and `Close` leak zero GPU resources or `Resources()` entries, verified under `-race`.
- **Costs and known limits**:
  - Fragment-shader fallback supports only `GPGPUVarTexture2D` variables; simulations requiring `GPGPUVarBuffer` or `GPGPUVarTexture3D` require compute support or a caller-provided CPU fallback.
  - `GPGPUVarTexture3D` uses 256-byte-padded rows in its staging storage buffers (`VolumeLayout`), so shaders writing 3D volumes index rows by `bytesPerRow` rather than tightly packed width until upstream `nsgo#5317` lands.
