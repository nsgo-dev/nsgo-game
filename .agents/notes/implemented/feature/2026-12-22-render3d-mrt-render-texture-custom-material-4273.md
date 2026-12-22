# Agent Note: Multiple Render Targets (MRT) for RenderTexture and CustomMaterial

Status: implemented

## Problem

`nsgo/gpu` v0.7.0 exposes `Limits.MaxColorAttachments`, `PipelineDesc.Targets []ColorTargetState`, and multi-attachment `RenderPassDesc.ColorAttachments`, but `pkg/render3d` only wrapped single-color targets:

1. `RenderTextureDesc` and `RenderTexture` ([RTT and multi-viewports](../../implemented/feature/2026-11-24-render3d-rtt-and-multi-viewports.md)) allocated strictly one color attachment plus optional depth, forcing G-buffers, deferred passes, and multi-AOV shaders to either manage raw `*gpu.Texture` sets manually or re-render scene geometry in separate passes.
2. `CustomShaderDesc` and `CustomMaterial` ([custom shader materials](../../implemented/feature/2026-11-24-render3d-custom-shader-materials.md)) accepted only a single `ColorFormat` and `Blend` and hardcoded a 1-element `Targets` slice in `buildCustomPipelineDesc`, preventing WGSL fragment shaders from outputting structs with `@location(0)`, `@location(1)`, `@location(2)`, etc.

## Decision

Extend `RenderTexture` (`pkg/render3d/viewport.go`, `pkg/render3d/mrt.go`) and `CustomMaterial` (`pkg/render3d/custom_material.go`) with backwards-compatible Multiple Render Targets (MRT) support:

- **Multi-attachment `RenderTexture` (`pkg/render3d/mrt.go`, `pkg/render3d/viewport.go`)**:
  - Add `RenderAttachmentDesc{Label, Format, Sampler}` and `RenderTextureDesc.ColorAttachments []RenderAttachmentDesc` (mutually exclusive with non-zero `ColorFormat`, preserving 100% single-attachment compatibility when empty).
  - Validate dimensions against `MaxTextureDimension2D`, attachment count against `max(dev.Limits().MaxColorAttachments, 1)`, format renderability (rejecting depth/stencil, compressed, import-only `R16Unorm`/`RG16Unorm`, unknown, and device-unsupported formats), and `MSAA4x` support before allocating any GPU texture.
  - Allocate all color attachments (plus matching single-sampled resolve textures when `SampleCount == 4`) and optional depth transactionally inside `ownedChildScope(cx)` + `runInScope`, threading `Retained` into every texture descriptor and tracking exact per-attachment bytes (including MSAA, resolve, mip chain, and layers) in `Resources()` and `ByteSize()`.
  - Keep existing 0-argument `ColorTexture()`, `Texture()`, `GPUTexture()`, `Target()`, `PassDesc(...)`, and `Resize(dev, width, height uint32) (bool, error)` unchanged, and expose indexed MRT accessors: `ColorCount()`, `ColorTextureAt(i)`, `ColorAttachmentTexture(i)`, `ColorGPUTexture(i)` (non-owning `*GPUTexture` wrapper that re-wraps safely if detached), `ColorFormatAt(i)`, `ColorLabelAt(i)`, `ColorSamplerOptions(i)`, `ColorSampler(dev, i)`, `ColorTargets()`, `ClearPassDesc` / `ClearPassDescFor` / `BeginClearPass` (defaulting omitted clears to `core.Transparent`), and `LoadPassDesc` / `LoadPassDescFor` / `BeginLoadPass`.
  - Track `usedInFrame` across pass creation (`PassDesc*`, `ClearPassDesc*`, `LoadPassDesc*`, `GenerateMipmapsPass`). When `Resize` runs after a pass was recorded in the current frame, retire old attachments/scopes/tracking IDs until `BeginFrame()` or `Close()` so in-flight encoders never reference closed textures; when `Resize` runs before any pass is recorded in the frame, release immediately so existing resize tests and setup flows keep deterministic immediate cleanup.
  - Apply `LoadOp` across all `desc.ColorAttachments` in `ViewportRenderer` pass helpers (`buildInitialPassDesc`, `buildReopenPassDesc`, `buildContinuationPassDesc`), and use per-attachment `mipDownsampler` instances so `GenerateMipmaps` / `GenerateMipmapsPass` work across mixed-format MRT attachments without resetting scratch state mid-encoder.
- **Multi-target `CustomMaterial` (`pkg/render3d/custom_material.go`)**:
  - Add `CustomShaderDesc.ColorTargets []gpu.ColorTargetState` (mutually exclusive with `ColorFormat`/`Blend`, falling back to single `ColorFormat`/`Blend` when empty).
  - Validate per-target color formats, `WriteMask` bits (defaulting `0` to `gpu.ColorWriteAll` while preserving `gpu.ColorWriteNone`), `MaxColorAttachments`, device format support, and reject `len(ColorTargets) > 1` on `ShaderKage` (whose generated entry point emits a single `@location(0) vec4<f32>`).
  - Update `Clone()` (deep-copying each target's `Blend` pointer), `CompileCheckDesc` (validating cross-backend MRT lowering across MSL, HLSL, GLSL 3.30, GLSL ES 3.00, and WGSL), `buildCustomPipelineDesc`, and expose `CustomMaterial.ColorTargets()` / `ColorTargetCount()`.

## Alternatives considered

- **Introduce a separate `MultiRenderTarget` struct with overloaded method names (`ColorTexture(i)`, `PassDesc([]color.RGBA, float32)`, `Resize(dev, w, h int) error`)**: would avoid `ColorTextureAt(i)` / `ClearPassDesc` names, but duplicates `RenderTexture`'s entire lifecycle, mipmap, array-layer, `ViewportRenderer`, and readback machinery while splitting `uint32`/`core.Color` conventions from the rest of `pkg/render3d`. Extending `RenderTexture` directly keeps one canonical offscreen render target type and lets `ViewportRenderer` and existing helpers work on MRT targets without type conversion.
- **Always defer `Resize` cleanup unconditionally until `BeginFrame()`**: simpler state machine, but breaks existing callers and tests (`TestRenderTextureResizeAndRebind`, `TestRenderTextureScopeDisposal`) that resize before recording a pass and expect prior handles to become invalid immediately without calling `BeginFrame()`. Gating deferral on `usedInFrame` (matching `HiZPyramid`) protects active encoders while preserving immediate release when unused.
- **Expose a float-HDR `PassDescLinear([][4]float32, float32)` clear helper**: considered for `RGBA16Float`/`R32Float` attachments, but `nsgo/gpu` v0.7.0 `gpu.ColorAttachment.ClearColor` is strictly 8-bit `core.Color`. Adding a linear float clear signature that silently clamps and quantizes values > 1.0 to 8-bit would mislead callers; HDR clears beyond `[0, 1]` should be written via a fullscreen clear pass until `nsgo/gpu` adds float clear colors.

## Consequences

- **Benefits**: Single-pass G-buffers, deferred pipelines, and multi-output custom shaders work natively through `RenderTexture` + `CustomMaterial` with mixed formats, optional 4x MSAA per-attachment resolve, `Retained` device-loss survival, exact `Resources()` VRAM tracking, and zero breaking changes to existing single-target callers.
- **Costs**: Mid-frame `Resize` keeps both old and new attachment sets resident in VRAM (and reflected in `Resources()`) until the caller invokes `BeginFrame()` or `Close()`. `RenderTexture.ReadPixels` / `ReadPixelsFloat32` remain scoped to attachment 0 (`rt.Texture()`); callers reading back secondary attachments read `rt.ColorTextureAt(i)` via `dev.ReadTexture` or sample `rt.ColorGPUTexture(i)` in a shader pass.
