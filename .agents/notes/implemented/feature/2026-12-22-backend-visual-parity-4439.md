# Agent Note: Cross-GPU backend 3D visual parity regression suite (#4439)

Status: implemented

## Problem

3D visual regression tests in `pkg/render3d` and `pkg/scenemodel` ran almost exclusively on `gpu.NewSoftwareRenderer` or `nsgotest`'s software GPU. The only hardware GPU test in `pkg/scenemodel` (`TestToonAndFeaturePipelinesCompileOnHardware`, [shader declaration order](../../implemented/testing/2026-12-12-scenemodel-shader-declaration-order-3940.md)) verified shader compilation without drawing or reading back pixels. Shader translation defects (MSL vs. HLSL vs. GLSL vs. WGSL), NDC Y-flips, texture sampler wrapping divergences, and post-processing format bugs could pass software tests while rendering blank or corrupted frames on Metal, Direct3D 11, OpenGL/EGL, WebGPU, or WebGL 2.

## Decision

Add a reusable, deterministic cross-GPU visual parity framework in `pkg/gametest`, a shared 7-scene procedural 3D corpus in `pkg/scenemodel`, a Chromium WebGPU/WebGL 2 WebAssembly harness in `tools/backendparity`, and CI steps in existing jobs of `.github/workflows/nightly.yml`:

- **`pkg/gametest/parity.go`**: Pure-Go perceptual and per-channel comparison (`CompareImages`, `CheckParity`, `CompositeParityDiff`, `WriteParityArtifacts`, `AssertBackendParity`, `OpenHardwareRenderer`, `RequireHardwareBackend`). Computes RGB RMSE, PSNR, O(W×H) summed-area-table 8×8 windowed luminance SSIM, max channel delta, exceeding-pixel ratio, and 5-bit quantized dominant-color blank-frame detection. Default tolerances are keyed by `gpu.GraphicsAPI` (`dev.Adapter().API`) via `DefaultBackendParityTolerance`. Failures emit a 3-panel side-by-side PNG (`reference | actual | dimmed grayscale + magenta diff`) and JSON report under `NSGO_PARITY_DIFF_DIR` (falling back to `GOLDEN_DIFF_DIR` or `t.TempDir()`). When `NSGO_REQUIRE_HARDWARE_GPU=1` is set, `OpenHardwareRenderer` fails loudly rather than skipping on device init failure.
- **`pkg/scenemodel/backend_parity_corpus.go` & `pkg/scenemodel/backend_parity_test.go`**: Deterministic, asset-free 7-scene procedural corpus at `128×96` covering:
  1. `pbr_normal` — PBR metallic/roughness + procedural tangent-space normal map
  2. `material_lobes` — clearcoat + sheen + solid subsurface material lobes
  3. `ibl_csm_shadows` — gradient sky IBL + 4-cascade CSM directional shadows
  4. `cutout_transmission` — alpha cutout (`AlphaModeMask`) + refractive transmission
  5. `skinned_morph` — 2-bone skinned mesh + 2 weighted morph targets
  6. `toon_outline` — stepped cel shading + inverted-hull screen-space outlines
  7. `hdr_bloom_tonemap_fxaa` — HDR `PostTarget` bloom + ACES tone map + GPU `FXAAPostPass`
  `TestBackendVisualParity` renders software references concurrently across available CPU cores, renders every scene on `gpu.NewHardwareRenderer`, asserts parity and zero `render3d.ResourceSummary()` leaks.
- **`tools/backendparity/`**: Shares `scenemodel.BackendParityCorpus` and `scenemodel.RecordBackendParityScene` directly. `tools/backendparity/wasm` mounts a `128×96` `gpu.View`, renders all 7 scenes, reads back pixels via `dev.ReadSurface`, and publishes PNGs + reported `dev.Adapter().API` to `window.__nsgoBackendParityResult`. `tools/backendparity/run-web.mjs` drives Playwright's bundled Chromium across both WebGPU and forced WebGL 2 (`globalThis.__nsgoForceWebGL2 = true`) and invokes `go run ./tools/backendparity -compare` to verify parity and write diff artifacts on mismatch.
- **`.github/workflows/nightly.yml`**: Adds parity steps and failure-only `actions/upload-artifact` steps strictly inside existing jobs without adding any new jobs or matrix entries:
  - `macos` (`macos-15`): Metal parity with `NSGO_REQUIRE_HARDWARE_GPU=1`.
  - `race-linux` (`scenemodel A-M` shard, where Mesa EGL/llvmpipe is already installed): OpenGL/EGL parity with `NSGO_REQUIRE_HARDWARE_GPU=1`.
  - `web-smoke` (`ubuntu-24.04`, where Playwright Chromium is already installed): builds `tools/backendparity/wasm` and runs `tools/backendparity/run-web.mjs` for WebGPU + WebGL 2.
  - Windows Direct3D 11 runs `TestBackendVisualParity` through `nightly.yml`'s `ci` reusable workflow (`ci.yml`'s `Test (Windows)` job) without allocating an extra Windows runner.

### Live verification & upstream NSGo findings

Running the parity suite live on Apple M4 Pro (Metal) and Playwright Chromium (WebGL 2 SwiftShader) immediately exposed three real backend bugs in NSGo v0.7.0 (confirmed against upstream `nsgo-dev/nsgo` `main`):

1. **Software 2D bilinear repeat clamp (`nsgo-dev/nsgo#5247`)**: `internal/driver/gpu_software.go:6224-6225` (`sampleSoftLevel`) hardcodes `min(max(x+offX, 0), w-1)` instead of calling `wrapTexelIdx(x+offX, w, desc.AddressU)` under `GPUAddressRepeat` (unlike `sampleSoftLevel3D` right below it). The backdrop stripe texture in `cutout_transmission` keeps matching border texels across the `u=0/1` seam as a scoped workaround citing `#5247`, after which all 7 corpus scenes pass on Metal with `SSIM >= 0.9979` and `RMSE <= 1.223` (6 of 7 scenes have `RMSE <= 0.243` and `SSIM >= 0.9999`).
2. **WebGL 2 `HALF_FLOAT` / `FLOAT` `texSubImage2D` typed-array mismatch**: `internal/platform/webgl/backend.go:771-795` always wraps uploaded texture bytes in a `Uint8Array` regardless of `tex.info.Type`. WebGL 2 rejects `HALF_FLOAT` uploads unless passed a `Uint16Array` (and `FLOAT` unless passed a `Float32Array`), failing every `FormatRGBA16Float` HDR skybox and IBL cubemap upload with `GL_INVALID_OPERATION` and rendering those skies/reflections solid black.
3. **WebGL 2 chained offscreen FBO Y-flip**: On `hdr_bloom_tonemap_fxaa` (HDR target -> Bloom -> ToneMap -> FXAA), the scene geometry and floor render vertically inverted relative to the bloom halo on WebGL 2, while single-pass `toon_outline` passes cleanly (`RMSE=3.385`, `SSIM=0.9984`).

Tolerances are intentionally kept strict rather than loosened so both WebGL 2 defects fail loudly with side-by-side diff artifacts until fixed upstream in NSGo.

## Alternatives considered

### Check in pre-rendered golden PNGs per scene instead of rendering software references at test time

Storing committed golden PNGs would avoid software rasterization time during hardware runs, but any intentional lighting or tone-map refinement in `pkg/render3d` or `pkg/scenemodel` would require regenerating golden binaries across repositories, and software-vs-hardware bugs would be conflated with stale goldens. Rendering `gpu.NewSoftwareRenderer` live at `128×96` guarantees zero golden drift, keeps the repository free of extra binary fixtures, and runs in seconds.

### Add dedicated per-OS CI jobs in `nightly.yml`

Separate Linux/macOS/Windows/Web visual parity jobs would isolate logs, but violate the repository CI concurrency budget (20 org runners, 5 macOS) documented in `AGENTS.md`. Adding steps to the existing `macos`, `race-linux` (`scenemodel A-M` shard), and `web-smoke` jobs reuses already-installed Mesa EGL, Go build caches, and Playwright Chromium with zero extra runner demand.

## Consequences

- **Benefits**: Catches real shader-translation, Y-flip, sampler, post-processing, and blank-render regressions across Metal, Direct3D 11, OpenGL/EGL, WebGPU, and WebGL 2, with automatic side-by-side diff PNGs uploaded on CI failure.
- **Costs**: Adds exported parity helpers to `pkg/gametest` and the 7-scene corpus helpers to `pkg/scenemodel` (both experimental packages); runs ~5–15s of additional test work in `nightly.yml` jobs.
- **Follow-up**: Once `nsgo-dev/nsgo#5247` is fixed and upgraded in `go.mod`, the border-matching workaround comment in `buildParityCutoutTransmissionScene` can be removed, and `ci.yml`'s `windows` job can optionally set `NSGO_REQUIRE_HARDWARE_GPU=1` + artifact upload in a dedicated CI change.
