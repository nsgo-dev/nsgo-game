# Agent Note: High-Throughput GPU RayQuery Camera Path Tracer

Status: implemented

The shader and its gate have since grown to the whole material model, and what follows describes the first version: see [the camera path tracer with the whole material model](2026-12-30-lightbake-rayquery-camera-material-model.md).

## Problem

`lightbake.RenderCamera` with `GPUDevice` or `HardwareRayQuery` was slower than the CPU path tracer at every tested resolution and scene size (#4843):

1. `renderCameraRayQuery` capped ray batches at 4096 rays (`min(4096, len(out.Pix))`).
2. Every pixel lane ran sequentially on a single goroutine via `iter.Pull`, ignoring `opts.Workers`.
3. Each batch submitted, called `wait()`, and then called `rqReadBuffer` (which could call `wait()` a second time), causing synchronous host-GPU stalls on every bounce and every light sample.
4. Eligible PBR scenes never used a full GPU compute path tracer even though `bakeAtlasRayQuery` already ran full path tracing on the GPU.

## Decision

`renderCameraRayQuery` in `pkg/render3d/lightbake/rayquery.go` now uses a two-tier GPU architecture that reuses the shared `BLAS`/`TLAS`, `textures`, and `materials_aux` buffers from [GPU RayQuery textured baking](2026-12-23-lightbake-rayquery-bake-textures-4844.md):

- **Full GPU compute camera path tracer (`renderCameraFullRayQuery` / `rqCameraFullWGSL`)**: gated by `canUseFullRayQueryCamera`. Runs the entire per-pixel loop—primary ray generation via `invVP`, metallic-roughness PBR direct lighting (`render3d.PBRReflectWGSL`), GGX VNDF and cosine-hemisphere BSDF importance sampling with power-heuristic MIS, multi-bounce indirect transport, `DirectOnly` environment bounce, emissive triangles, area lights, spot projector cookies, `AlphaMask` cutouts, unlit surfaces, vertex colors, triplanar projection, and solid/gradient/cubemap sky background vs. lighting—entirely on the GPU with zero per-bounce host round trips. Dispatches are chunked by a 4M pixel-sample budget (`rqCamFullSampleBudget`) and device storage buffer limits so large renders stay within GPU watchdog limits.
- **Extended `materials_aux` record (6 `vec4<u32>`s per material)**: adds raw linear `BaseColor`, `Metallic`, `Roughness`, `OcclusionStrength`, and optional `MetallicRoughnessTexture`/`OcclusionTexture` indices plus packed 8-bit sampler flags for all four maps in `info.z`, keeping the total binding count within WebGPU's 8-storage-buffer baseline.
- **Sharded double-buffered wavefront fallback (`renderCameraWavefrontRayQuery`)**: handles scenes with host-only shading or camera features (normal maps, clearcoat, transmission, sheen, anisotropy, subsurface, specular/iridescence extensions, bevel/material AO, decals, terrain, `AlphaBlend`/effects, DoF, panorama, non-box filters, adaptive sampling, passes/light groups, light linking, caustics, visibility flags, or custom light paths). Pixels and lanes are partitioned across `opts.Workers` disjoint shards (100% deterministic for any worker count), batched up to 65,536 rays per GPU dispatch (`rqCamWavefrontMaxBatch`), and double-buffered across two submission slots (`numSlots = 2` above 2048 pixels) so the GPU traces batch N+1 while parallel host workers shade batch N. Shadow rays stay on the same batched GPU path.
- **Single-wait readback**: `runCompute`, `renderCameraFullRayQuery`, and `renderCameraWavefrontRayQuery` enqueue `dev.ReadBuffer` immediately after `dev.Submit` without an intermediate `wait()`, halving synchronization stalls per dispatch.

Related prior design: [RayQuery baking and tetrahedral probes](2026-12-22-lightbake-rayquery-tetra-probes-4401.md).

## Alternatives considered

- **Wavefront-only optimization without a full GPU compute shader**: sharding lanes across `opts.Workers`, raising batches to 64k, and double-buffering removes single-core bottlenecks and cuts round trips by 16x, but multi-light scenes still pay one host-GPU round trip per bounce and per light sample, leaving GPU throughput behind CPU on simple PBR scenes.
- **Porting every advanced BSDF lobe (microfacet normal mapping, random-walk SSS, dispersion, thin-film iridescence, caustics, hair curves) into WGSL immediately**: would duplicate thousands of lines of subtle optical math and risk shader compile-time regressions across backends; gating the full GPU path with `canUseFullRayQueryCamera` and accelerating the wavefront fallback delivers large speedups immediately while preserving exact parity for every feature.

## Consequences

- **Benefits**: On macOS Metal at 512x512 (16 spp, 3 bounces, multi-light textured PBR scene), GPU `RayQuery` `RenderCamera` runs in ~134 ms vs. ~5.09 s on CPU (~38x speedup) with 1 readback, 0.02% frame-mean error, bit-identical determinism for a given `Seed`, and zero GPU resource leaks. Scenes requiring host shading scale across `opts.Workers` with 64k-ray double-buffered batches and remain bit-identical across worker counts.
- **Costs**: `renderCameraFullRayQuery` uses a GPU PCG RNG stream rather than the CPU `splitmix64` stream, so individual pixels at very low sample counts differ by Monte Carlo noise while frame means converge to CPU. `materials_aux` grows by 32 bytes per material (from 64 to 96 bytes).
