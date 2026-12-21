# Agent Note: Deterministic parallel CPU and GPU compute XPBD cloth and 3D fluid solvers

Status: implemented

## Problem

High-resolution cloth (`physics3d.SoftWorld`) and 3D fluid/liquid simulations (`fluid3d.Domain`, `fluid3d.LiquidDomain`) were bottlenecked on single-threaded CPU execution and CPU-to-GPU upload stalls (#4383):

1. `physics3d.SoftWorld.Step` ran strictly single-threaded, and `pkg/physics3d` is in `headlessPackages` (must never import `github.com/nsgo-dev/nsgo/...`), preventing GPU compute code from living inside `pkg/physics3d` directly.
2. `fluid3d.LiquidDomain.Step` and `SurfaceSDF` ran strictly single-goroutine, while `fluid3d.Domain` only activated Z-slab workers via an implicit `GOMAXPROCS` heuristic and lacked a GPU compute backend that writes directly into a `gpu.Dim3D` texture.
3. Both parallel CPU solvers must remain bit-identical across `Workers=1` and `Workers=4` (and preserve existing `SoftWorld` golden checksums when `Workers == 0` and `pkg/physics3d`'s zero arm64 FMA invariant).

## Decision

1. **Deterministic graph-colored parallel XPBD in `pkg/physics3d`**:
   - Add `SoftWorld.Workers` (`<= 0` keeps the legacy sequential constraint sweep order so existing golden checksum `TestGoldenSoftWorld3D` is untouched; `>= 1` uses deterministic greedy graph coloring over distance, bending, and volume constraints, including attached-rigid-body conflict edges for distance constraints).
   - Within each color batch, all constraints touch disjoint particles and disjoint tracked rigid bodies, so `workpool.Run` executes them concurrently with zero races and bit-identical results for any positive `Workers`.
   - Parallelize per-particle prediction, world collision resolution, velocity derivation, writeback, and `ComputeVertexNormals` (accumulating incident face normals in canonical ascending triangle order via CSR adjacency) while keeping every multiply-add FMA-free on arm64.
2. **Separate opt-in GPU compute XPBD subpackage (`pkg/physics3d/gpuxpbd`)**:
   - Keep `pkg/physics3d` 100% NSGo-free by placing `GPUSoftSim` in experimental subpackage `pkg/physics3d/gpuxpbd`, sharing `physics3d.ColorDistanceConstraints` and `physics3d.ColorBendingConstraints`.
   - Split compute bind group layouts by stage (`sim` = 1 storage buffer, `constraint` = 5 storage buffers, `mesh` = 6 storage buffers, `batch` = 0 storage buffers) so every compute pipeline stays strictly within the portable 8-storage-buffer-per-stage limit (WebGPU, D3D11 `cs_5_0`, OpenGL 4.3), and map 1D dispatches onto 2D `(wx, wy)` workgroup grids bounded by `MaxComputeWorkgroupsPerDim` while checking every `ComputePass.Dispatch` error.
   - On `dev != nil && dev.SupportsCompute()`, execute predict, per-color distance/bending passes, analytic sphere/plane colliders with Coulomb friction, velocity update, and two-pass face/vertex normal packing directly into a `UsageStorage|UsageVertex` buffer with zero per-frame CPU readbacks; otherwise fall back transparently to a CPU `SoftWorld` solving the exact same constraint set (particles, distances, bendings, and per-substep analytic sphere/plane colliders with matching friction).
3. **Deterministic parallel CPU `fluid3d.Domain` & `fluid3d.LiquidDomain`**:
   - Expose explicit `Workers` on `Config`/`Domain` and `LiquidConfig`/`LiquidDomain`.
   - For `LiquidDomain`, avoid nondeterministic float atomics and per-worker grid copies by bucketing particles per Z-slice in strict ascending index order and running a 3-color Z-slice scatter (`k % 3 == 0, 1, 2`), since every trilinear splat touches only Z-slices `{k-1, k, k+1}`. Parallelize extrapolation, gravity, viscosity, PCG `applyA`, fixed-256-cell-tile `dotCells` reductions (summed in canonical tile order), pressure gradient projection, G2P, RK2 advection, and `SurfaceSDF` for bit-identical hashes and SDFs across any `Workers`.
4. **Separate opt-in WGSL GPU compute fluid subpackage (`pkg/fluid3d/gpufluid`)**:
   - Because `pkg/mesh3d` imports `pkg/fluid3d` (for `MarchingCubes.ExtractLiquidSurface`) and `TestCPUGeometryPackagesDoNotDependOnRenderer` forbids `pkg/mesh3d`, `pkg/voxel`, and `pkg/world3d/csg` from linking `github.com/nsgo-dev/nsgo/gpu`, `GPUDomain` and `GPULiquidDomain` live in experimental subpackage `pkg/fluid3d/gpufluid`.
   - Split bind group layouts per stage so every compute pipeline stays at `<= 8` storage buffers (`GPUDomain`: `sim` = 7 storage buffers with sources moved to a uniform block, `pack` = 2; `GPULiquidDomain`: `p2g` = 7, `extrapolate` = 3, `pressure` = 6, `advect/pack` = 6), use 2D workgroup grids for 1D particle passes bounded by `MaxComputeWorkgroupsPerDim`, and propagate every `ComputePass.Dispatch` error.
   - Because `nsgo/gpu` v0.7.0 rejects `TextureStorageBinding` on `gpu.Dim3D` textures (tracked upstream at https://github.com/nsgo-dev/nsgo/issues/5317), both GPU solvers simulate in storage buffers and pack `FormatRGBA16Float` voxels via pure-WGSL bitwise `f32_to_f16` into a 256-byte-row-aligned staging buffer copied directly into a `gpu.Dim3D` `gpu.Texture` via `Encoder.CopyBufferToTexture` with zero per-frame CPU readbacks.
   - In `GPULiquidDomain`, fixed-point P2G uses `FIXED_SCALE = 256` with `round(...)`, skips zero-quantized weights (`qw == 0u`), and clamps per-axis particle speed to `[-64, 64]` m/s so >131k full-speed particles in one voxel cannot overflow signed `i32`; two ping-pong free-surface velocity extrapolation passes run before divergence (on both `saved_vel` and `vel_grid`) and after projection before G2P/RK2 advection; per-step `LiquidSource` inflows return `gpu.ErrUnsupported` on the GPU path rather than being silently ignored.
   - Both types fall back transparently to CPU `fluid3d.Domain`/`fluid3d.LiquidDomain` when `dev == nil`, `!dev.SupportsCompute()`, or `!dev.SupportsTexture3D()`, clear both simulation state and `Texture()` on `Reset(enc)`, and provide idempotent `Close()`.

## Alternatives considered

- **Adding GPU compute directly to `pkg/physics3d` or `pkg/fluid3d`**: rejected because `TestHeadlessPackagesDoNotDependOnNSGo` forbids `pkg/physics3d` from importing `github.com/nsgo-dev/nsgo/...` and `TestCPUGeometryPackagesDoNotDependOnRenderer` forbids `pkg/mesh3d` (which imports `pkg/fluid3d`), `pkg/voxel`, and `pkg/world3d/csg` from linking `github.com/nsgo-dev/nsgo/gpu`. Placing GPU compute in `pkg/physics3d/gpuxpbd` and `pkg/fluid3d/gpufluid` keeps both base simulation packages pure Go and GPU-free.
- **Per-worker grid accumulation buffers for `LiquidDomain` P2G**: rejected because allocating `Workers` full 3D velocity/weight grids scales memory linearly with thread count on `128^3`-class domains and makes float addition order depend on worker partitioning. The 3-color Z-slice scatter uses O(N + NZ) scratch memory and guarantees identical addition order across all worker counts.
- **Using `texture_storage_3d` directly in WGSL**: rejected because `nsgo/gpu@v0.7.0` explicitly rejects `TextureStorageBinding` on `Dim3D` textures (`device.go:2304`, tracked at https://github.com/nsgo-dev/nsgo/issues/5317). Packing into a 256-byte-aligned storage buffer + `CopyBufferToTexture` works across Software, Metal, Vulkan, D3D11, OpenGL, and WebGPU with zero CPU readback.

## Consequences

- `pkg/physics3d` stays NSGo-free and zero-FMA on arm64 while supporting deterministic multi-core XPBD (`SoftWorld.Workers`) and preserving legacy `Workers == 0` golden checksums; `pkg/fluid3d` stays GPU-free so `pkg/mesh3d`, `pkg/voxel`, and `pkg/world3d/csg` never link `nsgo/gpu`.
- High-vertex visual cloth and 3D smoke/liquid domains can opt into WGSL GPU compute (`gpuxpbd.GPUSoftSim`, `gpufluid.GPUDomain`, `gpufluid.GPULiquidDomain`) with zero per-frame CPU readbacks and automatic CPU fallback on compute-free devices.
- Future updates that add `TextureStorageBinding` for `Dim3D` in `nsgo/gpu` can replace the pack buffer + `CopyBufferToTexture` step transparently behind `GPUDomain.Texture()` and `GPULiquidDomain.Texture()`.
